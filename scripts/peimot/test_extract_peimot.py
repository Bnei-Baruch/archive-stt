from pathlib import Path

import extract_peimot as ep


def test_strip_header_removes_anchor_lines():
    text = "בכחול\nמוקלט מה-01.01.2020\n\nreal content line 1\nreal content line 2"
    body, stripped = ep.strip_header(text)
    assert stripped is True
    assert body == "real content line 1\nreal content line 2"


def test_strip_header_date_anchor():
    text = "01.01.2020\nsome content"
    body, stripped = ep.strip_header(text)
    assert stripped is True
    assert body == "some content"


def test_strip_header_no_anchor_leaves_text_unchanged():
    text = "just some content\nno header here"
    body, stripped = ep.strip_header(text)
    assert stripped is False
    assert body == text


def test_strip_header_leading_blank_lines_alone_count_as_stripped():
    # current behavior: strip_header advances past leading blank lines even
    # when no HEADER_ANCHORS pattern ever matches, so `stripped` goes True
    text = "\ncontent without any anchor"
    body, stripped = ep.strip_header(text)
    assert body == "content without any anchor"
    assert stripped is True


def test_split_excerpts_numbered_markers():
    body = "1. first excerpt\nmore of first\n2. second excerpt\nmore of second"
    excerpts = ep.split_excerpts(body)
    assert excerpts == [
        "1. first excerpt\nmore of first",
        "2. second excerpt\nmore of second",
    ]


def test_split_excerpts_bullet_markers():
    body = "• first\ntext\n• second\ntext2"
    excerpts = ep.split_excerpts(body)
    assert len(excerpts) == 2
    assert excerpts[0] == "• first\ntext"
    assert excerpts[1] == "• second\ntext2"


def test_split_excerpts_no_markers_yields_single_chunk():
    body = "just plain text\nno markers at all"
    assert ep.split_excerpts(body) == [body]


def test_split_excerpts_strips_blank_lines_per_chunk():
    body = "1. first\n\n\n2. second\n\n"
    assert ep.split_excerpts(body) == ["1. first", "2. second"]


def test_split_excerpts_preamble_before_first_marker_stays_in_first_chunk():
    body = "preamble text\n1. first excerpt"
    assert ep.split_excerpts(body) == ["preamble text\n1. first excerpt"]


def test_split_excerpts_recovers_number_missing_punctuation():
    # reproduces peimot/01.01.2016: excerpt 16 has no "." after the number,
    # so the strict regex alone would merge it into excerpt 15
    body = (
        "1. first excerpt\n"
        "2. second excerpt\n"
        "3. third excerpt\n"
        "4. fourth excerpt\n"
        "5. fifth excerpt\n"
        "6 sixth excerpt without punctuation\n"
        "7. seventh excerpt"
    )
    excerpts = ep.split_excerpts(body)
    assert len(excerpts) == 7
    assert excerpts[5] == "6 sixth excerpt without punctuation"
    assert excerpts[6] == "7. seventh excerpt"


def test_split_excerpts_does_not_recover_below_minimum_numbered_markers():
    # only 2 strict numbered markers - below MIN_NUMBERED_MARKERS_FOR_RECOVERY,
    # too weak a signal to guess this file is sequentially numbered at all
    body = "1. first\n2. second\n3 third without punctuation"
    excerpts = ep.split_excerpts(body)
    assert len(excerpts) == 2
    assert excerpts[1] == "2. second\n3 third without punctuation"


def test_split_excerpts_ignores_number_that_is_not_the_expected_next_one():
    # an unpunctuated number that doesn't match the expected next value is
    # just body text (e.g. a citation number), not a recovered marker
    body = "1. first\n2. second\n3. third\n99 not the next number, stays attached"
    excerpts = ep.split_excerpts(body)
    assert len(excerpts) == 3
    assert excerpts[2] == "3. third\n99 not the next number, stays attached"


def test_sanitize_is_identity():
    assert ep.sanitize("some name.doc") == "some name.doc"


def test_strip_timestamps_removes_trailing_and_inline_digit_run():
    text = "15. מ 0512 כאן\nעד ואהבת לרעך כמוך 0515"
    assert ep.strip_timestamps(text) == "15. מ כאן\nעד ואהבת לרעך כמוך"


def test_strip_timestamps_keeps_short_leading_excerpt_number():
    # the excerpt's own numbering (1-3 digits) must survive - only 4-6 digit
    # runs are timecodes
    text = "16 מ 051530 בחיבור"
    assert ep.strip_timestamps(text) == "16 מ בחיבור"


def test_strip_timestamps_removes_name_plus_long_timecode():
    text = "10. משה קולטון 042445 הכל נעשה בראש"
    assert ep.strip_timestamps(text) == "10. משה קולטון הכל נעשה בראש"


def test_strip_timestamps_removes_colon_separated_time():
    text = "הערה: עד כאן, דקה 16:20 הפתיחה של רב"
    assert ep.strip_timestamps(text) == "הערה: עד כאן, דקה הפתיחה של רב"


def test_strip_timestamps_removes_hms_colon_separated_time():
    text = "החל מ 03:02:30 ממשיך"
    assert ep.strip_timestamps(text) == "החל מ ממשיך"


def test_iter_source_files_filters_by_suffix_and_skips_temp_files(tmp_path):
    sub = tmp_path / "sub"
    sub.mkdir()
    (sub / "real.doc").write_text("x")
    (sub / "real2.DOCX").write_text("x")
    (sub / "ignored.txt").write_text("x")
    (sub / "~$lockfile.doc").write_text("x")

    found = sorted(p.name for p in ep.iter_source_files(tmp_path))
    assert found == ["real.doc", "real2.DOCX"]


def _patch_dirs(monkeypatch, tmp_path):
    src_dir = tmp_path / "peimot"
    dst_dir = tmp_path / "peimot_txt"
    src_dir.mkdir()
    monkeypatch.setattr(ep, "SRC", src_dir)
    monkeypatch.setattr(ep, "DST", dst_dir)
    return src_dir, dst_dir


def test_process_file_writes_excerpts_and_logs_success(tmp_path, monkeypatch):
    src_dir, dst_dir = _patch_dirs(monkeypatch, tmp_path)

    doc_path = src_dir / "01.01.2020" / "example.doc"
    doc_path.parent.mkdir(parents=True)
    doc_path.write_bytes(b"")  # content is irrelevant, extract_text is mocked below

    raw_text = (
        "בכחול\nמוקלט מה-01.01.2020\n\n"
        "1. first excerpt has enough words\ntext\n"
        "2. second excerpt also has enough words\ntext2"
    )
    monkeypatch.setattr(ep, "extract_text", lambda path: raw_text)

    log_rows = []
    ep.process_file(doc_path, log_rows)

    out_dir = dst_dir / "01.01.2020" / "example.doc"
    assert (out_dir / "001.txt").read_text(encoding="utf-8") == "1. first excerpt has enough words\ntext\n"
    assert (out_dir / "002.txt").read_text(encoding="utf-8") == "2. second excerpt also has enough words\ntext2\n"

    assert len(log_rows) == 1
    rel, header_stripped, excerpt_count, flags = log_rows[0]
    assert rel == str(Path("01.01.2020") / "example.doc")
    assert header_stripped == "yes"
    assert excerpt_count == 2
    assert flags == ""


def test_process_file_recovers_unpunctuated_number(tmp_path, monkeypatch):
    src_dir, dst_dir = _patch_dirs(monkeypatch, tmp_path)
    doc_path = src_dir / "gap.doc"

    raw_text = (
        "1. first excerpt has words\n2. second excerpt has words\n"
        "3. third excerpt has words\n4. fourth excerpt has words\n"
        "5. fifth excerpt has words\n6 sixth excerpt has words too\n"
        "7. seventh excerpt has words"
    )
    monkeypatch.setattr(ep, "extract_text", lambda path: raw_text)

    log_rows = []
    ep.process_file(doc_path, log_rows)

    out_dir = dst_dir / "gap.doc"
    assert (out_dir / "006.txt").read_text(encoding="utf-8") == "6 sixth excerpt has words too\n"
    assert (out_dir / "007.txt").read_text(encoding="utf-8") == "7. seventh excerpt has words\n"
    _, _, excerpt_count, _ = log_rows[0]
    assert excerpt_count == 7


def test_process_file_strips_timestamps_from_written_excerpts(tmp_path, monkeypatch):
    src_dir, dst_dir = _patch_dirs(monkeypatch, tmp_path)
    doc_path = src_dir / "with_timestamps.doc"

    raw_text = (
        "1. מ 0512 כאן\nעד ואהבת לרעך כמוך 0515\n"
        "2. מ 16:20 עוד קטע נוסף כאן בהמשך"
    )
    monkeypatch.setattr(ep, "extract_text", lambda path: raw_text)

    log_rows = []
    ep.process_file(doc_path, log_rows)

    out_dir = dst_dir / "with_timestamps.doc"
    assert (out_dir / "001.txt").read_text(encoding="utf-8") == "כאן\nעד ואהבת לרעך כמוך\n"  # number, attribution, timecode dropped
    assert (out_dir / "002.txt").read_text(encoding="utf-8") == "עוד קטע נוסף כאן בהמשך\n"


def test_process_file_flags_missing_header(tmp_path, monkeypatch):
    src_dir, dst_dir = _patch_dirs(monkeypatch, tmp_path)
    doc_path = src_dir / "no_header.doc"
    monkeypatch.setattr(ep, "extract_text", lambda path: "1. only excerpt with enough words\ntext")

    log_rows = []
    ep.process_file(doc_path, log_rows)

    _, header_stripped, excerpt_count, flags = log_rows[0]
    assert header_stripped == "no"
    assert excerpt_count == 1
    assert flags == "header_not_detected"


def test_process_file_flags_no_markers(tmp_path, monkeypatch):
    src_dir, dst_dir = _patch_dirs(monkeypatch, tmp_path)
    doc_path = src_dir / "no_markers.doc"
    monkeypatch.setattr(ep, "extract_text", lambda path: "בכחול\njust plain text, no markers")

    log_rows = []
    ep.process_file(doc_path, log_rows)

    _, header_stripped, excerpt_count, flags = log_rows[0]
    assert header_stripped == "yes"
    assert excerpt_count == 1
    assert flags == "no_markers_found"


def test_process_file_flags_both_missing_header_and_no_markers(tmp_path, monkeypatch):
    src_dir, dst_dir = _patch_dirs(monkeypatch, tmp_path)
    doc_path = src_dir / "neither.doc"
    monkeypatch.setattr(ep, "extract_text", lambda path: "plain text, nothing special")

    log_rows = []
    ep.process_file(doc_path, log_rows)

    _, header_stripped, excerpt_count, flags = log_rows[0]
    assert header_stripped == "no"
    assert flags == "header_not_detected;no_markers_found"


def test_process_file_skips_excerpts_shorter_than_min_words(tmp_path, monkeypatch):
    src_dir, dst_dir = _patch_dirs(monkeypatch, tmp_path)
    doc_path = src_dir / "short.doc"

    raw_text = (
        "1. too short\n"
        "2. this excerpt has plenty of words to keep\n"
        "3. also short"
    )
    monkeypatch.setattr(ep, "extract_text", lambda path: raw_text)

    log_rows = []
    ep.process_file(doc_path, log_rows)

    out_dir = dst_dir / "short.doc"
    written = sorted(p.name for p in out_dir.glob("*.txt"))
    assert written == ["001.txt"]
    assert (
        (out_dir / "001.txt").read_text(encoding="utf-8")
        == "2. this excerpt has plenty of words to keep\n"
    )
    _, _, excerpt_count, _ = log_rows[0]
    assert excerpt_count == 1


def test_process_file_removes_stub_excerpt_with_only_name_and_timestamp(tmp_path, monkeypatch):
    # "N. מ <name> <timestamp>" with no real content after it is a common
    # curator stub (peimot/01.01.2016 has real examples of this prefix shape,
    # just usually followed by actual text) - strip_timestamps + the min-word
    # filter together remove the empty ones without needing a dedicated rule
    src_dir, dst_dir = _patch_dirs(monkeypatch, tmp_path)
    doc_path = src_dir / "stub.doc"

    raw_text = (
        "12. מ עוזי 043445\n"
        "13. מ עוזי 043500 רואים, זה תלמיד נכון, הוא שואל מורה על החיים"
    )
    monkeypatch.setattr(ep, "extract_text", lambda path: raw_text)

    log_rows = []
    ep.process_file(doc_path, log_rows)

    out_dir = dst_dir / "stub.doc"
    written = sorted(p.name for p in out_dir.glob("*.txt"))
    assert written == ["001.txt"]  # stub "12." was dropped, "13." survives renumbered
    content = (out_dir / "001.txt").read_text(encoding="utf-8")
    assert content.startswith("רואים")  # "13. מ עוזי <timecode>" dropped
    assert "043500" not in content


def test_process_file_keeps_excerpt_when_only_first_line_looks_like_a_stub(tmp_path, monkeypatch):
    # the word-count filter must look at the WHOLE excerpt, not just its first
    # line - a "N. מ <name> <timestamp>" header followed by real content on a
    # later line must survive even though line 1 alone would look empty
    src_dir, dst_dir = _patch_dirs(monkeypatch, tmp_path)
    doc_path = src_dir / "multiline.doc"

    raw_text = "1. מ עוזי 043445\nרואים, זה תלמיד נכון, הוא שואל מורה על החיים"
    monkeypatch.setattr(ep, "extract_text", lambda path: raw_text)

    log_rows = []
    ep.process_file(doc_path, log_rows)

    out_dir = dst_dir / "multiline.doc"
    written = sorted(p.name for p in out_dir.glob("*.txt"))
    assert written == ["001.txt"]
    content = (out_dir / "001.txt").read_text(encoding="utf-8")
    assert content == "רואים, זה תלמיד נכון, הוא שואל מורה על החיים\n"


def test_process_file_extraction_failure_logs_error_and_writes_nothing(tmp_path, monkeypatch):
    src_dir, dst_dir = _patch_dirs(monkeypatch, tmp_path)
    doc_path = src_dir / "broken.doc"

    def boom(path):
        raise RuntimeError("textutil failed")

    monkeypatch.setattr(ep, "extract_text", boom)

    log_rows = []
    ep.process_file(doc_path, log_rows)

    assert len(log_rows) == 1
    rel, header_stripped, excerpt_count, flags = log_rows[0]
    assert rel == "broken.doc"
    assert header_stripped == ""
    assert excerpt_count == ""
    assert flags == "extraction_failed: textutil failed"
    assert not dst_dir.exists()
