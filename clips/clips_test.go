package clips

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"math"
	"math/rand"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/Bnei-Baruch/archive-stt/audiomatch"
	"github.com/Bnei-Baruch/archive-stt/kmedia"
	"github.com/Bnei-Baruch/archive-stt/models"
)

// speechLike: noise in blocks of changing loudness and colour -- band energies that vary like speech
func speechLike(seconds float64, seed int64) []float32 {
	rng := rand.New(rand.NewSource(seed))
	n := int(seconds * audiomatch.SR)
	out := make([]float32, n)
	block := audiomatch.SR / 8
	for s := 0; s < n; s += block {
		k := 2 + rng.Intn(30)
		gain := 0.05 + 0.9*rng.Float64()
		e := min(n, s+block)
		sum := 0.0
		var win []float64
		for i := s; i < e; i++ { // a moving average of k: lower k, brighter
			v := rng.NormFloat64()
			win = append(win, v)
			sum += v
			if len(win) > k {
				sum -= win[0]
				win = win[1:]
			}
			out[i] = float32(sum / float64(k) * gain * 0.3)
		}
	}
	return out
}

func TestReview(t *testing.T) {
	sure := &audiomatch.Match{Coverage: 0.95, Ordered: true, Pieces: []audiomatch.Piece{
		{Start: 10, End: 40, Fine: true}, {Start: 70, End: 90}}}
	if why := Review(sure); why != "" {
		t.Fatal(why)
	}
	bad := &audiomatch.Match{Coverage: 0.6, Ordered: false, Pieces: []audiomatch.Piece{
		{Start: 100, End: 140}, {Start: 10, End: 20}, {Start: 300, End: 310}}}
	if why := Review(bad); why != "coverage 0.60, not in order, gap 280s, not fine" {
		t.Fatal(why)
	}
}

func TestTextMatch(t *testing.T) {
	clip := [][]string{strings.Fields("אמר רבי שמעון בר יוחאי"), strings.Fields("ועוד מילה")}
	lesson := [][]string{strings.Fields("ואז אמר רבי שמעון בן יוחאי שם"), strings.Fields("ועוד מילים")}
	got, n := TextMatch(clip, lesson)
	// בר / בן, מילה / מילים: not alike enough (0.67 < 0.8)
	if n != 7 || got != 0.714 {
		t.Fatal(got, n)
	}
}

type fake struct {
	mu   sync.Mutex
	puts map[string]*models.Annotation // lesson -> written
	put  int
}

func words(prefix string, offset float64, n int) []models.TextWord {
	var out []models.TextWord
	for i := 0; i < n; i++ {
		out = append(out, models.TextWord{Text: fmt.Sprintf("%s%d,", prefix, i), Start: offset + float64(i),
			End: offset + float64(i) + 0.8})
	}
	return out
}

func (f *fake) serve(w http.ResponseWriter, r *http.Request) {
	// archive-stt
	markups := map[string]string{"Lesson01": "LesAud01", "Clip0001": "ClpAud01", "Lesson03": "LesAud03"}
	text := map[string][]models.TextWord{
		"Clip0001": words("מילה", 0, 40),  // the clip's heard words, on its own time
		"Lesson01": words("מילה", 30, 40), // the same, where it is in the lesson
	}
	parts := strings.Split(strings.Trim(r.URL.Path, "/"), "/")
	switch {
	case r.Method == "GET" && len(parts) == 3 && parts[0] == "cus" && parts[2] == "markup":
		file, ok := markups[parts[1]]
		if !ok {
			http.Error(w, "no markup", 404)
			return
		}
		fmt.Fprintf(w, `{"media":{"file_uid":%q},"paragraphs":[]}`, file)
	case r.Method == "GET" && len(parts) == 3 && parts[0] == "cus" && parts[2] == "text":
		ws, ok := text[parts[1]]
		if !ok {
			http.Error(w, "no markup", 404)
			return
		}
		from, _ := strconv.ParseFloat(r.URL.Query().Get("from"), 64)
		to, _ := strconv.ParseFloat(r.URL.Query().Get("to"), 64)
		out := models.LessonText{Words: []models.TextWord{}}
		for _, x := range ws {
			if x.End > from && x.Start < to {
				out.Words = append(out.Words, x)
			}
		}
		json.NewEncoder(w).Encode(out)
	case r.Method == "PUT" && len(parts) == 4 && parts[2] == "annotations":
		a := new(models.Annotation)
		dec := json.NewDecoder(r.Body)
		dec.DisallowUnknownFields()
		if err := dec.Decode(a); err != nil {
			http.Error(w, err.Error(), 400)
			return
		}
		f.mu.Lock()
		f.puts[parts[1]+"/"+*a.Origin] = a
		f.put++
		f.mu.Unlock()
		w.WriteHeader(201)
		fmt.Fprint(w, `{"result":"created","annotation":{}}`)
	default:
		http.NotFound(w, r)
	}
}

// units is MDB: units with no markup
type units map[string]*kmedia.Unit

func (u units) FetchUnit(uid string) (*kmedia.Unit, error) {
	if x, ok := u[uid]; ok {
		return x, nil
	}
	return nil, kmedia.ErrNotFound
}

func (u units) UnitName(uid, language string) (string, error) { return "", nil }

func (u units) LessonParts(date, language string) ([]kmedia.Unit, error) { return nil, nil }

var testUnits = units{
	"Clip0002": {ID: "Clip0002", OriginalLanguage: "he", Files: []kmedia.File{
		{ID: "ClpVid02", Type: "video", Language: "he", Size: 900},
		{ID: "ClpVid2s", Type: "video", Language: "he", Size: 300}}},
	"Lesson02": {ID: "Lesson02", OriginalLanguage: "he"},
}

func TestRun(t *testing.T) {
	f := &fake{puts: map[string]*models.Annotation{}}
	srv := httptest.NewServer(http.HandlerFunc(f.serve))
	defer srv.Close()
	lesson := speechLike(180, 1)
	sounds := map[string][]float32{
		"LesAud01": lesson,
		"ClpAud01": lesson[30*audiomatch.SR : 70*audiomatch.SR],
		"ClpVid2s": speechLike(30, 2), // not of this lesson
	}
	var decoded []string
	var mu sync.Mutex
	decode := func(ctx context.Context, source string) ([]float32, error) {
		file := source[strings.LastIndex(source, "/")+1:]
		mu.Lock()
		decoded = append(decoded, file)
		mu.Unlock()
		pcm, ok := sounds[file]
		if !ok {
			return nil, fmt.Errorf("ffmpeg: %s: 404", file)
		}
		return pcm, nil
	}
	dir := t.TempDir()
	var out bytes.Buffer
	newRunner := func() *Runner {
		return &Runner{Base: srv.URL, HTTP: srv.Client(), Kmedia: kmedia.New(srv.URL, srv.URL+"/cdn", 0, testUnits),
			Decode: decode, Parallel: 2, FoundPath: filepath.Join(dir, "found.txt"),
			NotFoundPath: filepath.Join(dir, "not-found.txt"), Out: &out}
	}
	pairs := []Pair{
		{Clip: "Clip0001", Source: "Lesson01", SourceType: "LESSON_PART", Sources: 1},
		{Clip: "Clip0002", Source: "Lesson01", SourceType: "LESSON_PART", Sources: 1},
		{Clip: "Clip0003", Source: "Lesson01", SourceType: "LESSON_PART", Sources: 1}, // no such unit in kmedia
		{Clip: "Clip0001", Source: "Lesson02", SourceType: "LESSON_PART", Sources: 1}, // no file
		{Clip: "Clip0001", Source: "Lesson03", SourceType: "LESSON_PART", Sources: 1}, // its file fails
	}
	r := newRunner()
	todo, err := r.Prepare(pairs)
	if err != nil || len(todo) != 5 {
		t.Fatal(todo, err)
	}
	if err := r.Run(context.Background(), todo); err != nil {
		t.Fatal(err)
	}
	r.Summary()
	if r.Found != 1 || r.NotFound != 2 || r.Errors != 2 {
		t.Fatalf("%d %d %d\n%s", r.Found, r.NotFound, r.Errors, out.String())
	}
	a := f.puts["Lesson01/mdb:Clip0001"]
	if a == nil || a.FileUID != "LesAud01" || a.Status != "accepted" || a.NeedsReview || a.Kind != "clip" ||
		math.Abs(a.Start-30) > 0.01 || math.Abs(a.End-70) > 0.01 || a.Data["clip_file_uid"] != "ClpAud01" ||
		a.Data["text_match"] != 1.0 || a.Data["method"] != "audio" {
		t.Fatalf("%+v\n%s", a, out.String())
	}
	// the lesson decoded once; the clip with no markup: its lightest video
	if strings.Join(decoded, " ") != "LesAud01 ClpAud01 ClpVid2s LesAud03" &&
		strings.Join(decoded, " ") != "LesAud01 ClpVid2s ClpAud01 LesAud03" {
		t.Fatal(decoded)
	}

	read := func(name string) string {
		b, _ := os.ReadFile(filepath.Join(dir, name))
		return string(b)
	}
	found := read("found.txt")
	if !strings.HasPrefix(found, "Clip0001\tLesson01\t30.000-70.000\t") || !strings.Contains(found, "\taccepted\tcreated") {
		t.Fatal(found)
	}
	notFound := read("not-found.txt")
	for _, want := range []string{"Clip0002\tLesson01\tno match: score", "Clip0003\tLesson01\terror: clip: kmedia",
		"Clip0001\tLesson02\tno file: lesson", "Clip0001\tLesson03\terror: lesson: ffmpeg"} {
		if !strings.Contains(notFound, want+"") {
			t.Fatalf("%q not in\n%s", want, notFound)
		}
	}

	// again: the errors only; one is found now -- it leaves the not-found list
	sounds["LesAud03"] = lesson
	r = newRunner()
	todo, err = r.Prepare(pairs)
	if err != nil || len(todo) != 2 || r.Skipped != 3 {
		t.Fatal(todo, err)
	}
	if err := r.Run(context.Background(), todo); err != nil {
		t.Fatal(err)
	}
	if r.Found != 1 || strings.Contains(read("not-found.txt"), "Lesson03") ||
		!strings.Contains(read("found.txt"), "Clip0001\tLesson03\t") {
		t.Fatalf("%s\n%s", read("not-found.txt"), out.String())
	}
	// the lesson with no words: not checked by them
	if a := f.puts["Lesson03/mdb:Clip0001"]; a == nil || a.Data["text_match"] != nil {
		t.Fatalf("%+v", a)
	}
}

func TestReadPairs(t *testing.T) {
	in := "# clip, source, type, sources\n" +
		"Clip0001\tLesson01\tLESSON_PART\t1\n" +
		"Clip0002\tLesson02\tLESSON_PART\t2\n" +
		"Clip0002\tProgCh01\tVIDEO_PROGRAM_CHAPTER\t2\n" +
		"Clip0003\tLesson01\tLESSON_PART\t1\n"
	got := func(types []string, single bool) string {
		t.Helper()
		pairs, err := ReadPairs("-", strings.NewReader(in), types, single)
		if err != nil {
			t.Fatal(err)
		}
		var s []string
		for _, p := range pairs {
			s = append(s, p.Clip+">"+p.Source)
		}
		return strings.Join(s, " ")
	}
	// a source's clips together
	if g := got(nil, false); g != "Clip0001>Lesson01 Clip0003>Lesson01 Clip0002>Lesson02 Clip0002>ProgCh01" {
		t.Fatal(g)
	}
	if g := got([]string{"LESSON_PART"}, true); g != "Clip0001>Lesson01 Clip0003>Lesson01" {
		t.Fatal(g)
	}
	if _, err := ReadPairs("-", strings.NewReader("Clip0001 Lesson01\n"), nil, false); err == nil {
		t.Fatal("no error")
	}
}
