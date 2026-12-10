package drawings

import (
	"archive/zip"
	"math"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"

	"github.com/Bnei-Baruch/archive-stt/audiomatch"
)

func TestReadUnits(t *testing.T) {
	in := "# a comment\n" +
		"Cn27Ztww\tLESSON_PART\t2010-12-01\t5pN6Iake\theb_o_rav.mp4\tBJBmNufc:x_orig_pic01-04.zip,0lgo9feH:x_pic01-14.zip\n"
	us, err := ReadUnits("-", strings.NewReader(in))
	if err != nil || len(us) != 1 {
		t.Fatalf("%v %v", us, err)
	}
	u := us[0]
	if u.UID != "Cn27Ztww" || u.Video != "5pN6Iake" || len(u.Images) != 2 || u.Images[1].UID != "0lgo9feH" {
		t.Fatalf("%+v", u)
	}
	if p := pictures(u); len(p) != 1 || p[0].Name != "x_pic01-14.zip" {
		t.Fatalf("pictures: %+v", p)
	}
	if _, err := ReadUnits("-", strings.NewReader("Cn27Ztww\tLESSON_PART\n")); err == nil {
		t.Fatal("a short line read")
	}
}

func TestUnzip(t *testing.T) {
	dir := t.TempDir()
	z := filepath.Join(dir, "a.zip")
	f, _ := os.Create(z)
	w := zip.NewWriter(f)
	for _, n := range []string{"sub/pic01.jpg", "pic02.PNG", "__MACOSX/sub/._pic01.jpg", "readme.txt", "sub/"} {
		e, _ := w.Create(n)
		e.Write([]byte("x"))
	}
	w.Close()
	f.Close()
	out := filepath.Join(dir, "out")
	os.Mkdir(out, 0o755)
	if err := unzip(z, out); err != nil {
		t.Fatal(err)
	}
	es, _ := os.ReadDir(out)
	var got []string
	for _, e := range es {
		got = append(got, e.Name())
	}
	sort.Strings(got)
	if strings.Join(got, ",") != "pic01.jpg,pic02.PNG" {
		t.Fatalf("%v", got)
	}
}

func TestTimeline(t *testing.T) {
	type P = audiomatch.Piece
	cases := []struct {
		name string
		tl   Timeline
		in   []float64
		want []float64
	}{
		// a title at the video's start (DtxQhMGX: -31.77 s)
		{"title", Timeline{Pieces: []P{{ClipStart: 35.9, ClipEnd: 3385.9, Start: 4.13, End: 3354.13}}, FileDur: 3354.7},
			[]float64{0, 10, 100, 3386.2}, []float64{0, 0, 68.23, 3354.43}},
		// a part cut out of the file (IYJHLDPp): the video's 964..968 is the file's 962.8..963
		{"cut", Timeline{Pieces: []P{{ClipStart: 1.5, ClipEnd: 964, Start: 0.2, End: 962.7},
			{ClipStart: 968, ClipEnd: 1019, Start: 962.6, End: 1013.6}}, FileDur: 2852.9},
			[]float64{500, 966, 1000}, []float64{498.7, 962.7, 994.6}},
		// pieces with a gap between them in both
		{"gap", Timeline{Pieces: []P{{ClipStart: 0, ClipEnd: 100, Start: 0, End: 100},
			{ClipStart: 110, ClipEnd: 200, Start: 120, End: 210}}, FileDur: 300},
			[]float64{105, 250}, []float64{110, 260}},
	}
	for _, c := range cases {
		for i, x := range c.in {
			if got := c.tl.At(x); math.Abs(got-c.want[i]) > 1e-6 {
				t.Errorf("%s: At(%v) = %v, want %v", c.name, x, got, c.want[i])
			}
		}
	}
	res := &Result{Duration: 3386.2, Annotations: []Board{{Start: 100, End: 200, Shows: []Span{{100, 150}},
		Stages: []Stage{{Span: Span{100, 200}}}}}}
	cases[0].tl.Apply(res)
	b := res.Annotations[0]
	if res.Duration != 3354.7 || b.Start != 68.23 || b.End != 168.23 || b.Shows[0].End != 118.23 ||
		b.Stages[0].Start != 68.23 {
		t.Fatalf("Apply: %+v", res)
	}
}
