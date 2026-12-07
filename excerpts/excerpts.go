// Package excerpts: where excerpts of the Rav's words written down by day (peimot: "טעימות", "פעימות הלב" --
// edited, not word for word) are in the lessons of their day, by their words, written to archive-stt as automatic
// annotations (kind clip, origin peimot:<day>/<document>/<NNN>, the excerpt's title and text in its texts).
//
// The excerpts: a folder of days, <dd.mm.yyyy>/<document>/NNN.txt (scripts/peimot/extract_peimot.py). The lessons of a
// day: a list made once from MDB (scripts/peimot-lessons.sql). An excerpt is looked for only in the lessons of its
// day (search.Anchored over the lesson's text: the transcript's words, else the heard ones); found in several (the
// morning lesson's text said again in the evening) -- the lesson with the lowest number that day (the morning one),
// then the one with more of its words.
package excerpts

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
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/Bnei-Baruch/archive-stt/clips"
	"github.com/Bnei-Baruch/archive-stt/models"
	"github.com/Bnei-Baruch/archive-stt/search"
)

const (
	// MinWords: a shorter excerpt is not looked for
	MinWords = 10
	// MinShare: fewer of the excerpt's words in the place -- not found
	MinShare = 0.4
	// SureShare: as many of them or more -- accepted; fewer -- suggested, needs_review
	SureShare = 0.6
	// EdgeWords: the excerpt's first and last words also looked for as they are (search.Index.Locate)
	EdgeWords = 8
	// Origin's prefix
	Origin = "peimot:"
	agent  = "archive-stt-excerpts"
)

// DayLayout: an excerpts' folder's name
const DayLayout = "02.01.2006"

// Lesson is a lesson part of a day (scripts/peimot-lessons.sql)
type Lesson struct {
	UID      string
	Part     int
	Number   int // the lesson's number that day: 1 -- the morning one; 0 unknown -- after the known
	Duration float64
	Name     string
}

// ReadLessons are the lessons by day (YYYY-MM-DD), in the list's order: day, lesson, part, duration, name, number
// (TABs)
func ReadLessons(path string) (map[string][]Lesson, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	out := map[string][]Lesson{}
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 64*1024), 1024*1024)
	for n := 1; sc.Scan(); n++ {
		line := sc.Text()
		if strings.TrimSpace(line) == "" || strings.HasPrefix(line, "#") {
			continue
		}
		c := strings.Split(line, "\t")
		if len(c) < 6 {
			return nil, fmt.Errorf("%s:%d: day, lesson, part, duration, name, number -- by TABs", path, n)
		}
		l := Lesson{UID: strings.TrimSpace(c[1]), Name: c[4]}
		l.Part, _ = strconv.Atoi(c[2])
		l.Duration, _ = strconv.ParseFloat(c[3], 64)
		l.Number, _ = strconv.Atoi(c[5])
		out[c[0]] = append(out[c[0]], l)
	}
	return out, sc.Err()
}

// Excerpt is an excerpt of a day
type Excerpt struct {
	ID    string // <dd.mm.yyyy>/<document>/<NNN>
	Day   string // YYYY-MM-DD
	Title string // the part of the lesson it is under (*...* lines), the last one of its document so far
	Text  string // as written, without the title lines, the bullets and the emphasis
	Words []string
}

var (
	titleRE   = regexp.MustCompile(`^\s*\*[^*]+\*\s*$`)
	speakerRE = regexp.MustCompile(`^\s*(?:ש|הרב|תלמיד|שאלה|תשובה)\s*:\s*`)
)

// Parse is an excerpt's text: its title (a line all in *...*) and the rest, without bullets and emphasis;
// spoken -- also without the speakers' labels (ש: / הרב:), the words to look for
func Parse(text string) (title, clean, spoken string) {
	var lines, said []string
	for _, line := range strings.Split(strings.ReplaceAll(text, "\r", ""), "\n") {
		if titleRE.MatchString(line) {
			if title == "" {
				title = strings.TrimSpace(strings.Trim(strings.TrimSpace(line), "*"))
			}
			continue
		}
		line = strings.TrimSpace(strings.NewReplacer("*", "", "•", "").Replace(line))
		if line == "" {
			continue
		}
		lines = append(lines, line)
		said = append(said, speakerRE.ReplaceAllString(line, ""))
	}
	return title, strings.Join(lines, "\n"), strings.Join(said, "\n")
}

// ReadExcerpts are the excerpts of the days from..to (both in; zero: no bound) in root, by day, document and number;
// folders not named by a day (_no_date) are left out
func ReadExcerpts(root string, from, to time.Time) ([]Excerpt, error) {
	days, err := os.ReadDir(root)
	if err != nil {
		return nil, err
	}
	type day struct {
		t    time.Time
		name string
	}
	var ds []day
	for _, d := range days {
		t, err := time.Parse(DayLayout, d.Name())
		if err != nil || !d.IsDir() || !from.IsZero() && t.Before(from) || !to.IsZero() && t.After(to) {
			continue
		}
		ds = append(ds, day{t, d.Name()})
	}
	sort.Slice(ds, func(a, b int) bool { return ds[a].t.Before(ds[b].t) })
	var out []Excerpt
	for _, d := range ds {
		docs, err := os.ReadDir(filepath.Join(root, d.name))
		if err != nil {
			return nil, err
		}
		for _, doc := range docs {
			if !doc.IsDir() {
				continue
			}
			files, err := filepath.Glob(filepath.Join(root, d.name, doc.Name(), "*.txt"))
			if err != nil {
				return nil, err
			}
			sort.Strings(files)
			title := ""
			for _, f := range files {
				b, err := os.ReadFile(f)
				if err != nil {
					return nil, err
				}
				t, clean, spoken := Parse(string(b))
				if t != "" {
					title = t
				}
				out = append(out, Excerpt{ID: d.name + "/" + doc.Name() + "/" + strings.TrimSuffix(filepath.Base(f), ".txt"),
					Day: d.t.Format("2006-01-02"), Title: title, Text: clean, Words: search.Words(spoken)})
			}
		}
	}
	return out, nil
}

// Place is where an excerpt is in a lesson
type Place struct {
	Lesson
	File       string
	Start, End float64
	Share      float64 // of the excerpt's words, in the place (each counted as many times as it is there)
	Matched    int     // the words of its pieces in the chain (search.Anchored)
	Pieces     int
}

// Share is the share of the words q among the index's words [from, to]
func Share(q []string, ix *search.Index, from, to int) float64 {
	if len(q) == 0 {
		return 0
	}
	have := map[string]int{}
	for i := from; i <= to; i++ {
		have[ix.Word(i)]++
	}
	hit := 0
	for _, w := range q {
		if have[w] > 0 {
			have[w]--
			hit++
		}
	}
	return float64(hit) / float64(len(q))
}

// Choose is the place to write of the places an excerpt was found at: of those with SureShare (its text said again
// later that day: the evening lesson repeats the morning one) -- the lesson with the lowest number (unknown: last),
// then the most of its words; none -- the most of them
func Choose(places []Place) *Place {
	var top *Place
	for i := range places {
		if top == nil || places[i].Share > top.Share {
			top = &places[i]
		}
	}
	if top == nil || top.Share < SureShare {
		return top
	}
	num := func(p *Place) int {
		if p.Number <= 0 {
			return math.MaxInt
		}
		return p.Number
	}
	best := top
	for i := range places {
		p := &places[i]
		if p.Share < SureShare {
			continue
		}
		if num(p) < num(best) || num(p) == num(best) && p.Share > best.Share {
			best = p
		}
	}
	return best
}

// Runner finds the excerpts in their days' lessons and writes them to archive-stt
type Runner struct {
	Base    string // archive-stt (the tunnel, or the service itself)
	HTTP    *http.Client
	Lessons map[string][]Lesson
	Again   bool // the excerpts in the lists done again
	DryRun  bool // nothing written: what would be
	// lists: excerpt<TAB>day<TAB>...; FoundPath appended, NotFoundPath rewritten
	FoundPath, NotFoundPath string
	Out                     io.Writer
	Stop                    <-chan struct{} // no next day; this one is finished

	clips.Lists
}

// Prepare reads the lists and leaves out the excerpts done (as clips.Lists.Skip)
func (r *Runner) Prepare(all []Excerpt) ([]Excerpt, error) {
	if err := r.Load(r.FoundPath, r.NotFoundPath, r.Out, r.DryRun); err != nil {
		return nil, err
	}
	var todo []Excerpt
	for _, e := range all {
		if !r.Skip(clips.Key(e.ID, e.Day), r.Again) {
			todo = append(todo, e)
		}
	}
	return todo, nil
}

// text is a lesson marked up: its file and the index of its text's words
type text struct {
	Lesson
	file string
	ix   *search.Index
}

// lessonText is the lesson's text (nil: no markup)
func (r *Runner) lessonText(l Lesson) (*text, error) {
	var doc struct {
		Media models.Media `json:"media"`
	}
	err := clips.Get(r.HTTP, r.Base, agent, "/cus/"+l.UID+"/markup", &doc)
	if errors.Is(err, clips.ErrNoMarkup) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	end := math.Max(doc.Media.DurationS, l.Duration)
	var words []models.Word
	for a := 0.0; a < end || a == 0; a += clips.MaxTextSpan {
		var t models.LessonText
		q := url.Values{"from": {fmt.Sprintf("%.3f", a)}, "to": {fmt.Sprintf("%.3f", a+clips.MaxTextSpan)}}
		if err := clips.Get(r.HTTP, r.Base, agent, "/cus/"+l.UID+"/text?"+q.Encode(), &t); err != nil {
			return nil, err
		}
		for _, w := range t.Words {
			if w.Start < a && a > 0 { // a word across a chunk's end is in both
				continue
			}
			words = append(words, models.Word{Word: w.Text, Start: w.Start, End: w.End})
		}
	}
	return &text{Lesson: l, file: doc.Media.FileUID, ix: search.NewWordsIndex(words)}, nil
}

// Find is where the excerpt is in the lessons: every place with MinShare, the chosen first; none -- nil
func Find(e Excerpt, lessons []*text) []Place {
	var places []Place
	n := len(e.Words)
	for _, l := range lessons {
		// by its pieces; by its first and last words as they are, if that holds more of it
		from, to, matched, pieces := l.ix.Anchored(e.Words)
		share := 0.0
		if from >= 0 {
			share = Share(e.Words, l.ix, from, to)
		}
		if a, b, found := l.ix.Locate(e.Words[:min(n, EdgeWords)], e.Words[max(0, n-EdgeWords):], n); found != "" {
			if s := Share(e.Words, l.ix, a, b); s > share {
				from, to, share = a, b, s
			}
		}
		if from < 0 || share < MinShare {
			continue
		}
		places = append(places, Place{Lesson: l.Lesson, File: l.file, Start: l.ix.Pos(from).Start,
			End: l.ix.Pos(to).End, Share: math.Round(share*1000) / 1000, Matched: matched, Pieces: pieces})
	}
	best := Choose(places)
	if best == nil {
		return nil
	}
	out := []Place{*best}
	for _, p := range places {
		if p.UID != best.UID {
			out = append(out, p)
		}
	}
	return out
}

// Run finds the excerpts (as ReadExcerpts gives them: by day), a day after another; an error only if a list
// cannot be written
func (r *Runner) Run(ctx context.Context, excerpts []Excerpt) error {
	r.SetTotal(len(excerpts))
	for i := 0; i < len(excerpts); {
		select {
		case <-r.Stop:
			r.Logf("stopped: %d excerpts not done", len(excerpts)-i)
			return nil
		case <-ctx.Done():
			return nil
		default:
		}
		j := i
		for j < len(excerpts) && excerpts[j].Day == excerpts[i].Day {
			j++
		}
		if err := r.runDay(excerpts[i:j]); err != nil {
			return err
		}
		i = j
	}
	return nil
}

func (r *Runner) runDay(excerpts []Excerpt) error {
	t0 := time.Now()
	day := excerpts[0].Day
	all := func(reason string) error {
		for _, e := range excerpts {
			if err := r.MarkNotFound(clips.Key(e.ID, e.Day), e.ID, reason, time.Since(t0)); err != nil {
				return err
			}
		}
		return nil
	}
	var lessons []*text
	var unmarked []string
	for _, l := range r.Lessons[day] {
		t, err := r.lessonText(l)
		if err != nil {
			return all(clips.ReasonError + ": lesson " + l.UID + ": " + err.Error())
		}
		if t == nil {
			unmarked = append(unmarked, l.UID)
			continue
		}
		lessons = append(lessons, t)
	}
	note := ""
	if len(unmarked) > 0 {
		note = ", no markup: " + strings.Join(unmarked, " ")
	}
	r.Logf("day %s: %d excerpts, %d lessons marked up%s", day, len(excerpts), len(lessons), note)
	switch {
	case len(r.Lessons[day]) == 0:
		return all(clips.ReasonNoMatch + ": no lessons that day")
	case len(lessons) == 0:
		return all(clips.ReasonError + ": no lesson of the day marked up") // done again once they are
	}
	for _, e := range excerpts {
		if err := r.runExcerpt(e, lessons); err != nil {
			return err
		}
	}
	return nil
}

func (r *Runner) runExcerpt(e Excerpt, lessons []*text) error {
	t0 := time.Now()
	k := clips.Key(e.ID, e.Day)
	if len(e.Words) < MinWords {
		return r.MarkNotFound(k, e.ID, fmt.Sprintf("%s: %d words, too short", clips.ReasonNoMatch, len(e.Words)),
			time.Since(t0))
	}
	places := Find(e, lessons)
	if places == nil {
		return r.MarkNotFound(k, e.ID, fmt.Sprintf("%s: under %.0f%% of its %d words in any lesson of the day",
			clips.ReasonNoMatch, MinShare*100, len(e.Words)), time.Since(t0))
	}
	p := places[0]
	var also []map[string]interface{}
	var alsoLine []string
	for _, o := range places[1:] {
		also = append(also, map[string]interface{}{"cu_uid": o.UID, "start": o.Start, "end": o.End, "share": o.Share})
		alsoLine = append(alsoLine, fmt.Sprintf("%s:%.0f-%.0f:%.2f", o.UID, o.Start, o.End, o.Share))
	}
	status, why := "accepted", ""
	if p.Share < SureShare {
		status, why = "suggested", fmt.Sprintf("share %.2f", p.Share)
	}
	data := map[string]interface{}{"method": "text", "source": "peimot", "share": p.Share, "matched": p.Matched,
		"pieces": p.Pieces, "words": len(e.Words), "lesson_number": p.Number}
	if also != nil {
		data["also_in"] = also
	}
	if why != "" {
		data["review"] = why
	}
	origin := Origin + e.ID
	a := &models.Annotation{Kind: "clip", FileUID: p.File, Start: p.Start, End: p.End, Origin: &origin,
		Status: status, NeedsReview: why != "", Data: data,
		Texts: map[string]models.AnnotationText{"he": {Title: e.Title, Description: e.Text}}}
	result := "would write"
	if !r.DryRun {
		var err error
		if result, err = clips.PutAuto(r.HTTP, r.Base, agent, p.UID, a); err != nil {
			return r.MarkNotFound(k, e.ID, clips.ReasonError+": write: "+err.Error(), time.Since(t0))
		}
	}
	line := fmt.Sprintf("%s\t%d\t%.3f-%.3f\t%.2f\t%d/%d\t%s\t%s\t%s", p.UID, p.Number, p.Start, p.End, p.Share,
		p.Matched, len(e.Words), status, result, strings.Join(alsoLine, ","))
	return r.MarkFound(k, e.ID+" in "+p.UID, line, time.Since(t0))
}
