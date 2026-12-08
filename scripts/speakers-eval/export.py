"""On ai-tools: the lessons whose current segmentation is built on a marked transcript -> /tmp/spk (lessons.json with
the run's diarization, words/<run>.json). Then: scp -r ai-tools:/tmp/spk <dir>, and the transcripts:
  python3 -c "import json;[print(l['transcript']) for l in json.load(open('<dir>/lessons.json'))]" | sort -u |
    xargs -P 8 -I{} curl -sf -o <dir>/html/{}.html https://kabbalahmedia.info/assets/api/doc2html/{}
Run: cd /var/lib/archive-stt && python3 export.py (read-only)."""
import json
import os
import shutil
import sqlite3

c = sqlite3.connect("file:archive-stt.db?mode=ro", uri=True)
rows = c.execute("""select s.cu_uid, s.words_run_id, s.file_uid, json_extract(s.data, '$.transcript.file_uid'), r.data,
                           d.data, r.words_source
                    from segmentation s join run r on r.id = s.words_run_id join diarization d on d.run_id = r.id
                    where s.rev = (select max(rev) from segmentation where cu_uid = s.cu_uid)
                      and json_extract(s.data, '$.source') = 'transcript'""").fetchall()
os.makedirs("/tmp/spk/words", exist_ok=True)
out = []
for uid, run, file_uid, transcript, run_data, diarization, words_source in rows:
    shutil.copy(f"words/{file_uid}/{run}.json", f"/tmp/spk/words/{run}.json")
    out.append({"uid": uid, "run": run, "file": file_uid, "transcript": transcript,
                "duration": json.loads(run_data).get("media", {}).get("duration_s", 0),
                "words_source": words_source, "diarization": json.loads(diarization)})
json.dump(out, open("/tmp/spk/lessons.json", "w"))
print(len(out), "lessons")
