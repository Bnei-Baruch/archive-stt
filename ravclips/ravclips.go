// Package ravclips: the Rav's recorded clips in a lesson he is not in live (TASK-rav-clips in ai-trns).
//
// His voice in such a lesson is a recording -- a clip of an earlier lesson, often edited (pieces of several places,
// some of a few seconds). Where he speaks (the run's diarization, the Rav's paragraphs: regions) is known; which
// lesson it is from is looked for by the words heard there: a minute's window every half minute, its phrases in
// the archive's search index (Elastic) and its text among the archive's chunks (Qdrant). A lesson that is the
// answer in two windows in a row is a candidate; its sound decides (audiomatch.Shared): around the region a minute
// each side, the window moved on a minute while a piece reaches its edge (a clip may start before the Rav speaks).
// Pieces of one lesson that follow each other are one clip; a clip found in two lessons is the earliest one's.
//
// Measured on 14 lessons of 2025-2026 (2026-12-09): 90% of the Rav's time found and confirmed by sound; the
// marks of aCCpgNKK by ear within 1-7 s. Not found: a source with no transcript or not indexed yet.
package ravclips

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"sort"
	"strings"
	"time"

	"github.com/Bnei-Baruch/archive-stt/audiomatch"
	"github.com/Bnei-Baruch/archive-stt/common"
	"github.com/Bnei-Baruch/archive-stt/kmedia"
	"github.com/Bnei-Baruch/archive-stt/markup"
	"github.com/Bnei-Baruch/archive-stt/models"
)

// Language: the clips are looked for in Hebrew (the Rav's lessons)
const Language = "he"

const (
	// the Rav's paragraphs this close are one region; a shorter region is not looked for
	RegionGapS = 20.0
	MinRegionS = 30.0
	// windows of a region's words
	WindowS        = 60.0
	StepS          = 30.0
	MinWindowWords = 10
	// MaxCandidates: lessons checked by sound per region, those in most windows first
	MaxCandidates = 4
	// AroundS: the sound around a region looked at, and how far it moves on while a piece reaches its edge
	// (EdgeS) -- at most MaxGrow times a side
	AroundS = 60.0
	EdgeS   = 15.0
	MaxGrow = 10
	// MinScore: a piece of the sound this good is the source's
	MinScore = 0.7
	// ClipGapS: pieces of one lesson this close are one clip
	ClipGapS = 10.0
	// MinUnsureS: what of a region is left without a source, longer than this, is reported
	MinUnsureS = 10.0
)

// Kmedia is what is needed of kmedia (kmedia.Client)
type Kmedia interface {
	FetchUnit(uid string) (*kmedia.Unit, error)
	AudioURL(fileID string) string
}

// Finder finds the clips; Elastic or Vectors may be nil (not asked)
type Finder struct {
	Elastic *Elastic
	Vectors *Vectors
	Kmedia  Kmedia
	Decode  func(context.Context, string) ([]float32, error)
}

// Regions are where the Rav speaks: his paragraphs, joined RegionGapS apart, MinRegionS long at least
func Regions(ps []models.DiarizeParagraph) [][2]float64 {
	var out [][2]float64
	for _, p := range ps {
		if markup.Role(p) != common.RoleRav {
			continue
		}
		if n := len(out); n > 0 && p.Start-out[n-1][1] <= RegionGapS {
			out[n-1][1] = math.Max(out[n-1][1], p.End)
		} else {
			out = append(out, [2]float64{p.Start, p.End})
		}
	}
	kept := out[:0]
	for _, r := range out {
		if r[1]-r[0] >= MinRegionS {
			kept = append(kept, r)
		}
	}
	return kept
}

type window struct {
	start float64
	words []string
}

func windows(r [2]float64, words []models.Word) []window {
	var out []window
	for t := r[0]; t < r[1]-20; t += StepS {
		var ws []string
		for _, w := range words {
			if w.Start >= t && w.Start < t+WindowS && w.Start < r[1] {
				ws = append(ws, w.Word)
			}
		}
		if len(ws) >= MinWindowWords {
			out = append(out, window{t, ws})
		}
	}
	return out
}

// candidates: the units that are a window's answer in two windows in a row, those in most windows first
func (f *Finder) candidates(ctx context.Context, wins []window, before string) ([]string, error) {
	answers := make([][]string, len(wins))
	var errs []string
	if f.Elastic != nil {
		for i, w := range wins {
			uid, _, err := f.Elastic.Top(ctx, w.words, before)
			if err != nil {
				errs = append(errs, err.Error())
				break
			}
			if uid != "" {
				answers[i] = append(answers[i], uid)
			}
		}
	}
	if f.Vectors != nil && len(wins) > 0 {
		texts := make([]string, len(wins))
		for i, w := range wins {
			texts[i] = strings.Join(w.words, " ")
		}
		vs, err := f.Vectors.Embed(texts)
		if err == nil {
			for i, v := range vs {
				uid, _, err2 := f.Vectors.Top(v, before)
				if err2 != nil {
					err = err2
					break
				}
				if uid != "" {
					answers[i] = append(answers[i], uid)
				}
			}
		}
		if err != nil {
			errs = append(errs, err.Error())
		}
	}
	nSearches := 0
	if f.Elastic != nil {
		nSearches++
	}
	if f.Vectors != nil {
		nSearches++
	}
	if len(errs) == nSearches && nSearches > 0 {
		return nil, fmt.Errorf("%s", strings.Join(errs, "; "))
	}
	for _, e := range errs {
		slog.Warn("ravclips: search", "err", e)
	}
	in := map[string][]int{}
	for i, a := range answers {
		seen := map[string]bool{}
		for _, uid := range a {
			if !seen[uid] {
				seen[uid] = true
				in[uid] = append(in[uid], i)
			}
		}
	}
	var out []string
	for uid, idx := range in {
		for k := 1; k < len(idx); k++ {
			if idx[k] == idx[k-1]+1 {
				out = append(out, uid)
				break
			}
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if len(in[out[i]]) != len(in[out[j]]) {
			return len(in[out[i]]) > len(in[out[j]])
		}
		return out[i] < out[j]
	})
	if len(out) > MaxCandidates {
		out = out[:MaxCandidates]
	}
	return out, nil
}

// grow: the source's pieces in the lesson around region r (seconds of the lesson), the window moved on while a
// piece reaches its edge
func grow(lesson []float32, r [2]float64, src []float32, sf *audiomatch.Features) []models.RavClipPiece {
	dur := float64(len(lesson)) / audiomatch.SR
	a, b := math.Max(0, r[0]-AroundS), math.Min(dur, r[1]+AroundS)
	var pieces []models.RavClipPiece
	for step := 0; step <= MaxGrow; step++ {
		m := audiomatch.Shared(lesson[int(a*audiomatch.SR):int(b*audiomatch.SR)], src, sf)
		pieces = pieces[:0]
		if m != nil {
			for _, p := range m.Pieces {
				if p.Score >= MinScore {
					pieces = append(pieces, models.RavClipPiece{Start: round1(a + p.ClipStart), End: round1(a + p.ClipEnd),
						SourceStart: round1(p.Start), SourceEnd: round1(p.End), Score: p.Score})
				}
			}
		}
		if len(pieces) == 0 {
			return nil
		}
		more := false
		if a > 0 && pieces[0].Start-a < EdgeS {
			a, more = math.Max(0, a-AroundS), true
		}
		if b < dur && b-pieces[len(pieces)-1].End < EdgeS {
			b, more = math.Min(dur, b+AroundS), true
		}
		if !more {
			break
		}
	}
	return append([]models.RavClipPiece(nil), pieces...)
}

func round1(x float64) float64 { return math.Round(x*10) / 10 }

// Find looks for the clips of the lesson (uid, filmed on date, its sound at audioURL) where its diarization says
// the Rav speaks. err: the lesson's sound or kmedia could not be read, or no search answered (worth another try)
func (f *Finder) Find(ctx context.Context, uid, date, audioURL string, ps []models.DiarizeParagraph,
	words []models.Word) (*models.RavClips, error) {
	t0 := time.Now()
	out := &models.RavClips{Regions: Regions(ps)}
	if len(out.Regions) == 0 {
		out.Done = true
		return out, nil
	}
	// the candidates of every region, then by candidate: its sound read once
	byUID := map[string][]int{}
	var order []string
	for i, r := range out.Regions {
		cs, err := f.candidates(ctx, windows(r, words), date)
		if err != nil {
			return nil, err
		}
		for _, c := range cs {
			if c == uid {
				continue
			}
			if _, ok := byUID[c]; !ok {
				order = append(order, c)
			}
			byUID[c] = append(byUID[c], i)
		}
	}
	lesson, err := f.Decode(ctx, audioURL)
	if err != nil {
		return nil, fmt.Errorf("the lesson's sound: %w", err)
	}
	var clips []models.RavClip
	for _, c := range order {
		unit, err := f.Kmedia.FetchUnit(c)
		if errors.Is(err, kmedia.ErrNotFound) || err == nil && unit == nil {
			continue
		}
		if err != nil {
			return nil, fmt.Errorf("kmedia %s: %w", c, err)
		}
		file := kmedia.MediaFile(unit, Language)
		if file == nil {
			continue
		}
		src, err := f.Decode(ctx, f.Kmedia.AudioURL(file.ID))
		if err != nil {
			slog.Warn("ravclips: a candidate's sound", "uid", uid, "candidate", c, "err", err)
			continue
		}
		sf := audiomatch.Feature(src)
		var pieces []models.RavClipPiece
		for _, i := range byUID[c] {
			pieces = append(pieces, grow(lesson, out.Regions[i], src, sf)...)
		}
		clips = append(clips, join(c, unit.FilmDate, pieces)...)
	}
	out.Clips = earliest(clips)
	out.Unsure = unsure(out.Regions, out.Clips)
	out.Done = true
	out.Took = math.Round(time.Since(t0).Seconds())
	return out, nil
}

// join: one source's pieces (of several regions: the same found twice) -> its clips
func join(source, date string, pieces []models.RavClipPiece) []models.RavClip {
	sort.Slice(pieces, func(i, j int) bool { return pieces[i].Start < pieces[j].Start })
	var uniq []models.RavClipPiece
	for _, p := range pieces {
		if n := len(uniq); n > 0 && p.Start < uniq[n-1].End-1 { // found again from the next region
			if p.End-p.Start > uniq[n-1].End-uniq[n-1].Start {
				uniq[n-1] = p
			}
			continue
		}
		uniq = append(uniq, p)
	}
	var out []models.RavClip
	for _, p := range uniq {
		if n := len(out); n > 0 && p.Start-out[n-1].End <= ClipGapS {
			c := &out[n-1]
			c.End = math.Max(c.End, p.End)
			c.Pieces = append(c.Pieces, p)
			continue
		}
		out = append(out, models.RavClip{Start: p.Start, End: p.End, Source: source, SourceDate: date,
			Pieces: []models.RavClipPiece{p}})
	}
	for i := range out {
		var s, l float64
		for _, p := range out[i].Pieces {
			s += p.Score * (p.End - p.Start)
			l += p.End - p.Start
		}
		out[i].Score = math.Round(s/l*1000) / 1000
	}
	return out
}

// earliest: of clips that overlap by more than half the shorter, the one of the earliest lesson (the same clip
// played again in a later lesson); the others' sources are its Also
func earliest(clips []models.RavClip) []models.RavClip {
	sort.SliceStable(clips, func(i, j int) bool {
		if clips[i].SourceDate != clips[j].SourceDate {
			return clips[i].SourceDate < clips[j].SourceDate
		}
		return clips[i].Score > clips[j].Score
	})
	var kept []models.RavClip
	for _, c := range clips {
		dup := false
		for k := range kept {
			o := math.Min(c.End, kept[k].End) - math.Max(c.Start, kept[k].Start)
			if o > 0.5*math.Min(c.End-c.Start, kept[k].End-kept[k].Start) {
				if c.Source != kept[k].Source {
					kept[k].Also = append(kept[k].Also, c.Source)
				}
				dup = true
				break
			}
		}
		if !dup {
			kept = append(kept, c)
		}
	}
	sort.Slice(kept, func(i, j int) bool { return kept[i].Start < kept[j].Start })
	return kept
}

// unsure: what of the regions no clip covers, MinUnsureS long at least
func unsure(regions [][2]float64, clips []models.RavClip) [][2]float64 {
	var out [][2]float64
	for _, r := range regions {
		left := [][2]float64{r}
		for _, c := range clips {
			var next [][2]float64
			for _, s := range left {
				if c.End <= s[0] || c.Start >= s[1] {
					next = append(next, s)
					continue
				}
				if c.Start > s[0] {
					next = append(next, [2]float64{s[0], c.Start})
				}
				if c.End < s[1] {
					next = append(next, [2]float64{c.End, s[1]})
				}
			}
			left = next
		}
		for _, s := range left {
			if s[1]-s[0] >= MinUnsureS {
				out = append(out, [2]float64{round1(s[0]), round1(s[1])})
			}
		}
	}
	return out
}
