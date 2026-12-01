-- The lessons of a day, for the peimot excerpts (run once; the excerpts' folders are by the day of the lesson):
-- public lesson parts with an original Hebrew file (heb_o_), from 2013 on.
-- day<TAB>lesson<TAB>part<TAB>duration (s)<TAB>Hebrew name<TAB>the lesson's number that day (1: the morning one),
-- by day, number, part.
--
--   psql "$MDB_URL" -At -F $'\t' -f scripts/peimot-lessons.sql > peimot-lessons.txt
SELECT cu.properties->>'film_date', cu.uid, coalesce(cu.properties->>'part', ''),
       coalesce(round((cu.properties->>'duration')::numeric)::text, ''),
       coalesce(replace(replace(i.name, E'\t', ' '), E'\n', ' '), ''),
       coalesce(cu.properties->>'number', '')
FROM content_units cu
JOIN content_types ct ON ct.id = cu.type_id AND ct.name = 'LESSON_PART'
LEFT JOIN content_unit_i18n i ON i.content_unit_id = cu.id AND i.language = 'he'
WHERE cu.published AND cu.secure = 0 AND cu.properties->>'film_date' >= '2013-01-01'
  AND EXISTS (SELECT 1 FROM files f WHERE f.content_unit_id = cu.id AND f.name LIKE 'heb\_o\_%'
              AND f.published AND f.secure = 0 AND f.removed_at IS NULL)
ORDER BY 1, (cu.properties->>'number')::int NULLS LAST, (cu.properties->>'part')::int NULLS LAST, 2;
