package subtitles

import (
	"fmt"
	"strings"

	"github.com/Bnei-Baruch/archive-stt/models"
)

// A cue of FromWords ends before a pause this long, or when it would get longer than this
const (
	CueGapS     = 1.0
	CueMaxChars = 84
	CueMaxS     = 8.0
)

func srtClock(s float64) string {
	ms := int64(s*1000 + 0.5)
	if ms < 0 {
		ms = 0
	}
	return fmt.Sprintf("%02d:%02d:%02d,%03d", ms/3600000, ms/60000%60, ms/1000%60, ms%1000)
}

// FromWords is a run's words as SRT cues for ai-trns's speakers job, and how many: the words in order, a cue
// broken at a pause of CueGapS or before it gets longer than CueMaxChars / CueMaxS; a cue's time is its words'
func FromWords(words []models.Word) (string, int) {
	var b strings.Builder
	n := 0
	var cue []string
	var start, end float64
	chars := 0
	flush := func() {
		if len(cue) == 0 {
			return
		}
		n++
		fmt.Fprintf(&b, "%d\n%s --> %s\n%s\n\n", n, srtClock(start), srtClock(end), strings.Join(cue, " "))
		cue, chars = nil, 0
	}
	for _, w := range words {
		text := strings.Join(strings.Fields(w.Word), " ")
		if text == "" {
			continue
		}
		if len(cue) > 0 && (w.Start-end >= CueGapS || chars+1+len([]rune(text)) > CueMaxChars ||
			w.End-start > CueMaxS) {
			flush()
		}
		if len(cue) == 0 {
			start = w.Start
			chars = len([]rune(text))
		} else {
			chars += 1 + len([]rune(text))
		}
		cue = append(cue, text)
		end = max(w.End, start)
	}
	flush()
	return b.String(), n
}
