package drawings

import (
	"archive/zip"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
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
