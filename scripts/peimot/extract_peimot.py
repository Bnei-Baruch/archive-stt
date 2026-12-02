"""The peimot excerpts ("טעימות", "פעימות הלב": the Rav's words written down by day) from the curators' .doc/.docx
files, one .txt per excerpt, for archive-stt excerpts: <dst>/<dd.mm.yyyy>/<document>/NNN.txt, and
<dst>/_processing_log.csv (document, header stripped, excerpts, flags). macOS only (textutil).

    python3 scripts/peimot/extract_peimot.py --src /Volumes/Data/mdb-search/peimot/data \
        --dst /Volumes/Data/mdb-search/peimot/txt [files or folders under --src]

The header (anchors below) is stripped; an excerpt starts at a numbered ("12.") or bullet (•) line; the curators'
inline timecodes and the attribution before a leading one are dropped (never spoken); shorter than 5 words -- left
out. With files or folders: only those, the log appended; none: all of --src, the log rewritten. From mdb-hl
(from_peimot/extract_peimot.py, 2026-08), tests: python3 -m pytest scripts/peimot.
"""
import argparse
import csv
import re
import subprocess
from pathlib import Path

SRC = Path("/Volumes/Data/mdb-search/peimot/data")
DST = Path("/Volumes/Data/mdb-search/peimot/txt")

HEADER_ANCHORS = [
    re.compile(r"בכחול"),
    re.compile(r"בצהוב"),
    re.compile(r"מצוות הקלדות וטעימות"),
    re.compile(r"\d{1,2}\.\d{1,2}\.\d{2,4}"),
    re.compile(r"מוקלט מה-"),
]

MARKER_RE = re.compile(r"^\s*(\d+[.,]\s|.*•)")
NUMBERED_MARKER_RE = re.compile(r"^\s*(\d+)[.,]\s")
LOOSE_LEADING_NUMBER_RE = re.compile(r"^\s*(\d+)(?:[.,]?\s|$)")
MIN_NUMBERED_MARKERS_FOR_RECOVERY = 3
MIN_EXCERPT_WORDS = 5

# curators drop their own inline timecode bookmarks throughout an excerpt's
# body, either as a run of digits ("...כמוך 0515", "10. משה קולטון 042445...")
# or colon-separated ("דקה 16:20", "03:02:30"). These were never actually
# spoken, so they're stripped out; the excerpt's own leading number ("15.",
# "16") is always 1-3 digits and is safe from the digit-run alternative.
TIMESTAMP_RE = re.compile(r"\b\d{4,7}\b|\b\d{1,2}:\d{2}(?::\d{2})?\b")
INLINE_WS_RE = re.compile(r"[ \t]+")

# the excerpt's leading "N." marker is often followed by a short curator
# attribution ("מ שחר", "משה קולטון", "בחור") and then a start-timecode, e.g.
# "4. מ שחר 035045 <real content>" - none of that prefix was actually spoken.
LEADING_NUMBER_RE = re.compile(r"^\s*\d+[.,]?\s*")
MAX_HEADER_ATTRIBUTION_WORDS = 4


def extract_text(path):
    result = subprocess.run(
        ["textutil", "-convert", "txt", "-stdout", str(path)],
        capture_output=True, text=True,
    )
    if result.returncode != 0:
        raise RuntimeError(result.stderr.strip())
    return result.stdout


def strip_header(text):
    lines = text.splitlines()
    i = 0
    while i < len(lines):
        line = lines[i]
        if not line.strip():
            i += 1
            continue
        if any(a.search(line) for a in HEADER_ANCHORS):
            i += 1
            continue
        break
    stripped = i > 0
    return "\n".join(lines[i:]), stripped


def find_marker_lines(lines):
    numbered = {}
    for i, line in enumerate(lines):
        m = NUMBERED_MARKER_RE.match(line)
        if m:
            numbered[i] = int(m.group(1))

    marker_lines = set(numbered)
    for i, line in enumerate(lines):
        if MARKER_RE.match(line) and NUMBERED_MARKER_RE.match(line) is None:
            marker_lines.add(i)  # bullet-style marker

    # some excerpts are numbered but occasionally missing the required "."/","
    # (e.g. "16 " instead of "16. "), so a strict regex silently merges them
    # into the previous excerpt. If the file is clearly using sequential
    # numbering, recover these by looking for a line that starts with exactly
    # the next expected number, punctuation or not.
    if len(numbered) >= MIN_NUMBERED_MARKERS_FOR_RECOVERY:
        expected = None
        for i, line in enumerate(lines):
            if i in numbered:
                expected = numbered[i] + 1
                continue
            if expected is None or i in marker_lines:
                continue
            m = LOOSE_LEADING_NUMBER_RE.match(line)
            if m and int(m.group(1)) == expected:
                marker_lines.add(i)
                expected += 1

    return marker_lines


def split_excerpts(body):
    lines = body.splitlines()
    marker_lines = find_marker_lines(lines)
    chunks = []
    current = []
    started = False
    for i, line in enumerate(lines):
        is_marker = i in marker_lines
        if is_marker and started:
            chunks.append(current)
            current = [line]
        else:
            current.append(line)
            if is_marker:
                started = True
    if current:
        chunks.append(current)
    # drop leading/trailing blank lines per chunk
    cleaned = []
    for c in chunks:
        while c and not c[0].strip():
            c.pop(0)
        while c and not c[-1].strip():
            c.pop()
        if c:
            cleaned.append("\n".join(c))
    return cleaned


def sanitize(name):
    return name


def strip_leading_header(excerpt):
    m = LEADING_NUMBER_RE.match(excerpt)
    if not m:
        return excerpt

    rest = excerpt[m.end():]
    first_line, sep, remainder = rest.partition("\n")

    ts_match = TIMESTAMP_RE.search(first_line)
    if not ts_match:
        return excerpt

    between = first_line[: ts_match.start()]
    if len(between.split()) >= MAX_HEADER_ATTRIBUTION_WORDS:
        return excerpt

    cleaned_first_line = first_line[ts_match.end() :].lstrip()
    if not cleaned_first_line:  # the line was only the number, the attribution and the timecode
        return remainder.lstrip("\n")
    return cleaned_first_line + sep + remainder


def strip_timestamps(excerpt):
    lines = []
    for line in excerpt.splitlines():
        line = TIMESTAMP_RE.sub(" ", line)
        line = INLINE_WS_RE.sub(" ", line).strip()
        lines.append(line)
    return "\n".join(lines)


def process_file(path, log_rows):
    rel = path.relative_to(SRC)
    out_dir = DST / rel.parent / sanitize(path.name)

    try:
        raw = extract_text(path)
    except Exception as e:
        log_rows.append([str(rel), "", "", f"extraction_failed: {e}"])
        return

    body, header_stripped = strip_header(raw)
    excerpts = [strip_timestamps(strip_leading_header(e)) for e in split_excerpts(body)]
    excerpts = [e for e in excerpts if len(e.split()) >= MIN_EXCERPT_WORDS]

    flags = []
    if not header_stripped:
        flags.append("header_not_detected")
    has_markers = bool(find_marker_lines(body.splitlines()))
    if not has_markers:
        flags.append("no_markers_found")

    out_dir.mkdir(parents=True, exist_ok=True)
    for idx, excerpt in enumerate(excerpts, start=1):
        out_path = out_dir / f"{idx:03d}.txt"
        out_path.write_text(excerpt + "\n", encoding="utf-8")

    log_rows.append([str(rel), "yes" if header_stripped else "no", len(excerpts), ";".join(flags)])


def iter_source_files(base):
    for path in sorted(base.rglob("*")):
        if path.is_dir():
            continue
        if path.name.startswith("~$"):
            continue
        if path.suffix.lower() not in (".doc", ".docx"):
            continue
        yield path


def main():
    global SRC, DST
    ap = argparse.ArgumentParser(description="the peimot excerpts from .doc/.docx, one .txt per excerpt")
    ap.add_argument("--src", type=Path, default=SRC, help="the curators' documents, by day")
    ap.add_argument("--dst", type=Path, default=DST, help="the excerpts: <day>/<document>/NNN.txt")
    ap.add_argument("paths", nargs="*", type=Path, help="only these files or folders under --src")
    args = ap.parse_args()
    SRC, DST = args.src.resolve(), args.dst
    if args.paths:
        targets = []
        for p in args.paths:
            p = p.resolve()
            if p.is_dir():
                targets.extend(iter_source_files(p))
            else:
                targets.append(p)
    else:
        targets = list(iter_source_files(SRC))

    log_rows = []
    for path in targets:
        process_file(path, log_rows)

    DST.mkdir(parents=True, exist_ok=True)
    log_path = DST / "_processing_log.csv"
    write_header = not log_path.exists() or not args.paths
    with open(log_path, "w" if write_header else "a", newline="", encoding="utf-8") as f:
        writer = csv.writer(f)
        if write_header:
            writer.writerow(["source_path", "header_stripped", "excerpt_count", "flags"])
        writer.writerows(log_rows)

    print(f"Processed {len(targets)} files -> {DST}")
    print(f"Log: {log_path}")


if __name__ == "__main__":
    main()
