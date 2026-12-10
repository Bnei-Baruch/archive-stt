package api

import (
	"context"
	"testing"
	"time"

	"github.com/Bnei-Baruch/archive-stt/models"
)

// ravClipsBy: e's pipeline looks for the Rav's clips with fn and tells it was asked (the Rav's paragraphs given)
func (e *env) ravClipsBy(fn func() (*models.RavClips, error)) chan int {
	asked := make(chan int, 4)
	e.p.RavClips = func(ctx context.Context, uid, date, audioURL string, ps []models.DiarizeParagraph,
		words []models.Word) (*models.RavClips, error) {
		asked <- len(ps)
		return fn()
	}
	return asked
}

// waitReady: syncs the lesson until its run is ready (the clips are looked for in the background)
func (e *env) waitReady() *models.Run {
	e.t.Helper()
	for i := 0; i < 200; i++ {
		if r := e.run("/cus/Unit0001/runs/latest"); r.Status == "ready" {
			return r
		}
		time.Sleep(10 * time.Millisecond)
	}
	e.t.Fatal("not ready")
	return nil
}

func norav(e *env) {
	e.km.unit.Files[1].Name = "heb_o_norav_2025-07-28_lesson_x.mp3"
}

func TestTheRavsClipsInANoravLessonGoToAiTrnsAndAreAnnotations(t *testing.T) {
	e := newEnv(t)
	norav(e)
	clip := models.RavClip{Start: 1020.1, End: 1135.5, Source: "Src00001", SourceDate: "2019-01-12", Score: 0.98,
		Pieces: []models.RavClipPiece{{Start: 1020.1, End: 1135.5, SourceStart: 1826, SourceEnd: 1941.4, Score: 0.98}}}
	asked := e.ravClipsBy(func() (*models.RavClips, error) {
		return &models.RavClips{Done: true, Regions: [][2]float64{{1040, 1135}, {2674, 2796}}, Clips: []models.RavClip{clip},
			Unsure: [][2]float64{{2674, 2796}}}, nil
	})
	e.do("POST", "/cus/Unit0001/markup", nil)
	e.ai.jobs["w1"].Status = "done"
	e.run("/cus/Unit0001/runs/latest")
	e.ai.jobs["s1"].Status = "done"
	check(t, e.run("/cus/Unit0001/runs/latest").Status, "pending") // waits for the clips
	r := e.waitReady()
	check(t, <-asked > 0, true)
	check(t, []interface{}{r.Data.RavClips.Done, r.Data.RavClips.Sent, len(r.Data.RavClips.Clips)}, []interface{}{true, true, 1})
	last := e.ai.calls[len(e.ai.calls)-1]
	check(t, last, []string{"set recorded", "s1", "[[1020.1,1135.5],[2674,2796]]"})
	var anns []models.Annotation
	check(t, e.do("GET", "/cus/Unit0001/annotations?kind=clip", &anns).Code, 200)
	check(t, len(anns), 1)
	check(t, []interface{}{*anns[0].Origin, anns[0].Start, anns[0].End, anns[0].FileUID, anns[0].Data["source"]},
		[]interface{}{"lesson:Src00001@1826", 1020.1, 1135.5, "AudioOr1", "Src00001"})
}

func TestTheRavsClipsAreNotLookedForInALessonWithHim(t *testing.T) {
	e := newEnv(t)
	e.ravClipsBy(func() (*models.RavClips, error) { t.Fatal("looked for"); return nil, nil })
	e.do("POST", "/cus/Unit0001/markup", nil)
	e.finish()
	r := e.run("/cus/Unit0001/runs/latest")
	check(t, []interface{}{r.Status, r.Data.RavClips}, []interface{}{"ready", (*models.RavClips)(nil)})
}

func TestFromTheDateEveryLessonIsLookedIn(t *testing.T) {
	e := newEnv(t)
	e.km.unit.FilmDate = "2025-08-01"
	e.p.RavClipsFrom = "2025-06-01"
	e.ravClipsBy(func() (*models.RavClips, error) {
		return &models.RavClips{Done: true, Regions: [][2]float64{{0, 40}}}, nil
	})
	e.do("POST", "/cus/Unit0001/markup", nil)
	e.ai.jobs["w1"].Status = "done"
	e.run("/cus/Unit0001/runs/latest")
	e.ai.jobs["s1"].Status = "done"
	r := e.waitReady()
	check(t, r.Data.RavClips.Regions, [][2]float64{{0, 40}})
	check(t, e.ai.calls[len(e.ai.calls)-1], []string{"set recorded", "s1", "[[0,40]]"})
}

func TestNoSearchTheRunGoesOn(t *testing.T) {
	e := newEnv(t)
	norav(e)
	e.ravClipsBy(func() (*models.RavClips, error) { return nil, context.DeadlineExceeded })
	e.do("POST", "/cus/Unit0001/markup", nil)
	e.ai.jobs["w1"].Status = "done"
	e.run("/cus/Unit0001/runs/latest")
	e.ai.jobs["s1"].Status = "done"
	r := e.waitReady()
	// the fake's Rav speaks a few seconds at a time: no region of MinRegionS, nothing sent
	check(t, []interface{}{r.Data.RavClips.Error, r.Data.RavClips.Regions, r.Data.RavClips.Sent},
		[]interface{}{"context deadline exceeded", [][2]float64(nil), true})
	check(t, e.ai.calls[len(e.ai.calls)-1][0] != "set recorded", true)
}
