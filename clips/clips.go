// Package clips: where MDB's clips are in the lessons they were cut from, by their sound (audiomatch), written to
// archive-stt as automatic annotations (kind clip, origin mdb:<clip uid>) through its API -- the server is the
// only writer of its SQLite.
//
// A lesson's sound is decoded once for all its clips. The files: those of the units' markup (media.file_uid), so the
// time in a clip's markup and in its pieces is on one scale; a unit with no markup -- its sound as markup would take
// it (kmedia.MediaFile). Found and sure (nothing to review) -- accepted at once; else suggested, needs_review.
package clips

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/Bnei-Baruch/archive-stt/audiomatch"
	"github.com/Bnei-Baruch/archive-stt/kmedia"
	"github.com/Bnei-Baruch/archive-stt/markup"
	"github.com/Bnei-Baruch/archive-stt/models"
	"github.com/Bnei-Baruch/archive-stt/search"
)

const (
	// a found clip needs a person's look when ...
	MinCoverage  = 0.8  // less of it is in pieces
	MaxGapS      = 60.0 // its pieces are further apart in the lesson
	MinTextMatch = 0.5  // fewer of its heard words are the lesson's there
	// MinTextWords: a clip with fewer heard words (a song, music) is not checked by its words
	MinTextWords = 20
	// TextSlackS: the lesson's words looked at around a piece
	TextSlackS = 2.0
	// MaxTextSpan: seconds one GET /cus/{uid}/text gives (api.MaxTextSpan)
	MaxTextSpan = 900.0
)

// Reasons a clip is not found in a lesson (clips-not-found.txt); ReasonError -- tried again by the next pass
const (
	ReasonNoMatch = "no match"
	ReasonNoFile  = "no file"
	ReasonError   = "error"
)

// Pair is a clip and a unit it was cut from (MDB's content_unit_derivations; scripts/clips-pairs.sql)
type Pair struct {
	Clip       string
	Source     string
	SourceType string // LESSON_PART, VIDEO_PROGRAM_CHAPTER, ...
	Sources    int    // the clip's sources, of every type
}

// ReadPairs reads the pairs: clip<TAB>source<TAB>type<TAB>the clip's sources per line (# -- a comment), from a file
// or stdin ("-"), of these types (all if none), only the clips with one source if single; a source's clips
// together (its sound is decoded once for them all), in the order the sources come
func ReadPairs(path string, stdin io.Reader, types []string, single bool) ([]Pair, error) {
	in := stdin
	if path != "-" {
		f, err := os.Open(path)
		if err != nil {
			return nil, err
		}
		defer f.Close()
		in = f
	}
	want := map[string]bool{}
	for _, t := range types {
		want[t] = true
	}
	bySource := map[string][]Pair{}
	var order []string
	sc := bufio.NewScanner(in)
	for n := 1; sc.Scan(); n++ {
		line := strings.TrimSpace(sc.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		f := strings.Split(line, "\t")
		if len(f) != 4 {
			return nil, fmt.Errorf("%s:%d: clip, source, type, sources -- by TABs", path, n)
		}
		p := Pair{Clip: f[0], Source: f[1], SourceType: f[2]}
		var err error
		if p.Sources, err = strconv.Atoi(f[3]); err != nil || !kmedia.UIDRe.MatchString(p.Clip) ||
			!kmedia.UIDRe.MatchString(p.Source) {
			return nil, fmt.Errorf("%s:%d: clip, source, type, sources -- by TABs", path, n)
		}
		if len(want) > 0 && !want[p.SourceType] || single && p.Sources != 1 {
			continue
		}
		if _, seen := bySource[p.Source]; !seen {
			order = append(order, p.Source)
		}
		bySource[p.Source] = append(bySource[p.Source], p)
	}
	if err := sc.Err(); err != nil {
		return nil, err
	}
	var out []Pair
	for _, s := range order {
		out = append(out, bySource[s]...)
	}
	return out, nil
}

type Runner struct {
	Base     string // archive-stt (the tunnel, or the service itself)
	HTTP     *http.Client
	Kmedia   *kmedia.Client
	Decode   func(ctx context.Context, source string) ([]float32, error)
	Parallel int  // clips of a lesson matched at once
	Again    bool // the pairs in the lists done again
	DryRun   bool // nothing decoded or written: what would be done
	// lists: clip<TAB>lesson<TAB>...; FoundPath appended, NotFoundPath rewritten
	FoundPath, NotFoundPath string
	Out                     io.Writer
	Stop                    <-chan struct{} // no next lesson; the clips of this one are finished

	Lists // the lists, the log, the counts
}

const agent = "archive-stt-clips"

// Prepare reads the lists and leaves out the pairs done: found, or not found for a reason other than an error
// (unless Again)
func (r *Runner) Prepare(pairs []Pair) ([]Pair, error) {
	if err := r.Load(r.FoundPath, r.NotFoundPath, r.Out, r.DryRun); err != nil {
		return nil, err
	}
	var todo []Pair
	for _, p := range pairs {
		if !r.Skip(Key(p.Clip, p.Source), r.Again) {
			todo = append(todo, p)
		}
	}
	return todo, nil
}

func (r *Runner) markFound(p Pair, line string, took time.Duration) error {
	return r.MarkFound(Key(p.Clip, p.Source), p.Clip+" in "+p.Source, line, took)
}

func (r *Runner) markNotFound(p Pair, reason string, took time.Duration) error {
	return r.MarkNotFound(Key(p.Clip, p.Source), p.Clip+" in "+p.Source, reason, took)
}

func (r *Runner) get(path string, out interface{}) error {
	return Get(r.HTTP, r.Base, agent, path, out)
}

// unitFile is the file of the unit's sound: its markup's (marked true), else as markup would take it
func (r *Runner) unitFile(uid string) (string, bool, error) {
	f, err := UnitFile(r.HTTP, r.Base, agent, r.Kmedia, uid)
	return f.UID, f.Marked, err
}

// File is a unit's file of its sound
type File struct {
	UID       string
	Marked    bool    // its markup's; else as markup would take it
	DurationS float64 // 0 -- unknown
}

// UnitFile is the file of the unit's sound: its markup's, else as markup would take it (kmedia.MediaFile in its
// original language); no file -- UID empty; kmedia has no such unit -- kmedia.ErrNotFound
func UnitFile(c *http.Client, base, agent string, k *kmedia.Client, uid string) (File, error) {
	var doc struct {
		Media models.Media `json:"media"`
	}
	err := Get(c, base, agent, "/cus/"+uid+"/markup", &doc)
	if err == nil && doc.Media.FileUID != "" {
		return File{UID: doc.Media.FileUID, Marked: true, DurationS: doc.Media.DurationS}, nil
	}
	if err != nil && !errors.Is(err, ErrNoMarkup) {
		return File{}, err
	}
	u, err := k.FetchUnit(uid)
	if err != nil {
		return File{}, fmt.Errorf("kmedia %s: %w", uid, err)
	}
	lang := u.OriginalLanguage
	if lang == "" {
		lang = kmedia.OriginalLanguage(u)
	}
	f := kmedia.MediaFile(u, lang)
	if f == nil {
		return File{DurationS: u.Duration}, nil
	}
	d := f.Duration
	if d == 0 {
		d = u.Duration
	}
	return File{UID: f.ID, DurationS: d}, nil
}

// words are the unit's words in [from, to) (by the text of its current markup), normalized
func (r *Runner) words(uid string, from, to float64) ([]string, error) {
	var out []string
	from = math.Max(0, from)
	for a := from; a < to; a += MaxTextSpan {
		b := math.Min(to, a+MaxTextSpan)
		var t models.LessonText
		q := url.Values{"from": {fmt.Sprintf("%.3f", a)}, "to": {fmt.Sprintf("%.3f", b)}}
		if err := r.get("/cus/"+uid+"/text?"+q.Encode(), &t); err != nil {
			return nil, err
		}
		for _, w := range t.Words {
			// a word across a chunk's end is in both
			if w.Start < a && a > from {
				continue
			}
			if n := search.Norm(w.Text); n != "" {
				out = append(out, n)
			}
		}
	}
	return out, nil
}

// TextMatch is the share of the clip's words that are the lesson's at the same place of the alignment (equal, or
// nearly: markup.FuzzyThreshold), piece by piece; the clip's words counted
func TextMatch(clip, lesson [][]string) (float64, int) {
	same, n := 0, 0
	for i := range clip {
		n += len(clip[i])
		for _, op := range markup.WordOps(clip[i], lesson[i], markup.FuzzyThreshold) {
			if op.Kind == "eq" {
				same++
			}
		}
	}
	if n == 0 {
		return 0, 0
	}
	return math.Round(float64(same)/float64(n)*1000) / 1000, n
}

// textMatch: the clip's words against the lesson's on its pieces; ok false if either has no markup or the clip has
// too few words
func (r *Runner) textMatch(clip, lesson string, m *audiomatch.Match) (float64, bool, error) {
	var cw, lw [][]string
	for _, p := range m.Pieces {
		c, err := r.words(clip, p.ClipStart, p.ClipEnd)
		if errors.Is(err, ErrNoMarkup) {
			return 0, false, nil
		}
		if err != nil {
			return 0, false, err
		}
		l, err := r.words(lesson, p.Start-TextSlackS, p.End+TextSlackS)
		if errors.Is(err, ErrNoMarkup) {
			return 0, false, nil
		}
		if err != nil {
			return 0, false, err
		}
		cw, lw = append(cw, c), append(lw, l)
	}
	score, n := TextMatch(cw, lw)
	if n < MinTextWords {
		return 0, false, nil
	}
	return score, true, nil
}

// Review: why a person should look at a found clip ("" -- sure)
func Review(m *audiomatch.Match) string {
	var why []string
	if m.Coverage < MinCoverage {
		why = append(why, fmt.Sprintf("coverage %.2f", m.Coverage))
	}
	if !m.Ordered {
		why = append(why, "not in order")
	}
	gap := 0.0
	for i := 1; i < len(m.Pieces); i++ {
		gap = math.Max(gap, m.Pieces[i].Start-m.Pieces[i-1].End)
	}
	if gap > MaxGapS {
		why = append(why, fmt.Sprintf("gap %.0fs", gap))
	}
	fine := false
	for _, p := range m.Pieces {
		fine = fine || p.Fine
	}
	if !fine {
		why = append(why, "not fine")
	}
	return strings.Join(why, ", ")
}

// lesson is a lesson's sound, decoded once for its clips
type lesson struct {
	uid, file string
	marked    bool
	pcm       []float32
	features  *audiomatch.Features
}

// Run finds the pairs' clips in their lessons, a lesson after another (the pairs by lesson, as ReadPairs gives
// them); an error only if a list cannot be written
func (r *Runner) Run(ctx context.Context, pairs []Pair) error {
	parallel := max(1, r.Parallel)
	r.SetTotal(len(pairs))
	for i := 0; i < len(pairs); {
		select {
		case <-r.Stop:
			r.Logf("stopped: %d pairs not done", len(pairs)-i)
			return nil
		default:
		}
		j := i
		for j < len(pairs) && pairs[j].Source == pairs[i].Source {
			j++
		}
		if err := r.runLesson(ctx, pairs[i:j], parallel); err != nil {
			return err
		}
		i = j
	}
	return nil
}

func (r *Runner) runLesson(ctx context.Context, pairs []Pair, parallel int) error {
	t0 := time.Now()
	l := &lesson{uid: pairs[0].Source}
	all := func(reason string) error {
		for _, p := range pairs {
			if err := r.markNotFound(p, reason, time.Since(t0)); err != nil {
				return err
			}
		}
		return nil
	}
	var err error
	l.file, l.marked, err = r.unitFile(l.uid)
	switch {
	case err != nil:
		return all(ReasonError + ": lesson: " + err.Error())
	case l.file == "":
		return all(ReasonNoFile + ": lesson")
	}
	marked := "no markup"
	if l.marked {
		marked = "markup"
	}
	r.Logf("lesson %s (%s): file %s (%s), %d clips", l.uid, pairs[0].SourceType, l.file, marked, len(pairs))
	if !r.DryRun {
		if l.pcm, err = r.Decode(ctx, r.Kmedia.AudioURL(l.file)); err != nil {
			return all(ReasonError + ": lesson: " + err.Error())
		}
		l.features = audiomatch.Feature(l.pcm)
	}

	work := make(chan Pair)
	errs := make(chan error, len(pairs))
	var wg sync.WaitGroup
	for w := 0; w < parallel; w++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for p := range work {
				if err := r.runClip(ctx, l, p); err != nil {
					errs <- err
				}
			}
		}()
	}
	for _, p := range pairs {
		work <- p
	}
	close(work)
	wg.Wait()
	close(errs)
	return <-errs // nil if none
}

func (r *Runner) runClip(ctx context.Context, l *lesson, p Pair) error {
	t0 := time.Now()
	notFound := func(reason string) error { return r.markNotFound(p, reason, time.Since(t0)) }
	file, marked, err := r.unitFile(p.Clip)
	switch {
	case err != nil:
		return notFound(ReasonError + ": clip: " + err.Error())
	case file == "":
		return notFound(ReasonNoFile + ": clip")
	}
	if r.DryRun {
		return r.markFound(p, fmt.Sprintf("would match file %s (markup %v)", file, marked), time.Since(t0))
	}
	pcm, err := r.Decode(ctx, r.Kmedia.AudioURL(file))
	if err != nil {
		return notFound(ReasonError + ": clip: " + err.Error())
	}
	m := audiomatch.Locate(pcm, l.pcm, l.features)
	switch {
	case m == nil && len(pcm) > len(l.pcm):
		return notFound(ReasonNoMatch + ": the clip is longer than the lesson")
	case m == nil:
		return notFound(ReasonNoMatch + ": the clip is too short")
	case !m.Found():
		return notFound(fmt.Sprintf("%s: score %.3f, coverage %.2f", ReasonNoMatch, m.Score, m.Coverage))
	}

	data := map[string]interface{}{"clip_file_uid": file, "method": "audio", "score": m.Score,
		"coverage": m.Coverage, "ordered": m.Ordered, "pieces": m.Pieces, "source_type": p.SourceType}
	why := Review(m)
	if marked && l.marked {
		tm, ok, err := r.textMatch(p.Clip, l.uid, m)
		if err != nil {
			return notFound(ReasonError + ": text: " + err.Error())
		}
		if ok {
			data["text_match"] = tm
			if tm < MinTextMatch {
				why = strings.TrimPrefix(why+fmt.Sprintf(", text %.2f", tm), ", ")
			}
		}
	}
	status := "accepted"
	if why != "" {
		status = "suggested"
		data["review"] = why
	}
	origin := "mdb:" + p.Clip
	a := &models.Annotation{Kind: "clip", FileUID: l.file, Start: m.Start, End: m.End, Origin: &origin,
		Status: status, NeedsReview: why != "", Data: data}
	result, err := r.put(l.uid, a)
	if err != nil {
		return notFound(ReasonError + ": write: " + err.Error())
	}
	line := fmt.Sprintf("%.3f-%.3f\t%.3f\t%.2f\t%d\t%s\t%s", m.Start, m.End, m.Score, m.Coverage, len(m.Pieces),
		status, result)
	if why != "" {
		line += "\t" + why
	}
	return r.markFound(p, line, time.Since(t0))
}

func (r *Runner) put(lesson string, a *models.Annotation) (string, error) {
	return PutAuto(r.HTTP, r.Base, agent, lesson, a)
}
