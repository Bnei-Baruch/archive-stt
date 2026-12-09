// Package recorded: where a lesson plays a recording of an earlier lesson (TASK-rav-clips in ai-trns).
//
// A lesson named "(מוקלט מתאריך 2.11.2023)" plays a large piece of a lesson of that day (up to an hour and more) as
// is, with hosts speaking before, after or between. The lesson parts of that day are the candidates; each is looked
// at quickly (audiomatch.Probe), the ones that share sound are matched in full (audiomatch.Shared): every one that
// does is a source (a lesson may play two parts of that day). The spans of the lesson they cover go to the ai-trns
// speakers job (recorded=): the voices outside them are the hosts.
//
// 69tFaC6L (2026-12-09): 0:00-25:09 is 7ACGV64y (2.11.2023) from 0:00.8, the rest two hosts.
package recorded

import (
	"context"
	"fmt"
	"math"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"github.com/Bnei-Baruch/archive-stt/audiomatch"
	"github.com/Bnei-Baruch/archive-stt/kmedia"
	"github.com/Bnei-Baruch/archive-stt/models"
)

// Language of the names the mark is in
const Language = "he"

// MergeGapS: pieces of the source this close in the lesson are one span
const MergeGapS = 2.0

var markRe = regexp.MustCompile(`מוקלט\s+מתאריך\s*(\d{1,2})[./](\d{1,2})[./](\d{4}|\d{2})`)

// Date is the date in the mark ("2006-01-02"), false if the name has none
func Date(name string) (string, bool) {
	m := markRe.FindStringSubmatch(name)
	if m == nil {
		return "", false
	}
	day, _ := strconv.Atoi(m[1])
	month, _ := strconv.Atoi(m[2])
	year, _ := strconv.Atoi(m[3])
	if year < 100 {
		year += 2000
	}
	if day < 1 || day > 31 || month < 1 || month > 12 {
		return "", false
	}
	return fmt.Sprintf("%04d-%02d-%02d", year, month, day), true
}

// Kmedia is what is needed of kmedia (kmedia.Client)
type Kmedia interface {
	LessonParts(date, language string) ([]kmedia.Unit, error)
	AudioURL(fileID string) string
}

// Find matches the lesson (uid, its sound at audioURL, in language) with the lesson parts of date: the spans of the
// lesson that one of them covers. No source found: Spans empty and Error says why; err: kmedia or the sound could
// not be read (worth another try)
func Find(ctx context.Context, k Kmedia, decode func(context.Context, string) ([]float32, error),
	uid, language, audioURL, date string) (*models.Recorded, error) {
	out := &models.Recorded{Date: date}
	parts, err := k.LessonParts(date, Language)
	if err != nil {
		return nil, err
	}
	var candidates []kmedia.Unit
	for _, u := range parts {
		if u.ID == uid {
			continue
		}
		if audio, _ := kmedia.LessonFiles(&u, language); audio != nil {
			candidates = append(candidates, u)
		}
	}
	if len(candidates) == 0 {
		out.Error = fmt.Sprintf("no lesson part with %s audio on %s", language, date)
		return out, nil
	}
	lesson, err := decode(ctx, audioURL)
	if err != nil {
		return nil, err
	}
	lf := audiomatch.Feature(lesson)
	type found struct {
		uid    string
		pieces []audiomatch.Piece
		length float64
	}
	var sources []found
	for _, u := range candidates {
		audio, _ := kmedia.LessonFiles(&u, language)
		pcm, err := decode(ctx, k.AudioURL(audio.ID))
		if err != nil {
			return nil, err
		}
		sf := audiomatch.Feature(pcm)
		if !audiomatch.Probe(lf, sf) {
			continue
		}
		m := audiomatch.Shared(lesson, pcm, sf)
		if m == nil || len(m.Pieces) == 0 {
			continue
		}
		f := found{uid: u.ID, pieces: m.Pieces}
		for _, p := range m.Pieces {
			f.length += p.ClipEnd - p.ClipStart
		}
		sources = append(sources, f)
	}
	if len(sources) == 0 {
		out.Error = fmt.Sprintf("none of the %d lesson parts of %s shares sound with it", len(candidates), date)
		return out, nil
	}
	sort.SliceStable(sources, func(i, j int) bool { return sources[i].length > sources[j].length })
	var pieces []audiomatch.Piece
	var ids []string
	var score, length float64
	for _, f := range sources {
		ids = append(ids, f.uid)
		pieces = append(pieces, f.pieces...)
		for _, p := range f.pieces {
			score += p.Score * (p.ClipEnd - p.ClipStart)
			length += p.ClipEnd - p.ClipStart
		}
	}
	out.Source, out.Score = strings.Join(ids, ","), math.Round(score/length*1000)/1000
	sort.Slice(pieces, func(i, j int) bool { return pieces[i].ClipStart < pieces[j].ClipStart })
	for _, p := range pieces {
		if n := len(out.Spans); n > 0 && p.ClipStart-out.Spans[n-1][1] <= MergeGapS {
			out.Spans[n-1][1] = math.Max(out.Spans[n-1][1], p.ClipEnd)
		} else {
			out.Spans = append(out.Spans, [2]float64{p.ClipStart, p.ClipEnd})
		}
	}
	return out, nil
}
