// Package audiomatch: where a clip's sound is in the sound of the lesson it was cut from (16 kHz mono, Decode).
//
// A clip is edited: pieces of the lesson one after another, pauses and digressions cut out between them, sometimes
// a title at its start or end (measured on 25 kmedia clips: half are not one piece; a 211 s clip -- 6 pieces). So it
// is found piece by piece:
//
//  1. Band energies: log energies of Bands frequency bands every 10 ms. They survive re-encoding (mp3 -> aac), a
//     loudness change and a small resampling; the waveform's phase does not.
//  2. Windows: the clip cut into WindowS windows, each found where its band energies correlate best with the
//     lesson's (Pearson over all bands and frames, every offset at once by FFT). The first windows are looked for in
//     the whole lesson until two agree (or one is sure): the anchor; the rest only within NearS of it.
//  3. Pieces: neighbouring windows found at the same offset (within SameS) are one piece. Where one piece ends and
//     the next begins is decided on SubS sub-windows compared at both offsets, then on FineSubS ones a frame apart;
//     the first and last runs of sub-windows that match bound the pieces at the clip's ends (titles are not the
//     lesson).
//  4. Fine: each piece's offset is refined on the waveform (its first FineS seconds, within FineSlackS), to the
//     sample when the piece is a plain cut; if the waveforms do not agree (below MinFineScore) the 10 ms one stays.
//
// Ported from ai-trns (ai_trns/locate/audiomatch.py, 2026-11-30), where it was measured: a 95 s cut re-encoded
// mp3 -> aac at -4 dB found to the millisecond (score 0.992; other lessons 0.23-0.29); 25 kmedia clips with one
// LESSON_PART source -- all found, 14 of 2-6 pieces.
package audiomatch

import (
	"math"
	"sync"

	"gonum.org/v1/gonum/dsp/fourier"
)

const (
	SR    = 16000
	Hop   = 160 // 10 ms
	FPS   = SR / Hop
	Win   = 512
	Bands = 24
	FMin  = 100.0
	FMax  = 6000.0

	FineS       = 20.0 // piece seconds compared by waveform
	FineSlackS  = 0.05 // around the coarse offset
	WindowS     = 10.0
	MinWindowS  = 3.0 // a last window shorter than this joins the one before
	SubS        = 1.0
	SubStepS    = 0.25
	EdgeRun     = 3    // sub-windows in a row that bound a piece
	FineSubS    = 0.3  // then the bound to the frame: sub-windows this long, a frame apart,
	FineAroundS = 0.75 // this far around the coarse one

	// MinScore: correlation of a window found (the same lesson ~0.99; other lessons 0.23-0.29, up to 0.47 for 15 s)
	MinScore     = 0.7
	SureScore    = 0.9 // one window this sure is the anchor
	MinSubScore  = 0.5 // a sub-window at a piece's offset: still the piece
	MinFineScore = 0.5
	MinCoverage  = 0.5 // share of the clip in pieces for a match
	MaxFull      = 6   // windows looked for in the whole lesson before giving up the anchor
	NearS        = 600.0
	SameS        = 0.3 // windows whose offsets differ less are one piece
	// SharedWindows: Shared's pieces are at least this many windows in a row at one offset, or one SureScore window:
	// a lesson's own speech scores up to 0.83 in a single window somewhere in another lesson of the same hall
	// (69tFaC6L's hosts against 7ACGV64y)
	SharedWindows = 2
	// ProbeEveryS: Probe looks for one window this often
	ProbeEveryS = 60.0

	// a piece Shared found is followed on, out of it, in windows this short (an edited recording: pieces of a few
	// seconds, too short for SharedWindows), each looked for this near the lesson's place of the one before it,
	// with at least this correlation; a window that misses is tried again half a window on, then it stops
	FollowS     = 5.0
	FollowNearS = 120.0
	FollowScore = 0.75
	// MinFollowedS: a piece found by following, shorter once its bounds are found, is left out (69tFaC6L: 3 s of
	// noise past the recording's end, at 0.86, just before the host speaks)
	MinFollowedS = 4.0
)

// Piece is a piece of the lesson in the clip: where in the clip, where in the lesson (seconds)
type Piece struct {
	ClipStart float64 `json:"clip_start_s"`
	ClipEnd   float64 `json:"clip_end_s"`
	Start     float64 `json:"start_s"`
	End       float64 `json:"end_s"`
	Score     float64 `json:"score"` // its windows' correlation
	Fine      bool    `json:"fine"`  // its offset refined on the waveform
}

// Match is where the clip is in the lesson
type Match struct {
	Start    float64 `json:"start_s"`  // the first piece's start in the lesson (not ordered: the earliest)
	End      float64 `json:"end_s"`    // the last piece's end (not ordered: the latest)
	Score    float64 `json:"score"`    // the pieces' correlation by their length; without pieces: the best window's
	Coverage float64 `json:"coverage"` // share of the clip in pieces
	Ordered  bool    `json:"ordered"`  // the pieces are in the lesson's order
	Pieces   []Piece `json:"pieces"`
}

// Found: pieces with Score >= MinScore covering at least MinCoverage of the clip
func (m *Match) Found() bool {
	return len(m.Pieces) > 0 && m.Score >= MinScore && m.Coverage >= MinCoverage
}

// Fine: every piece refined on the waveform
func (m *Match) Fine() bool {
	if len(m.Pieces) == 0 {
		return false
	}
	for _, p := range m.Pieces {
		if !p.Fine {
			return false
		}
	}
	return true
}

func round3(x float64) float64 {
	return math.Round(x*1000) / 1000
}

// Features are the log band energies of a sound: N frames of Bands, one frame per Hop samples
type Features struct {
	N int
	D []float64 // N x Bands, row major
}

func (f *Features) row(i int) []float64 {
	return f.D[i*Bands : (i+1)*Bands]
}

// slice is frames [a, b)
func (f *Features) slice(a, b int) *Features {
	return &Features{N: b - a, D: f.D[a*Bands : b*Bands]}
}

// bandEdges: the first FFT bin of each band and the end of the last; the bands as numpy.add.reduceat gives them
// (ai-trns): bin edges at a geometric series of frequencies, a band whose edges meet is its one bin, the last band
// runs to the last bin
func bandEdges() []int {
	bins := Win/2 + 1
	edges := make([]int, Bands+1)
	for i := 0; i <= Bands; i++ {
		hz := FMin * math.Pow(FMax/FMin, float64(i)/Bands)
		k := 0
		for k < bins && float64(k)*SR/Win < hz {
			k++
		}
		edges[i] = k
	}
	return edges
}

// Feature computes the sound's features (frames in parallel)
func Feature(pcm []float32) *Features {
	n := 0
	if len(pcm) >= Win {
		n = (len(pcm)-Win)/Hop + 1
	}
	out := &Features{N: n, D: make([]float64, n*Bands)}
	if n == 0 {
		return out
	}
	window := make([]float64, Win)
	for i := range window {
		window[i] = 0.5 - 0.5*math.Cos(2*math.Pi*float64(i)/float64(Win-1))
	}
	edges := bandEdges()
	bins := Win/2 + 1
	const workers = 8
	chunk := (n + workers - 1) / workers
	var wg sync.WaitGroup
	for w := 0; w < workers; w++ {
		lo, hi := w*chunk, min(n, (w+1)*chunk)
		if lo >= hi {
			break
		}
		wg.Add(1)
		go func(lo, hi int) {
			defer wg.Done()
			fft := fourier.NewFFT(Win)
			frame := make([]float64, Win)
			coeff := make([]complex128, bins)
			power := make([]float64, bins)
			for i := lo; i < hi; i++ {
				s := pcm[i*Hop : i*Hop+Win]
				for j := range frame {
					frame[j] = float64(s[j]) * window[j]
				}
				fft.Coefficients(coeff, frame)
				for j, c := range coeff {
					power[j] = real(c)*real(c) + imag(c)*imag(c)
				}
				row := out.D[i*Bands : (i+1)*Bands]
				for b := 0; b < Bands; b++ {
					e0, e1 := edges[b], edges[b+1]
					if b == Bands-1 {
						e1 = bins
					}
					sum := 0.0
					if e1 <= e0 {
						sum = power[e0]
					} else {
						for j := e0; j < e1; j++ {
							sum += power[j]
						}
					}
					row[b] = math.Log(sum + 1e-8)
				}
			}
		}(lo, hi)
	}
	wg.Wait()
	return out
}

func nextPow2(n int) int {
	p := 1
	for p < n {
		p <<= 1
	}
	return p
}

// correlate: Pearson correlation of short (all its bands and frames) with every same-length window of long
func correlate(long, short *Features) []float64 {
	n, m := long.N, short.N
	if m == 0 || n < m {
		return nil
	}
	count := float64(m * Bands)
	mean := 0.0
	for _, v := range short.D {
		mean += v
	}
	mean /= count
	normShort := 0.0
	for _, v := range short.D {
		normShort += (v - mean) * (v - mean)
	}
	normShort = math.Sqrt(normShort)

	// the numerator: the cross-correlation of each band, summed -- one inverse FFT of the summed spectra
	size := nextPow2(n + m)
	bins := size/2 + 1
	sum := make([]complex128, bins)
	var mu sync.Mutex
	var wg sync.WaitGroup
	sem := make(chan struct{}, 8)
	for b := 0; b < Bands; b++ {
		wg.Add(1)
		sem <- struct{}{}
		go func(b int) {
			defer func() { <-sem; wg.Done() }()
			fft := fourier.NewFFT(size)
			l := make([]float64, size)
			s := make([]float64, size)
			for i := 0; i < n; i++ {
				l[i] = long.D[i*Bands+b]
			}
			for i := 0; i < m; i++ {
				s[i] = short.D[i*Bands+b] - mean
			}
			lc := fft.Coefficients(nil, l)
			sc := fft.Coefficients(nil, s)
			for k := range lc {
				lc[k] *= complex(real(sc[k]), -imag(sc[k]))
			}
			mu.Lock()
			for k := range sum {
				sum[k] += lc[k]
			}
			mu.Unlock()
		}(b)
	}
	wg.Wait()
	num := fourier.NewFFT(size).Sequence(nil, sum)

	// the windows' variance from cumulative sums of the rows
	c1 := make([]float64, n+1)
	c2 := make([]float64, n+1)
	for i := 0; i < n; i++ {
		r, r2 := 0.0, 0.0
		for _, v := range long.row(i) {
			r += v
			r2 += v * v
		}
		c1[i+1], c2[i+1] = c1[i]+r, c2[i]+r2
	}
	out := make([]float64, n-m+1)
	for o := range out {
		s1, s2 := c1[o+m]-c1[o], c2[o+m]-c2[o]
		v := math.Max(s2-s1*s1/count, 1e-12)
		out[o] = num[o] / float64(size) / (math.Sqrt(v) * math.Max(normShort, 1e-12))
	}
	return out
}

func argmax(x []float64) int {
	best := 0
	for i, v := range x {
		if v > x[best] {
			best = i
		}
	}
	return best
}

// pearson of two equally long sequences
func pearson(a, b []float64) float64 {
	n := float64(len(a))
	ma, mb := 0.0, 0.0
	for i := range a {
		ma += a[i]
		mb += b[i]
	}
	ma, mb = ma/n, mb/n
	var ab, aa, bb float64
	for i := range a {
		x, y := a[i]-ma, b[i]-mb
		ab += x * y
		aa += x * x
		bb += y * y
	}
	d := math.Sqrt(aa * bb)
	if d <= 0 {
		return 0
	}
	return ab / d
}

// refine: the clip's first FineS seconds against the lesson's waveform within FineSlackS of sample start: the best
// start sample and its correlation
func refine(clip, lesson []float32, start int) (int, float64) {
	head := clip[:min(len(clip), int(FineS*SR))]
	slack := int(FineSlackS * SR)
	lo := max(0, start-slack)
	hi := min(len(lesson), start+slack+len(head))
	if hi-lo < len(head) || len(head) == 0 {
		return start, 0
	}
	seg := lesson[lo:hi]
	h := make([]float64, len(head))
	mean := 0.0
	for _, v := range head {
		mean += float64(v)
	}
	mean /= float64(len(head))
	for i, v := range head {
		h[i] = float64(v) - mean
	}
	size := nextPow2(len(seg) + len(head))
	fft := fourier.NewFFT(size)
	a := make([]float64, size)
	b := make([]float64, size)
	for i, v := range seg {
		a[i] = float64(v)
	}
	copy(b, h)
	ac := fft.Coefficients(nil, a)
	bc := fft.Coefficients(nil, b)
	for k := range ac {
		ac[k] *= complex(real(bc[k]), -imag(bc[k]))
	}
	xc := fft.Sequence(nil, ac)[:len(seg)-len(head)+1]
	best := argmax(xc)
	s := make([]float64, len(head))
	for i := range s {
		s[i] = float64(seg[best+i])
	}
	return lo + best, pearson(h, s)
}

type window struct{ a, b int }

// windows: the clip's windows in frames, WindowS each, a short last one joined to the one before
func windows(n int) []window {
	w, short := int(WindowS*FPS), int(MinWindowS*FPS)
	var out []window
	for s := 0; s < n; s += w {
		out = append(out, window{s, min(n, s+w)})
	}
	if k := len(out); k > 1 && out[k-1].b-out[k-1].a < short {
		out[k-2].b = out[k-1].b
		out = out[:k-1]
	}
	return out
}

// find: window cf[a:b] in rf[lo:hi] (hi < 0: to the end): its offset (lesson frame - clip frame) and correlation
func find(rf, cf *Features, a, b, lo, hi int) (int, float64) {
	if hi < 0 || hi > rf.N {
		hi = rf.N
	}
	lo = max(0, lo)
	if hi-lo < b-a {
		return 0, -1
	}
	scores := correlate(rf.slice(lo, hi), cf.slice(a, b))
	f := argmax(scores)
	return lo + f - a, scores[f]
}

// anchor: the offset of the clip's first windows in the whole lesson -- two agreeing (within NearS) or one sure;
// ok false (and the best window's correlation) if none
func anchor(rf, cf *Features, wins []window) (int, float64, bool) {
	var seen []int
	best := -1.0
	for i, w := range wins {
		if i == MaxFull {
			break
		}
		off, score := find(rf, cf, w.a, w.b, 0, -1)
		best = math.Max(best, score)
		if score < MinScore {
			continue
		}
		if score >= SureScore {
			return off, best, true
		}
		for _, o := range seen {
			if abs(o-off) <= int(NearS*FPS) {
				return o, best, true
			}
		}
		seen = append(seen, off)
	}
	return 0, best, false
}

func abs(x int) int {
	if x < 0 {
		return -x
	}
	return x
}

type scored struct {
	t int
	v float64
}

// scores: sub-windows of size frames, step apart, of cf[a:b] at offset off: (the frame at the sub-window's middle,
// correlation)
func scores(cf, rf *Features, a, b, off, size, step int) []scored {
	var out []scored
	for t := a; t < max(a+1, b-size+1); t += step {
		r0 := t + off
		if r0 < 0 || r0+size > rf.N || t+size > cf.N || t < 0 {
			out = append(out, scored{t + size/2, -1})
		} else {
			out = append(out, scored{t + size/2, pearson(cf.D[t*Bands:(t+size)*Bands], rf.D[r0*Bands:(r0+size)*Bands])})
		}
	}
	return out
}

// subs: SubS sub-windows of cf[a:b] at offset off, SubStepS apart: (their first frame, correlation)
func subs(cf, rf *Features, a, b, off int) []scored {
	size := int(SubS * FPS)
	out := scores(cf, rf, a, b, off, size, int(SubStepS*FPS))
	for i := range out {
		out[i].t -= size / 2
	}
	return out
}

func values(s []scored) []float64 {
	out := make([]float64, len(s))
	for i, x := range s {
		out[i] = x.v
	}
	return out
}

// split: k that best splits two score sequences: va's before it, vb's from it
func split(va, vb []float64) int {
	n := len(va)
	suffix := make([]float64, n+1)
	for i := n - 1; i >= 0; i-- {
		suffix[i] = suffix[i+1] + vb[i]
	}
	best, bestGain, prefix := 0, math.Inf(-1), 0.0
	for k := 0; k <= n; k++ {
		if g := prefix + suffix[k]; g > bestGain {
			best, bestGain = k, g
		}
		if k < n {
			prefix += va[k]
		}
	}
	return best
}

// fineBound: a bound to the frame, near a coarse one, between the piece at offA (before) and the one at offB
// (after); nil for either: no piece there (the clip's ends, a gap) -- a sub-window counts by how far it is above
// MinSubScore
func fineBound(cf, rf *Features, near int, offA, offB *int) int {
	size, around := int(FineSubS*FPS), int(FineAroundS*FPS)
	lo, hi := max(0, near-around-size/2), min(cf.N, near+around+size/2)
	if hi-lo < size+2 {
		return near
	}
	side := func(off *int) []float64 {
		if off == nil {
			return nil
		}
		return values(scores(cf, rf, lo, hi, *off, size, 1))
	}
	va, vb := side(offA), side(offB)
	fill := func(n int) []float64 {
		out := make([]float64, n)
		for i := range out {
			out[i] = MinSubScore
		}
		return out
	}
	if va == nil {
		va = fill(len(vb))
	}
	if vb == nil {
		vb = fill(len(va))
	}
	return min(hi, lo+size/2+split(va, vb))
}

// cut: where in cf[a:b] the piece at offA gives way to the one at offB
func cut(cf, rf *Features, a, b, offA, offB int) int {
	sa, sb := subs(cf, rf, a, b, offA), subs(cf, rf, a, b, offB)
	if len(sa) == 0 {
		return b
	}
	k := split(values(sa), values(sb))
	coarse := b
	if k < len(sa) {
		coarse = sa[k].t
	}
	return fineBound(cf, rf, coarse, &offA, &offB)
}

// edge: within cf[a:b], the first (first) / last frame where the piece at off matches: from / up to EdgeRun SubS
// sub-windows in a row that match (one may by chance: music, a title), then to the frame; a or b when the run
// reaches it; def if none
func edge(cf, rf *Features, a, b, off int, first bool, def int) int {
	s := subs(cf, rf, a, b, off)
	run := min(EdgeRun, len(s))
	if run == 0 {
		return def
	}
	var starts []int
	for i := 0; i+run <= len(s); i++ {
		ok := true
		for _, x := range s[i : i+run] {
			if x.v < MinSubScore {
				ok = false
				break
			}
		}
		if ok {
			starts = append(starts, i)
		}
	}
	if len(starts) == 0 {
		return def
	}
	if first {
		if starts[0] == 0 {
			return a
		}
		return fineBound(cf, rf, s[starts[0]].t, nil, &off)
	}
	last := starts[len(starts)-1]
	if last+run == len(s) {
		return b
	}
	o := off
	return fineBound(cf, rf, s[last+run-1].t+int(SubS*FPS), &o, nil)
}

type group struct {
	a, b, off int
	scores    [][2]float64 // (correlation, frames)
	followed  bool         // found by follow
}

// Locate is where the clip's pieces are in the lesson; nil if the clip is too short or longer than the lesson.
// lessonFeatures: Feature(lesson), when the same lesson is searched for many clips (nil: computed here).
func Locate(clip, lesson []float32, lessonFeatures *Features) *Match {
	if len(clip) < Win || len(clip) > len(lesson) {
		return nil
	}
	cf := Feature(clip)
	rf := lessonFeatures
	if rf == nil {
		rf = Feature(lesson)
	}
	if cf.N > rf.N {
		return nil
	}
	wins := windows(cf.N)
	anc, best, ok := anchor(rf, cf, wins)
	none := &Match{Score: round3(best), Ordered: true, Pieces: []Piece{}}
	if !ok {
		return none
	}
	// every window near the anchor; pieces: neighbouring good windows at the same offset
	near := int(NearS * FPS)
	var groups []*group
	for _, w := range wins {
		off, score := find(rf, cf, w.a, w.b, w.a+anc-near, w.b+anc+near)
		if score < MinScore {
			continue
		}
		frames := float64(w.b - w.a)
		if k := len(groups); k > 0 && abs(off-groups[k-1].off) <= int(SameS*FPS) {
			g := groups[k-1]
			g.b = w.b
			g.scores = append(g.scores, [2]float64{score, frames})
		} else {
			groups = append(groups, &group{a: w.a, b: w.b, off: off, scores: [][2]float64{{score, frames}}})
		}
	}
	if m := assemble(cf, rf, clip, lesson, groups); m != nil {
		return m
	}
	return none
}

// Shared is every piece of the lesson's sound in the clip, wherever in either: each window of the clip looked for in
// the whole lesson (first at the offset of the piece before it), no anchor, the clip may be the longer one. For a
// lesson that plays a recording of an earlier one (archive-stt recorded): the recording may start after minutes of
// the hosts and be any share of the lesson. nil if either is too short; Found is not asked of it.
func Shared(clip, lesson []float32, lessonFeatures *Features) *Match {
	if len(clip) < Win || len(lesson) < Win {
		return nil
	}
	cf := Feature(clip)
	rf := lessonFeatures
	if rf == nil {
		rf = Feature(lesson)
	}
	var groups []*group
	same := int(SameS * FPS)
	for _, w := range windows(cf.N) {
		off, score := 0, -1.0
		if k := len(groups); k > 0 {
			off, score = find(rf, cf, w.a, w.b, w.a+groups[k-1].off-same, w.b+groups[k-1].off+same)
		}
		if score < MinScore {
			off, score = find(rf, cf, w.a, w.b, 0, -1)
		}
		if score < MinScore {
			continue
		}
		frames := float64(w.b - w.a)
		if k := len(groups); k > 0 && groups[k-1].b == w.a && abs(off-groups[k-1].off) <= same {
			g := groups[k-1]
			g.b = w.b
			g.scores = append(g.scores, [2]float64{score, frames})
		} else {
			groups = append(groups, &group{a: w.a, b: w.b, off: off, scores: [][2]float64{{score, frames}}})
		}
	}
	kept := groups[:0]
	for _, g := range groups {
		if len(g.scores) >= SharedWindows || g.scores[0][0] >= SureScore {
			kept = append(kept, g)
		}
	}
	kept = follow(cf, rf, kept)
	if m := assemble(cf, rf, clip, lesson, kept); m != nil {
		return m
	}
	return &Match{Ordered: true, Pieces: []Piece{}}
}

// follow: each group followed on out of it, back to the one before and on to the one after (or the clip's ends), in
// FollowS windows near its lesson place; the windows found are groups of their own (or join theirs at one offset)
func follow(cf, rf *Features, groups []*group) []*group {
	fw, near, same := int(FollowS*FPS), int(FollowNearS*FPS), int(SameS*FPS)
	// step: from t towards lim (dir +1 / -1), at offset off: the groups found, nearest to the start first
	step := func(t, lim, off, dir int) []*group {
		var out []*group
		missed := false
		for {
			a, b := t, t+fw
			if dir < 0 {
				a, b = t-fw, t
			}
			a, b = max(a, min(lim, t)), min(b, max(lim, t))
			if b-a < fw/2 {
				return out
			}
			o, score := find(rf, cf, a, b, a+off-near, b+off+near)
			if score < FollowScore {
				if missed {
					return out
				}
				missed = true
				t += dir * fw / 2
				continue
			}
			missed = false
			frames := float64(b - a)
			if k := len(out); k > 0 && abs(o-out[k-1].off) <= same {
				g := out[k-1]
				g.a, g.b = min(g.a, a), max(g.b, b)
				g.scores = append(g.scores, [2]float64{score, frames})
			} else {
				out = append(out, &group{a: a, b: b, off: o, scores: [][2]float64{{score, frames}}, followed: true})
			}
			off = o
			if dir > 0 {
				t = b
			} else {
				t = a
			}
		}
	}
	var out []*group
	for i, g := range groups {
		lo := 0
		if k := len(out); k > 0 {
			lo = out[k-1].b
		}
		back := step(g.a, lo, g.off, -1)
		for j := len(back) - 1; j >= 0; j-- {
			out = append(out, back[j])
		}
		out = append(out, g)
		hi := cf.N
		if i+1 < len(groups) {
			hi = groups[i+1].a
		}
		out = append(out, step(g.b, hi, g.off, 1)...)
	}
	// neighbours at one offset are one group
	merged := out[:0]
	for _, g := range out {
		if k := len(merged); k > 0 && merged[k-1].b >= g.a-fw/2 && abs(merged[k-1].off-g.off) <= same {
			h := merged[k-1]
			h.b = max(h.b, g.b)
			h.scores = append(h.scores, g.scores...)
			h.followed = h.followed && g.followed
			continue
		}
		merged = append(merged, g)
	}
	return merged
}

// Probe: does the clip share a piece with the lesson at all -- a window every ProbeEveryS looked for in the whole
// lesson, two found at one offset (SameS) or one SureScore. A few seconds where Shared would take a minute on a
// lesson that shares nothing: for choosing among several candidate lessons first.
func Probe(clip, lesson *Features) bool {
	every, w, same := int(ProbeEveryS*FPS), int(WindowS*FPS), int(SameS*FPS)
	var offs []int
	for a := 0; a+w <= clip.N; a += every {
		off, score := find(lesson, clip, a, a+w, 0, -1)
		if score < MinScore {
			continue
		}
		if score >= SureScore {
			return true
		}
		for _, o := range offs {
			if abs(o-off) <= same {
				return true
			}
		}
		offs = append(offs, off)
	}
	return false
}

// assemble: groups of windows (one offset each, in the clip's order) -> the match: bounds between them and at the
// clip's ends to the frame, offsets to the sample; nil if no piece is left
func assemble(cf, rf *Features, clip, lesson []float32, groups []*group) *Match {
	if len(groups) == 0 {
		return nil
	}
	// where one ends and the next begins: neighbouring windows -- split between them; a gap of windows found
	// nowhere near (something not of the lesson put in) -- each piece's own edge, the gap left out
	w, n := int(WindowS*FPS), cf.N
	for i := 0; i+1 < len(groups); i++ {
		g, h := groups[i], groups[i+1]
		if g.b == h.a {
			c := cut(cf, rf, max(g.a, g.b-w), min(h.b, h.a+w), g.off, h.off)
			g.b, h.a = c, c
		} else { // each looked for a window around its own edge: a long gap matches anywhere by chance in SubS pieces
			g.b = edge(cf, rf, max(g.a, g.b-w), min(h.a, g.b+w), g.off, false, g.b)
			h.a = edge(cf, rf, max(g.b, h.a-w), min(h.b, h.a+w), h.off, true, h.a)
		}
	}
	// the clip's ends: a title or music is not the lesson
	first, last := groups[0], groups[len(groups)-1]
	first.a = edge(cf, rf, max(0, first.a-w), min(first.b, first.a+w), first.off, true, first.a)
	last.b = edge(cf, rf, max(last.a, last.b-w), min(n, last.b+w), last.off, false, last.b)

	var pieces []Piece
	var lengths []float64
	for _, g := range groups {
		if g.b-g.a < int(SubS*FPS) || g.followed && g.b-g.a < int(MinFollowedS*FPS) {
			continue
		}
		start := (g.a + g.off) * Hop
		end := g.b * Hop
		// the features end a few samples before the clip (a frame needs Win samples): a piece to their end ends
		// with the clip
		if g.b >= cf.N {
			end = len(clip)
		}
		sample, wave := refine(clip[g.a*Hop:end], lesson, max(0, start))
		fine := wave >= MinFineScore
		if fine {
			start = sample
		}
		length := end - g.a*Hop
		var s, f float64
		for _, x := range g.scores {
			s += x[0] * x[1]
			f += x[1]
		}
		pieces = append(pieces, Piece{
			ClipStart: round3(float64(g.a*Hop) / SR), ClipEnd: round3(float64(g.a*Hop+length) / SR),
			Start: round3(float64(start) / SR), End: round3(float64(start+length) / SR),
			Score: round3(s / f), Fine: fine,
		})
		lengths = append(lengths, float64(length)/SR)
	}
	if len(pieces) == 0 {
		return nil
	}
	m := &Match{Ordered: true, Pieces: pieces, Start: pieces[0].Start, End: pieces[len(pieces)-1].End}
	for i := 1; i < len(pieces); i++ {
		if pieces[i-1].Start >= pieces[i].Start {
			m.Ordered = false
		}
	}
	if !m.Ordered {
		for _, p := range pieces {
			m.Start, m.End = math.Min(m.Start, p.Start), math.Max(m.End, p.End)
		}
	}
	var s, total float64
	for i, p := range pieces {
		s += p.Score * lengths[i]
		total += lengths[i]
	}
	m.Score = round3(s / total)
	m.Coverage = round3(total / (float64(len(clip)) / SR))
	return m
}
