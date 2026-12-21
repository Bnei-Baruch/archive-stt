package migrations

import (
	"context"
	"database/sql"
	"path/filepath"
	"testing"

	_ "modernc.org/sqlite"
)

func open(t *testing.T) *sql.DB {
	t.Helper()
	db, err := sql.Open("sqlite", "file:"+filepath.Join(t.TempDir(), "t.db")+"?_pragma=foreign_keys(1)")
	if err != nil {
		t.Fatal(err)
	}
	db.SetMaxOpenConns(1) // as the store: one writer
	t.Cleanup(func() { db.Close() })
	return db
}

func version(t *testing.T, db *sql.DB) int64 {
	t.Helper()
	p, err := SQLite(db)
	if err != nil {
		t.Fatal(err)
	}
	v, err := p.GetDBVersion(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	return v
}

func tables(t *testing.T, db *sql.DB) map[string]bool {
	t.Helper()
	rows, err := db.Query(`SELECT name FROM sqlite_master WHERE type = 'table'`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	m := map[string]bool{}
	for rows.Next() {
		var n string
		if err := rows.Scan(&n); err != nil {
			t.Fatal(err)
		}
		m[n] = true
	}
	return m
}

var schema = []string{"run", "segmentation", "diarization", "annotation", "annotation_rev", "annotation_text"}

func TestFresh(t *testing.T) {
	db := open(t)
	if err := Apply(db); err != nil {
		t.Fatal(err)
	}
	if err := Apply(db); err != nil { // the next start: nothing to do
		t.Fatal(err)
	}
	got := tables(t, db)
	for _, n := range schema {
		if !got[n] {
			t.Errorf("no table %s", n)
		}
	}
	if v := version(t, db); v != 1 {
		t.Errorf("version %d, want 1", v)
	}
}

// a database the old migrations made (no goose_db_version): taken as is, its rows kept
func TestBeforeGoose(t *testing.T) {
	db := open(t)
	p, err := SQLite(db)
	if err != nil {
		t.Fatal(err)
	}
	// the schema without goose's own table: the baseline's Up, run by hand
	if _, err := p.ApplyVersion(context.Background(), 1, true); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`DROP TABLE goose_db_version`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO run (id, cu_uid, kind, language, file_uid, stage, status, words_source, created,
		updated) VALUES ('r1', 'cu', 'first', 'he', 'f', 'words', 'ready', 'stt', 'now', 'now')`); err != nil {
		t.Fatal(err)
	}
	if err := Apply(db); err != nil {
		t.Fatal(err)
	}
	if v := version(t, db); v != 1 {
		t.Errorf("version %d, want 1", v)
	}
	var n int
	if err := db.QueryRow(`SELECT count(*) FROM run`).Scan(&n); err != nil || n != 1 {
		t.Errorf("runs %d (%v), want 1", n, err)
	}
}

func TestDown(t *testing.T) {
	db := open(t)
	if err := Apply(db); err != nil {
		t.Fatal(err)
	}
	p, err := SQLite(db)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := p.DownTo(context.Background(), 0); err != nil {
		t.Fatal(err)
	}
	got := tables(t, db)
	for _, n := range schema {
		if got[n] {
			t.Errorf("table %s left", n)
		}
	}
	if err := Apply(db); err != nil { // and up again
		t.Fatal(err)
	}
}
