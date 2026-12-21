package markup

import (
	"reflect"
	"strconv"
	"strings"
	"testing"

	"github.com/Bnei-Baruch/archive-stt/models"
)

func eqSeg(t *testing.T, got, want interface{}) {
	t.Helper()
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("\ngot  %#v\nwant %#v", got, want)
	}
}

// para is paragraph i with n words, a second each from start, said by speaker ("" -- none), asked by asker
func para(i int, start float64, n int, speaker, asker string) SegParagraph {
	p := SegParagraph{Paragraph: models.Paragraph{I: i, Start: start, End: start + float64(n)}, Asker: asker}
	if speaker != "" {
		s := speaker
		p.Speaker = &s
	}
	for k := 0; k < n; k++ {
		t := start + float64(k)
		p.Words = append(p.Words, SegWord{Text: "w" + strconv.Itoa(i) + "_" + strconv.Itoa(k), Start: t, End: t + 1})
	}
	return p
}

func ch(typ, title string, a, b int) models.Chapter {
	return models.Chapter{Type: typ, Title: title, PStart: a, PEnd: b}
}

type segShape struct {
	Type, Title  string
	Titles       []string
	Context      string
	PStart, PEnd int
	Words        int
	Part, Parts  int
}

func shapes(ss []models.Segment) []segShape {
	out := make([]segShape, len(ss))
	for k, s := range ss {
		c := ""
		if s.Context != nil {
			c = *s.Context
		}
		out[k] = segShape{s.Type, s.Title, s.Titles, c, s.PStart, s.PEnd, s.Words, s.Part, s.Parts}
	}
	return out
}

// A series of one student's questions is packed whole up to target; another student, an unknown asker or
// anything between starts a new segment. Commentary gets the reading's title as context.
func TestQuestionsOfOneStudentArePackedWhole(t *testing.T) {
	chapters := []models.Chapter{
		ch("other", "", 0, 0),
		ch("reading", "קריין: קטע 1", 1, 1),
		ch("commentary", "", 2, 2),
		ch("qa", "שאלה: א", 3, 4),
		ch("qa", "שאלה: ב", 5, 6),
		ch("qa", "שאלה: ג", 7, 8),   // another student
		ch("qa", "שאלה: ד", 9, 10),  // the asker not known
		ch("qa", "שאלה: ה", 11, 12), // the first student again, but over target with ג... a new run anyway
	}
	paras := []SegParagraph{
		para(0, 0, 10, "rav", ""),
		para(1, 10, 20, "reader", ""),
		para(2, 30, 40, "rav", ""),
		para(3, 70, 5, "student", "SPEAKER_01"), para(4, 75, 20, "rav", ""),
		para(5, 95, 5, "student", "SPEAKER_01"), para(6, 100, 20, "rav", ""),
		para(7, 120, 5, "student", "SPEAKER_02"), para(8, 125, 20, "rav", ""),
		para(9, 145, 5, "student", ""), para(10, 150, 20, "rav", ""),
		para(11, 170, 5, "student", "SPEAKER_01"), para(12, 175, 20, "rav", ""),
	}
	got := Segments(chapters, paras, 100, 150)
	eqSeg(t, shapes(got), []segShape{
		{"other", "", nil, "", 0, 0, 10, 1, 1},
		{"reading", "קריין: קטע 1", nil, "", 1, 1, 20, 1, 1},
		{"commentary", "", nil, "קריין: קטע 1", 2, 2, 40, 1, 1},
		{"qa", "שאלה: א", []string{"שאלה: א", "שאלה: ב"}, "קריין: קטע 1", 3, 6, 50, 1, 1},
		{"qa", "שאלה: ג", nil, "קריין: קטע 1", 7, 8, 25, 1, 1},
		{"qa", "שאלה: ד", nil, "קריין: קטע 1", 9, 10, 25, 1, 1},
		{"qa", "שאלה: ה", nil, "קריין: קטע 1", 11, 12, 25, 1, 1},
	})
	s := got[3]
	eqSeg(t, []interface{}{s.N, s.Start, s.End, s.Speakers}, []interface{}{3, 70.0, 120.0, []string{"student", "rav"}})
	eqSeg(t, strings.Count(s.Text, "\n"), 3) // a line per paragraph
}

// One student's questions stop being packed at target; commentary on another reading is not merged
func TestPackingStopsAtTarget(t *testing.T) {
	chapters := []models.Chapter{
		ch("qa", "q1", 0, 0), ch("qa", "q2", 1, 1), ch("qa", "q3", 2, 2),
		ch("reading", "r1", 3, 3), ch("commentary", "", 4, 4), ch("commentary", "", 5, 5),
		ch("reading", "r2", 6, 6), ch("commentary", "", 7, 7),
	}
	paras := []SegParagraph{
		para(0, 0, 40, "student", "S1"), para(1, 40, 40, "student", "S1"), para(2, 80, 40, "student", "S1"),
		para(3, 120, 10, "reader", ""), para(4, 130, 30, "rav", ""), para(5, 160, 30, "rav", ""),
		para(6, 190, 10, "reader", ""), para(7, 200, 30, "rav", ""),
	}
	got := shapes(Segments(chapters, paras, 100, 150))
	eqSeg(t, got, []segShape{
		{"qa", "q1", []string{"q1", "q2"}, "", 0, 1, 80, 1, 1},
		{"qa", "q3", nil, "", 2, 2, 40, 1, 1},
		{"reading", "r1", nil, "", 3, 3, 10, 1, 1},
		{"commentary", "", nil, "r1", 4, 5, 60, 1, 1},
		{"reading", "r2", nil, "", 6, 6, 10, 1, 1},
		{"commentary", "", nil, "r2", 7, 7, 30, 1, 1},
	})
}

// A long chapter is cut into windows of whole paragraphs, one overlapping; a short tail joins the one before
func TestLongChapterIsCutWithOverlap(t *testing.T) {
	chapters := []models.Chapter{ch("commentary", "", 0, 4)}
	paras := []SegParagraph{
		para(0, 0, 60, "rav", ""), para(1, 60, 60, "rav", ""), para(2, 120, 60, "rav", ""),
		para(3, 180, 60, "rav", ""), para(4, 240, 20, "rav", ""),
	}
	got := Segments(chapters, paras, 130, 160)
	eqSeg(t, shapes(got), []segShape{
		{"commentary", "", nil, "", 0, 1, 120, 1, 4},
		{"commentary", "", nil, "", 1, 2, 120, 2, 4},
		{"commentary", "", nil, "", 2, 3, 120, 3, 4},
		{"commentary", "", nil, "", 3, 4, 80, 4, 4}, // 80 words: not a tail
	})
	eqSeg(t, []float64{got[1].Start, got[1].End}, []float64{60, 180})

	// no overlap where the paragraph would not fit with the next one; a tail under 60 words joins the window before
	paras = []SegParagraph{para(0, 0, 50, "rav", ""), para(1, 50, 50, "rav", ""), para(2, 100, 100, "rav", ""),
		para(3, 200, 30, "rav", "")}
	chapters = []models.Chapter{ch("commentary", "", 0, 3)}
	eqSeg(t, shapes(Segments(chapters, paras, 100, 160)), []segShape{
		{"commentary", "", nil, "", 0, 1, 100, 1, 2},
		{"commentary", "", nil, "", 2, 3, 130, 2, 2},
	})
}

// A paragraph over max words is cut by words into equal parts of <= target, with their words' times
func TestLongParagraphIsCutByWords(t *testing.T) {
	chapters := []models.Chapter{ch("commentary", "", 0, 0)}
	got := Segments(chapters, []SegParagraph{para(0, 0, 250, "rav", "")}, 100, 150)
	eqSeg(t, shapes(got), []segShape{
		{"commentary", "", nil, "", 0, 0, 84, 1, 3},
		{"commentary", "", nil, "", 0, 0, 84, 2, 3},
		{"commentary", "", nil, "", 0, 0, 82, 3, 3},
	})
	eqSeg(t, []float64{got[1].Start, got[1].End}, []float64{84, 168})
	if !strings.HasPrefix(got[1].Text, "w0_84 ") {
		t.Fatal(got[1].Text[:20])
	}
}

// Paragraphs outside every chapter are other; paragraphs without words are left out; no paragraphs: none
func TestOutsideChaptersAndEmpty(t *testing.T) {
	chapters := []models.Chapter{ch("reading", "r", 2, 3)}
	paras := []SegParagraph{para(0, 0, 5, "", ""), para(1, 5, 0, "rav", ""), para(2, 5, 10, "reader", ""),
		para(3, 15, 0, "reader", ""), para(4, 15, 5, "rav", "")}
	eqSeg(t, shapes(Segments(chapters, paras, 100, 150)), []segShape{
		{"other", "", nil, "", 0, 0, 5, 1, 1},
		{"reading", "r", nil, "", 2, 2, 10, 1, 1},
		{"other", "", nil, "", 4, 4, 5, 1, 1},
	})
	eqSeg(t, Segments(chapters, nil, 100, 150), []models.Segment{})
}

func TestAskerByTheDiarization(t *testing.T) {
	ds := []models.DiarizeParagraph{
		{Speaker: "Rav", Label: "הרב", Start: 0, End: 10},
		{Speaker: "SPEAKER_01", Start: 10, End: 12},
		{Speaker: "SPEAKER_02", Start: 12, End: 20},
		{Speaker: "Reader", Label: "קריין", Start: 20, End: 30},
	}
	student, rav := "student", "rav"
	eqSeg(t, Asker(models.Paragraph{Start: 9, End: 19, Speaker: &student}, ds), "SPEAKER_02") // the most overlap
	eqSeg(t, Asker(models.Paragraph{Start: 10, End: 11, Speaker: &student}, ds), "SPEAKER_01")
	eqSeg(t, Asker(models.Paragraph{Start: 21, End: 25, Speaker: &student}, ds), "") // only the reader there
	eqSeg(t, Asker(models.Paragraph{Start: 10, End: 20, Speaker: &rav}, ds), "")     // not a student's
	eqSeg(t, Asker(models.Paragraph{Start: 10, End: 20}, ds), "")
}

// Annotations overlapping a segment (a moment: inside it), with the share of the segment they cover
func TestAttachAnnotations(t *testing.T) {
	segs := []models.Segment{{Start: 0, End: 100}, {Start: 100, End: 200}}
	clip, drawing := "mdb:Clip0001", "mdb:Pics0001/pic01"
	as := []*models.Annotation{
		{ID: 1, Kind: "clip", Origin: &clip, Start: 50, End: 150, Status: "accepted"},
		{ID: 2, Kind: "drawing", Origin: &drawing, Start: 120, End: 130, Status: "suggested", NeedsReview: true},
		{ID: 3, Kind: "note", Start: 100, End: 100, Texts: map[string]models.AnnotationText{"he": {Title: "רגע"}}},
		{ID: 4, Kind: "clip", Start: 300, End: 400},
	}
	AttachAnnotations(segs, as)
	ids := func(s models.Segment) (out []int64) {
		for _, a := range s.Annotations {
			out = append(out, a.ID)
		}
		return out
	}
	eqSeg(t, [][]int64{ids(segs[0]), ids(segs[1])}, [][]int64{{1, 3}, {1, 2, 3}})
	a := segs[1].Annotations[1]
	eqSeg(t, []interface{}{a.Kind, *a.Origin, a.Status, a.NeedsReview, a.Share}, []interface{}{"drawing", drawing, "suggested", true, 0.1})
	eqSeg(t, []interface{}{segs[0].Annotations[0].Share, segs[0].Annotations[1].Share, segs[0].Annotations[1].Texts["he"].Title},
		[]interface{}{0.5, 0.0, "רגע"})

	none := []models.Segment{{Start: 0, End: 10}}
	AttachAnnotations(none, nil)
	eqSeg(t, none[0].Annotations, []models.SegmentAnnotation{})
}

// A recorded lesson's spans and the Rav's recorded clips, on the segments they overlap
func TestReplays(t *testing.T) {
	d := models.RunData{
		Recorded: &models.Recorded{Source: "Earlier1", Spans: [][2]float64{{0, 50}}},
		RavClips: &models.RavClips{Clips: []models.RavClip{{Start: 150, End: 250, Source: "Earlier2",
			Pieces: []models.RavClipPiece{{Start: 150, End: 250, SourceStart: 1830, SourceEnd: 1930}}}}},
	}
	rs := Replays(d)
	eqSeg(t, len(rs), 2)
	segs := []models.Segment{{Start: 0, End: 100}, {Start: 100, End: 200}, {Start: 300, End: 400}}
	AttachReplays(segs, rs)
	r0, r1 := segs[0].Replay[0], segs[1].Replay[0]
	eqSeg(t, []interface{}{r0.Kind, r0.Source, r0.SourceStart, r0.Share}, []interface{}{"recorded", "Earlier1", (*float64)(nil), 0.5})
	eqSeg(t, []interface{}{r1.Kind, r1.Source, *r1.SourceStart, r1.Share}, []interface{}{"rav_clip", "Earlier2", 1830.0, 0.5})
	eqSeg(t, len(segs[2].Replay), 0)
	eqSeg(t, Replays(models.RunData{Recorded: &models.Recorded{Spans: [][2]float64{{0, 1}}}}), []models.SegmentReplay(nil)) // no source found
}
