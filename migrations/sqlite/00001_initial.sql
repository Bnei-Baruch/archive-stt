-- The schema as of 2026-12-21: the old 01_initial_schema, 02_diarization, 04_annotation, kept IF NOT EXISTS so
-- that a database those made (applied at every start, before goose) takes it as is and is only marked version 1.
-- The old 03 (moving the transcript from a run to its segmentation) changed data only; every database had it.

-- +goose Up
-- Runs: the lesson's media file -> ai-trns words job -> ai-trns speakers job -> words kept, segmentation rev auto
CREATE TABLE IF NOT EXISTS run (
    id            TEXT PRIMARY KEY,
    cu_uid        TEXT NOT NULL,
    kind          TEXT NOT NULL,                -- first | file | model
    language      TEXT NOT NULL,
    file_uid      TEXT NOT NULL,                -- the media file transcribed
    stage         TEXT NOT NULL,                -- words -> speakers
    status        TEXT NOT NULL,                -- pending -> ready | failed
    words_source  TEXT NOT NULL,                -- stt | vtt
    vtt_file_uid  TEXT,
    error         TEXT,
    jobs          TEXT NOT NULL DEFAULT '{}',   -- ai-trns jobs {words, speakers}
    data          TEXT NOT NULL DEFAULT '{}',   -- audio_url, original_language, media, finished, stats
    author        TEXT,
    created       TEXT NOT NULL,
    updated       TEXT NOT NULL
);
CREATE INDEX IF NOT EXISTS run_cu ON run (cu_uid, created);
CREATE INDEX IF NOT EXISTS run_status ON run (status);

-- The lesson's segmentation (paragraphs, speakers, chapters) by revision; the current one is computed
CREATE TABLE IF NOT EXISTS segmentation (
    cu_uid        TEXT NOT NULL,
    rev           INTEGER NOT NULL,
    file_uid      TEXT NOT NULL,
    words_run_id  TEXT NOT NULL,
    source        TEXT NOT NULL,                -- auto | human | migrated
    based_on      INTEGER,
    author        TEXT,
    created       TEXT NOT NULL,
    data          TEXT NOT NULL,                -- {source: transcript | audio, paragraphs, chapters, stats}
    PRIMARY KEY (cu_uid, rev)
);
CREATE INDEX IF NOT EXISTS segmentation_run ON segmentation (words_run_id);

-- A run's diarization: ai-trns's paragraphs (?format=paragraphs) without the text and the words -- who speaks,
-- reading or not, when. Immutable, one per run; the input of a rebuild together with the run's words file
CREATE TABLE IF NOT EXISTS diarization (
    run_id        TEXT PRIMARY KEY REFERENCES run (id),
    data          TEXT NOT NULL                 -- {paragraphs: [{speaker, label, reading, start, end}]}
);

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

-- +goose Down
DROP TABLE IF EXISTS annotation_text;
DROP TABLE IF EXISTS annotation_rev;
DROP TABLE IF EXISTS annotation;
DROP TABLE IF EXISTS diarization;
DROP TABLE IF EXISTS segmentation;
DROP TABLE IF EXISTS run;
