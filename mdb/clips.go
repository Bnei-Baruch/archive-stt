package mdb

import (
	"strings"
)

// ClipSource is a clip and a unit it was cut from (content_unit_derivations): the clip public with an original
// Hebrew file (heb_o_), the source public
type ClipSource struct {
	Clip       string
	Source     string
	SourceType string // LESSON_PART, VIDEO_PROGRAM_CHAPTER, ...
	Sources    int    // the clip's public sources, of every type
}

// ClipSources are the public Hebrew clips' sources of these types (all types if none), by source then clip: a
// source's clips together, its sound decoded once for them all. single: only the clips with one source.
func (c *Client) ClipSources(types []string, single bool) ([]ClipSource, error) {
	rows, err := c.DB.Query(`
WITH clips AS (
  SELECT cu.id, cu.uid FROM content_units cu
  JOIN content_types ct ON ct.id = cu.type_id AND ct.name = 'CLIP'
  WHERE cu.published AND cu.secure = 0
    AND EXISTS (SELECT 1 FROM files f WHERE f.content_unit_id = cu.id AND f.name LIKE 'heb\_o\_%'
                AND f.published AND f.secure = 0 AND f.removed_at IS NULL)
), pairs AS (
  SELECT c.uid AS clip, s.uid AS source, st.name AS type, count(*) OVER (PARTITION BY c.id) AS n
  FROM clips c
  JOIN content_unit_derivations d ON d.derived_id = c.id
  JOIN content_units s ON s.id = d.source_id AND s.published AND s.secure = 0
  JOIN content_types st ON st.id = s.type_id
)
SELECT clip, source, type, n FROM pairs
WHERE (cardinality($1::text[]) = 0 OR type = ANY($1::text[])) AND (NOT $2 OR n = 1)
ORDER BY source, clip`, "{"+strings.Join(types, ",")+"}", single)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []ClipSource
	for rows.Next() {
		var cs ClipSource
		if err := rows.Scan(&cs.Clip, &cs.Source, &cs.SourceType, &cs.Sources); err != nil {
			return nil, err
		}
		out = append(out, cs)
	}
	return out, rows.Err()
}
