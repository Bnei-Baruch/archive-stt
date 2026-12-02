package store

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"math"
	"strings"

	"github.com/Bnei-Baruch/archive-stt/models"
	"github.com/Bnei-Baruch/archive-stt/utils"
)

// What PutAuto did with an automatic annotation
const (
	AutoCreated   = "created"   // new
	AutoUpdated   = "updated"   // replaced: a new revision
	AutoUnchanged = "unchanged" // the same as it is
	AutoKept      = "kept"      // a person has touched it (or split it): left as it is
)

const annCols = "id, cu_uid, kind, file_uid, start_s, end_s, source, status, needs_review, origin, rev, author, " +
	"created, updated, data"

func scanAnnotation(row scanner) (*models.Annotation, error) {
	a := new(models.Annotation)
	var data string
	err := row.Scan(&a.ID, &a.CuUID, &a.Kind, &a.FileUID, &a.Start, &a.End, &a.Source, &a.Status, &a.NeedsReview,
		&a.Origin, &a.Rev, &a.Author, &a.Created, &a.Updated, &data)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if err := json.Unmarshal([]byte(data), &a.Data); err != nil {
		return nil, fmt.Errorf("annotation %d data: %w", a.ID, err)
	}
	if a.Data == nil {
		a.Data = map[string]interface{}{}
	}
	a.Texts = map[string]models.AnnotationText{}
	return a, nil
}

// ms: times are kept to the millisecond
func ms(t float64) float64 {
	return math.Round(t*1000) / 1000
}

func dataJSON(d map[string]interface{}) (string, error) {
	if d == nil {
		return "{}", nil
	}
	b, err := json.Marshal(d) // map keys sorted: the same data, the same string
	return string(b), err
}

type execer interface {
	Exec(query string, args ...interface{}) (sql.Result, error)
}

func addAnnotationRev(tx execer, a *models.Annotation, data string) error {
	_, err := tx.Exec(`INSERT INTO annotation_rev (annotation_id, rev, source, file_uid, start_s, end_s, status,
		needs_review, data, author, created) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		a.ID, a.Rev, a.Source, a.FileUID, a.Start, a.End, a.Status, a.NeedsReview, data, a.Author, a.Updated)
	return err
}

func setTexts(tx execer, id int64, texts map[string]models.AnnotationText) error {
	if _, err := tx.Exec("DELETE FROM annotation_text WHERE annotation_id = ?", id); err != nil {
		return err
	}
	for lang, t := range texts {
		if _, err := tx.Exec("INSERT INTO annotation_text (annotation_id, lang, title, description) VALUES (?, ?, ?, ?)",
			id, lang, t.Title, t.Description); err != nil {
			return err
		}
	}
	return nil
}

func sameTexts(a, b map[string]models.AnnotationText) bool {
	if len(a) != len(b) {
		return false
	}
	for k, v := range a {
		if w, ok := b[k]; !ok || w != v {
			return false
		}
	}
	return true
}

// AutoStatuses: what an automatic annotation may be written as: a suggestion, or accepted at once when the finding
// is sure (a clip found by its sound, nothing to review)
var AutoStatuses = map[string]bool{"suggested": true, "accepted": true}

// PutAuto writes an automatic annotation (source auto; a.Status suggested -- the default -- or accepted; a.Origin
// required): none of the same lesson, kind and origin -> created; one -> replaced (a new revision, its status too)
// while no person has touched it; else (touched, or split by a person into a few) kept. a gets the id, revision
// and times of what is stored.
func (s *Store) PutAuto(a *models.Annotation) (string, error) {
	if a.Origin == nil || *a.Origin == "" {
		return "", fmt.Errorf("an automatic annotation needs its origin")
	}
	if a.Status == "" {
		a.Status = "suggested"
	}
	if !AutoStatuses[a.Status] {
		return "", fmt.Errorf("an automatic annotation is suggested or accepted, not %q", a.Status)
	}
	a.Source = "auto"
	a.Start, a.End = ms(a.Start), ms(a.End)
	data, err := dataJSON(a.Data)
	if err != nil {
		return "", err
	}
	tx, err := s.DB.Begin()
	if err != nil {
		return "", err
	}
	defer tx.Rollback()
	// at most 2: one is the automatic one, more -- a person has split it
	rows, err := tx.Query("SELECT "+annCols+" FROM annotation WHERE origin = ? AND kind = ? AND cu_uid = ? LIMIT 2",
		*a.Origin, a.Kind, a.CuUID)
	if err != nil {
		return "", err
	}
	var found []*models.Annotation
	for rows.Next() {
		o, err := scanAnnotation(rows)
		if err != nil {
			rows.Close()
			return "", err
		}
		found = append(found, o)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return "", err
	}
	if len(found) > 1 {
		return AutoKept, nil
	}
	a.Updated = utils.Now()
	if len(found) == 0 {
		a.Created, a.Rev = a.Updated, 1
		res, err := tx.Exec("INSERT INTO annotation (cu_uid, kind, file_uid, start_s, end_s, source, status, needs_review, "+
			"origin, rev, author, created, updated, data) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)",
			a.CuUID, a.Kind, a.FileUID, a.Start, a.End, a.Source, a.Status, a.NeedsReview, a.Origin, a.Rev, a.Author,
			a.Created, a.Updated, data)
		if err != nil {
			return "", err
		}
		if a.ID, err = res.LastInsertId(); err != nil {
			return "", err
		}
		if err := addAnnotationRev(tx, a, data); err != nil {
			return "", err
		}
		if err := setTexts(tx, a.ID, a.Texts); err != nil {
			return "", err
		}
		return AutoCreated, tx.Commit()
	}
	old := found[0]
	a.ID, a.Created = old.ID, old.Created
	var human int
	if err := tx.QueryRow("SELECT COUNT(*) FROM annotation_rev WHERE annotation_id = ? AND source <> 'auto'", old.ID).
		Scan(&human); err != nil {
		return "", err
	}
	if human > 0 || old.Source != "auto" || !AutoStatuses[old.Status] {
		return AutoKept, nil
	}
	if err := loadTexts(tx, old); err != nil {
		return "", err
	}
	oldData, _ := dataJSON(old.Data)
	if old.FileUID == a.FileUID && old.Start == a.Start && old.End == a.End && old.Status == a.Status &&
		old.NeedsReview == a.NeedsReview && oldData == data && sameTexts(old.Texts, a.Texts) {
		a.Rev, a.Updated = old.Rev, old.Updated
		return AutoUnchanged, nil
	}
	a.Rev = old.Rev + 1
	if _, err := tx.Exec("UPDATE annotation SET file_uid = ?, start_s = ?, end_s = ?, status = ?, needs_review = ?, "+
		"rev = ?, author = ?, updated = ?, data = ? WHERE id = ?",
		a.FileUID, a.Start, a.End, a.Status, a.NeedsReview, a.Rev, a.Author, a.Updated, data, a.ID); err != nil {
		return "", err
	}
	if err := addAnnotationRev(tx, a, data); err != nil {
		return "", err
	}
	if err := setTexts(tx, a.ID, a.Texts); err != nil {
		return "", err
	}
	return AutoUpdated, tx.Commit()
}

type querier interface {
	Query(query string, args ...interface{}) (*sql.Rows, error)
}

func loadTexts(q querier, anns ...*models.Annotation) error {
	if len(anns) == 0 {
		return nil
	}
	byID := make(map[int64]*models.Annotation, len(anns))
	ids := make([]interface{}, 0, len(anns))
	for _, a := range anns {
		byID[a.ID] = a
		ids = append(ids, a.ID)
	}
	// SQLite takes up to 32766 parameters; a lesson has far fewer annotations
	rows, err := q.Query("SELECT annotation_id, lang, title, description FROM annotation_text WHERE annotation_id IN (?"+
		strings.Repeat(", ?", len(ids)-1)+")", ids...)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var id int64
		var lang string
		var t models.AnnotationText
		if err := rows.Scan(&id, &lang, &t.Title, &t.Description); err != nil {
			return err
		}
		byID[id].Texts[lang] = t
	}
	return rows.Err()
}

// GetAnnotation is the annotation with its texts, or nil
func (s *Store) GetAnnotation(id int64) (*models.Annotation, error) {
	a, err := scanAnnotation(s.RO.QueryRow("SELECT "+annCols+" FROM annotation WHERE id = ?", id))
	if err != nil || a == nil {
		return a, err
	}
	return a, loadTexts(s.RO, a)
}

// Annotations are the lesson's annotations that pass the filter, with their texts, by time
func (s *Store) Annotations(cuUID string, f models.AnnotationFilter) ([]*models.Annotation, error) {
	return s.annotations("cu_uid = ?", cuUID, f, " ORDER BY start_s, end_s, id")
}

// AnnotationsOf are the annotations made from origin (a clip: mdb:<its unit uid>) that pass the filter, in any
// lesson: by lesson, then time
func (s *Store) AnnotationsOf(origin string, f models.AnnotationFilter) ([]*models.Annotation, error) {
	return s.annotations("origin = ?", origin, f, " ORDER BY cu_uid, start_s, end_s, id")
}

func (s *Store) annotations(where string, key string, f models.AnnotationFilter, order string) ([]*models.Annotation, error) {
	q := "SELECT " + annCols + " FROM annotation WHERE " + where
	args := []interface{}{key}
	if f.Kind != "" {
		q += " AND kind = ?"
		args = append(args, f.Kind)
	}
	if len(f.Statuses) > 0 {
		q += " AND status IN (?" + strings.Repeat(", ?", len(f.Statuses)-1) + ")"
		for _, st := range f.Statuses {
			args = append(args, st)
		}
	}
	if f.From > 0 {
		q += " AND end_s >= ?"
		args = append(args, f.From)
	}
	if f.To >= 0 {
		q += " AND start_s <= ?"
		args = append(args, f.To)
	}
	rows, err := s.RO.Query(q+order, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]*models.Annotation, 0)
	for rows.Next() {
		a, err := scanAnnotation(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	rows.Close()
	return out, loadTexts(s.RO, out...)
}

// AnnotationRevisions are every state the annotation had, the first first
func (s *Store) AnnotationRevisions(id int64) ([]models.AnnotationRev, error) {
	rows, err := s.RO.Query("SELECT rev, source, file_uid, start_s, end_s, status, needs_review, data, author, created "+
		"FROM annotation_rev WHERE annotation_id = ? ORDER BY rev", id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]models.AnnotationRev, 0)
	for rows.Next() {
		var r models.AnnotationRev
		var data string
		if err := rows.Scan(&r.Rev, &r.Source, &r.FileUID, &r.Start, &r.End, &r.Status, &r.NeedsReview, &data,
			&r.Author, &r.Created); err != nil {
			return nil, err
		}
		if err := json.Unmarshal([]byte(data), &r.Data); err != nil {
			return nil, fmt.Errorf("annotation %d rev %d data: %w", id, r.Rev, err)
		}
		out = append(out, r)
	}
	return out, rows.Err()
}
