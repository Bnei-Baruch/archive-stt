"""Drawings probe v2, coarse to fine.

1. Boards: pictures in name order; the next one is the same board when, brought onto it by a homography
   (SuperPoint+LightGlue), it holds the previous one's strokes (containment >= --contain).
2. Coarse: a frame every --step s, matched against each board's last stage (it holds all the earlier strokes).
3. Fine: the edges of every showing found by bisection to 1 s; inside a showing, the stage by strokes at the
   coarse frames and its changes bisected.
Frames are read straight from the video by time (ffmpeg -ss), cached.

usage: probe2.py <lesson dir> [--step 10]
"""
import argparse, glob, json, os, subprocess, time

import cv2
import numpy as np
import torch
from lightglue import LightGlue, SuperPoint

ap = argparse.ArgumentParser()
ap.add_argument("lesson")
ap.add_argument("--step", type=float, default=10)
ap.add_argument("--side", type=int, default=640)
ap.add_argument("--thr", type=int, default=25, help="inliers: the board is in the frame")
ap.add_argument("--min-rec", type=float, default=0.0, help="strokes of a stage seen in the frame: the board is there")
ap.add_argument("--contain", type=float, default=0.85)
ap.add_argument("--gap", type=float, default=300, help="s: a board shown again after this (another between) -> new")
ap.add_argument("--tail", type=float, default=30)
ap.add_argument("--debug", type=float, nargs=2, help="print what look() sees between these times (s)")
ap.add_argument("--min-show", type=float, default=3, help="s: shorter showings dropped (transitions)")
args = ap.parse_args()
L, dev = args.lesson, "cuda"
T0 = time.time()
video = os.path.join(L, "video.mp4")
dur = float(subprocess.run(["ffprobe", "-v", "error", "-show_entries", "format=duration", "-of", "csv=p=0", video],
                           capture_output=True, text=True).stdout)
pics, _seen = [], set()
for p in sorted((p for p in glob.glob(os.path.join(L, "pics", "*", "*")) if p.lower().endswith((".jpg", ".jpeg", ".png"))
                 and "_orig_" not in os.path.basename(p)), key=os.path.basename):
    if os.path.basename(p) not in _seen:  # the same picture in a zip and as a file of its own
        _seen.add(os.path.basename(p))
        pics.append(p)
names = [("scan_" if "_scan_" in os.path.basename(p) else "") + os.path.basename(p).rsplit("_", 1)[-1].rsplit(".", 1)[0]
         for p in pics]
sp = SuperPoint(max_num_keypoints=2048).eval().to(dev)
lg = LightGlue(features="superpoint").eval().to(dev)
stats = {"frames": 0, "pairs": 0}


def fit(im):
    h, w = im.shape[:2]
    s = args.side / max(h, w)
    return cv2.resize(im, (round(w * s), round(h * s)), interpolation=cv2.INTER_AREA if s < 1 else cv2.INTER_CUBIC)


@torch.no_grad()
def feats(im):
    return sp.extract(torch.from_numpy(cv2.cvtColor(im, cv2.COLOR_BGR2GRAY)).float()[None, None].to(dev) / 255)


@torch.no_grad()
def homography(fa, fb):
    """a -> b, inliers"""
    stats["pairs"] += 1
    m = lg({"image0": fa, "image1": fb})["matches"][0].cpu().numpy()
    if len(m) < 8:
        return None, 0
    ka = fa["keypoints"][0].cpu().numpy()[m[:, 0]]
    kb = fb["keypoints"][0].cpu().numpy()[m[:, 1]]
    h, mask = cv2.findHomography(ka, kb, cv2.USAC_MAGSAC, 4.0)
    return (h, int(mask.sum())) if h is not None else (None, 0)


def ink(im):
    g = cv2.cvtColor(im, cv2.COLOR_BGR2GRAY)
    bg = cv2.medianBlur(g, 21).astype(np.int16)
    s = cv2.cvtColor(im, cv2.COLOR_BGR2HSV)[..., 1]
    return ((bg - g.astype(np.int16)) > 40) | ((s > 90) & (g < 230))


KERN = np.ones((5, 5), np.uint8)


def dil(m):
    return cv2.dilate(m.astype(np.uint8), KERN) > 0


def warp(m, h, shape):
    return cv2.warpPerspective(m.astype(np.uint8), h, (shape[1], shape[0]), flags=cv2.INTER_NEAREST) > 0


# pictures
pim = [fit(cv2.imread(p)) for p in pics]
pink = [ink(im) for im in pim]


def on_ink(f, m):
    """only the keypoints on strokes: the canvas (grid, paper texture) matches any board"""
    m = cv2.dilate(m.astype(np.uint8), np.ones((7, 7), np.uint8)) > 0
    kp = f["keypoints"][0].round().long().cpu().numpy()
    kp[:, 0] = kp[:, 0].clip(0, m.shape[1] - 1)
    kp[:, 1] = kp[:, 1].clip(0, m.shape[0] - 1)
    keep = torch.from_numpy(m[kp[:, 1], kp[:, 0]]).to(dev)
    return {k: (v[:, keep] if torch.is_tensor(v) and v.dim() >= 2 and v.shape[1] == keep.shape[0] else v)
            for k, v in f.items()}


pf_all = [feats(im) for im in pim]
pf = [on_ink(f, m) for f, m in zip(pf_all, pink)]
print("keypoints on strokes:", [int(f["keypoints"].shape[1]) for f in pf])
# inliers needed: --thr, less for a sparse picture (an early stage: a line and a word)
need = [max(20, min(args.thr, round(0.25 * int(f["keypoints"].shape[1])))) for f in pf]

# 1. boards
boards = [[0]] if pics else []
for j in range(1, len(pics)):
    h, n = homography(pf[j - 1], pf[j])
    c = 0.0
    if h is not None:
        w = warp(pink[j - 1], h, pim[j].shape)
        c = (w & dil(pink[j])).sum() / max(1, w.sum())
    if c >= args.contain:
        boards[-1].append(j)
    else:
        boards.append([j])
    print(f"  {names[j-1]}->{names[j]}: inl {n}, contain {c:.2f}")
print("boards:", [[names[j] for j in b] for b in boards], flush=True)

# the first stage -> the last stage of each board (a homography found on the first stage maps the last one too)
last_from_first = []
for b in boards:
    h = np.eye(3)
    if len(b) > 1:
        h1, _ = homography(pf[b[-1]], pf[b[0]])  # last -> first
        h = h1 if h1 is not None else h
    last_from_first.append(h)

# frames by time
cache = {}


def frame(t):
    t = round(t)
    if t not in cache:
        out = subprocess.run(["ffmpeg", "-loglevel", "error", "-ss", str(t), "-i", video, "-frames:v", "1", "-f", "image2pipe",
                              "-vcodec", "png", "-"], capture_output=True).stdout
        im = cv2.imdecode(np.frombuffer(out, np.uint8), cv2.IMREAD_COLOR)
        stats["frames"] += 1
        cache[t] = None if im is None else (fit(im), None)
    return cache[t]


def look(t):
    """-> (board or -1, inliers, homography of the board's last stage). A board is in the frame when its homography
    has >= --thr inliers AND a stage's strokes are there (recall >= --min-rec): the canvas (a grid, white) alone matches
    any board. Of several, the best strokes."""
    fr = frame(t)
    if fr is None:
        return -1, 0, None
    im, f = fr
    if f is None:
        f = feats(im)
        cache[round(t)] = (im, f)
    best, bf1 = (-1, 0, None), -1.0
    for k, b in enumerate(boards):
        hk, nk = None, 0
        for j in {b[0], b[-1]}:  # the last stage holds every stroke; the first one matches the early frames
            h, n = homography(pf[j], f)
            if n >= need[j] and n > nk:
                hk, nk = (h if j == b[-1] else h @ last_from_first[k]), n
        if args.debug and args.debug[0] <= t <= args.debug[1]:
            print(f"    look {t:.0f}s board {k}: inl {nk} (need {[need[j] for j in {b[0], b[-1]}]})"
                  + (f", rec {stage_in(im, k, hk)}" if hk is not None else ""))
        if hk is None:
            continue
        _, _, rec = stage_in(im, k, hk)
        if rec >= args.min_rec and rec > bf1:
            best, bf1 = (k, nk, hk), rec
    return best


def stage(t, k, h):
    return stage_in(frame(t)[0], k, h)


def stage_in(im, k, h):
    fink = ink(im)
    best, bj, brec = -1, -1, 0.0
    for j in boards[k]:
        area = warp(np.ones(pink[j].shape, bool), h, im.shape)
        w = warp(pink[j], h, im.shape)
        f_in = fink & area
        rec = (w & dil(f_in)).sum() / max(1, w.sum())
        pre = (f_in & dil(w)).sum() / max(1, f_in.sum())
        f1 = 2 * rec * pre / max(1e-9, rec + pre)
        if f1 > best:
            best, bj = f1, j
        brec = max(brec, rec)
    return bj, best, brec


# 2. coarse
grid = list(np.arange(0, dur, args.step))
seen = {}
for t in grid:
    seen[round(t)] = look(t)
print(f"coarse: {len(grid)} frames, {sum(1 for v in seen.values() if v[0] >= 0)} with a board, "
      f"{time.time()-T0:.0f}s", flush=True)


# 3. fine: edges by bisection
def key(t):
    t = round(t)
    if t not in seen:
        seen[t] = look(t)
    return seen[t][0]


ts = [round(t) for t in grid]
for a, b in zip(ts, ts[1:]):
    ka, kb = key(a), key(b)
    if ka == kb:
        continue
    # find the change between a and b (one change assumed inside a step)
    lo, hi = a, b
    while hi - lo > 1:
        mid = (lo + hi) // 2
        if key(mid) == ka:
            lo = mid
        else:
            hi = mid

# stages: at every looked-at time with a board, then bisect changes of the stage within the same board
st = {}
for t in sorted(seen):
    k, n, h = seen[t]
    if k >= 0:
        st[t] = (k, *stage(t, k, h)[:2])
tt = sorted(st)
for a, b in zip(tt, tt[1:]):
    if st[a][0] != st[b][0] or st[a][1] == st[b][1] or b - a <= 1:
        continue
    lo, hi = a, b
    while hi - lo > 1:
        mid = (lo + hi) // 2
        k, n, h = seen.get(mid) or look(mid)
        seen[mid] = (k, n, h)
        if k != st[a][0]:
            break  # board gone in between: keep the change where it is
        st[mid] = (k, *stage(mid, k, h)[:2])
        if st[mid][1] == st[a][1]:
            lo = mid
        else:
            hi = mid

# timeline: per second, the last looked-at state holds until the next one
tt = sorted(seen)
segs = []  # [board, stage, start, end]
for i, t in enumerate(tt):
    k = seen[t][0]
    nxt = tt[i + 1] if i + 1 < len(tt) else dur
    if k < 0:
        continue
    j = st[t][1]
    if segs and segs[-1][0] == k and segs[-1][1] == j and segs[-1][3] >= t:
        segs[-1][3] = nxt
    else:
        segs.append([k, j, t, nxt])
# showings: consecutive segments of a board without a gap
shows = []
for k, j, a, b in segs:
    if shows and shows[-1]["board"] == k and a <= shows[-1]["end"]:
        shows[-1]["end"] = b
        shows[-1]["stages"].append((names[j], a, b))
    else:
        shows.append({"board": k, "start": a, "end": b, "stages": [(names[j], a, b)]})
shows = [s for s in shows if s["end"] - s["start"] >= args.min_show]
# annotations: a board's showings joined unless a gap > --gap with another board between
ann = []
for s in shows:
    prev = next((x for x in reversed(ann) if x["board"] == s["board"]), None)
    # the same board again: joined unless another board came between and the gap is long
    if prev is not None and (prev is ann[-1] or s["start"] - prev["end"] <= args.gap):
        prev["end"] = s["end"]
        prev["shows"].append((s["start"], s["end"]))
        prev["stages"] += s["stages"]
    else:
        ann.append({"board": s["board"], "start": s["start"], "end": s["end"], "shows": [(s["start"], s["end"])],
                    "stages": list(s["stages"])})
def monotone(stages):
    """the board only grows: the non-decreasing chain of stages with the longest time; the rest join the stage before"""
    idx = [names.index(n) for n, _, _ in stages]
    dur_ = [b - a for _, a, b in stages]
    best, prev = dur_[:], [-1] * len(stages)
    for i in range(len(stages)):
        for q in range(i):
            if idx[q] <= idx[i] and best[q] + dur_[i] > best[i]:
                best[i], prev[i] = best[q] + dur_[i], q
    i = int(np.argmax(best))
    keep = set()
    while i >= 0:
        keep.add(i)
        i = prev[i]
    out = []
    for i, (n, a, b) in enumerate(stages):
        if i in keep or not out:
            n = n if i in keep else stages[min(keep)][0]
            if out and out[-1][0] == n:
                out[-1] = (n, out[-1][1], b)
            else:
                out.append((n, a, b))
        else:
            out[-1] = (out[-1][0], out[-1][1], b)
    return out


for a in ann:
    a["stages"] = monotone(a["stages"])
found = {st_[0] for a in ann for st_ in a["stages"]}
for a in ann:
    a["end"] = min(dur, a["end"] + args.tail)
    a["image"] = a["stages"][-1][0]
    print(f"board {a['board']} [{names[boards[a['board']][0]]}..{names[boards[a['board']][-1]]}] "
          f"{a['start']:.0f}-{a['end']:.0f}s, {len(a['shows'])} shows, image {a['image']}, "
          f"stages {[(n, int(x), int(y)) for n, x, y in a['stages']]}")
print(f"not found: {[n for n in names if n not in found]}")
print(f"frames read {stats['frames']}, pairs {stats['pairs']}, {time.time()-T0:.0f}s, "
      f"GPU peak {torch.cuda.max_memory_allocated()/2**30:.2f} GiB")
json.dump({"boards": [[names[j] for j in b] for b in boards], "annotations": ann},
          open(os.path.join(L, "probe2.json"), "w"), indent=1, default=float)
