-- Annotations: whatever is tied to a span of the lesson's media -- a clip, a drawing, a slide, a link, a note;
-- kind tells which, data holds that kind's own fields. Time is the media file's seconds (end_s = start_s: a moment).
CREATE TABLE IF NOT EXISTS annotation (
    id            INTEGER PRIMARY KEY AUTOINCREMENT,
    cu_uid        TEXT NOT NULL,
    kind          TEXT NOT NULL,                -- clip | drawing | slide | link | note | ...
    file_uid      TEXT NOT NULL,                -- the media file the time is on
    start_s       REAL NOT NULL,
    end_s         REAL NOT NULL,
    source        TEXT NOT NULL,                -- auto | human
    status        TEXT NOT NULL,                -- suggested | accepted | rejected | deleted | lost
    needs_review  INTEGER NOT NULL DEFAULT 0,
    -- what an automatic annotation was made from (a clip: "mdb:<clip unit uid>"): found again, it is the same
    -- annotation, replaced while no person has touched it. Not unique: a person may split it (a clip edited from
    -- a few pieces of the lesson -> an annotation per piece, the same origin)
    origin        TEXT,
    rev           INTEGER NOT NULL,             -- the last annotation_rev
    author        TEXT,
    created       TEXT NOT NULL,
    updated       TEXT NOT NULL,
    data          TEXT NOT NULL DEFAULT '{}'
);
CREATE INDEX IF NOT EXISTS annotation_cu ON annotation (cu_uid, kind, start_s);
-- where an origin is annotated (a clip unit -> the lessons it was found in); the automatic pass finds its own by it
CREATE INDEX IF NOT EXISTS annotation_origin ON annotation (origin, kind, cu_uid) WHERE origin IS NOT NULL;

-- Every state an annotation had, the first one included (rev 1): who changed it and when
CREATE TABLE IF NOT EXISTS annotation_rev (
    annotation_id INTEGER NOT NULL REFERENCES annotation (id),
    rev           INTEGER NOT NULL,
    source        TEXT NOT NULL,                -- auto | human: who wrote this state
    file_uid      TEXT NOT NULL,
    start_s       REAL NOT NULL,
    end_s         REAL NOT NULL,
    status        TEXT NOT NULL,
    needs_review  INTEGER NOT NULL,
    data          TEXT NOT NULL,
    author        TEXT,
    created       TEXT NOT NULL,
    PRIMARY KEY (annotation_id, rev)
);

-- The annotation's title and description by language
CREATE TABLE IF NOT EXISTS annotation_text (
    annotation_id INTEGER NOT NULL REFERENCES annotation (id),
    lang          TEXT NOT NULL,
    title         TEXT NOT NULL DEFAULT '',
    description   TEXT NOT NULL DEFAULT '',
    PRIMARY KEY (annotation_id, lang)
);
