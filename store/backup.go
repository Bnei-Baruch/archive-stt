package store

import (
	"database/sql"
	"errors"
	"os"
	"path/filepath"
)

// Backup writes a consistent copy of the database in dir to dst while the server runs (VACUUM INTO, from a
// read-only connection: the server's writer does not stop, the copy is one moment of it, compacted), checks it
// and only then puts it at dst (a dst already there is replaced). The words and align files are not in it: they
// are only ever added, never changed
func Backup(dir, dst string) (int64, error) {
	src := filepath.Join(dir, "archive-stt.db")
	if _, err := os.Stat(src); err != nil {
		return 0, err
	}
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		return 0, err
	}
	tmp := dst + ".tmp"
	os.Remove(tmp) // VACUUM INTO does not write over a file
	db, err := sql.Open("sqlite", "file:"+src+"?mode=ro&_pragma=busy_timeout(30000)")
	if err != nil {
		return 0, err
	}
	_, err = db.Exec(`VACUUM INTO ?`, tmp)
	db.Close()
	if err == nil {
		err = check(tmp)
	}
	if err != nil {
		os.Remove(tmp)
		return 0, err
	}
	fi, err := os.Stat(tmp)
	if err != nil {
		return 0, err
	}
	return fi.Size(), os.Rename(tmp, dst)
}

// check: the copy opens and SQLite finds it sound
func check(file string) error {
	db, err := sql.Open("sqlite", "file:"+file+"?mode=ro")
	if err != nil {
		return err
	}
	defer db.Close()
	var res string
	if err := db.QueryRow(`PRAGMA quick_check`).Scan(&res); err != nil {
		return err
	}
	if res != "ok" {
		return errors.New("the copy: " + res)
	}
	return nil
}
