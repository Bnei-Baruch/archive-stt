// Package common holds the values shared by the packages: speaker roles, run and revision states.
package common

// Speaker roles: codes, the client draws the labels
const (
	RoleRav     = "rav"
	RoleRabash  = "rabash" // recordings of Rabash (ai-trns knows his voice: speaker "Rabash")
	RoleReader  = "reader"
	RoleStudent = "student"
	// the hosts of a lesson that plays a recording of an earlier one (ai-trns Host1 / Host2, package recorded),
	// told apart in the order they first speak
	RoleHost1 = "host1"
	RoleHost2 = "host2"
)

// IsTeacher: the one who gives the lesson -- the Rav or, in his recordings, Rabash
func IsTeacher(role string) bool { return role == RoleRav || role == RoleRabash }

// IsHost: a host of a lesson that plays a recording
func IsHost(role string) bool { return role == RoleHost1 || role == RoleHost2 }

// Run kinds
const (
	RunKindFirst    = "first"    // the lesson's first markup
	RunKindFile     = "file"     // the original file was replaced
	RunKindModel    = "model"    // the same file, a newer STT model
	RunKindSpeakers = "speakers" // the speakers again on a run's kept words (new voice samples): no STT
)

// Run stages and statuses
const (
	StageWords    = "words"
	StageSpeakers = "speakers"

	StatusPending = "pending"
	StatusReady   = "ready"
	StatusFailed  = "failed"
)

// Where a run's words come from
const (
	WordsSourceSTT = "stt"
	WordsSourceVTT = "vtt"
)

// Segmentation revision sources
const (
	RevAuto     = "auto"
	RevHuman    = "human"
	RevMigrated = "migrated"
)

// What a segmentation is built on
const (
	SegFromTranscript = "transcript"
	SegFromAudio      = "audio"
)

// Languages ai-trns transcribes
var Languages = []string{"he", "en", "ru"}

func IsLanguage(lang string) bool {
	for _, l := range Languages {
		if l == lang {
			return true
		}
	}
	return false
}
