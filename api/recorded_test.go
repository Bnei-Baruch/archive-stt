package api

import (
	"context"
	"testing"
	"time"

	"github.com/Bnei-Baruch/archive-stt/models"
)

// matchedBy: e's pipeline matches recorded lessons with fn, and tells which dates it was asked for
func (e *env) matchedBy(fn func(date string) (*models.Recorded, error)) chan string {
	asked := make(chan string, 4)
	e.p.Recorded = func(ctx context.Context, uid, language, audioURL, date string) (*models.Recorded, error) {
		asked <- date
		return fn(date)
	}
	return asked
}

// waitJob: syncs the lesson until its run has a speakers job (the match runs in the background)
func (e *env) waitJob() *models.Run {
	e.t.Helper()
	for i := 0; i < 200; i++ {
		if r := e.run("/cus/Unit0001/runs/latest"); r.Jobs.Speakers != "" {
			return r
		}
		time.Sleep(10 * time.Millisecond)
	}
	e.t.Fatal("no speakers job")
	return nil
}

const markedName = "בעל הסולם. תלמוד עשר הספירות (מוקלט מתאריך 2.11.2023)"

func TestARecordedLessonsSpansGoToTheSpeakersJob(t *testing.T) {
	e := newEnv(t)
	e.km.name = markedName
	asked := e.matchedBy(func(date string) (*models.Recorded, error) {
		return &models.Recorded{Date: date, Source: "Src00001", Score: 0.99, Spans: [][2]float64{{0, 1509.1}}}, nil
	})
	run := new(models.Run)
	check(t, e.do("POST", "/cus/Unit0001/markup", run).Code, 202)
	check(t, run.Data.Recorded, &models.Recorded{Date: "2023-11-02"})
	e.ai.jobs["w1"].Status = "done"
	r := e.waitJob()
	check(t, <-asked, "2023-11-02")
	check(t, r.Data.Recorded, &models.Recorded{Date: "2023-11-02", Done: true, Source: "Src00001", Score: 0.99,
		Spans: [][2]float64{{0, 1509.1}}})
	c := e.ai.calls[1]
	check(t, []string{c[0], c[4], c[5]}, []string{"speakers", "Unit0001", "[[0,1509.1]]"})
}

func TestNoSourceFoundTheSpeakersJobGoesWithoutSpans(t *testing.T) {
	e := newEnv(t)
	e.km.name = markedName
	e.matchedBy(func(date string) (*models.Recorded, error) {
		return &models.Recorded{Date: date, Error: "none of the 4 lesson parts of 2023-11-02 shares sound with it"}, nil
	})
	e.do("POST", "/cus/Unit0001/markup", nil)
	e.ai.jobs["w1"].Status = "done"
	r := e.waitJob()
	check(t, []interface{}{r.Data.Recorded.Done, r.Data.Recorded.Error != ""}, []interface{}{true, true})
	check(t, len(e.ai.calls[1]), 5) // no recorded= sent
}

func TestWithoutTheMarkNothingWaits(t *testing.T) {
	e := newEnv(t)
	e.km.name = "בעל הסולם. מתן תורה"
	e.matchedBy(func(string) (*models.Recorded, error) { t.Fatal("matched"); return nil, nil })
	run := new(models.Run)
	e.do("POST", "/cus/Unit0001/markup", run)
	check(t, run.Data.Recorded, (*models.Recorded)(nil))
	e.ai.jobs["w1"].Status = "done"
	check(t, e.run("/cus/Unit0001/runs/latest").Jobs.Speakers, "s1")
}

func TestARecordedLessonWithSubtitlesStartsItsSpeakersJobOnceMatched(t *testing.T) {
	e := newEnv(t)
	e.km.name = markedName
	e.mdb["Unit0001/he"] = "Vtt00001"
	e.km.files["Vtt00001"] = vtt
	e.matchedBy(func(date string) (*models.Recorded, error) {
		return &models.Recorded{Date: date, Source: "Src00001", Spans: [][2]float64{{12.5, 40}}}, nil
	})
	run := new(models.Run)
	check(t, e.do("POST", "/cus/Unit0001/markup", run).Code, 202)
	check(t, []interface{}{run.Stage, run.Jobs, len(e.ai.calls)}, []interface{}{"speakers", models.Jobs{}, 0})
	r := e.waitJob()
	check(t, r.Stage, "speakers")
	c := e.ai.calls[0]
	check(t, []string{c[0], c[3], c[5]}, []string{"speakers",
		"1\n00:00:01,000 --> 00:00:02,500\nשלום לכם.\n\n2\n00:00:02,500 --> 00:00:04,000\nחברים\n\n", "[[12.5,40]]"})
	e.ai.jobs["s1"].Status = "done"
	check(t, e.run("/cus/Unit0001/runs/latest").Status, "ready")
}

func TestSpeakersAgainOnARecordedLessonWaitsForTheMatch(t *testing.T) {
	e := newEnv(t)
	first := new(models.Run)
	e.do("POST", "/cus/Unit0001/markup", first)
	e.finish()
	e.ai.calls = nil
	delete(e.ai.jobs, "s1")
	e.km.name = markedName
	e.matchedBy(func(date string) (*models.Recorded, error) {
		return &models.Recorded{Date: date, Source: "Src00001", Spans: [][2]float64{{0, 30}}}, nil
	})
	run := new(models.Run)
	check(t, e.do("POST", "/cus/Unit0001/speakers", run).Code, 202)
	check(t, run.Jobs, models.Jobs{})
	e.waitJob()
	c := e.ai.calls[0]
	check(t, []string{c[0], c[5]}, []string{"timed speakers", "[[0,30]]"})
	e.ai.jobs["s1"].Status = "done"
	check(t, e.run("/cus/Unit0001/runs/latest").Status, "ready")
}
