package excerpts

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Bnei-Baruch/archive-stt/models"
)

func TestParse(t *testing.T) {
	title, clean, spoken := Parse("*ערבות בדרך ללשמה*\n\n• ש: מה זה הרגש?\nהרב: *כשאדם מתייחס לבורא*, יש לו.\r\n")
	if title != "ערבות בדרך ללשמה" || clean != "ש: מה זה הרגש?\nהרב: כשאדם מתייחס לבורא, יש לו." ||
		spoken != "מה זה הרגש?\nכשאדם מתייחס לבורא, יש לו." {
		t.Fatalf("%q %q %q", title, clean, spoken)
	}
}

func write(t *testing.T, path, text string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestReadExcerptsAndLessons(t *testing.T) {
	dir := t.TempDir()
	write(t, filepath.Join(dir, "02.01.2025", "doc", "001.txt"), "*חלק 1*\n• א ב ג")
	write(t, filepath.Join(dir, "02.01.2025", "doc", "002.txt"), "• ד ה ו") // under the title before it
	write(t, filepath.Join(dir, "01.01.2025", "doc", "001.txt"), "• ז ח")
	write(t, filepath.Join(dir, "31.12.2024", "doc", "001.txt"), "• out of the days")
	write(t, filepath.Join(dir, "_no_date", "doc", "001.txt"), "• no day")
	write(t, filepath.Join(dir, "_processing_log.csv"), "x")
	es, err := ReadExcerpts(dir, time.Date(2025, 1, 1, 0, 0, 0, 0, time.UTC), time.Time{})
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, e := range es {
		got = append(got, fmt.Sprintf("%s %s %q %v", e.ID, e.Day, e.Title, e.Words))
	}
	want := []string{`01.01.2025/doc/001 2025-01-01 "" [ז ח]`, `02.01.2025/doc/001 2025-01-02 "חלק 1" [א ב ג]`,
		`02.01.2025/doc/002 2025-01-02 "חלק 1" [ד ה ו]`}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Fatal(strings.Join(got, "\n"))
	}

	write(t, filepath.Join(dir, "lessons.txt"), "2025-01-01\tMorn0001\t1\t3600\tשיעור\t1\n"+
		"2025-01-01\tEven0001\t1\t3600\tשיעור\t2\n2025-01-02\tMorn0002\t\t\t\t\n")
	ls, err := ReadLessons(filepath.Join(dir, "lessons.txt"))
	if err != nil || len(ls["2025-01-01"]) != 2 || ls["2025-01-01"][1].Number != 2 || ls["2025-01-02"][0].Number != 0 {
		t.Fatal(ls, err)
	}
	write(t, filepath.Join(dir, "bad.txt"), "2025-01-01\tMorn0001\n")
	if _, err := ReadLessons(filepath.Join(dir, "bad.txt")); err == nil {
		t.Fatal("a line of two fields")
	}
}

func TestChoose(t *testing.T) {
	p := func(uid string, number int, share float64) Place {
		return Place{Lesson: Lesson{UID: uid, Number: number}, Share: share}
	}
	for _, c := range []struct {
		places []Place
		want   string
	}{
		{[]Place{p("Even", 2, 0.97), p("Morn", 1, 0.84)}, "Morn"}, // said again in the evening: the morning one
		{[]Place{p("Even", 2, 0.97), p("Morn", 1, 0.5)}, "Even"},  // not in the morning one
		{[]Place{p("Unkn", 0, 0.9), p("Even", 2, 0.7)}, "Even"},   // no number: last
		{[]Place{p("Even", 2, 0.55), p("Morn", 1, 0.45)}, "Even"}, // none sure: the most
		{[]Place{p("Mor1", 1, 0.7), p("Mor2", 1, 0.8)}, "Mor2"},   // the same number: the most
	} {
		if got := Choose(c.places); got == nil || got.UID != c.want {
			t.Fatalf("%+v: %+v", c.places, got)
		}
	}
	if Choose(nil) != nil {
		t.Fatal("none")
	}
}

// fake archive-stt: lessons' markup and text (a word a second), the annotations written
type fake struct {
	mu    sync.Mutex
	texts map[string][]string // lesson -> its words
	puts  map[string]*models.Annotation
}

func (f *fake) serve(w http.ResponseWriter, r *http.Request) {
	parts := strings.Split(strings.Trim(r.URL.Path, "/"), "/") // cus, uid, ...
	if len(parts) < 3 || parts[0] != "cus" {
		http.NotFound(w, r)
		return
	}
	uid := parts[1]
	words, ok := f.texts[uid]
	switch {
	case r.Method == http.MethodPut && parts[2] == "annotations":
		a := new(models.Annotation)
		json.NewDecoder(r.Body).Decode(a)
		f.mu.Lock()
		f.puts[uid+"/"+*a.Origin] = a
		f.mu.Unlock()
		json.NewEncoder(w).Encode(map[string]string{"result": "created"})
	case !ok:
		http.NotFound(w, r)
	case parts[2] == "markup":
		json.NewEncoder(w).Encode(map[string]interface{}{"media": models.Media{FileUID: "F" + uid[1:],
			DurationS: float64(len(words))}})
	case parts[2] == "text":
		from, _ := strconv.ParseFloat(r.URL.Query().Get("from"), 64)
		to, _ := strconv.ParseFloat(r.URL.Query().Get("to"), 64)
		t := models.LessonText{UID: uid}
		for i, word := range words {
			if float64(i)+0.5 > from && float64(i) < to {
				t.Words = append(t.Words, models.TextWord{Text: word, Start: float64(i), End: float64(i) + 0.5})
			}
		}
		json.NewEncoder(w).Encode(t)
	default:
		http.NotFound(w, r)
	}
}

func TestRun(t *testing.T) {
	excerpt := "אני פונה לבורא אחרי שאני רואה שבשום מעשים שלי אני לא יכול להנות לעצמי ולכן אני בוחר דרך חדשה " +
		"ומתחיל להשפיע אבל הכוונה שלו היא עדיין לקבל תענוגים"
	filler := func(n int) string { return strings.Repeat("מילוי ", n) }
	f := &fake{puts: map[string]*models.Annotation{}, texts: map[string][]string{
		// the evening lesson says the morning one's text again
		"Morn0001": strings.Fields(filler(1000) + excerpt + " " + filler(100)),
		"Even0001": strings.Fields(filler(10) + excerpt + " " + filler(10)),
	}}
	srv := httptest.NewServer(http.HandlerFunc(f.serve))
	defer srv.Close()

	dir := t.TempDir()
	txt := filepath.Join(dir, "txt")
	write(t, filepath.Join(txt, "01.01.2025", "doc", "001.txt"), "*ערבות*\n• ש: למה להשפיע? הרב: "+excerpt)
	write(t, filepath.Join(txt, "01.01.2025", "doc", "002.txt"), "• קצר מדי")
	write(t, filepath.Join(txt, "01.01.2025", "doc", "003.txt"), "• "+strings.Repeat("משהו אחר לגמרי שלא נאמר ", 4))
	write(t, filepath.Join(txt, "02.01.2025", "doc", "001.txt"), "• "+excerpt) // its lesson not marked up
	write(t, filepath.Join(txt, "03.01.2025", "doc", "001.txt"), "• "+excerpt) // no lessons that day
	lessons := map[string][]Lesson{
		"2025-01-01": {{UID: "Even0001", Number: 2}, {UID: "Morn0001", Number: 1}},
		"2025-01-02": {{UID: "Morn0002", Number: 1}},
	}
	all, err := ReadExcerpts(txt, time.Time{}, time.Time{})
	if err != nil || len(all) != 5 {
		t.Fatal(all, err)
	}
	var out bytes.Buffer
	newRunner := func() *Runner {
		return &Runner{Base: srv.URL, HTTP: srv.Client(), Lessons: lessons, FoundPath: filepath.Join(dir, "found.txt"),
			NotFoundPath: filepath.Join(dir, "not-found.txt"), Out: &out}
	}
	r := newRunner()
	todo, err := r.Prepare(all)
	if err != nil || len(todo) != 5 {
		t.Fatal(todo, err)
	}
	if err := r.Run(context.Background(), todo); err != nil {
		t.Fatal(err)
	}
	r.Summary()
	if r.Found != 1 || r.NotFound != 3 || r.Errors != 1 {
		t.Fatalf("%d %d %d\n%s", r.Found, r.NotFound, r.Errors, out.String())
	}
	a := f.puts["Morn0001/peimot:01.01.2025/doc/001"]
	if a == nil || a.Kind != "clip" || a.FileUID != "Forn0001" || a.Status != "accepted" || a.NeedsReview ||
		a.Start < 1000 || a.Start > 1012 || a.End < 1025 || a.End > 1035 || a.Data["method"] != "text" ||
		a.Texts["he"].Title != "ערבות" || !strings.HasPrefix(a.Texts["he"].Description, "ש: למה להשפיע?") {
		t.Fatalf("%+v\n%s", a, out.String())
	}
	if also, _ := a.Data["also_in"].([]interface{}); len(also) != 1 || also[0].(map[string]interface{})["cu_uid"] != "Even0001" {
		t.Fatalf("%+v", a.Data)
	}
	if len(f.puts) != 1 {
		t.Fatal(f.puts)
	}
	read := func(name string) string {
		b, _ := os.ReadFile(filepath.Join(dir, name))
		return string(b)
	}
	if found := read("found.txt"); !strings.HasPrefix(found, "01.01.2025/doc/001\t2025-01-01\tMorn0001\t1\t") ||
		!strings.Contains(found, "\taccepted\tcreated\tEven0001:") {
		t.Fatal(found)
	}
	notFound := read("not-found.txt")
	for _, want := range []string{"01.01.2025/doc/002\t2025-01-01\tno match: 2 words, too short",
		"01.01.2025/doc/003\t2025-01-01\tno match: under 40%", "02.01.2025/doc/001\t2025-01-02\terror: no lesson",
		"03.01.2025/doc/001\t2025-01-03\tno match: no lessons that day"} {
		if !strings.Contains(notFound, want) {
			t.Fatalf("%q not in\n%s", want, notFound)
		}
	}

	// again: only the error; the lesson marked up now -- found, it leaves the not-found list
	f.texts["Morn0002"] = strings.Fields(excerpt)
	r = newRunner()
	todo, err = r.Prepare(all)
	if err != nil || len(todo) != 1 || r.Skipped != 4 {
		t.Fatal(todo, err)
	}
	if err := r.Run(context.Background(), todo); err != nil {
		t.Fatal(err)
	}
	if r.Found != 1 || strings.Contains(read("not-found.txt"), "02.01.2025") {
		t.Fatalf("%s\n%s", read("not-found.txt"), out.String())
	}
}
