-- The pairs clip -> the unit it was cut from, for archive-stt clips (run once; a later pass of new clips is apart):
-- public clips with an original Hebrew file (heb_o_), their public sources (content_unit_derivations).
-- clip<TAB>source<TAB>source type<TAB>the clip's sources, by source then clip.
--
--   psql "$MDB_URL" -At -F $'\t' -f scripts/clips-pairs.sql > clips-pairs.txt
WITH clips AS (
  SELECT cu.id, cu.uid FROM content_units cu
  JOIN content_types ct ON ct.id = cu.type_id AND ct.name = 'CLIP'
  WHERE cu.published AND cu.secure = 0
    AND EXISTS (SELECT 1 FROM files f WHERE f.content_unit_id = cu.id AND f.name LIKE 'heb\_o\_%'
                AND f.published AND f.secure = 0 AND f.removed_at IS NULL)
)
SELECT c.uid, s.uid, st.name, count(*) OVER (PARTITION BY c.id)
FROM clips c
JOIN content_unit_derivations d ON d.derived_id = c.id
JOIN content_units s ON s.id = d.source_id AND s.published AND s.secure = 0
JOIN content_types st ON st.id = s.type_id
ORDER BY s.uid, c.uid;
