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
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/url"
	"os"
	"sort"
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

// ErrNoMarkup: the unit has no markup (in that language)
var ErrNoMarkup = errors.New("no markup")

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

	mu       sync.Mutex
	found    map[string]bool
	notFound map[string]string
	total    int
	done     int
	Found    int
	NotFound int
	Errors   int
	Skipped  int
}

func key(clip, lesson string) string {
	return clip + "\t" + lesson
}

func (r *Runner) logf(format string, a ...interface{}) {
	r.mu.Lock()
	defer r.mu.Unlock()
	fmt.Fprintf(r.Out, "%s %s\n", time.Now().Format("15:04:05"), fmt.Sprintf(format, a...))
}

// readPairs is clip<TAB>lesson -> the rest of the line, from a list; empty if there is none
func readPairs(path string) (map[string]string, error) {
	out := map[string]string{}
	f, err := os.Open(path)
	if os.IsNotExist(err) {
		return out, nil
	}
	if err != nil {
		return nil, err
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		parts := strings.SplitN(sc.Text(), "\t", 3)
		if len(parts) < 2 || strings.HasPrefix(parts[0], "#") {
			continue
		}
		rest := ""
		if len(parts) == 3 {
			rest = parts[2]
		}
		out[key(strings.TrimSpace(parts[0]), strings.TrimSpace(parts[1]))] = rest
	}
	return out, sc.Err()
}

// Prepare reads the lists and leaves out the pairs done: found, or not found for a reason other than an error
// (unless Again)
func (r *Runner) Prepare(pairs []Pair) ([]Pair, error) {
	found, err := readPairs(r.FoundPath)
	if err != nil {
		return nil, err
	}
	r.notFound, err = readPairs(r.NotFoundPath)
	if err != nil {
		return nil, err
	}
	r.found = map[string]bool{}
	for k := range found {
		r.found[k] = true
	}
	var todo []Pair
	for _, p := range pairs {
		k := key(p.Clip, p.Source)
		reason, notFound := r.notFound[k]
		if !r.Again && (r.found[k] || notFound && !strings.HasPrefix(reason, ReasonError)) {
			r.Skipped++
			continue
		}
		todo = append(todo, p)
	}
	return todo, nil
}

func (r *Runner) saveNotFound() error {
	keys := make([]string, 0, len(r.notFound))
	for k := range r.notFound {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	var b strings.Builder
	for _, k := range keys {
		fmt.Fprintf(&b, "%s\t%s\n", k, r.notFound[k])
	}
	if err := os.WriteFile(r.NotFoundPath+".tmp", []byte(b.String()), 0o644); err != nil {
		return err
	}
	return os.Rename(r.NotFoundPath+".tmp", r.NotFoundPath)
}

func (r *Runner) progress() string {
	return fmt.Sprintf("[%d/%d]", r.done, r.total)
}

func (r *Runner) markFound(p Pair, line string, took time.Duration) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.done++
	r.Found++
	k := key(p.Clip, p.Source)
	fmt.Fprintf(r.Out, "%s %s in %s: %s (%.0fs) %s\n", time.Now().Format("15:04:05"), p.Clip, p.Source, line,
		took.Seconds(), r.progress())
	if r.DryRun {
		return nil
	}
	if !r.found[k] {
		r.found[k] = true
		f, err := os.OpenFile(r.FoundPath, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
		if err != nil {
			return err
		}
		_, err = fmt.Fprintf(f, "%s\t%s\n", k, line)
		f.Close()
		if err != nil {
			return err
		}
	}
	if _, was := r.notFound[k]; was {
		delete(r.notFound, k)
		return r.saveNotFound()
	}
	return nil
}

func (r *Runner) markNotFound(p Pair, reason string, took time.Duration) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.done++
	if strings.HasPrefix(reason, ReasonError) {
		r.Errors++
	} else {
		r.NotFound++
	}
	reason = strings.Join(strings.Fields(reason), " ")
	fmt.Fprintf(r.Out, "%s %s in %s: NOT FOUND -- %s (%.0fs) %s\n", time.Now().Format("15:04:05"), p.Clip, p.Source,
		reason, took.Seconds(), r.progress())
	if r.DryRun {
		return nil
	}
	r.notFound[key(p.Clip, p.Source)] = reason
	return r.saveNotFound()
}

// get GETs the archive-stt path into out (if not nil): ErrNoMarkup on 404
func (r *Runner) get(path string, out interface{}) error {
	req, err := http.NewRequest(http.MethodGet, r.Base+path, nil)
	if err != nil {
		return err
	}
	req.Header.Set("User-Agent", "archive-stt-clips")
	res, err := r.HTTP.Do(req)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	if res.StatusCode == http.StatusNotFound {
		return ErrNoMarkup
	}
	if res.StatusCode != http.StatusOK {
		b, _ := io.ReadAll(io.LimitReader(res.Body, 500))
		return fmt.Errorf("GET %s: %d %s", path, res.StatusCode, strings.TrimSpace(string(b)))
	}
	if out == nil {
		return nil
	}
	return json.NewDecoder(res.Body).Decode(out)
}

// unitFile is the file of the unit's sound: its markup's (marked true), else as markup would take it
func (r *Runner) unitFile(uid string) (string, bool, error) {
	var doc struct {
		Media models.Media `json:"media"`
	}
	err := r.get("/cus/"+uid+"/markup", &doc)
	if err == nil && doc.Media.FileUID != "" {
		return doc.Media.FileUID, true, nil
	}
	if err != nil && !errors.Is(err, ErrNoMarkup) {
		return "", false, err
	}
	u, err := r.Kmedia.FetchUnit(uid)
	if err != nil {
		return "", false, fmt.Errorf("kmedia %s: %w", uid, err)
	}
	lang := u.OriginalLanguage
	if lang == "" {
		lang = kmedia.OriginalLanguage(u)
	}
	f := kmedia.MediaFile(u, lang)
	if f == nil {
		return "", false, nil
	}
	return f.ID, false, nil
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
	r.total = len(pairs)
	for i := 0; i < len(pairs); {
		select {
		case <-r.Stop:
			r.logf("stopped: %d pairs not done", len(pairs)-i)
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
	r.logf("lesson %s (%s): file %s (%s), %d clips", l.uid, pairs[0].SourceType, l.file, marked, len(pairs))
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

// put writes the annotation (PUT /cus/{lesson}/annotations/auto); the result: created, updated, unchanged, kept.
// The network failing (a tunnel, a restart) is tried again a few times.
func (r *Runner) put(lesson string, a *models.Annotation) (string, error) {
	body, err := json.Marshal(a)
	if err != nil {
		return "", err
	}
	var last error
	for try := 0; try < 4; try++ {
		if try > 0 {
			time.Sleep(time.Duration(try*10) * time.Second)
		}
		req, err := http.NewRequest(http.MethodPut, r.Base+"/cus/"+lesson+"/annotations/auto", strings.NewReader(string(body)))
		if err != nil {
			return "", err
		}
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("User-Agent", "archive-stt-clips")
		res, err := r.HTTP.Do(req)
		if err != nil {
			last = err
			continue
		}
		b, _ := io.ReadAll(res.Body)
		res.Body.Close()
		if res.StatusCode >= 500 {
			last = fmt.Errorf("%d %s", res.StatusCode, strings.TrimSpace(string(b)))
			continue
		}
		if res.StatusCode != http.StatusOK && res.StatusCode != http.StatusCreated {
			return "", fmt.Errorf("%d %s", res.StatusCode, strings.TrimSpace(string(b)))
		}
		var out struct {
			Result string `json:"result"`
		}
		if err := json.Unmarshal(b, &out); err != nil {
			return "", err
		}
		return out.Result, nil
	}
	return "", last
}

// Summary prints what this pass did
func (r *Runner) Summary() {
	r.logf("done: %d found, %d not found, %d errors (tried again by the next pass), %d skipped (in the lists)",
		r.Found, r.NotFound, r.Errors, r.Skipped)
	if !r.DryRun {
		fmt.Fprintf(r.Out, "lists: %d in %s, %d in %s\n", len(r.found), r.FoundPath, len(r.notFound), r.NotFoundPath)
	}
}
