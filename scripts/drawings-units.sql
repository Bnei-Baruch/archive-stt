-- The lessons with drawings, for archive-stt drawings: public units of the lesson types with public image files
-- (zip or a picture) and an original video (<lang>_o_...mp4; the light one, not _hd, if there is one).
-- unit<TAB>type<TAB>film date<TAB>video file<TAB>its name<TAB>images (file:name, comma separated), newest first.
--
--   psql "$MDB_URL" -At -F $'\t' -f scripts/drawings-units.sql > drawings-units.txt
WITH units AS (
  SELECT cu.id, cu.uid, ct.name AS type, cu.properties->>'film_date' AS film_date FROM content_units cu
  JOIN content_types ct ON ct.id = cu.type_id
    AND ct.name IN ('LESSON_PART', 'VIRTUAL_LESSON', 'LECTURE', 'WOMEN_LESSON', 'FULL_LESSON')
  WHERE cu.published AND cu.secure = 0
), images AS (
  SELECT f.content_unit_id AS id, string_agg(f.uid || ':' || f.name, ',' ORDER BY f.name) AS list FROM files f
  WHERE f.type = 'image' AND f.published AND f.secure = 0 AND f.removed_at IS NULL
  GROUP BY 1
), video AS (
  SELECT DISTINCT ON (f.content_unit_id) f.content_unit_id AS id, f.uid, f.name FROM files f
  WHERE f.type = 'video' AND f.name LIKE '%\_o\_%.mp4' AND f.published AND f.secure = 0 AND f.removed_at IS NULL
  ORDER BY f.content_unit_id, f.name LIKE '%\_hd\_%' OR f.name LIKE '%\_hd.mp4', f.size
)
SELECT u.uid, u.type, coalesce(u.film_date, ''), v.uid, v.name, i.list
FROM units u JOIN images i ON i.id = u.id JOIN video v ON v.id = u.id
ORDER BY u.film_date DESC NULLS LAST, u.uid;
