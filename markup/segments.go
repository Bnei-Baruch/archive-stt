package markup

import (
	"strings"

	"github.com/Bnei-Baruch/archive-stt/common"
	"github.com/Bnei-Baruch/archive-stt/models"
)

// Segments: the lesson cut by meaning for a vector index (GET /cus/{uid}/segments). The unit is a chapter of the
// revision; its paragraphs' words are the text.
//
//  1. Adjacent chapters of one type are packed whole into a segment while the sum is <= target words: a series
//     of questions of one student (qa after qa, nothing else between, the same asker by the diarization) and
//     commentary on the same reading. Questions whose asker is not known, reading and other are never merged.
//  2. A segment over max words is cut into windows of whole paragraphs of about target words, one paragraph
//     overlapping; a paragraph over max words is cut by words into equal parts of <= target.
//  3. The last window under SegmentTailWords goes to the one before if they fit in max words together.
//
// Paragraphs outside every chapter are a chapter other; paragraphs without words are left out.

// SegmentTailWords: a window this short at the end of a cut segment joins the one before
const SegmentTailWords = 60

// SegWord is a word of a paragraph's text (as written) with its time on the media
type SegWord struct {
	Text       string
	Start, End float64
}

// SegParagraph is a paragraph of the revision with its words: the transcript's aligned ones or the heard ones.
// Asker: a student's paragraph -- the voice in the diarization (its speaker id, SPEAKER_NN), "" if not known.
type SegParagraph struct {
	models.Paragraph
	Words []SegWord
	Asker string
}

// Asker is the diarization's voice of a student's paragraph: the student diarize paragraph overlapping it most
// in time; "" if the paragraph is not a student's or none overlaps. The ids are a lesson's own: SPEAKER_NN.
func Asker(p models.Paragraph, ds []models.DiarizeParagraph) string {
	if p.Speaker == nil || *p.Speaker != common.RoleStudent {
		return ""
	}
	best, most := "", 0.0
	for _, d := range ds {
		if d.Start >= p.End || d.End <= p.Start || Role(d) != common.RoleStudent {
			continue
		}
		if o := min(d.End, p.End) - max(d.Start, p.Start); o > most {
			best, most = d.Speaker, o
		}
	}
	return best
}

// piece is a paragraph, or a part of a long one, with its words
type piece struct {
	i          int
	speaker    *string
	start, end float64
	words      []SegWord
}

// unit is the paragraphs of one chapter (in order), then the chapters merged
type unit struct {
	typ     string
	titles  []string // every chapter's title, empty ones too: the first is the segment's title
	context *string
	asker   string // qa: the voice of its first student paragraph; "" if not known
	pieces  []piece
	words   int
}

// Segments cuts the paragraphs by the chapters; target, max: words (max >= target > 0)
func Segments(chapters []models.Chapter, paras []SegParagraph, target, max int) []models.Segment {
	units := chapterUnits(chapters, paras)
	setContext(units)
	var out []models.Segment
	for _, u := range merge(units, target) {
		wins := windows(cutLong(u.pieces, target, max), target, max, u.words)
		for k, w := range wins {
			out = append(out, segment(len(out), u, w, k+1, len(wins)))
		}
	}
	if out == nil {
		out = []models.Segment{}
	}
	return out
}

// chapterUnits groups the paragraphs with words by their chapter, in order
func chapterUnits(chapters []models.Chapter, paras []SegParagraph) []*unit {
	var units []*unit
	last := -2 // the chapter of the last unit; -1: none
	for _, p := range paras {
		if len(p.Words) == 0 {
			continue
		}
		k := chapterOf(chapters, p.I)
		if k != last || len(units) == 0 {
			u := &unit{typ: "other", titles: []string{""}}
			if k >= 0 {
				u.typ, u.titles = chapters[k].Type, []string{chapters[k].Title}
			}
			units = append(units, u)
			last = k
		}
		u := units[len(units)-1]
		if u.asker == "" {
			u.asker = p.Asker
		}
		u.pieces = append(u.pieces, piece{i: p.I, speaker: p.Speaker, start: p.Start, end: p.End, words: p.Words})
		u.words += len(p.Words)
	}
	return units
}

// chapterOf is the index of the chapter with paragraph i, -1 if none
func chapterOf(chapters []models.Chapter, i int) int {
	for k, c := range chapters {
		if c.PStart <= i && i <= c.PEnd {
			return k
		}
	}
	return -1
}

// setContext gives commentary and qa the title of the last reading before them
func setContext(units []*unit) {
	var reading *string
	for _, u := range units {
		switch u.typ {
		case "reading":
			t := u.titles[0]
			reading = &t
		case "commentary", "qa":
			u.context = reading
		}
	}
}

func sameContext(a, b *string) bool {
	return (a == nil && b == nil) || (a != nil && b != nil && *a == *b)
}

// mergeable: adjacent questions of one known asker, or commentary on the same reading
func mergeable(prev, u *unit) bool {
	if prev.typ != u.typ || !sameContext(prev.context, u.context) {
		return false
	}
	switch u.typ {
	case "qa":
		return u.asker != "" && u.asker == prev.asker
	case "commentary":
		return true
	}
	return false
}

// merge packs adjacent mergeable units whole while the sum is <= target
func merge(units []*unit, target int) []*unit {
	var out []*unit
	for _, u := range units {
		if n := len(out); n > 0 {
			prev := out[n-1]
			if mergeable(prev, u) && prev.words+u.words <= target {
				prev.titles = append(prev.titles, u.titles...)
				prev.pieces = append(prev.pieces, u.pieces...)
				prev.words += u.words
				continue
			}
		}
		out = append(out, u)
	}
	return out
}

// cutLong cuts the paragraphs over max words into equal parts of <= target words; total: the words of all
func cutLong(ps []piece, target, max int) []piece {
	var out []piece
	for _, p := range ps {
		n := len(p.words)
		if n <= max {
			out = append(out, p)
			continue
		}
		parts := (n + target - 1) / target
		size := (n + parts - 1) / parts
		for a := 0; a < n; a += size {
			ws := p.words[a:min(a+size, n)]
			out = append(out, piece{i: p.i, speaker: p.speaker, start: ws[0].Start, end: ws[len(ws)-1].End, words: ws})
		}
	}
	return out
}

func wordsIn(ps []piece) int {
	n := 0
	for _, p := range ps {
		n += len(p.words)
	}
	return n
}

// windows: all the pieces if their words are <= max; else windows of about target words, one piece overlapping
// where it fits, a short last one joined to the one before
func windows(ps []piece, target, max, total int) [][]piece {
	if total <= max {
		return [][]piece{ps}
	}
	type span struct{ a, b int }
	var spans []span
	for a := 0; ; {
		b, n := a, 0
		for b < len(ps) && (n == 0 || n+len(ps[b].words) <= target) {
			n += len(ps[b].words)
			b++
		}
		spans = append(spans, span{a, b})
		if b >= len(ps) {
			break
		}
		// the last paragraph again, if the next window can take it with the next one: else that window would
		// be only the paragraph already given
		if b-1 > a && len(ps[b-1].words)+len(ps[b].words) <= target {
			a = b - 1
		} else {
			a = b
		}
	}
	if k := len(spans); k >= 2 {
		prev, last := spans[k-2], spans[k-1]
		if wordsIn(ps[last.a:last.b]) < SegmentTailWords && wordsIn(ps[prev.a:last.b]) <= max {
			spans = append(spans[:k-2], span{prev.a, last.b})
		}
	}
	out := make([][]piece, len(spans))
	for k, s := range spans {
		out[k] = ps[s.a:s.b]
	}
	return out
}

func segment(n int, u *unit, ps []piece, part, parts int) models.Segment {
	s := models.Segment{N: n, Type: u.typ, Title: u.titles[0], Context: u.context,
		Start: ps[0].start, End: ps[len(ps)-1].end, PStart: ps[0].i, PEnd: ps[len(ps)-1].i,
		Speakers: []string{}, Part: part, Parts: parts}
	var titles []string
	for _, t := range u.titles {
		if t != "" {
			titles = append(titles, t)
		}
	}
	if len(titles) > 1 {
		s.Titles = titles
	}
	seen := map[string]bool{}
	lines := make([]string, 0, len(ps))
	for _, p := range ps {
		if p.speaker != nil && !seen[*p.speaker] {
			seen[*p.speaker] = true
			s.Speakers = append(s.Speakers, *p.speaker)
		}
		ws := make([]string, len(p.words))
		for k, w := range p.words {
			ws[k] = w.Text
		}
		lines = append(lines, strings.Join(ws, " "))
		s.Words += len(p.words)
	}
	s.Text = strings.Join(lines, "\n")
	return s
}

// share is the part of [a, b] that [c, d] covers; 0 for an empty [a, b]
func share(a, b, c, d float64) float64 {
	if b <= a {
		return 0
	}
	return round2(max(0, min(b, d)-max(a, c)) / (b - a))
}

// overlaps: [c, d] (a moment if c = d) meets [a, b]
func overlaps(a, b, c, d float64) bool {
	if c == d {
		return a <= c && c <= b
	}
	return c < b && d > a
}

// AttachAnnotations gives every segment the annotations overlapping it, by time
func AttachAnnotations(segs []models.Segment, as []*models.Annotation) {
	for k := range segs {
		s := &segs[k]
		s.Annotations = []models.SegmentAnnotation{}
		for _, a := range as {
			if !overlaps(s.Start, s.End, a.Start, a.End) {
				continue
			}
			s.Annotations = append(s.Annotations, models.SegmentAnnotation{ID: a.ID, Kind: a.Kind, Origin: a.Origin,
				Status: a.Status, NeedsReview: a.NeedsReview, FileUID: a.FileUID, Start: a.Start, End: a.End,
				Share: share(s.Start, s.End, a.Start, a.End), Texts: a.Texts})
		}
	}
}

// Replays are the spans of earlier lessons a run's lesson plays: a recorded lesson's spans, the Rav's recorded
// clips found in it
func Replays(d models.RunData) []models.SegmentReplay {
	var out []models.SegmentReplay
	if r := d.Recorded; r != nil && r.Source != "" {
		for _, sp := range r.Spans {
			out = append(out, models.SegmentReplay{Kind: "recorded", Source: r.Source, Start: sp[0], End: sp[1]})
		}
	}
	if rc := d.RavClips; rc != nil {
		for _, c := range rc.Clips {
			r := models.SegmentReplay{Kind: "rav_clip", Source: c.Source, Start: c.Start, End: c.End}
			if len(c.Pieces) > 0 {
				st := c.Pieces[0].SourceStart
				r.SourceStart = &st
			}
			out = append(out, r)
		}
	}
	return out
}

// AttachReplays gives every segment the replayed spans overlapping it
func AttachReplays(segs []models.Segment, replays []models.SegmentReplay) {
	for k := range segs {
		s := &segs[k]
		for _, r := range replays {
			if r.End > r.Start && overlaps(s.Start, s.End, r.Start, r.End) {
				r.Share = share(s.Start, s.End, r.Start, r.End)
				s.Replay = append(s.Replay, r)
			}
		}
	}
}
