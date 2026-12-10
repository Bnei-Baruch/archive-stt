package audiomatch

import (
	"context"
	"math"
	"math/rand"
	"os/exec"
	"path/filepath"
	"testing"
)

// speechLike: noise shaped by a syllable-rate envelope and changing colour -- band energies that vary like speech
func speechLike(seconds float64, seed int64) []float32 {
	rng := rand.New(rand.NewSource(seed))
	n := int(seconds * SR)
	noise := make([]float64, n)
	for i := range noise {
		noise[i] = rng.NormFloat64()
	}
	out := make([]float64, n)
	block := SR / 8
	for s := 0; s < n; s += block {
		k := 2 + rng.Intn(38)
		gain := 0.05 + 0.95*rng.Float64()
		e := min(n, s+block)
		for i := s; i < e; i++ { // a moving average of k: lower k, brighter
			sum := 0.0
			for j := i - k/2; j < i-k/2+k; j++ {
				if j >= s && j < e {
					sum += noise[j]
				}
			}
			out[i] = sum / float64(k) * gain
		}
	}
	peak := 0.0
	for _, v := range out {
		peak = math.Max(peak, math.Abs(v))
	}
	pcm := make([]float32, n)
	for i, v := range out {
		pcm[i] = float32(v / peak * 0.5)
	}
	return pcm
}

func concat(parts ...[]float32) []float32 {
	var out []float32
	for _, p := range parts {
		out = append(out, p...)
	}
	return out
}

func seconds(pcm []float32, a, b float64) []float32 {
	return pcm[int(a*SR):int(b*SR)]
}

// A plain cut, quieter and with a little noise: found to the sample, one piece
func TestSoundIsFoundToTheSample(t *testing.T) {
	lesson := speechLike(120, 1)
	start := 47*SR + 123
	rng := rand.New(rand.NewSource(2))
	clip := make([]float32, 50*SR)
	for i := range clip {
		clip[i] = lesson[start+i]*0.6 + float32(rng.NormFloat64()*0.003)
	}
	m := Locate(clip, lesson, nil)
	if !m.Found() || !m.Fine() || !m.Ordered || m.Score < 0.8 || m.Coverage != 1 || len(m.Pieces) != 1 {
		t.Fatalf("%+v", m)
	}
	if m.Start != round3(float64(start)/SR) || m.End != round3(float64(start+50*SR)/SR) {
		t.Fatalf("%v-%v, want %v", m.Start, m.End, float64(start)/SR)
	}
}

// Three pieces of the lesson, what is between them cut out; a title before them and an end title after them
func TestAnEditedClipIsFoundPieceByPiece(t *testing.T) {
	lesson := speechLike(600, 5)
	cuts := [][2]float64{{100, 125}, {131.5, 160}, {200, 222}}
	clip := concat(speechLike(6, 6), seconds(lesson, 100, 125), seconds(lesson, 131.5, 160),
		seconds(lesson, 200, 222), speechLike(12, 7))
	m := Locate(clip, lesson, nil)
	if !m.Found() || !m.Ordered || !m.Fine() || len(m.Pieces) != 3 {
		t.Fatalf("%+v", m)
	}
	for i, p := range m.Pieces {
		if math.Abs(p.Start-cuts[i][0]) > 0.15 || math.Abs(p.End-cuts[i][1]) > 0.15 {
			t.Fatalf("piece %d %+v, want %v", i, p, cuts[i])
		}
	}
	if math.Abs(m.Pieces[0].ClipStart-6) > 0.15 || math.Abs(m.Pieces[2].ClipEnd-81.5) > 0.15 {
		t.Fatalf("the titles are not the lesson: %+v", m.Pieces)
	}
	if math.Abs(m.Start-100) > 0.15 || math.Abs(m.End-222) > 0.15 || m.Coverage < 0.78 || m.Coverage > 0.83 {
		t.Fatalf("%+v", m)
	}
}

func TestOtherSoundIsNotAMatch(t *testing.T) {
	m := Locate(speechLike(30, 3), speechLike(120, 4), nil)
	if m.Found() || m.Score >= MinScore || len(m.Pieces) != 0 {
		t.Fatalf("%+v", m)
	}
	if Locate(speechLike(30, 3), speechLike(10, 4), nil) != nil { // longer than the lesson
		t.Fatal("a clip longer than the lesson")
	}
}

// The same lesson's features serve many clips
func TestLessonFeaturesReused(t *testing.T) {
	lesson := speechLike(200, 8)
	rf := Feature(lesson)
	for _, at := range []float64{10, 90, 150} {
		m := Locate(seconds(lesson, at, at+25), lesson, rf)
		if !m.Found() || m.Start != at {
			t.Fatalf("%v: %+v", at, m)
		}
	}
}

func TestWindows(t *testing.T) {
	w := windows(2350) // 23.5 s: 10, 10, 3.5
	if len(w) != 3 || w[2] != (window{2000, 2350}) {
		t.Fatal(w)
	}
	w = windows(2250) // a last 2.5 s joins the one before
	if len(w) != 2 || w[1] != (window{1000, 2250}) {
		t.Fatal(w)
	}
	if w = windows(250); len(w) != 1 || w[0] != (window{0, 250}) {
		t.Fatal(w)
	}
}

// The FFT bins of the bands as ai-trns took them (numpy searchsorted / add.reduceat)
func TestBandEdges(t *testing.T) {
	e := bandEdges()
	if len(e) != Bands+1 || e[0] != 4 || e[1] != 4 || e[Bands] != 192 {
		t.Fatal(e)
	}
}

// ffmpeg: a file's audio track, 16 kHz mono
func TestDecode(t *testing.T) {
	if _, err := exec.LookPath("ffmpeg"); err != nil {
		t.Skip("no ffmpeg")
	}
	path := filepath.Join(t.TempDir(), "tone.mp3")
	if out, err := exec.Command("ffmpeg", "-loglevel", "error", "-f", "lavfi", "-i", "sine=frequency=440:duration=3",
		"-ac", "2", "-ar", "44100", "-y", path).CombinedOutput(); err != nil {
		t.Fatalf("%v %s", err, out)
	}
	pcm, err := Decode(context.Background(), path)
	if err != nil {
		t.Fatal(err)
	}
	if d := float64(len(pcm)) / SR; d < 2.9 || d > 3.2 {
		t.Fatalf("%v s", d)
	}
	if _, err := Decode(context.Background(), filepath.Join(t.TempDir(), "none.mp3")); err == nil {
		t.Fatal("no file: an error")
	}
}

// A lesson that plays a recording: two minutes of hosts, then 3 minutes of the earlier lesson, hosts again; the
// lesson is longer than the part of the earlier one it plays, and the recording is under half of it
func TestSharedFindsTheRecordingWhereverItIs(t *testing.T) {
	earlier := speechLike(240, 11)
	lesson := concat(speechLike(120, 12), seconds(earlier, 30, 210), speechLike(260, 13))
	if Locate(lesson, earlier, nil) != nil {
		t.Fatal("Locate: the lesson is longer than the earlier one")
	}
	m := Shared(lesson, earlier, nil)
	if len(m.Pieces) != 1 {
		t.Fatalf("%+v", m)
	}
	p := m.Pieces[0]
	if math.Abs(p.ClipStart-120) > 0.15 || math.Abs(p.ClipEnd-300) > 0.15 || math.Abs(p.Start-30) > 0.15 || !p.Fine {
		t.Fatalf("%+v, want 120-300 in the lesson, from 30 of the earlier one", p)
	}
	if !Probe(Feature(lesson), Feature(earlier)) {
		t.Fatal("Probe: they share 3 minutes")
	}
}

func TestSharedAndProbeOnOtherSound(t *testing.T) {
	m := Shared(speechLike(300, 14), speechLike(200, 15), nil)
	if len(m.Pieces) != 0 {
		t.Fatalf("%+v", m)
	}
	if Probe(Feature(speechLike(300, 14)), Feature(speechLike(200, 15))) {
		t.Fatal("Probe: nothing shared")
	}
}

// A clip of an earlier lesson whose end is edited: after a minute in one piece, three pieces of 6-9 s from 30 s on,
// each too short for SharedWindows; they are followed on from the piece before them, and the hosts after are not
func TestSharedFollowsShortPiecesOfAnEditedEnd(t *testing.T) {
	earlier := speechLike(300, 21)
	lesson := concat(speechLike(60, 22), seconds(earlier, 100, 160), seconds(earlier, 190, 199), seconds(earlier, 202, 208),
		seconds(earlier, 212, 218), speechLike(90, 23))
	m := Shared(lesson, earlier, nil)
	want := [][3]float64{{60, 120, 100}, {120, 129, 190}, {129, 135, 202}, {135, 141, 212}}
	if len(m.Pieces) != len(want) {
		t.Fatalf("%+v", m.Pieces)
	}
	for i, w := range want {
		p := m.Pieces[i]
		// the last end, before other sound: speechLike of another seed correlates up to ~0.45 in 1 s, the bound
		// goes up to a second further (on real sound it is where a person hears it: aCCpgNKK 18:56)
		slack := 0.3
		if i == len(want)-1 {
			slack = 1.2
		}
		if math.Abs(p.ClipStart-w[0]) > 0.3 || math.Abs(p.ClipEnd-w[1]) > slack || math.Abs(p.Start-w[2]) > 0.3 {
			t.Fatalf("piece %d: %+v, want %v", i, p, w)
		}
	}
}
