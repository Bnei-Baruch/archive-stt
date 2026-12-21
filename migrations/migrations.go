// Package migrations: the database schema as versioned goose migrations (github.com/pressly/goose), one directory
// per database: sqlite/ now; a postgres/ with the same version numbers when the store moves there. Applied at every
// start by Apply; the version is in the table goose_db_version.
//
// A new migration: the next number, NNNNN_what.sql with -- +goose Up and -- +goose Down (or a Go migration, for a
// change of data SQL cannot make). Never edit one that is applied somewhere: add the next.
package migrations

import (
	"context"
	"database/sql"
	"embed"
	"fmt"
	"io/fs"
	"log/slog"

	"github.com/pressly/goose/v3"
)

//go:embed sqlite/*.sql
var files embed.FS

// SQLite is the provider of the SQLite schema on db
func SQLite(db *sql.DB) (*goose.Provider, error) {
	fsys, err := fs.Sub(files, "sqlite")
	if err != nil {
		return nil, err
	}
	return goose.NewProvider(goose.DialectSQLite3, db, fsys)
}

// Apply applies the migrations db does not have yet
func Apply(db *sql.DB) error {
	p, err := SQLite(db)
	if err != nil {
		return err
	}
	res, err := p.Up(context.Background())
	if err != nil {
		return fmt.Errorf("migrations: %w", err)
	}
	for _, r := range res {
		slog.Info("migration applied", "version", r.Source.Version, "file", r.Source.Path, "took", r.Duration)
	}
	return nil
}
