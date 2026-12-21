package kmedia

import (
	"database/sql"
	"errors"
	"fmt"
	"strings"
)

// Units are the content units with their files, as kmedia's API (archive-backend) gives them
type Units interface {
	FetchUnit(uid string) (*Unit, error)
	UnitName(uid, language string) (string, error)
	LessonParts(date, language string) ([]Unit, error)
}

// ErrNoUnits: the client has no Units (no mdb.url)
var ErrNoUnits = errors.New("no MDB (mdb.url): content units are read from it")

// MDB is Units read from MDB directly (read only), filtered as archive-backend does: units and files public
// (secure = 0) and published, files not removed
type MDB struct {
	DB *sql.DB
}

const unitColumns = `cu.id, cu.uid, COALESCE(i.name, ''), LEFT(COALESCE(cu.properties->>'film_date', ''), 10),
  COALESCE((cu.properties->>'duration')::float8, 0), COALESCE(cu.properties->>'original_language', '')`

const unitFrom = `content_units cu
LEFT JOIN content_unit_i18n i ON i.content_unit_id = cu.id AND i.language = $2`

const publicUnit = `cu.secure = 0 AND cu.published`

type scanner interface {
	Scan(dest ...any) error
}

func scanUnit(s scanner) (int64, *Unit, error) {
	var id int64
	u := new(Unit)
	err := s.Scan(&id, &u.ID, &u.Name, &u.FilmDate, &u.Duration, &u.OriginalLanguage)
	return id, u, err
}

// files fills the units' files (by MDB id), in the order they were added
func (m *MDB) files(units map[int64]*Unit) error {
	if len(units) == 0 {
		return nil
	}
	ids := make([]int64, 0, len(units))
	for id := range units {
		ids = append(ids, id)
	}
	rows, err := m.DB.Query(`
SELECT content_unit_id, uid, name, size, type, COALESCE(mime_type, ''), COALESCE(language, ''),
  COALESCE(properties->>'insert_type', ''), COALESCE((properties->>'duration')::float8, 0),
  COALESCE(properties->>'video_size', '') = 'HLS'
FROM files
WHERE content_unit_id = ANY($1) AND secure = 0 AND published AND removed_at IS NULL
ORDER BY id`, ids)
	if err != nil {
		return fmt.Errorf("mdb files: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var cu int64
		var f File
		if err := rows.Scan(&cu, &f.ID, &f.Name, &f.Size, &f.Type, &f.MimeType, &f.Language, &f.InsertType,
			&f.Duration, &f.IsHLS); err != nil {
			return fmt.Errorf("mdb files: %w", err)
		}
		f.Language = strings.TrimSpace(f.Language)
		units[cu].Files = append(units[cu].Files, f)
	}
	return rows.Err()
}

// FetchUnit is the content unit with its files (Name empty); ErrNotFound if there is no such public unit
func (m *MDB) FetchUnit(uid string) (*Unit, error) {
	id, u, err := scanUnit(m.DB.QueryRow(`SELECT `+unitColumns+` FROM `+unitFrom+`
WHERE cu.uid = $1 AND `+publicUnit, uid, ""))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("mdb unit %s: %w", uid, err)
	}
	return u, m.files(map[int64]*Unit{id: u})
}

// UnitName is the unit's name in language ("" if it has none in it); ErrNotFound if there is no such public unit
func (m *MDB) UnitName(uid, language string) (string, error) {
	_, u, err := scanUnit(m.DB.QueryRow(`SELECT `+unitColumns+` FROM `+unitFrom+`
WHERE cu.uid = $1 AND `+publicUnit, uid, language))
	if errors.Is(err, sql.ErrNoRows) {
		return "", ErrNotFound
	}
	if err != nil {
		return "", fmt.Errorf("mdb unit %s: %w", uid, err)
	}
	return u.Name, nil
}

// LessonParts are the lesson parts filmed on date (2006-01-02) with their files, names in language
func (m *MDB) LessonParts(date, language string) ([]Unit, error) {
	rows, err := m.DB.Query(`SELECT `+unitColumns+` FROM `+unitFrom+`
JOIN content_types ct ON ct.id = cu.type_id AND ct.name = 'LESSON_PART'
WHERE cu.properties->>'film_date' LIKE $1 || '%' AND `+publicUnit+`
ORDER BY cu.id`, date, language)
	if err != nil {
		return nil, fmt.Errorf("mdb lesson parts %s: %w", date, err)
	}
	defer rows.Close()
	var order []int64
	byID := map[int64]*Unit{}
	for rows.Next() {
		id, u, err := scanUnit(rows)
		if err != nil {
			return nil, fmt.Errorf("mdb lesson parts %s: %w", date, err)
		}
		order = append(order, id)
		byID[id] = u
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if err := m.files(byID); err != nil {
		return nil, err
	}
	out := make([]Unit, 0, len(order))
	for _, id := range order {
		out = append(out, *byID[id])
	}
	return out, nil
}
