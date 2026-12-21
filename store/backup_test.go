package store

import (
	"database/sql"
	"os"
	"path/filepath"
	"testing"
)

// a copy while the writer holds a transaction open: it has what was committed, not what is being written
func TestBackup(t *testing.T) {
	dir := t.TempDir()
	s, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	ins := `INSERT INTO run (id, cu_uid, kind, language, file_uid, stage, status, words_source, created, updated)
	        VALUES (?, 'cu', 'first', 'he', 'f', 'words', 'ready', 'stt', 'now', 'now')`
	if _, err := s.DB.Exec(ins, "r1"); err != nil {
		t.Fatal(err)
	}
	tx, err := s.DB.Begin()
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	if _, err := tx.Exec(ins, "r2"); err != nil {
		t.Fatal(err)
	}

	dst := filepath.Join(t.TempDir(), "b", "archive-stt.db")
	for i := 0; i < 2; i++ { // the second over the first
		size, err := Backup(dir, dst)
		if err != nil {
			t.Fatal(err)
		}
		if size == 0 {
			t.Fatal("empty copy")
		}
	}
	if _, err := os.Stat(dst + ".tmp"); !os.IsNotExist(err) {
		t.Error("tmp left")
	}
	b, err := sql.Open("sqlite", "file:"+dst+"?mode=ro")
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close()
	var n int
	if err := b.QueryRow(`SELECT count(*) FROM run`).Scan(&n); err != nil || n != 1 {
		t.Errorf("runs in the copy %d (%v), want 1", n, err)
	}
}

func TestBackupNoDatabase(t *testing.T) {
	if _, err := Backup(t.TempDir(), filepath.Join(t.TempDir(), "x.db")); err == nil {
		t.Error("a copy of nothing")
	}
}
