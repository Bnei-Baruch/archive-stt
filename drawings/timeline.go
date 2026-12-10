package drawings

import (
	"context"
	"fmt"
	"math"

	"github.com/Bnei-Baruch/archive-stt/audiomatch"
	"github.com/Bnei-Baruch/archive-stt/clips"
)

// MinTimelineCoverage: the video's sound found in the annotation file's for at least this share -- else its time
// cannot be carried over (failed: scale)
const MinTimelineCoverage = 0.8

// Timeline carries the video's time over to the annotation file's when their lengths differ: by the pieces of the
// video's sound found in the file's (audiomatch.Shared), in order. Seen on the scale failures of the first pass: a
// stored length that is wrong (one piece, offset ~0), a title at the video's start (one piece, offset -32 s), parts
// cut out of the file (pieces, offsets in steps), a drift (pieces, the offset growing ~2.4 s per 1000 s).
type Timeline struct {
	Pieces  []audiomatch.Piece
	FileDur float64 // the file's length as decoded
}

// At is the file's time of the video's t: inside a piece by its offset; between two pieces from the end of one to
// the start of the next in the file (a part cut out of the file: its start); before the first and after the last
// by their offsets; within the file
func (tl *Timeline) At(t float64) float64 {
	ps := tl.Pieces
	var out float64
	switch {
	case len(ps) == 0:
		out = t
	case t <= ps[0].ClipStart:
		out = t + ps[0].Start - ps[0].ClipStart
	case t >= ps[len(ps)-1].ClipEnd:
		p := ps[len(ps)-1]
		out = t + p.End - p.ClipEnd
	default:
		for i, p := range ps {
			if t <= p.ClipEnd {
				if t >= p.ClipStart {
					out = t + p.Start - p.ClipStart
					break
				}
				q := ps[i-1] // t between q and p
				gap, fileGap := p.ClipStart-q.ClipEnd, math.Max(0, p.Start-q.End)
				out = q.End
				if gap > 0 {
					out += (t - q.ClipEnd) / gap * fileGap
				}
				break
			}
		}
	}
	return math.Round(math.Max(0, math.Min(tl.FileDur, out))*1000) / 1000
}

// Offsets: the first and the last piece's (file - video), for the log
func (tl *Timeline) Offsets() (float64, float64) {
	a, b := tl.Pieces[0], tl.Pieces[len(tl.Pieces)-1]
	return a.Start - a.ClipStart, b.End - b.ClipEnd
}

// timeline: nil when the video's time is the file's (the same file, or lengths within MaxScaleDiffS); else by the
// sound -- a reason (ReasonScale...) when it cannot be carried over, an error when the sound cannot be read
func (r *Runner) timeline(ctx context.Context, video string, u Unit, file clips.File, videoDur float64) (*Timeline, string,
	error) {
	if file.UID == u.Video {
		return nil, "", nil
	}
	fileDur := file.DurationS
	if !file.Marked {
		var err error
		if fileDur, err = probeDuration(ctx, r.Kmedia.AudioURL(file.UID)); err != nil {
			fileDur = 0 // unknown (ffprobe: "N/A"): by the sound
		}
	}
	if fileDur > 0 && math.Abs(fileDur-videoDur) <= MaxScaleDiffS {
		return nil, "", nil
	}
	why := fmt.Sprintf("%s: video %.1fs, file %s %.1fs", ReasonScale, videoDur, file.UID, fileDur)
	if r.Decode == nil {
		return nil, why, nil
	}
	vs, err := r.Decode(ctx, video)
	if err != nil {
		return nil, "", fmt.Errorf("the video's sound: %w", err)
	}
	fs, err := r.Decode(ctx, r.Kmedia.AudioURL(file.UID))
	if err != nil {
		return nil, "", fmt.Errorf("the sound of %s: %w", file.UID, err)
	}
	fileDur = float64(len(fs)) / audiomatch.SR
	m := audiomatch.Shared(vs, fs, nil)
	if m == nil || len(m.Pieces) == 0 || !m.Ordered || m.Coverage < MinTimelineCoverage ||
		m.Score < audiomatch.MinScore {
		cov, score, ordered := 0.0, 0.0, false
		if m != nil {
			cov, score, ordered = m.Coverage, m.Score, m.Ordered
		}
		return nil, fmt.Sprintf("%s (decoded %.1fs); by the sound: coverage %.2f, score %.2f, ordered %v", why,
			fileDur, cov, score, ordered), nil
	}
	return &Timeline{Pieces: m.Pieces, FileDur: fileDur}, "", nil
}

// Apply carries find.py's times over to the file's
func (tl *Timeline) Apply(res *Result) {
	res.Duration = tl.FileDur
	for i := range res.Annotations {
		b := &res.Annotations[i]
		b.Start, b.End = tl.At(b.Start), tl.At(b.End)
		for j := range b.Shows {
			b.Shows[j].Start, b.Shows[j].End = tl.At(b.Shows[j].Start), tl.At(b.Shows[j].End)
		}
		for j := range b.Stages {
			b.Stages[j].Start, b.Stages[j].End = tl.At(b.Stages[j].Start), tl.At(b.Stages[j].End)
		}
	}
}
