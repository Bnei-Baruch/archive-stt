package subtitles

import (
	"testing"

	"github.com/Bnei-Baruch/archive-stt/models"
)

func TestFromWords(t *testing.T) {
	words := []models.Word{{Word: "שלום", Start: 0.5, End: 0.9}, {Word: " חברים. ", Start: 1.0, End: 1.6},
		{Word: "", Start: 1.7, End: 1.7}, {Word: "היום", Start: 3.0, End: 3.4}, {Word: "נלמד", Start: 3.5, End: 3661.25}}
	srt, n := FromWords(words)
	want := "1\n00:00:00,500 --> 00:00:01,600\nשלום חברים.\n\n" +
		"2\n00:00:03,000 --> 00:00:03,400\nהיום\n\n" + // the last word makes the cue too long: a cue of its own
		"3\n00:00:03,500 --> 01:01:01,250\nנלמד\n\n"
	if n != 3 || srt != want {
		t.Fatalf("%d cues:\n%q\nwant\n%q", n, srt, want)
	}
	if _, n := FromWords(nil); n != 0 {
		t.Fatal("no words: no cues")
	}
}
