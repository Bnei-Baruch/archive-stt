// Command speakers-eval measures ai-trns's speakers against the marks of the lessons' transcripts (קריין: -> reader,
// שאלה: / תלמיד: -> student, unmarked -> rav): per paragraph (the majority of its heard words' labels) and per word,
// a confusion matrix, the final speaker of the segmentation, the reading flag, the worst lessons and examples.
//
//	go run ./scripts/speakers-eval <dir>
//
// <dir> (export.py on ai-tools, then the transcripts): lessons.json, words/<run>.json, html/<transcript>.html.
// Env: ONLYRAV=1 -- only lessons where the Rav's voice was named; SKIPDOM=1 -- leave out lessons where another
// voice speaks more than the Rav (a recording of Rabash, another teacher); FIX=1 -- try: no Rav named, the
// voice that speaks most (>= 50%) is his.
//
// Caveats: the truth is the editors' marks -- some questions are unmarked (then "rav" is wrong), and a quoted
// paragraph in a reading is taken as the reader's even when the Rav reads it himself.
package main

import (
	"encoding/json"
	"fmt"
	"os"
	"sort"
	"strings"

	"github.com/Bnei-Baruch/archive-stt/markup"
	"github.com/Bnei-Baruch/archive-stt/models"
)

type lesson struct {
	UID, Run, File, Transcript string
	Duration                   float64
	WordsSource                string `json:"words_source"`
	Diarization                models.Diarization
}

var roles = []string{"rav", "reader", "student", ""}

func main() {
	dir := os.Args[1]
	var ls []lesson
	b, _ := os.ReadFile(dir + "/lessons.json")
	must(json.Unmarshal(b, &ls))
	// confusion: truth -> audio majority (paragraphs), and words
	confP := map[[2]string]int{}
	confW := map[[2]string]int{}
	finalP := map[[2]string]int{}
	readFlag := map[[2]string]int{} // truth-reader-in-reading vs audio reading flag (words)
	type per struct {
		uid                                 string
		n, agree, stuTruth, stuAudio, stuOK int
		ravAsStu                            int
	}
	var pers []per
	examples := map[string][]string{}
	lenB := map[[2]string]int{}
	for _, l := range ls {
		hb, err := os.ReadFile(dir + "/html/" + l.Transcript + ".html")
		if err != nil {
			continue
		}
		wb, _ := os.ReadFile(dir + "/words/" + l.Run + ".json")
		var w models.Words
		must(json.Unmarshal(wb, &w))
		if os.Getenv("FIX") != "" {
			dominantRav(l.Diarization.Paragraphs)
		}
		if os.Getenv("SKIPDOM") != "" && speakerDominates(l.Diarization.Paragraphs) {
			continue
		}
		if os.Getenv("ONLYRAV") != "" && !hasRav(l.Diarization.Paragraphs) {
			continue
		}
		paras := markup.TranscriptParagraphs(string(hb))
		chs := markup.MarkedChapters(paras)
		if chs == nil {
			continue
		}
		marked := markup.MarkedSpeaker(paras, chs)
		heard := markup.HeardWords(l.Diarization.Paragraphs, w.Words)
		spans := markup.Align(paras, heard)
		seg := markup.FromTranscript(paras, heard, l.Duration)
		final := map[int]string{}
		for _, p := range seg.Paragraphs {
			if p.Speaker != nil {
				final[p.I] = *p.Speaker
			} else {
				final[p.I] = ""
			}
		}
		inReading := map[int]bool{}
		for _, c := range chs {
			if c.Type == "reading" {
				for i := c.PStart; i <= c.PEnd; i++ {
					inReading[i] = true
				}
			}
		}
		pr := per{uid: l.UID}
		for i, s := range spans {
			if s == nil || len(s.Words) == 0 {
				continue
			}
			truth := marked[i]
			if truth == "" {
				truth = "rav"
			}
			cnt := map[string]int{}
			for _, j := range s.Words {
				cnt[heard[j].Label]++
				confW[[2]string{truth, heard[j].Label}]++
				if truth == "reader" {
					readFlag[[2]string{"reader", fmt.Sprint(heard[j].Reading)}]++
				} else {
					readFlag[[2]string{truth, fmt.Sprint(heard[j].Reading)}]++
				}
			}
			maj, best := "", -1
			for _, r := range roles {
				if cnt[r] > best {
					maj, best = r, cnt[r]
				}
			}
			confP[[2]string{truth, maj}]++
			finalP[[2]string{truth, final[i]}]++
			pr.n++
			if maj == truth {
				pr.agree++
			}
			if truth == "student" {
				pr.stuTruth++
				if maj == "student" {
					pr.stuOK++
				}
			}
			if maj == "student" {
				pr.stuAudio++
			}
			if truth == "rav" {
				b := "1-3"
				switch n := len(s.Words); {
				case n > 30:
					b = "31+"
				case n > 10:
					b = "11-30"
				case n > 3:
					b = "4-10"
				}
				lenB[[2]string{b, fmt.Sprint(maj == "student")}]++
			}
			if truth == "rav" && maj == "student" {
				pr.ravAsStu++
				k := "rav->student"
				if len(examples[k]) < 25 && len(s.Words) > 10 {
					examples[k] = append(examples[k], fmt.Sprintf("%s p%d %.0fs %d/%d: %s", l.UID, i, s.Start, cnt["student"], len(s.Words), trunc(paras[i])))
				}
			}
			if truth == "student" && maj != "student" {
				k := "student->" + maj
				if len(examples[k]) < 8 {
					examples[k] = append(examples[k], fmt.Sprintf("%s p%d %.0fs %d/%d: %s", l.UID, i, s.Start, cnt["student"], len(s.Words), trunc(paras[i])))
				}
			}
			if truth == "reader" && maj != "reader" {
				k := "reader->" + maj
				if len(examples[k]) < 8 {
					examples[k] = append(examples[k], fmt.Sprintf("%s p%d %.0fs %d/%d: %s", l.UID, i, s.Start, cnt["reader"], len(s.Words), trunc(paras[i])))
				}
			}
			_ = inReading
		}
		pers = append(pers, pr)
	}
	fmt.Println("lessons evaluated:", len(pers))
	fmt.Println("truth rav paragraphs by length: share labeled student")
	for _, b := range []string{"1-3", "4-10", "11-30", "31+"} {
		t, f := lenB[[2]string{b, "true"}], lenB[[2]string{b, "false"}]
		fmt.Printf("  %-6s %5d of %6d (%.1f%%)\n", b, t, t+f, 100*float64(t)/float64(t+f))
	}
	table("PARAGRAPHS truth(row) vs audio majority(col)", confP)
	table("WORDS truth(row) vs audio label(col)", confW)
	table("PARAGRAPHS truth(row) vs FINAL speaker in segmentation(col)", finalP)
	fmt.Println("\nreading flag on words, by truth:")
	for _, t := range []string{"rav", "reader", "student"} {
		f, tr := readFlag[[2]string{t, "false"}], readFlag[[2]string{t, "true"}]
		fmt.Printf("  %-8s reading=true %5.1f%% of %d\n", t, 100*float64(tr)/float64(f+tr+1), f+tr)
	}
	// per-lesson agreement distribution
	sort.Slice(pers, func(a, b int) bool { return frac(pers[a].agree, pers[a].n) < frac(pers[b].agree, pers[b].n) })
	fmt.Println("\nper-lesson paragraph agreement percentiles:")
	for _, q := range []float64{0.05, 0.1, 0.25, 0.5, 0.75} {
		p := pers[int(q*float64(len(pers)))]
		fmt.Printf("  p%.0f: %.2f\n", q*100, frac(p.agree, p.n))
	}
	fmt.Println("worst lessons:")
	for _, p := range pers[:15] {
		fmt.Printf("  %s agree %d/%d  truth-student %d (audio found %d)  audio-student %d  rav-as-student %d\n", p.uid, p.agree, p.n, p.stuTruth, p.stuOK, p.stuAudio, p.ravAsStu)
	}
	for k, v := range examples {
		fmt.Println("\n== examples", k)
		for _, e := range v {
			fmt.Println("  ", e)
		}
	}
}

func table(title string, m map[[2]string]int) {
	fmt.Println("\n" + title)
	fmt.Printf("  %-8s", "")
	for _, c := range roles {
		fmt.Printf("%10s", or(c))
	}
	fmt.Println("   recall")
	for _, r := range roles[:3] {
		fmt.Printf("  %-8s", r)
		tot := 0
		for _, c := range roles {
			tot += m[[2]string{r, c}]
		}
		for _, c := range roles {
			fmt.Printf("%10d", m[[2]string{r, c}])
		}
		fmt.Printf("   %.3f\n", frac(m[[2]string{r, r}], tot))
	}
	fmt.Printf("  %-8s", "precis.")
	for _, c := range roles[:3] {
		tot := 0
		for _, r := range roles[:3] {
			tot += m[[2]string{r, c}]
		}
		fmt.Printf("%10.3f", frac(m[[2]string{c, c}], tot))
	}
	fmt.Println()
}

func or(s string) string {
	if s == "" {
		return "none"
	}
	return s
}
func frac(a, b int) float64 {
	if b == 0 {
		return 1
	}
	return float64(a) / float64(b)
}
func trunc(s string) string {
	r := []rune(s)
	if len(r) > 90 {
		return string(r[:90]) + "…"
	}
	return strings.TrimSpace(s)
}
func must(err error) {
	if err != nil {
		panic(err)
	}
}

func hasRav(ps []models.DiarizeParagraph) bool {
	for _, p := range ps {
		if p.Speaker == "Rav" {
			return true
		}
	}
	return false
}

// no Rav recognized: the voice that speaks most of the time (>= 50%) is his
func dominantRav(ps []models.DiarizeParagraph) {
	if hasRav(ps) {
		return
	}
	dur := map[string]float64{}
	tot := 0.0
	for _, p := range ps {
		dur[p.Speaker] += p.End - p.Start
		tot += p.End - p.Start
	}
	best := ""
	for k, v := range dur {
		if strings.HasPrefix(k, "SPEAKER_") && (best == "" || v > dur[best]) {
			best = k
		}
	}
	if best == "" || dur[best] < 0.5*tot {
		return
	}
	for i := range ps {
		if ps[i].Speaker == best {
			ps[i].Speaker, ps[i].Label = "Rav", "הרב"
		}
	}
}

// a voice other than the Rav speaks more than he does (another teacher, a recording of Rabash)
func speakerDominates(ps []models.DiarizeParagraph) bool {
	dur := map[string]float64{}
	for _, p := range ps {
		dur[p.Speaker] += p.End - p.Start
	}
	for k, v := range dur {
		if strings.HasPrefix(k, "SPEAKER_") && v > dur["Rav"] {
			return true
		}
	}
	return false
}
