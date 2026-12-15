package api

// The run: kmedia files -> ai-trns words job -> ai-trns speakers job -> markup stored and served. ai-trns and
// kmedia are fakes behind the pipeline's interfaces.

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"reflect"
	"strconv"
	"strings"
	"testing"

	"github.com/Bnei-Baruch/archive-stt/aitrns"
	"github.com/Bnei-Baruch/archive-stt/kmedia"
	"github.com/Bnei-Baruch/archive-stt/markup"
	"github.com/Bnei-Baruch/archive-stt/models"
	"github.com/Bnei-Baruch/archive-stt/pipeline"
	"github.com/Bnei-Baruch/archive-stt/store"
)

var paras = []string{
	"",
	"שיעור בוקר - אחרי עריכה",
	"קריין: שיעור בנושא חוק הערבות.",
	"נמשיך אותו כי אנחנו צריכים חיבור בינינו",
	"קריין: קטע מס' 46 מתוך חוק הערבות.",
	`"כל ישראל יש להם חלק לעולם הבא"`,
	`(הרב"ש. מאמר 3)`,
	"תתאר לעצמך שאתה הולך להתחתן עם החברים",
	"שאלה: מה זו אותה מערכת שקושרת בין דברים?",
	"זו המערכת של הבורא שקושרת הכול",
	"תלמיד: ולמה דווקא הבורא?",
	"כי הוא המקור של הכול",
	"קריין: קטע הבא, מס' 47, מאור ושמש.",
	`"העיקר הוא שכל אחד ואחד אל יחשוב לעצמו"`,
	"מי שעושה מעצמו אפס בחברה מקשר את כולם",
}

var markRE = strings.NewReplacer("קריין:", "", "שאלה:", "", "תלמיד:", "")

// diarizeAnswer is what ai-trns answers to ?format=paragraphs -- a paragraph per run of one speaker (the header,
// paragraph 1, is not spoken) -- and to ?format=json: the same words, each with its speaker and cue
func diarizeAnswer(format string) []byte {
	var out, all []map[string]interface{}
	t := 0.0
	for i, p := range paras {
		if i == 1 {
			t += 5
			continue
		}
		label := "הרב"
		if strings.HasPrefix(p, "קריין") || strings.HasPrefix(p, `"`) || strings.HasPrefix(p, "(") {
			label = "קריין"
		} else if strings.HasPrefix(p, "שאלה") || strings.HasPrefix(p, "תלמיד") {
			label = "תלמיד"
		}
		for _, tok := range strings.Fields(markRE.Replace(p)) {
			w := map[string]interface{}{"word": tok, "start": t, "end": t + 0.25}
			all = append(all, map[string]interface{}{"word": tok, "start": t, "end": t + 0.25, "speaker": label,
				"cue": i})
			if n := len(out); n > 0 && out[n-1]["label"] == label {
				out[n-1]["words"] = append(out[n-1]["words"].([]map[string]interface{}), w)
			} else {
				out = append(out, map[string]interface{}{"speaker": label, "label": label, "reading": false,
					"start": t, "words": []map[string]interface{}{w}})
			}
			t += 0.3
		}
	}
	for _, p := range out {
		ws := p["words"].([]map[string]interface{})
		p["end"] = ws[len(ws)-1]["end"]
		var text []string
		for _, w := range ws {
			text = append(text, w["word"].(string))
		}
		p["text"] = strings.Join(text, " ")
	}
	if format == "json" {
		b, _ := json.Marshal(map[string]interface{}{"version": 1, "kind": "diarize", "words": all,
			"stats": map[string]interface{}{"speakers": 3}})
		return b
	}
	b, _ := json.Marshal(map[string]interface{}{"paragraphs": out, "stats": map[string]interface{}{"paragraphs": len(out)}})
	return b
}

type fakeAiTrns struct {
	jobs    map[string]*aitrns.Job
	calls   [][]string
	down    bool
	refuse  error // the speakers job is refused with it
	noWords bool  // the words job's SRT has no cues
}

func (f *fakeAiTrns) CreateWordsJob(url, language string) (string, error) {
	f.calls = append(f.calls, []string{"words", url, language})
	f.jobs["w1"] = &aitrns.Job{ID: "w1", Status: "running"}
	return "w1", nil
}

// spansArg: the recorded spans sent, as one more string of the call (none: nothing appended)
func spansArg(call []string, recorded [][2]float64) []string {
	if recorded == nil {
		return call
	}
	b, _ := json.Marshal(recorded)
	return append(call, string(b))
}

func (f *fakeAiTrns) CreateSpeakersJob(url, language, srt, uid string, recorded [][2]float64) (string, error) {
	f.calls = append(f.calls, spansArg([]string{"speakers", url, language, srt, uid}, recorded))
	if f.refuse != nil {
		return "", f.refuse
	}
	f.jobs["s1"] = &aitrns.Job{ID: "s1", Status: "running"}
	return "s1", nil
}

func (f *fakeAiTrns) CreateTimedSpeakersJob(url, language string, words []byte, uid string,
	recorded [][2]float64) (string, error) {
	f.calls = append(f.calls, spansArg([]string{"timed speakers", url, language, string(words), uid}, recorded))
	f.jobs["s1"] = &aitrns.Job{ID: "s1", Status: "running"}
	return "s1", nil
}

func (f *fakeAiTrns) SetRecorded(id string, recorded [][2]float64) error {
	f.calls = append(f.calls, spansArg([]string{"set recorded", id}, recorded))
	return nil
}

func (f *fakeAiTrns) Job(id string) (*aitrns.Job, error) {
	if f.down {
		return nil, &aitrns.Error{}
	}
	j := f.jobs[id]
	if j == nil {
		return nil, nil
	}
	c := *j
	return &c, nil
}

func (f *fakeAiTrns) Result(id, format string) ([]byte, error) {
	switch id + "/" + format {
	case "w1/srt":
		if f.noWords {
			return []byte("\n"), nil
		}
		return []byte("1\n00:00:00,000 --> 00:00:01,000\nשלום\n"), nil
	case "w1/json":
		return []byte(`{"version": 1, "model": "whisper_trainer@abc123", "words": []}`), nil
	case "s1/paragraphs", "s1/json":
		return diarizeAnswer(format), nil
	}
	return nil, &aitrns.Error{}
}

type fakeKmedia struct {
	unit       *kmedia.Unit
	name       string            // the unit's Hebrew name
	noDoc      bool              // the transcript cannot be had
	transcript string            // its HTML ("": that of paras)
	files      map[string]string // the CDN
}

func (k *fakeKmedia) FetchUnit(uid string) (*kmedia.Unit, error) {
	if uid != "Unit0001" {
		return nil, kmedia.ErrNotFound
	}
	return k.unit, nil
}

func (k *fakeKmedia) UnitName(uid, language string) (string, error) {
	if uid != "Unit0001" {
		return "", kmedia.ErrNotFound
	}
	return k.name, nil
}

func (k *fakeKmedia) FetchTranscriptHTML(string) (string, error) {
	if k.noDoc {
		return "", errors.New("doc2html: 500")
	}
	if k.transcript != "" {
		return k.transcript, nil
	}
	return "<p>" + strings.Join(paras, "</p><p>") + "</p>", nil
}

func (k *fakeKmedia) FetchFile(id string) ([]byte, error) {
	if b, ok := k.files[id]; ok {
		return []byte(b), nil
	}
	return nil, errors.New("cdn: 404")
}

// fakeMDB: the lessons' checked subtitles by uid/language
type fakeMDB map[string]string

func (m fakeMDB) VTT(uid, language string) (string, error) {
	if uid == "Broken01" {
		return "", errors.New("connection refused")
	}
	return m[uid+"/"+language], nil
}

func (k *fakeKmedia) AudioURL(id string) string { return "https://cdn.kabbalahmedia.info/" + id }

func unit() *kmedia.Unit {
	return &kmedia.Unit{ID: "Unit0001", Duration: 60, Files: []kmedia.File{
		{ID: "AudioTr1", Type: "audio", Language: "he", MimeType: "audio/mpeg", Name: "heb_t_x.mp3"},
		{ID: "AudioOr1", Type: "audio", Language: "he", MimeType: "audio/mpeg", Name: "heb_o_x.mp3"},
		{ID: "TextPdf1", Type: "text", Language: "he", InsertType: "tamlil", Name: "heb_o_x.pdf"},
		{ID: "TextDoc1", Type: "text", Language: "he", InsertType: "tamlil", Name: "heb_o_x.doc"},
	}}
}

type env struct {
	t       *testing.T
	p       *pipeline.Pipeline
	h       *Handlers
	handler http.Handler
	ai      *fakeAiTrns
	km      *fakeKmedia
	mdb     fakeMDB
}

func newEnv(t *testing.T) *env {
	s, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	ai := &fakeAiTrns{jobs: map[string]*aitrns.Job{}}
	km := &fakeKmedia{unit: unit(), files: map[string]string{}}
	m := fakeMDB{}
	p := &pipeline.Pipeline{Store: s, AiTrns: ai, Kmedia: km, Subtitles: m}
	h := &Handlers{Pipeline: p}
	return &env{t: t, p: p, h: h, handler: Handler(h), ai: ai, km: km, mdb: m}
}

// do sends a request from addr (default: this host) and decodes the answer into out
func (e *env) do(method, path string, out interface{}, opts ...func(*http.Request)) *httptest.ResponseRecorder {
	e.t.Helper()
	req := httptest.NewRequest(method, path, nil)
	req.RemoteAddr = "127.0.0.1:50000"
	for _, o := range opts {
		o(req)
	}
	rec := httptest.NewRecorder()
	e.handler.ServeHTTP(rec, req)
	if out != nil {
		if err := json.Unmarshal(rec.Body.Bytes(), out); err != nil {
			e.t.Fatalf("%s %s: %d %s", method, path, rec.Code, rec.Body.String())
		}
	}
	return rec
}

func (e *env) run(path string) *models.Run {
	e.t.Helper()
	r := new(models.Run)
	e.do("GET", path, r)
	return r
}

func check(t *testing.T, got, want interface{}) {
	t.Helper()
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("\ngot  %#v\nwant %#v", got, want)
	}
}

func TestTheChainWordsThenSpeakersThenMarkup(t *testing.T) {
	e := newEnv(t)
	check(t, e.do("GET", "/cus/Unit0001/markup", nil).Code, 404)
	check(t, e.do("GET", "/cus/Unit0001/runs/latest", nil).Code, 404)
	run := new(models.Run)
	rec := e.do("POST", "/cus/Unit0001/markup", run)
	check(t, rec.Code, 202)
	check(t, []interface{}{run.Status, run.Stage, run.Kind, run.FileUID, run.Language, run.WordsSource, *run.Author},
		[]interface{}{"pending", "words", "first", "AudioOr1", "he", "stt", "local"})
	check(t, e.ai.calls, [][]string{{"words", "https://cdn.kabbalahmedia.info/AudioOr1", "he"}})
	// a second start while it runs is the same run
	again := new(models.Run)
	e.do("POST", "/cus/Unit0001/markup", again)
	check(t, again.ID, run.ID)

	// nothing changes while ai-trns works
	check(t, e.run("/cus/Unit0001/runs/latest").Stage, "words")
	e.ai.jobs["w1"].Status = "done"
	r := e.run("/cus/Unit0001/runs/latest")
	check(t, []string{r.Stage, r.Jobs.Words, r.Jobs.Speakers}, []string{"speakers", "w1", "s1"})
	check(t, r.Data.SttModel, "whisper_trainer@abc123") // which STT gave the words
	check(t, r.Data.Batch, "")                          // started by hand
	c := e.ai.calls[1]
	check(t, []string{c[0], c[4]}, []string{"speakers", "Unit0001"})
	if !strings.Contains(c[3], "שלום") {
		t.Fatal("the words job's SRT goes to the speakers job")
	}

	e.ai.jobs["s1"].Status = "done"
	e.p.SyncAll()
	r = e.run("/cus/Unit0001/runs/" + run.ID)
	check(t, r.Status, "ready")
	var runs []models.Run
	e.do("GET", "/cus/Unit0001/runs", &runs)
	check(t, len(runs), 1)

	doc := new(models.Document)
	rec = e.do("GET", "/cus/Unit0001/markup", doc, func(r *http.Request) { r.Header.Set("Origin", "https://kabbalahmedia.info") })
	check(t, rec.Code, 200)
	check(t, rec.Header().Get("Access-Control-Allow-Origin"), "*")
	check(t, rec.Header().Get("Cache-Control"), "public, max-age=300")
	check(t, []interface{}{doc.Version, doc.OriginalLanguage, doc.Language, doc.Media.FileUID},
		[]interface{}{2, "he", "he", "AudioOr1"})
	check(t, doc.Transcript, &models.FileRef{FileUID: "TextDoc1"})
	check(t, doc.Run, models.DocumentRun{ID: run.ID, Created: run.Created, WordsSource: "stt",
		SttModel: "whisper_trainer@abc123", Source: "transcript"})
	check(t, []interface{}{doc.Segmentation.Rev, doc.Segmentation.Source}, []interface{}{1, "auto"})
	var types []string
	for _, ch := range doc.Chapters {
		types = append(types, ch.Type)
	}
	check(t, types, []string{"other", "reading", "commentary", "qa", "reading", "commentary"})
	for _, p := range doc.Paragraphs {
		if p.Speaker != nil && markup.Roles[*p.Speaker] != *p.Speaker {
			t.Fatalf("speaker %q is not a role code", *p.Speaker)
		}
	}
	check(t, doc.Stats["aligned_paragraphs"], 13.0)
	byRev := new(models.Document)
	e.do("GET", "/cus/Unit0001/markup?rev=1", byRev)
	check(t, byRev, doc)
	check(t, e.do("GET", "/cus/Unit0001/markup?rev=2", nil).Code, 404)
	// the words (by the media file) and the diarization (by the run) are kept, so the markup can be rebuilt
	// without ai-trns
	words, err := e.p.Store.LoadWords("AudioOr1", run.ID)
	if err != nil || len(words.Words) == 0 {
		t.Fatalf("words: %v", err)
	}
	d, err := e.p.Store.Diarization(run.ID)
	if err != nil || d == nil || len(d.Paragraphs) == 0 {
		t.Fatalf("diarization: %v", err)
	}
	seg, _ := e.p.Store.Segmentation("Unit0001", 1)
	check(t, seg.Data.Transcript, &models.FileRef{FileUID: "TextDoc1"})
	for _, p := range doc.Paragraphs {
		if p.Text != nil {
			t.Fatal("a paragraph of the transcript got the text of the words")
		}
	}
}

func (e *env) finish() {
	e.ai.jobs["w1"].Status = "done"
	e.run("/cus/Unit0001/runs/latest")
	e.ai.jobs["s1"].Status = "done"
	e.run("/cus/Unit0001/runs/latest")
}

func TestASecondRunIsANewAutoRevision(t *testing.T) {
	e := newEnv(t)
	for i := 0; i < 2; i++ {
		e.do("POST", "/cus/Unit0001/markup?force=true", nil)
		e.finish()
	}
	doc := new(models.Document)
	e.do("GET", "/cus/Unit0001/markup", doc)
	check(t, doc.Segmentation.Rev, 2)
	var runs []models.Run
	e.do("GET", "/cus/Unit0001/runs", &runs)
	check(t, len(runs), 2)
}

func TestTheOriginalLanguageComesFromTheOriginalRecording(t *testing.T) {
	e := newEnv(t)
	e.km.unit = &kmedia.Unit{ID: "Unit0001", Files: []kmedia.File{
		{ID: "AudioHe1", Type: "audio", Language: "he", MimeType: "audio/mpeg", Name: "heb_t_x.mp3"},
		{ID: "AudioRu1", Type: "audio", Language: "ru", MimeType: "audio/mpeg", Name: "rus_o_x.mp3"}}}
	run := new(models.Run)
	e.do("POST", "/cus/Unit0001/markup", run)
	check(t, []string{run.Language, run.FileUID, run.Data.OriginalLanguage}, []string{"ru", "AudioRu1", "ru"})
	// a translation, asked for by name
	e.do("POST", "/cus/Unit0001/markup?language=he&force=true", run)
	check(t, []string{run.Language, run.FileUID, run.Data.OriginalLanguage}, []string{"he", "AudioHe1", "ru"})
	for i := range e.km.unit.Files {
		e.km.unit.Files[i].Name = "x.mp3"
	}
	check(t, e.do("POST", "/cus/Unit0001/markup?force=true", nil).Code, 422)
}

func TestAFailedJobFailsTheRunAndItCanBeStartedAgain(t *testing.T) {
	e := newEnv(t)
	e.do("POST", "/cus/Unit0001/markup", nil)
	e.ai.jobs["w1"].Status, e.ai.jobs["w1"].Error = "error", "boom"
	r := e.run("/cus/Unit0001/runs/latest")
	if r.Status != "failed" || !strings.Contains(*r.Error, "boom") {
		t.Fatalf("%+v", r)
	}
	e.do("POST", "/cus/Unit0001/markup", r)
	check(t, r.Status, "pending")
}

func TestAiTrnsDownForAMomentDoesNotFailTheRun(t *testing.T) {
	e := newEnv(t)
	e.do("POST", "/cus/Unit0001/markup", nil)
	e.ai.down = true
	check(t, e.run("/cus/Unit0001/runs/latest").Status, "pending")
}

// A song: the transcription has no words -- the run fails at once with its reason, no speakers job
func TestNoSpeechFailsTheRunWithoutASpeakersJob(t *testing.T) {
	e := newEnv(t)
	e.do("POST", "/cus/Unit0001/markup", nil)
	e.ai.noWords = true
	e.ai.jobs["w1"].Status = "done"
	r := e.run("/cus/Unit0001/runs/latest")
	check(t, []interface{}{r.Status, *r.Error, len(e.ai.calls)}, []interface{}{"failed", pipeline.NoSpeech, 1})
}

// ai-trns refusing a request (4xx) fails the run: asked again, it answers the same
func TestAiTrnsRefusingFailsTheRun(t *testing.T) {
	e := newEnv(t)
	e.do("POST", "/cus/Unit0001/markup", nil)
	e.ai.refuse = &aitrns.Refused{}
	e.ai.jobs["w1"].Status = "done"
	check(t, e.run("/cus/Unit0001/runs/latest").Status, "failed")
}

func TestChecks(t *testing.T) {
	e := newEnv(t)
	check(t, e.do("GET", "/cus/bad/markup", nil).Code, 400)
	check(t, e.do("POST", "/cus/Missing1/markup", nil).Code, 404)
	check(t, e.do("POST", "/cus/Unit0001/markup?language=xx", nil).Code, 400)
	check(t, e.do("GET", "/cus/Unit0001/markup?rev=x", nil).Code, 400)
	e.h.APIKeys = map[string]string{"dudi": "secret"}
	check(t, e.do("POST", "/cus/Unit0001/markup", nil).Code, 401)
	run := new(models.Run)
	rec := e.do("POST", "/cus/Unit0001/markup", run, func(r *http.Request) { r.Header.Set("X-API-Key", "secret") })
	check(t, []interface{}{rec.Code, *run.Author}, []interface{}{202, "key:dudi"})
	check(t, e.do("GET", "/cus/Unit0001/runs/latest", nil).Code, 200)  // reading stays public
	check(t, e.do("GET", "/cus/Unit0002/runs/"+run.ID, nil).Code, 404) // not this lesson's run
	detail := map[string]string{}
	e.do("POST", "/cus/Unit0001/markup", &detail)
	check(t, detail["detail"], "X-API-Key required")
}

func TestWithoutKeysARunIsStartedOnlyFromThisHost(t *testing.T) {
	e := newEnv(t)
	remote := func(r *http.Request) {
		r.RemoteAddr = "203.0.113.7:50000"
		r.Header.Set("X-Forwarded-For", "127.0.0.1")
	}
	check(t, e.do("POST", "/cus/Unit0001/markup", nil, remote).Code, 403)
	check(t, e.do("GET", "/health", nil, remote).Code, 200)
	check(t, e.do("POST", "/cus/Unit0001/markup", nil, func(r *http.Request) { r.RemoteAddr = "[::1]:50000" }).Code, 202)
}

func TestCorsPreflight(t *testing.T) {
	e := newEnv(t)
	rec := e.do("OPTIONS", "/cus/Unit0001/markup", nil, func(r *http.Request) {
		r.Header.Set("Origin", "https://kabbalahmedia.info")
		r.Header.Set("Access-Control-Request-Method", "POST")
		r.Header.Set("Access-Control-Request-Headers", "X-API-Key")
	})
	check(t, rec.Code, 204)
	check(t, rec.Header().Get("Access-Control-Allow-Headers"), "X-API-Key")
}

const vtt = "WEBVTT\n\n1\n00:00:01.000 --> 00:00:02.500\n.שלום לכם\n\n2\n00:00:02.500 --> 00:00:04.000\n<i>חברים</i>\n"

func TestCheckedSubtitlesAreTheWordsNoTranscriptionJob(t *testing.T) {
	e := newEnv(t)
	e.mdb["Unit0001/he"] = "Vtt00001"
	e.km.files["Vtt00001"] = vtt
	run := new(models.Run)
	check(t, e.do("POST", "/cus/Unit0001/markup", run).Code, 202)
	check(t, []interface{}{run.Stage, run.WordsSource, *run.VttFileUID, run.Jobs},
		[]interface{}{"speakers", "vtt", "Vtt00001", models.Jobs{Speakers: "s1"}})
	check(t, len(e.ai.calls), 1)
	c := e.ai.calls[0]
	check(t, []string{c[0], c[1], c[2], c[4]},
		[]string{"speakers", "https://cdn.kabbalahmedia.info/AudioOr1", "he", "Unit0001"})
	check(t, c[3], "1\n00:00:01,000 --> 00:00:02,500\nשלום לכם.\n\n2\n00:00:02,500 --> 00:00:04,000\nחברים\n\n")
	e.ai.jobs["s1"].Status = "done"
	check(t, e.run("/cus/Unit0001/runs/latest").Status, "ready")
	doc := new(models.Document)
	e.do("GET", "/cus/Unit0001/markup", doc)
	check(t, doc.Run.WordsSource, "vtt")
}

func TestSubtitlesInAnotherLanguageOrUnusableGoToTheSTT(t *testing.T) {
	e := newEnv(t)
	e.mdb["Unit0001/ru"] = "Vtt00001"
	run := new(models.Run)
	e.do("POST", "/cus/Unit0001/markup", run)
	check(t, []interface{}{run.Stage, run.WordsSource, run.VttFileUID}, []interface{}{"words", "stt", (*string)(nil)})

	e.mdb["Unit0001/he"] = "Vtt00002"
	e.km.files["Vtt00002"] = "WEBVTT\n\n"
	e.do("POST", "/cus/Unit0001/markup?force=true", run)
	check(t, []interface{}{run.Stage, run.WordsSource, run.VttFileUID}, []interface{}{"words", "stt", (*string)(nil)})

	e.mdb["Unit0001/he"] = "Vtt00003" // not on the CDN
	check(t, e.do("POST", "/cus/Unit0001/markup?force=true", nil).Code, 502)
}

func TestMDBDownFailsTheStart(t *testing.T) {
	e := newEnv(t)
	e.km.unit.ID = "Broken01"
	km := *e.km
	e.p.Kmedia = &brokenKmedia{&km}
	check(t, e.do("POST", "/cus/Broken01/markup", nil).Code, 502)
}

type brokenKmedia struct{ *fakeKmedia }

func (k *brokenKmedia) FetchUnit(uid string) (*kmedia.Unit, error) { return k.unit, nil }

type rebuilt struct {
	Rev        int                    `json:"rev"`
	Unchanged  bool                   `json:"unchanged"`
	Current    bool                   `json:"current"`
	WordsRunID string                 `json:"words_run_id"`
	Source     string                 `json:"source"`
	Transcript *models.FileRef        `json:"transcript"`
	Stats      map[string]interface{} `json:"stats"`
	Alignment  map[string]int         `json:"alignment"`
}

func TestRebuildFromTheKeptWordsAndDiarization(t *testing.T) {
	e := newEnv(t)
	check(t, e.do("POST", "/cus/Unit0001/rebuild", nil).Code, 404) // nothing to rebuild from
	first := new(models.Run)
	e.do("POST", "/cus/Unit0001/markup", first)
	e.finish()
	calls := len(e.ai.calls)

	// the same input: no new revision
	out := new(rebuilt)
	check(t, e.do("POST", "/cus/Unit0001/rebuild", out).Code, 200)
	check(t, []interface{}{out.Rev, out.Unchanged, out.Current, out.WordsRunID, out.Source, *out.Transcript},
		[]interface{}{1, true, true, first.ID, "transcript", models.FileRef{FileUID: "TextDoc1"}})

	// the transcript is gone from kmedia: built from the audio, a new revision
	files := e.km.unit.Files
	e.km.unit.Files = files[:2]
	out = new(rebuilt)
	check(t, e.do("POST", "/cus/Unit0001/rebuild", out).Code, 201)
	check(t, []interface{}{out.Rev, out.Unchanged, out.Current, out.Source, out.Transcript},
		[]interface{}{2, false, true, "audio", (*models.FileRef)(nil)})
	doc := new(models.Document)
	e.do("GET", "/cus/Unit0001/markup", doc)
	check(t, []interface{}{doc.Segmentation.Rev, doc.Run.Source, doc.Transcript, doc.Paragraphs[0].Text != nil},
		[]interface{}{2, "audio", (*models.FileRef)(nil), true})

	// a new transcript file in kmedia: the document names it, not the run's
	e.km.unit.Files = append(files[:2:2], kmedia.File{ID: "TextNew1", Type: "text", Language: "he", Name: "heb_o_y.docx"})
	e.do("POST", "/cus/Unit0001/rebuild", out)
	check(t, []interface{}{out.Rev, out.Source}, []interface{}{3, "transcript"})
	e.do("GET", "/cus/Unit0001/markup", doc)
	check(t, *doc.Transcript, models.FileRef{FileUID: "TextNew1"})

	// a transcript that cannot be had is an error, not a rebuild from the audio
	e.km.noDoc = true
	check(t, e.do("POST", "/cus/Unit0001/rebuild", nil).Code, 502)
	e.km.noDoc = false
	check(t, len(e.ai.calls), calls) // no ai-trns
	runs, _ := e.p.Store.Runs("Unit0001")
	check(t, len(runs), 1)

	// a human revision stays current
	if err := e.p.Store.AddSegmentation(&models.Segmentation{CuUID: "Unit0001", FileUID: "AudioOr1",
		WordsRunID: first.ID, Source: "human", Data: models.SegmentationData{Source: "audio"}}); err != nil {
		t.Fatal(err)
	}
	e.km.transcript = "<p>" + strings.Join(paras[:10], "</p><p>") + "</p>"
	e.do("POST", "/cus/Unit0001/rebuild", out)
	check(t, []interface{}{out.Rev, out.Unchanged, out.Current}, []interface{}{5, false, false})
	e.do("GET", "/cus/Unit0001/markup", doc)
	check(t, []interface{}{doc.Segmentation.Rev, doc.Segmentation.Source}, []interface{}{4, "human"})
}

func TestRebuildFromAGivenRun(t *testing.T) {
	e := newEnv(t)
	first := new(models.Run)
	e.do("POST", "/cus/Unit0001/markup", first)
	e.finish()
	second := new(models.Run)
	e.do("POST", "/cus/Unit0001/markup?force=true", second)
	// the latest run is pending: the latest ready one is used
	out := new(rebuilt)
	e.do("POST", "/cus/Unit0001/rebuild", out)
	check(t, out.WordsRunID, first.ID)
	check(t, e.do("POST", "/cus/Unit0001/rebuild?run="+second.ID, nil).Code, 409)
	check(t, e.do("POST", "/cus/Unit0001/rebuild?run=nosuchrun", nil).Code, 404)
	check(t, e.do("POST", "/cus/Unit0002/rebuild?run="+first.ID, nil).Code, 404)
	e.do("POST", "/cus/Unit0001/rebuild?run="+first.ID, out)
	check(t, []interface{}{out.WordsRunID, out.Unchanged}, []interface{}{first.ID, true})
	// only from this host, like a run
	check(t, e.do("POST", "/cus/Unit0001/rebuild", nil, func(r *http.Request) { r.RemoteAddr = "203.0.113.7:1" }).Code, 403)
}

func TestSpeakersAgainOnTheKeptWordsNoSTT(t *testing.T) {
	e := newEnv(t)
	check(t, e.do("POST", "/cus/Unit0001/speakers", nil).Code, 404) // no run to take the words of
	first := new(models.Run)
	e.do("POST", "/cus/Unit0001/markup?batch=first", first)
	e.finish()
	e.ai.calls = nil
	delete(e.ai.jobs, "s1")
	run := new(models.Run)
	check(t, e.do("POST", "/cus/Unit0001/speakers?batch=rabash", run).Code, 202)
	check(t, []interface{}{run.Kind, run.Stage, run.Status, run.FileUID, run.WordsSource, run.Jobs},
		[]interface{}{"speakers", "speakers", "pending", "AudioOr1", "stt", models.Jobs{Speakers: "s1"}})
	check(t, []string{run.Data.WordsRun, run.Data.SttModel, run.Data.Batch},
		[]string{first.ID, "whisper_trainer@abc123", "rabash"})
	// only the speakers job, on the kept words with their times
	check(t, len(e.ai.calls), 1)
	c := e.ai.calls[0]
	check(t, []string{c[0], c[1], c[2], c[4]},
		[]string{"timed speakers", "https://cdn.kabbalahmedia.info/AudioOr1", "he", "Unit0001"})
	words, _ := e.p.Store.LoadWords("AudioOr1", first.ID)
	sent := new(models.Words)
	if err := json.Unmarshal([]byte(c[3]), sent); err != nil {
		t.Fatal(err)
	}
	check(t, sent, words)
	// a second start while it runs is the same run
	again := new(models.Run)
	e.do("POST", "/cus/Unit0001/speakers", again)
	check(t, again.ID, run.ID)
	e.ai.jobs["s1"].Status = "done"
	check(t, e.run("/cus/Unit0001/runs/latest").Status, "ready")
	doc := new(models.Document)
	e.do("GET", "/cus/Unit0001/markup", doc)
	check(t, []interface{}{doc.Run.ID, doc.Run.SttModel, doc.Run.Batch, doc.Segmentation.Rev},
		[]interface{}{run.ID, "whisper_trainer@abc123", "rabash", 2})
	check(t, e.do("POST", "/cus/Unit0001/speakers?run=nosuchrun", nil).Code, 404)
	check(t, e.do("POST", "/cus/Unit0001/speakers", nil, func(r *http.Request) { r.RemoteAddr = "203.0.113.7:1" }).Code, 403)
}

func TestATranscriptThatCannotBeHadAtARunsEndGivesTheAudioNotAFailure(t *testing.T) {
	e := newEnv(t)
	e.do("POST", "/cus/Unit0001/markup", nil)
	e.km.noDoc = true
	e.finish()
	check(t, e.run("/cus/Unit0001/runs/latest").Status, "ready")
	doc := new(models.Document)
	e.do("GET", "/cus/Unit0001/markup", doc)
	check(t, []interface{}{doc.Run.Source, doc.Transcript}, []interface{}{"audio", (*models.FileRef)(nil)})
}

func TestTheTranscriptWordsAreAlignedAtARunsEndAndAtARebuild(t *testing.T) {
	e := newEnv(t)
	run := new(models.Run)
	e.do("POST", "/cus/Unit0001/markup", run)
	e.finish()
	path := e.p.Store.AlignmentPath("TextDoc1", run.ID)
	a, err := e.p.Store.LoadAlignment("TextDoc1", run.ID)
	if err != nil || a == nil {
		t.Fatalf("no alignment at the run's end: %v", err)
	}
	check(t, len(a.Paragraphs), len(paras))
	if a.Stats["words"] == 0 || a.Stats["eq"] == 0 {
		t.Fatalf("alignment stats %v", a.Stats)
	}

	// an unchanged rebuild writes it all the same (an older build has none)
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	out := new(rebuilt)
	e.do("POST", "/cus/Unit0001/rebuild", out)
	check(t, out.Unchanged, true)
	check(t, out.Alignment, a.Stats)
	if again, _ := e.p.Store.LoadAlignment("TextDoc1", run.ID); again == nil {
		t.Fatal("no alignment after an unchanged rebuild")
	}

	// a transcript without marks: the segmentation is the audio's, its words are aligned all the same
	e.km.transcript = "<p>שלום עולם</p>"
	e.do("POST", "/cus/Unit0001/rebuild", out)
	check(t, []interface{}{out.Source, *out.Transcript}, []interface{}{"audio", models.FileRef{FileUID: "TextDoc1"}})
	doc := new(models.Document)
	e.do("GET", "/cus/Unit0001/markup", doc)
	check(t, doc.Transcript, (*models.FileRef)(nil)) // the paragraphs are not its <p>
	a, _ = e.p.Store.LoadAlignment("TextDoc1", run.ID)
	check(t, a.Stats["words"], 2)
}

func TestTimecodeGivesEveryWordOfTheTranscriptItsTime(t *testing.T) {
	e := newEnv(t)
	check(t, e.do("GET", "/cus/Unit0001/timecode", nil).Code, 404)
	run := new(models.Run)
	e.do("POST", "/cus/Unit0001/markup", run)
	e.finish()
	tc := new(models.Timecode)
	rec := e.do("GET", "/cus/Unit0001/timecode", tc)
	check(t, rec.Code, 200)
	check(t, rec.Header().Get("Cache-Control"), "public, max-age=300")
	check(t, []interface{}{tc.UID, tc.Language, tc.Transcript.FileUID, tc.RunID, tc.Rev, len(tc.Paragraphs)},
		[]interface{}{"Unit0001", "he", "TextDoc1", run.ID, 1, len(paras)})
	for i, p := range paras {
		check(t, len(tc.Paragraphs[i]), len(strings.Fields(p)))
	}
	// in order of the text
	last := 0.0
	for _, ws := range tc.Paragraphs {
		for _, s := range ws {
			if s < last {
				t.Fatalf("time back: %v after %v", s, last)
			}
			last = s
		}
	}
	check(t, e.do("GET", "/cus/Unit0001/timecode?lang=he", nil).Code, 200)
	check(t, e.do("GET", "/cus/Unit0001/timecode?lang=ru", nil).Code, 404) // translations: not yet
	check(t, e.do("GET", "/cus/Unit0001/timecode?lang=xx", nil).Code, 400)

	// no transcript: none
	e.km.unit.Files = e.km.unit.Files[:2]
	e.do("POST", "/cus/Unit0001/rebuild", nil)
	check(t, e.do("GET", "/cus/Unit0001/timecode", nil).Code, 404)
}

type located struct {
	UID     string `json:"uid"`
	Rev     int    `json:"rev"`
	Results []struct {
		Q       string          `json:"q"`
		Found   string          `json:"found"`
		Start   *float64        `json:"start"`
		End     *float64        `json:"end"`
		P       *int            `json:"p"`
		W       *int            `json:"w"`
		Chapter *models.Chapter `json:"chapter"`
	} `json:"results"`
}

func TestLocateFindsFragmentsByTheirFirstAndLastWords(t *testing.T) {
	e := newEnv(t)
	check(t, e.do("GET", "/cus/Unit0001/locate?q=x", nil).Code, 404)
	e.do("POST", "/cus/Unit0001/markup", nil)
	e.finish()
	check(t, e.do("GET", "/cus/Unit0001/locate", nil).Code, 400)
	q := url.Values{}
	q.Add("q", "כל ישראל יש להם|לעולם הבא|7")   // paras[5], 7 words
	q.Add("q", "זו המערכת של הבורא")            // paras[9], no end
	q.Add("q", "שום דבר כזה|לא קיים בטקסט הזה") // not there
	out := new(located)
	rec := e.do("GET", "/cus/Unit0001/locate?"+q.Encode(), out)
	check(t, rec.Code, 200)
	check(t, rec.Header().Get("Cache-Control"), "public, max-age=300")
	check(t, len(out.Results), 3)
	r := out.Results[0]
	check(t, []interface{}{r.Q, r.Found, *r.P, *r.W, r.Chapter.Type}, []interface{}{q["q"][0], "exact", 5, 0, "reading"})
	if *r.End <= *r.Start {
		t.Fatalf("span %v-%v", *r.Start, *r.End)
	}
	r = out.Results[1]
	check(t, []interface{}{r.Found, *r.P, r.Chapter.Type}, []interface{}{"exact", 9, "qa"})
	r = out.Results[2]
	check(t, []interface{}{r.Found, r.Start, r.P, r.Chapter}, []interface{}{"", (*float64)(nil), (*int)(nil), (*models.Chapter)(nil)})
	many := strings.Repeat("q=x&", MaxQueries+1)
	check(t, e.do("GET", "/cus/Unit0001/locate?"+many, nil).Code, 400)
}

func TestTextAtAMomentAndInASpan(t *testing.T) {
	e := newEnv(t)
	check(t, e.do("GET", "/cus/Unit0001/text?at=1", nil).Code, 404)
	e.do("POST", "/cus/Unit0001/markup", nil)
	e.finish()
	for _, bad := range []string{"", "?at=x", "?at=-1", "?from=5", "?from=5&to=4", "?at=1&from=1&to=2",
		"?from=0&to=1000", "?at=1&lang=xx"} {
		check(t, []interface{}{bad, e.do("GET", "/cus/Unit0001/text"+bad, nil).Code}, []interface{}{bad, 400})
	}
	at := new(models.LessonText)
	rec := e.do("GET", "/cus/Unit0001/text?at=12.1", at)
	check(t, rec.Code, 200)
	check(t, rec.Header().Get("Cache-Control"), "public, max-age=300")
	check(t, []interface{}{at.Source, at.Rev, len(at.Words), len(at.Paragraphs), len(at.Chapters)},
		[]interface{}{"transcript", 1, 1, 1, 1})
	w := at.Words[0]
	if w.P == nil || w.Start > 12.1 || at.Paragraphs[0].Start > 12.1 || at.Chapters[0].Start > 12.1 {
		t.Fatalf("not the word at 12.1: %+v %+v", w, at.Paragraphs[0])
	}
	check(t, strings.Fields(paras[*w.P])[*w.W], w.Text) // the timecode's place
	span := new(models.LessonText)
	e.do("GET", "/cus/Unit0001/text?from=10&to=15", span)
	if len(span.Words) < 10 || len(span.Paragraphs) < 2 {
		t.Fatalf("span 10-15: %d words, %d paragraphs", len(span.Words), len(span.Paragraphs))
	}
	for _, w := range span.Words {
		if w.End <= 10 || w.Start >= 15 {
			t.Fatalf("word %+v out of 10-15", w)
		}
	}
	// no transcript: the heard words
	e.km.unit.Files = e.km.unit.Files[:2]
	e.do("POST", "/cus/Unit0001/rebuild", nil)
	span = new(models.LessonText)
	e.do("GET", "/cus/Unit0001/text?from=10&to=15", span)
	check(t, []interface{}{span.Source, span.Rev, span.Words[0].P}, []interface{}{"audio", 2, (*int)(nil)})
}

func TestFindAPhraseInTheLesson(t *testing.T) {
	e := newEnv(t)
	check(t, e.do("GET", "/cus/Unit0001/find?q=x", nil).Code, 404)
	e.do("POST", "/cus/Unit0001/markup", nil)
	e.finish()
	check(t, e.do("GET", "/cus/Unit0001/find", nil).Code, 400)
	check(t, e.do("GET", "/cus/Unit0001/find?q=x&limit=0", nil).Code, 400)
	find := func(q string) *models.Found {
		out := new(models.Found)
		check(t, e.do("GET", "/cus/Unit0001/find?q="+url.QueryEscape(q), out).Code, 200)
		return out
	}
	out := find("זו המערכת של הבורא")
	check(t, len(out.Results), 1)
	r := out.Results[0]
	check(t, []interface{}{r.Score, r.Source, *r.P, *r.W, r.Chapter.Type, *r.Paragraph.Speaker},
		[]interface{}{1.0, "transcript", 9, 0, "qa", "rav"})
	if !strings.Contains(r.Context, "זו המערכת של הבורא") || r.End <= r.Start {
		t.Fatalf("%+v", r)
	}
	// a word changed: fuzzy
	r = find("זו המערכת של האלוקים שקושרת הכול").Results[0]
	if r.Score >= 1 || r.Score < 0.6 || *r.P != 9 {
		t.Fatalf("%+v", r)
	}
	check(t, len(find("שום דבר כזה לא נאמר").Results), 0)
	// no transcript: the heard words
	e.km.unit.Files = e.km.unit.Files[:2]
	e.do("POST", "/cus/Unit0001/rebuild", nil)
	r = find("זו המערכת של הבורא").Results[0]
	check(t, []interface{}{r.Source, r.P, r.Score}, []interface{}{"audio", (*int)(nil), 1.0})
}

func TestContentUnitsWithoutTranscriptAndTheirContent(t *testing.T) {
	e := newEnv(t)
	check(t, e.do("GET", "/cus/Unit0001/content", nil).Code, 404)
	units := func(q string) []models.UnitRef {
		var out []models.UnitRef
		check(t, e.do("GET", "/cus"+q, &out).Code, 200)
		return out
	}
	check(t, units(""), []models.UnitRef{})
	e.do("POST", "/cus/Unit0001/markup", nil)
	e.finish()
	check(t, units(""), []models.UnitRef{}) // on a transcript: not listed
	check(t, e.do("GET", "/cus?lang=xx", nil).Code, 400)

	// no transcript: listed, its text is the heard words
	e.km.unit.Files = e.km.unit.Files[:2]
	e.do("POST", "/cus/Unit0001/rebuild", nil)
	check(t, units(""), []models.UnitRef{{UID: "Unit0001", Language: "he"}})
	check(t, units("?lang=he"), []models.UnitRef{{UID: "Unit0001", Language: "he"}})
	check(t, units("?lang=ru"), []models.UnitRef{})

	rec := e.do("GET", "/cus/Unit0001/content", nil)
	check(t, []interface{}{rec.Code, rec.Header().Get("Content-Type"), rec.Header().Get("Cache-Control")},
		[]interface{}{200, "text/plain; charset=utf-8", "public, max-age=300"})
	text := rec.Body.String()
	doc := new(models.Document)
	e.do("GET", "/cus/Unit0001/markup", doc)
	got := strings.Split(text, "\n\n")
	var want []string
	for _, p := range doc.Paragraphs {
		if p.Text != nil && strings.TrimSpace(*p.Text) != "" {
			want = append(want, *p.Text)
		}
	}
	if len(got) < 2 {
		t.Fatalf("%d paragraphs:\n%s", len(got), text)
	}
	check(t, got, want) // the markup's paragraphs' text
	check(t, e.do("GET", "/cus/Unit0001/content?lang=ru", nil).Code, 404)
	check(t, e.do("GET", "/cus/Unit0001/content?lang=he", nil).Code, 200)

	// its fragments are located among the heard words
	words := strings.Fields(got[1])
	q := url.Values{}
	q.Add("q", strings.Join(words[:min(3, len(words))], " "))
	out := new(located)
	check(t, e.do("GET", "/cus/Unit0001/locate?"+q.Encode(), out).Code, 200)
	r := out.Results[0]
	check(t, []interface{}{r.Found, r.P, r.W}, []interface{}{"exact", (*int)(nil), (*int)(nil)})
	if r.Start == nil || *r.End <= *r.Start {
		t.Fatalf("%+v", r)
	}
}

// Annotations: public sees the accepted ones; with a key (here: from this host) any status
func TestAnnotations(t *testing.T) {
	e := newEnv(t)
	origin := "mdb:Clip0001"
	a := &models.Annotation{CuUID: "Unit0001", Kind: "clip", FileUID: "AudioOr1", Start: 10, End: 70, Origin: &origin,
		Texts: map[string]models.AnnotationText{"he": {Title: "שמעתי"}}}
	if _, err := e.p.Store.PutAuto(a); err != nil {
		t.Fatal(err)
	}
	remote := func(r *http.Request) { r.RemoteAddr = "10.0.0.5:1234" }
	var list []models.Annotation
	check(t, e.do("GET", "/cus/Unit0001/annotations", &list, remote).Code, 200)
	check(t, len(list), 0)
	check(t, e.do("GET", "/cus/Unit0001/annotations?status=suggested", nil, remote).Code, 403)
	check(t, e.do("GET", "/cus/Unit0001/annotations?status=suggested", &list).Code, 200)
	check(t, []interface{}{len(list), list[0].ID, list[0].Texts["he"].Title}, []interface{}{1, a.ID, "שמעתי"})
	check(t, e.do("GET", "/cus/Unit0001/annotations?status=all&kind=clip&from=60&to=100", &list).Code, 200)
	check(t, len(list), 1)
	check(t, e.do("GET", "/cus/Unit0001/annotations?status=all&from=71", &list).Code, 200)
	check(t, len(list), 0)
	check(t, e.do("GET", "/cus/Unit0001/annotations?status=bogus", nil).Code, 400)

	path := "/annotations/" + strconv.FormatInt(a.ID, 10)
	check(t, e.do("GET", path, nil, remote).Code, 404)
	one := new(models.Annotation)
	check(t, e.do("GET", path, one).Code, 200)
	check(t, one.Status, "suggested")
	var revs []models.AnnotationRev
	check(t, e.do("GET", path+"/revisions", &revs).Code, 200)
	check(t, len(revs), 1)

	if _, err := e.p.Store.DB.Exec("UPDATE annotation SET status = 'accepted'"); err != nil {
		t.Fatal(err)
	}
	check(t, e.do("GET", path, one, remote).Code, 200)
	check(t, e.do("GET", "/cus/Unit0001/annotations", &list, remote).Code, 200)
	check(t, len(list), 1)
	check(t, e.do("GET", "/annotations/x", nil).Code, 400)
}

// GET /annotations?origin=: where a clip is, in every lesson
func TestAnnotationsOfAnOrigin(t *testing.T) {
	e := newEnv(t)
	origin := "mdb:Clip0001"
	for _, cu := range []string{"Unit0001", "Unit0002"} {
		a := &models.Annotation{CuUID: cu, Kind: "clip", FileUID: "AudioOr1", Start: 10, End: 70, Origin: &origin}
		if _, err := e.p.Store.PutAuto(a); err != nil {
			t.Fatal(err)
		}
	}
	var list []models.Annotation
	check(t, e.do("GET", "/annotations?origin=mdb:Clip0001&status=suggested", &list).Code, 200)
	check(t, []interface{}{len(list), list[0].CuUID, list[1].CuUID}, []interface{}{2, "Unit0001", "Unit0002"})
	check(t, e.do("GET", "/annotations?origin=mdb:Clip0001", &list).Code, 200)
	check(t, len(list), 0)
	check(t, e.do("GET", "/annotations", nil).Code, 400)
}

// PUT /cus/{uid}/annotations/auto: created, unchanged, updated; from elsewhere without a key: 403
func TestPutAutoAnnotation(t *testing.T) {
	e := newEnv(t)
	put := func(body string, opts ...func(*http.Request)) (*httptest.ResponseRecorder, *AutoAnnotation) {
		t.Helper()
		req := httptest.NewRequest("PUT", "/cus/Unit0001/annotations/auto", strings.NewReader(body))
		req.RemoteAddr = "127.0.0.1:50000"
		for _, o := range opts {
			o(req)
		}
		rec := httptest.NewRecorder()
		e.handler.ServeHTTP(rec, req)
		out := new(AutoAnnotation)
		json.Unmarshal(rec.Body.Bytes(), out)
		return rec, out
	}
	body := `{"kind":"clip","file_uid":"AudioOr1","start":10,"end":70,"origin":"mdb:Clip0001",` +
		`"data":{"clip_file_uid":"ClipAud1","method":"audio","score":0.99}}`
	rec, out := put(body)
	check(t, []interface{}{rec.Code, out.Result, out.Annotation.CuUID, *out.Annotation.Author, out.Annotation.Status},
		[]interface{}{201, "created", "Unit0001", "local", "suggested"})
	rec, out = put(body)
	check(t, []interface{}{rec.Code, out.Result, out.Annotation.Rev}, []interface{}{200, "unchanged", 1})
	rec, out = put(strings.Replace(body, `"end":70`, `"end":71`, 1))
	check(t, []interface{}{rec.Code, out.Result, out.Annotation.Rev, out.Annotation.End},
		[]interface{}{200, "updated", 2, 71.0})

	// sure: accepted at once, public
	rec, out = put(strings.Replace(body, `"end":70`, `"end":71,"status":"accepted"`, 1))
	check(t, []interface{}{rec.Code, out.Result, out.Annotation.Rev, out.Annotation.Status},
		[]interface{}{200, "updated", 3, "accepted"})
	var list []*models.Annotation
	check(t, e.do("GET", "/cus/Unit0001/annotations", &list).Code, 200)
	check(t, len(list), 1)
	rec, _ = put(body, func(r *http.Request) { r.RemoteAddr = "10.0.0.5:1234" })
	check(t, rec.Code, 403)
	for _, bad := range []string{`{"kind":"clip","file_uid":"AudioOr1","start":1,"end":2}`,
		`{"kind":"clip","file_uid":"x","start":1,"end":2,"origin":"o"}`,
		`{"kind":"clip","file_uid":"AudioOr1","start":3,"end":2,"origin":"o"}`,
		`{"kind":"clip","file_uid":"AudioOr1","start":1,"end":2,"origin":"o","status":"rejected"}`,
		`not json`} {
		rec, _ = put(bad)
		if rec.Code != 400 {
			t.Fatalf("%s: %d", bad, rec.Code)
		}
	}
}

func TestTheBatchIsKeptInTheRun(t *testing.T) {
	e := newEnv(t)
	run := new(models.Run)
	check(t, e.do("POST", "/cus/Unit0001/markup?batch=peimot-all", run).Code, 202)
	check(t, run.Data.Batch, "peimot-all")
	// a start by another process while it runs: the same run, its batch kept
	again := new(models.Run)
	e.do("POST", "/cus/Unit0001/markup?batch=other", again)
	check(t, []string{again.ID, again.Data.Batch}, []string{run.ID, "peimot-all"})
	check(t, e.do("POST", "/cus/Unit0001/markup?force=true&batch="+strings.Repeat("x", 65), nil).Code, 400)
}

// GET /cus/{uid}/segments: on the transcript (its words), then on the audio (the heard words)
func TestSegments(t *testing.T) {
	e := newEnv(t)
	check(t, e.do("GET", "/cus/Unit0001/segments", nil).Code, 404)
	e.do("POST", "/cus/Unit0001/markup", nil)
	e.finish()
	out := new(models.Segments)
	rec := e.do("GET", "/cus/Unit0001/segments", out)
	check(t, []interface{}{rec.Code, rec.Header().Get("Cache-Control")}, []interface{}{200, "public, max-age=300"})
	check(t, []interface{}{out.Source, out.Transcript, out.Rev, out.Params},
		[]interface{}{"transcript", &models.FileRef{FileUID: "TextDoc1"}, 1, models.SegmentParams{TargetWords: 300, MaxWords: 450}})
	segTypes := func(ss []models.Segment) []string {
		var out []string
		for _, s := range ss {
			out = append(out, s.Type)
		}
		return out
	}
	check(t, segTypes(out.Segments), []string{"other", "reading", "commentary", "qa", "reading", "commentary"})
	qa := out.Segments[3]
	check(t, []interface{}{qa.Title, *qa.Context, qa.Speakers, qa.PStart, qa.PEnd},
		[]interface{}{"מה זו אותה מערכת שקושרת בין דברים?", "קטע מס' 46 מתוך חוק הערבות.", []string{"student", "rav"}, 8, 11})
	check(t, strings.Split(qa.Text, "\n")[0], paras[8]) // the transcript's words, as written
	check(t, e.do("GET", "/cus/Unit0001/segments?lang=ru", nil).Code, 404)
	check(t, e.do("GET", "/cus/Unit0001/segments?rev=9", nil).Code, 404)
	check(t, e.do("GET", "/cus/Unit0001/segments?target_words=10", nil).Code, 400)
	check(t, e.do("GET", "/cus/Unit0001/segments?target_words=100&max_words=50", nil).Code, 400)

	// no transcript: the heard words
	e.km.unit.Files = e.km.unit.Files[:2]
	e.do("POST", "/cus/Unit0001/rebuild", nil)
	audio := new(models.Segments)
	check(t, e.do("GET", "/cus/Unit0001/segments", audio).Code, 200)
	check(t, []interface{}{audio.Source, audio.Transcript, audio.Rev}, []interface{}{"audio", (*models.FileRef)(nil), 2})
	// two questions of one voice in the diarization: one segment
	check(t, segTypes(audio.Segments), []string{"other", "qa"})
	check(t, len(audio.Segments[1].Titles), 2)
	// the first revision is still there
	check(t, e.do("GET", "/cus/Unit0001/segments?rev=1", out).Code, 200)
	check(t, out.Source, "transcript")

	// the annotations overlapping each segment: public -- accepted only; others with a key / from this host
	origin := "mdb:Clip0001"
	clip := &models.Annotation{CuUID: "Unit0001", Kind: "clip", FileUID: "AudioOr1", Start: 16, End: 20, Origin: &origin}
	if _, err := e.p.Store.PutAuto(clip); err != nil {
		t.Fatal(err)
	}
	remote := func(r *http.Request) { r.RemoteAddr = "10.0.0.5:1234" }
	annotated := func(ss []models.Segment) (out []int) {
		for _, s := range ss {
			if len(s.Annotations) > 0 {
				out = append(out, s.N)
			}
		}
		return out
	}
	check(t, e.do("GET", "/cus/Unit0001/segments?rev=1", out, remote).Code, 200)
	check(t, annotated(out.Segments), []int(nil)) // suggested: not public
	check(t, e.do("GET", "/cus/Unit0001/segments?rev=1&status=all", nil, remote).Code, 403)
	rec = e.do("GET", "/cus/Unit0001/segments?rev=1&status=suggested", out)
	check(t, []interface{}{rec.Code, rec.Header().Get("Cache-Control")}, []interface{}{200, "no-store"})
	check(t, annotated(out.Segments), []int{3}) // the question, 15.2..21.45
	a := out.Segments[3].Annotations[0]
	check(t, []interface{}{a.Kind, *a.Origin, a.Status}, []interface{}{"clip", origin, "suggested"})
	check(t, e.do("GET", "/cus/Unit0001/segments?status=bogus", nil).Code, 400)
}
