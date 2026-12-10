package ravclips

import (
	"reflect"
	"testing"

	"github.com/Bnei-Baruch/archive-stt/models"
)

func check(t *testing.T, got, want interface{}) {
	t.Helper()
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("\ngot  %#v\nwant %#v", got, want)
	}
}

func TestRegionsJoinTheRavsParagraphsAndDropShortOnes(t *testing.T) {
	ps := []models.DiarizeParagraph{
		{Speaker: "Rav", Label: "הרב", Start: 100, End: 130},
		{Speaker: "SPEAKER_01", Start: 130, End: 140},
		{Speaker: "Rav", Label: "הרב", Start: 145, End: 170}, // 15 s after: the same region
		{Speaker: "Rav", Label: "הרב", Start: 300, End: 320}, // 20 s alone: too short
		{Speaker: "Reader", Label: "קריין", Start: 320, End: 400},
	}
	check(t, Regions(ps), [][2]float64{{100, 170}})
}

func TestPhrasesAreSixWordsEveryThreeToTheEndWithoutPunctuation(t *testing.T) {
	ws := []string{"שלום,", "חברים", "אנחנו", "מתחילים", "היום", "לימוד", "מאוד", "מיוחד."}
	check(t, phrases(ws), []string{"שלום חברים אנחנו מתחילים היום לימוד", "אנחנו מתחילים היום לימוד מאוד מיוחד"})
	check(t, phrases([]string{"א", "ב"}), []string{"א ב"})
}

func piece(s, e, ss float64) models.RavClipPiece {
	return models.RavClipPiece{Start: s, End: e, SourceStart: ss, SourceEnd: ss + e - s, Score: 0.9}
}

func TestJoinDropsPiecesFoundTwiceAndMakesClips(t *testing.T) {
	// found from two regions whose windows overlap: 1360-1494 twice; an edited clip 1020-1135 in two pieces
	ps := []models.RavClipPiece{piece(1360, 1494, 1277), piece(1020, 1050, 1826), piece(1051, 1135, 1900),
		piece(1358, 1494, 1275)}
	cs := join("Src00001", "2019-01-12", ps)
	check(t, len(cs), 2)
	check(t, []float64{cs[0].Start, cs[0].End, float64(len(cs[0].Pieces))}, []float64{1020, 1135, 2})
	check(t, []float64{cs[1].Start, cs[1].End, float64(len(cs[1].Pieces))}, []float64{1358, 1494, 1})
}

func TestTheSameClipInTwoLessonsIsTheEarliestOnes(t *testing.T) {
	later := models.RavClip{Start: 730, End: 898, Source: "Later001", SourceDate: "2025-10-27", Score: 0.97}
	first := models.RavClip{Start: 733, End: 866, Source: "First001", SourceDate: "2021-12-03", Score: 0.96}
	other := models.RavClip{Start: 1000, End: 1100, Source: "Later001", SourceDate: "2025-10-27", Score: 0.95}
	got := earliest([]models.RavClip{later, other, first})
	check(t, len(got), 2)
	check(t, []interface{}{got[0].Source, got[0].Also, got[1].Source}, []interface{}{"First001", []string{"Later001"}, "Later001"})
}

func TestUnsureIsWhatNoClipCovers(t *testing.T) {
	regions := [][2]float64{{217, 530}, {1018, 1628}}
	clips := []models.RavClip{{Start: 330, End: 362}, {Start: 1018, End: 1625}}
	check(t, unsure(regions, clips), [][2]float64{{217, 330}, {362, 530}})
}

func TestSpansAreTheRegionsAndTheClipsJoined(t *testing.T) {
	rc := &models.RavClips{Regions: [][2]float64{{1040, 1135}, {1214, 1322}},
		Clips: []models.RavClip{{Start: 1021, End: 1136}, {Start: 1206, End: 1322}, {Start: 1323, End: 1494}}}
	check(t, rc.Spans(), [][2]float64{{1021, 1136}, {1206, 1494}})
}
