#!/usr/bin/env python3
"""Backfill: runs made before archive-stt kept the STT model get data.stt_model from their ai-trns words job.

The words job's ?format=json answer names the model: whisper_trainer@<sha>, or ai-trns's local model when the STT
service was down. Pending runs are left to the service (it sets the model itself). A job ai-trns no longer has (it
keeps the recent ones only) or one with no result is counted and left without a model.

Run on ai-tools: ARCHIVE_STT_AI_TRNS_KEY=... python3 stt-models.py /var/lib/archive-stt/<db> http://127.0.0.1:8766
"""
import json
import os
import sqlite3
import sys
import urllib.error
import urllib.request
from collections import Counter


def model(base, key, job):
    req = urllib.request.Request(f"{base}/jobs/{job}/result?format=json&fix_rtl=false", headers={"X-API-Key": key})
    try:
        with urllib.request.urlopen(req, timeout=120) as r:
            return json.load(r).get("model") or None
    except urllib.error.HTTPError as e:
        if e.code in (404, 409):  # no such job any more; a job with no result (failed)
            return None
        raise


def main():
    db, base = sys.argv[1], sys.argv[2].rstrip("/")
    key = os.environ.get("ARCHIVE_STT_AI_TRNS_KEY", "")
    con = sqlite3.connect(db, timeout=60)
    rows = con.execute("SELECT id, json_extract(jobs, '$.words') FROM run WHERE status != 'pending' "
                       "AND words_source = 'stt' AND json_extract(jobs, '$.words') IS NOT NULL "
                       "AND json_extract(data, '$.stt_model') IS NULL").fetchall()
    print(f"{len(rows)} runs without a model", flush=True)
    seen = Counter()
    for i, (run, job) in enumerate(rows, 1):
        m = model(base, key, job)
        seen[m or "(no job)"] += 1
        if m:
            con.execute("UPDATE run SET data = json_set(data, '$.stt_model', ?) WHERE id = ?", (m, run))
            con.commit()
        if i % 500 == 0:
            print(f"{i}/{len(rows)} {dict(seen)}", flush=True)
    print("done:", dict(seen))


if __name__ == "__main__":
    main()
