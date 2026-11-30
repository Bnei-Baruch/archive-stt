package store

import (
	"strings"
	"testing"

	"github.com/Bnei-Baruch/archive-stt/models"
)

func clip(start, end float64, title string) *models.Annotation {
	origin := "mdb:Clip0001"
	return &models.Annotation{CuUID: "Unit0001", Kind: "clip", FileUID: "AudioOr1", Start: start, End: end,
		Origin: &origin, Data: map[string]interface{}{"clip_file_uid": "ClipAud1", "score": 0.99},
		Texts: map[string]models.AnnotationText{"he": {Title: title}}}
}

// Found again, an automatic annotation is the same one: unchanged, or a new revision; once a person touched it,
// kept
func TestPutAuto(t *testing.T) {
	s, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	put := func(a *models.Annotation, want string) *models.Annotation {
		t.Helper()
		got, err := s.PutAuto(a)
		if err != nil {
			t.Fatal(err)
		}
		if got != want {
			t.Fatalf("%s, want %s", got, want)
		}
		return a
	}
	a := put(clip(10.0004, 70, "שמעתי"), AutoCreated)
	if a.ID == 0 || a.Rev != 1 || a.Start != 10 || a.Status != "suggested" || a.Source != "auto" {
		t.Fatalf("%+v", a)
	}
	put(clip(10, 70, "שמעתי"), AutoUnchanged)
	b := put(clip(10, 71.5, "שמעתי"), AutoUpdated)
	if b.ID != a.ID || b.Rev != 2 {
		t.Fatalf("%+v", b)
	}
	put(clip(10, 71.5, "שמעתי רמ\"ז"), AutoUpdated)
	other := clip(5, 6, "x")
	o := "mdb:Clip0002"
	other.Origin = &o
	put(other, AutoCreated)

	got, err := s.GetAnnotation(a.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.Rev != 3 || got.End != 71.5 || got.Texts["he"].Title != "שמעתי רמ\"ז" || got.Data["clip_file_uid"] != "ClipAud1" {
		t.Fatalf("%+v", got)
	}
	revs, err := s.AnnotationRevisions(a.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(revs) != 3 || revs[0].End != 70 || revs[1].End != 71.5 {
		t.Fatalf("%+v", revs)
	}

	list, err := s.Annotations("Unit0001", models.AnnotationFilter{Kind: "clip", Statuses: []string{"suggested"}, To: -1})
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 2 || list[0].Start != 5 || list[1].ID != a.ID || list[1].Texts["he"].Title == "" {
		t.Fatalf("%+v", list)
	}
	// overlapping a span
	list, _ = s.Annotations("Unit0001", models.AnnotationFilter{From: 60, To: 65})
	if len(list) != 1 || list[0].ID != a.ID {
		t.Fatalf("%+v", list)
	}
	list, _ = s.Annotations("Unit0001", models.AnnotationFilter{Statuses: []string{"accepted"}, To: -1})
	if len(list) != 0 {
		t.Fatalf("%+v", list)
	}

	// accepted at once (sure); found again as a suggestion: the automatic pass may change its own status
	acc := clip(10, 71.5, "שמעתי רמ\"ז")
	acc.Status = "accepted"
	if put(acc, AutoUpdated).Rev != 4 {
		t.Fatalf("%+v", acc)
	}
	put(acc, AutoUnchanged)
	list, _ = s.Annotations("Unit0001", models.AnnotationFilter{Statuses: []string{"accepted"}, To: -1})
	if len(list) != 1 || list[0].ID != a.ID {
		t.Fatalf("%+v", list)
	}
	bad := clip(10, 71.5, "x")
	bad.Status = "rejected"
	if _, err := s.PutAuto(bad); err == nil {
		t.Fatal("rejected written automatically")
	}

	// a person accepted it (a revision of theirs): the automatic pass leaves it
	if _, err := s.DB.Exec(`INSERT INTO annotation_rev (annotation_id, rev, source, file_uid, start_s, end_s, status,
		needs_review, data, created) VALUES (?, 5, 'human', 'AudioOr1', 10, 71.5, 'accepted', 0, '{}', 'x')`, a.ID); err != nil {
		t.Fatal(err)
	}
	put(clip(11, 72, "x"), AutoKept)
	if got, _ := s.GetAnnotation(a.ID); got.Start != 10 {
		t.Fatalf("%+v", got)
	}

	// split by a person into two pieces of the same origin: kept, nothing added
	if _, err := s.DB.Exec("DELETE FROM annotation_rev WHERE source = 'human'"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.DB.Exec(`INSERT INTO annotation (cu_uid, kind, file_uid, start_s, end_s, source, status, origin,
		rev, created, updated) VALUES ('Unit0001', 'clip', 'AudioOr1', 40, 71.5, 'human', 'accepted', 'mdb:Clip0001', 1,
		'x', 'x')`); err != nil {
		t.Fatal(err)
	}
	put(clip(11, 72, "x"), AutoKept)
	list, _ = s.Annotations("Unit0001", models.AnnotationFilter{Kind: "clip", To: -1})
	if len(list) != 3 {
		t.Fatalf("%+v", list)
	}
}

// A clip found in two lessons: where it is, by its origin; both lookups go by an index
func TestAnnotationsOfAnOrigin(t *testing.T) {
	s, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	for _, cu := range []string{"Unit0002", "Unit0001"} {
		a := clip(10, 70, "")
		a.CuUID, a.Texts = cu, nil
		if _, err := s.PutAuto(a); err != nil {
			t.Fatal(err)
		}
	}
	other := clip(1, 2, "")
	o := "mdb:Clip0002"
	other.Origin = &o
	if _, err := s.PutAuto(other); err != nil {
		t.Fatal(err)
	}
	got, err := s.AnnotationsOf("mdb:Clip0001", models.AnnotationFilter{Kind: "clip", To: -1})
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || got[0].CuUID != "Unit0001" || got[1].CuUID != "Unit0002" {
		t.Fatalf("%+v", got)
	}
	for q, index := range map[string]string{
		"SELECT " + annCols + " FROM annotation WHERE origin = ? AND kind = ? AND status IN (?)": "annotation_origin",
		"SELECT " + annCols + " FROM annotation WHERE cu_uid = ? AND kind = ? ORDER BY start_s":  "annotation_cu",
	} {
		rows, err := s.RO.Query("EXPLAIN QUERY PLAN "+q, "x", "clip", "accepted")
		if err != nil {
			t.Fatal(err)
		}
		plan := ""
		for rows.Next() {
			var id, parent, notused int
			var detail string
			rows.Scan(&id, &parent, &notused, &detail)
			plan += detail + "; "
		}
		rows.Close()
		if !strings.Contains(plan, "USING INDEX "+index) || strings.Contains(plan, "TEMP B-TREE") {
			t.Fatalf("%s:\n%s", q, plan)
		}
	}
}
