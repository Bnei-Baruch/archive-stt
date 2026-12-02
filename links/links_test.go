package links

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestParseTime(t *testing.T) {
	for _, c := range []struct {
		in    string
		sec   float64
		fixed bool
	}{
		{"0", 0, false}, {"95", 95, false}, {"1m35s", 95, false}, {"1h2m3s", 3723, false}, {"7m", 420, false},
		{"1h9m", 4140, false}, {"2h5s", 7205, false},
		{"44m42", 2682, true}, {"1h47", 6420, true}, {"46m6sI", 2766, true}, {"32m6sj", 1926, true},
		{"1h19m11s3", 4751, true},
	} {
		sec, fixed, err := ParseTime(c.in)
		if err != nil || sec != c.sec || fixed != c.fixed {
			t.Errorf("ParseTime(%q) = %v, %v, %v; want %v, %v", c.in, sec, fixed, err, c.sec, c.fixed)
		}
	}
	for _, bad := range []string{"", "abc", "m5"} {
		if _, _, err := ParseTime(bad); err == nil {
			t.Errorf("ParseTime(%q): no error", bad)
		}
	}
}

func TestParseURL(t *testing.T) {
	l, ok, err := ParseURL("https://kabbalahmedia.info/lessons/cu/dmkhrHlq?sstart=57m7s&send=59m26s")
	if !ok || err != nil || l.UID != "dmkhrHlq" || l.Start != 3427 || l.End != 3566 || l.Fixed {
		t.Fatalf("got %+v %v %v", l, ok, err)
	}
	if l.Origin() != "link:dmkhrHlq/3427-3566" {
		t.Errorf("origin %s", l.Origin())
	}
	l, ok, _ = ParseURL("https://kabbalahmedia.info/he/programs/cu/gAbWLPoS?sstart=2m59s&send=7m14s&mediaType=audio")
	if !ok || l.UID != "gAbWLPoS" || l.Start != 179 || l.End != 434 {
		t.Errorf("programs: %+v %v", l, ok)
	}
	l, ok, _ = ParseURL("https://kabbalahmedia.info/lessons/cu/zLNh43YM?sstart=56m17s")
	if !ok || l.End != 0 {
		t.Errorf("no end: %+v %v", l, ok)
	}
	for _, not := range []string{
		"https://kabbalahmedia.info/he/lessons/cu/dmkhrHlq?c=lsBR0w9X",
		"https://kabbalahmedia.info/lessons/series/c/abcdEFGH?sstart=1m&send=2m",
		"https://example.com/cu/dmkhrHlq?sstart=1m&send=2m",
	} {
		if _, ok, _ := ParseURL(not); ok {
			t.Errorf("%s: taken", not)
		}
	}
}

const export = `{"name": "chan", "type": "private_channel", "id": 42, "messages": [
 {"id": 8, "type": "message", "date": "2026-03-20T10:08:54", "text": ["header\n\nקטע 1\n",
  {"type": "link", "text": "https://kabbalahmedia.info/lessons/cu/HyIBgZmT?sstart=4m42s&send=6m41s"},
  "\n", {"type": "bold", "text": "קטע 2"}, " \n",
  {"type": "link", "text": "https://kabbalahmedia.info/lessons/cu/dmkhrHlq?sstart=57m7s&send=59m26"},
  "\nבלי\n", {"type": "link", "text": "https://kabbalahmedia.info/he/lessons/cu/dmkhrHlq?c=lsBR0w9X"},
  "\nרע\n", {"type": "link", "text": "https://kabbalahmedia.info/lessons/cu/dmkhrHlq?sstart=x&send=1m"}]},
 {"id": 9, "type": "message", "date": "2026-03-21T10:00:00", "text": "plain"},
 {"id": 10, "type": "message", "date": "2026-03-22T10:00:00", "text": [
  {"type": "text_link", "text": "here", "href": "https://kabbalahmedia.info/lessons/cu/HyIBgZmT?sstart=282&send=401"}]}
]}`

func TestReadTelegramExtractReadList(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "result.json")
	if err := os.WriteFile(p, []byte(export), 0o644); err != nil {
		t.Fatal(err)
	}
	ls, bad, err := ReadTelegram(p)
	if err != nil {
		t.Fatal(err)
	}
	if len(ls) != 2 || len(bad) != 1 {
		t.Fatalf("links %+v bad %+v", ls, bad)
	}
	if ls[0].UID != "HyIBgZmT" || len(ls[0].Sources) != 2 || ls[0].Sources[0].Label != "קטע 1" ||
		ls[0].Sources[1].Message != 10 || ls[0].Sources[0].Chat != "telegram:42" || ls[0].Sources[0].Date != "2026-03-20" {
		t.Errorf("first %+v", ls[0])
	}
	if ls[1].Sources[0].Label != "קטע 2" || !ls[1].Fixed || ls[1].End != 3566 {
		t.Errorf("second %+v", ls[1])
	}

	var buf bytes.Buffer
	if err := Extract(&buf, ls, bad); err != nil {
		t.Fatal(err)
	}
	if n := strings.Count(buf.String(), "\n"); n != 5 { // header, 3 sources, a bad one
		t.Errorf("extract: %d lines\n%s", n, buf.String())
	}
	// choose: the second link's line commented out, the first's start fixed by hand
	text := strings.Replace(buf.String(), "dmkhrHlq\t3427", "#dmkhrHlq\t3427", 1)
	text = strings.Replace(text, "HyIBgZmT\t282\t", "HyIBgZmT\t280\t", 1)
	lp := filepath.Join(dir, "links.txt")
	if err := os.WriteFile(lp, []byte(text+"https://kabbalahmedia.info/lessons/cu/abcdEFGH?sstart=1m&send=2m\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	got, bad2, err := ReadList(lp)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 3 || len(bad2) != 0 {
		t.Fatalf("list: %+v %+v", got, bad2)
	}
	if got[0].Start != 280 || len(got[0].Sources) != 1 || got[1].Start != 282 || got[1].Sources[0].Message != 10 {
		t.Errorf("list: %+v", got)
	}
	if got[2].UID != "abcdEFGH" || got[2].Start != 60 || got[2].End != 120 || got[2].Sources != nil {
		t.Errorf("bare link: %+v", got[2])
	}
}
