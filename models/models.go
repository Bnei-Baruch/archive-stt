// Package models: the data archive-stt keeps and serves.
package models

import (
	"math"
	"sort"
)

// FileRef is a kmedia (MDB) file by its uid
type FileRef struct {
	FileUID string `json:"file_uid"`
}

// Media is the media file a run transcribed
type Media struct {
	FileUID   string  `json:"file_uid"`
	DurationS float64 `json:"duration_s,omitempty"`
}

// Jobs are a run's ai-trns jobs
type Jobs struct {
	Words    string `json:"words,omitempty"`
	Speakers string `json:"speakers,omitempty"`
}

// RunData is the rest of a run: what it was started on and what it gave
type RunData struct {
	AudioURL         string                 `json:"audio_url,omitempty"`
	OriginalLanguage string                 `json:"original_language,omitempty"`
	Media            Media                  `json:"media"`
	SttModel         string                 `json:"stt_model,omitempty"` // ai-trns words: whisper_trainer@<sha> or its local model
	Batch            string                 `json:"batch,omitempty"`     // the process that started it (a list's name); "" -- by hand
	WordsRun         string                 `json:"words_run,omitempty"` // kind speakers: the run whose words it took
	Finished         string                 `json:"finished,omitempty"`
	Stats            map[string]interface{} `json:"stats,omitempty"`
	// a lesson that plays a recording of an earlier one ("(מוקלט מתאריך …)", package recorded); nil: no mark
	Recorded *Recorded `json:"recorded,omitempty"`
	// a lesson the Rav is not in live: his recorded clips in it (package ravclips); nil: not looked for
	RavClips *RavClips `json:"rav_clips,omitempty"`
}

// RavClips: where the Rav speaks in a lesson he is not in live (his regions by voice) and which earlier lessons
// those clips are from, by their words (Elastic, Qdrant) then their sound. Done false: still being looked for --
// the run waits. Every region is a recording: Spans (regions and clips) go to ai-trns, the voices outside them
// are the hosts.
type RavClips struct {
	Done    bool         `json:"done"`
	Regions [][2]float64 `json:"regions,omitempty"` // the Rav's voice, seconds of the lesson
	Clips   []RavClip    `json:"clips,omitempty"`
	Error   string       `json:"error,omitempty"` // why it was not looked for to the end
	// Unsure: regions (or parts of them, longer than a few seconds) no source was found for
	Unsure [][2]float64 `json:"unsure,omitempty"`
	Took   float64      `json:"took_s,omitempty"`
	// Sent: the spans given to the speakers job (ai-trns names the hosts again) and the clips written as
	// annotations (kind clip, origin lesson:<source>@<its second>)
	Sent bool `json:"sent,omitempty"`
}

// RavClip is a clip of one earlier lesson in this one; its pieces (an edited clip) in the lesson's order
type RavClip struct {
	Start      float64        `json:"start"`
	End        float64        `json:"end"`
	Source     string         `json:"source"`      // the earlier lesson's unit
	SourceDate string         `json:"source_date"` // its film date
	Score      float64        `json:"score"`       // its pieces' sound correlation by length
	Pieces     []RavClipPiece `json:"pieces"`
	Also       []string       `json:"also,omitempty"` // later lessons the same clip was found in too
}

// RavClipPiece: [Start, End] of the lesson is [SourceStart, SourceEnd] of the source
type RavClipPiece struct {
	Start       float64 `json:"start"`
	End         float64 `json:"end"`
	SourceStart float64 `json:"source_start"`
	SourceEnd   float64 `json:"source_end"`
	Score       float64 `json:"score"`
}

// Spans are the regions and the clips, joined where they meet: what of the lesson is recorded
func (r *RavClips) Spans() [][2]float64 {
	if r == nil {
		return nil
	}
	all := append([][2]float64{}, r.Regions...)
	for _, c := range r.Clips {
		all = append(all, [2]float64{c.Start, c.End})
	}
	sort.Slice(all, func(i, j int) bool { return all[i][0] < all[j][0] })
	var out [][2]float64
	for _, s := range all {
		if n := len(out); n > 0 && s[0] <= out[n-1][1]+2 {
			out[n-1][1] = math.Max(out[n-1][1], s[1])
		} else {
			out = append(out, s)
		}
	}
	return out
}

// Recorded is where the lesson plays the earlier lesson: the spans (seconds of this lesson's sound) go to the
// speakers job, the voices outside them are the hosts. Done false: still being matched -- the speakers job waits
type Recorded struct {
	Date   string       `json:"date"` // in the mark, 2006-01-02
	Done   bool         `json:"done"`
	Source string       `json:"source,omitempty"` // the earlier lesson's unit (several: by comma, most played first)
	Score  float64      `json:"score,omitempty"`
	Spans  [][2]float64 `json:"spans,omitempty"`
	Error  string       `json:"error,omitempty"` // why no source was found
}

// Run is one pass over a lesson's media file: ai-trns words -> speakers -> a segmentation revision `auto`
type Run struct {
	ID          string  `json:"id"`
	CuUID       string  `json:"cu_uid"`
	Kind        string  `json:"kind"`
	Language    string  `json:"language"`
	FileUID     string  `json:"file_uid"`
	Stage       string  `json:"stage"`
	Status      string  `json:"status"`
	WordsSource string  `json:"words_source"`
	VttFileUID  *string `json:"vtt_file_uid"`
	Error       *string `json:"error"`
	Jobs        Jobs    `json:"jobs"`
	Data        RunData `json:"data"`
	Author      *string `json:"author"`
	Created     string  `json:"created"`
	Updated     string  `json:"updated"`
}

// Paragraph is a paragraph on the media's time line. I: the index of the <p> in the transcript's doc2html, or of
// the diarize paragraph when there is no transcript. Speaker: a role code or nil. Text is not stored: the document
// served fills it from the run's words when there is no transcript.
type Paragraph struct {
	I       int     `json:"i"`
	Start   float64 `json:"start"`
	End     float64 `json:"end"`
	Speaker *string `json:"speaker"`
	Text    *string `json:"text,omitempty"`
}

// Chapter is a part of the lesson: reading | commentary | qa | other; PStart / PEnd: its paragraphs' I
type Chapter struct {
	Type   string  `json:"type"`
	Title  string  `json:"title"`
	Start  float64 `json:"start"`
	End    float64 `json:"end"`
	PStart int     `json:"p_start"`
	PEnd   int     `json:"p_end"`
}

// SegmentationData is the content of a segmentation revision
type SegmentationData struct {
	Source string `json:"source"` // transcript | audio
	// the kmedia transcript at the build: the paragraphs' I are its <p> if Source is transcript; its words are
	// aligned (Alignment) whatever the Source
	Transcript *FileRef               `json:"transcript,omitempty"`
	Paragraphs []Paragraph            `json:"paragraphs"`
	Chapters   []Chapter              `json:"chapters"`
	Stats      map[string]interface{} `json:"stats"`
}

// Segmentation is a revision of the lesson's paragraphs, speakers and chapters
type Segmentation struct {
	CuUID      string           `json:"cu_uid"`
	Rev        int              `json:"rev"`
	FileUID    string           `json:"file_uid"`
	WordsRunID string           `json:"words_run_id"`
	Source     string           `json:"source"` // auto | human | migrated
	BasedOn    *int             `json:"based_on"`
	Author     *string          `json:"author"`
	Created    string           `json:"created"`
	Data       SegmentationData `json:"data"`
}

// Word is a heard word with its time
type Word struct {
	Word  string  `json:"word"`
	Start float64 `json:"start"`
	End   float64 `json:"end"`
}

// Words is the words file (words/{file_uid}/{run_id}.json): every heard word of the media file in order, as
// ai-trns's diarize job timed it (?format=json, CTC forced alignment); the immutable layer
type Words struct {
	Words []Word `json:"words"`
}

// AlignedWord is a word of the transcript with its time on the media. Text: the token as written (punctuation
// kept). Match: "eq" the same heard word, "sub" another heard word in its place (its time), "" not heard -- its
// time shares the gap between its matched neighbours.
type AlignedWord struct {
	Text  string  `json:"t"`
	Start float64 `json:"s"`
	End   float64 `json:"e"`
	Match string  `json:"m,omitempty"`
}

// Alignment is the transcript's words on a run's words (align/{transcript_file_uid}/{run_id}.json): Paragraphs[p]
// are the whitespace tokens of the p-th <p> of its doc2html (empty for an empty <p>), in order. Derived: built
// again from the words and the transcript.
type Alignment struct {
	Paragraphs [][]AlignedWord `json:"paragraphs"`
	Stats      map[string]int  `json:"stats"` // words, eq, sub
}

// Timecode is the time of every word of the lesson's transcript (GET /cus/{uid}/timecode): Paragraphs[p][w] is
// the start of the w-th whitespace token of the p-th <p> of the transcript's doc2html, in seconds of the media
type Timecode struct {
	UID        string      `json:"uid"`
	Language   string      `json:"language"`
	Transcript FileRef     `json:"transcript"`
	Media      Media       `json:"media"`
	RunID      string      `json:"run_id"`
	Rev        int         `json:"rev"` // the segmentation revision it is taken from (the current one)
	Paragraphs [][]float64 `json:"paragraphs"`
}

// UnitRef is a content unit with markup and the language of its current revision (GET /cus)
type UnitRef struct {
	UID      string `json:"uid"`
	Language string `json:"language"`
}

// Located is the fragments of the lesson's transcript found (GET /cus/{uid}/locate), in the order asked
type Located struct {
	UID        string     `json:"uid"`
	Language   string     `json:"language"`
	Transcript *FileRef   `json:"transcript"` // nil: found among the heard words (no transcript)
	RunID      string     `json:"run_id"`
	Rev        int        `json:"rev"`
	Results    []Fragment `json:"results"`
}

// Fragment is a fragment found: Found exact | fuzzy | "" (not found: the rest null); Start / End its time on the
// media, P / W its first word (the <p> of the transcript's doc2html and the place there, as the timecode; null
// when found among the heard words), Chapter the chapter at its start
type Fragment struct {
	Q       string   `json:"q"`
	Found   string   `json:"found"`
	Start   *float64 `json:"start"`
	End     *float64 `json:"end"`
	P       *int     `json:"p"`
	W       *int     `json:"w"`
	Chapter *Chapter `json:"chapter"`
}

// TextWord is a word of the lesson's text with its time: of the transcript (P / W: its <p> and its place there,
// as the timecode) or, without one, heard (no P / W)
type TextWord struct {
	Text  string  `json:"t"`
	Start float64 `json:"s"`
	End   float64 `json:"e"`
	P     *int    `json:"p,omitempty"`
	W     *int    `json:"w,omitempty"`
}

// LessonText is the lesson's text at a moment or in a span of time (GET /cus/{uid}/text): its words (Source
// transcript: the transcript's; audio: the heard ones) and the paragraphs and chapters of the current revision
// there
type LessonText struct {
	UID        string      `json:"uid"`
	Language   string      `json:"language"`
	Rev        int         `json:"rev"`
	Source     string      `json:"source"` // transcript | audio
	Words      []TextWord  `json:"words"`
	Paragraphs []Paragraph `json:"paragraphs"`
	Chapters   []Chapter   `json:"chapters"`
}

// Phrase is a place of a phrase in the lesson: its time, how sure (Score: the share of the phrase's words there;
// 1 an exact match), the words around it, the paragraph and chapter there; P / W its first word in the transcript
// (Source transcript)
type Phrase struct {
	Start     float64    `json:"start"`
	End       float64    `json:"end"`
	Score     float64    `json:"score"`
	Source    string     `json:"source"` // transcript | audio: matched in the transcript or the heard words
	Context   string     `json:"context"`
	P         *int       `json:"p,omitempty"`
	W         *int       `json:"w,omitempty"`
	Paragraph *Paragraph `json:"paragraph"`
	Chapter   *Chapter   `json:"chapter"`
}

// Found is where a phrase is said in the lesson (GET /cus/{uid}/find), the best first
type Found struct {
	UID      string   `json:"uid"`
	Language string   `json:"language"`
	Rev      int      `json:"rev"`
	Q        string   `json:"q"`
	Results  []Phrase `json:"results"`
}

// DiarizeParagraph is a paragraph of ai-trns's diarize job (?format=paragraphs) without its text and words: who
// speaks (Speaker: "Rav", "Reader", SPEAKER_NN; Label: its display name), whether the source is read, when. A
// paragraph's words are those of the run's words between its start and the next one's.
type DiarizeParagraph struct {
	Speaker string  `json:"speaker"`
	Label   string  `json:"label"`
	Reading bool    `json:"reading"`
	Start   float64 `json:"start"`
	End     float64 `json:"end"`
}

// Diarization is a run's diarization as ai-trns gave it, without the text (table diarization)
type Diarization struct {
	Paragraphs []DiarizeParagraph `json:"paragraphs"`
}

// DiarizeAnswer is ai-trns's ?format=paragraphs answer
type DiarizeAnswer struct {
	Paragraphs []struct {
		DiarizeParagraph
		Words []Word `json:"words"`
	} `json:"paragraphs"`
	Stats map[string]interface{} `json:"stats"`
}

// Diarization is the answer without the text and the words
func (a *DiarizeAnswer) Diarization() *Diarization {
	d := &Diarization{Paragraphs: make([]DiarizeParagraph, len(a.Paragraphs))}
	for i, p := range a.Paragraphs {
		d.Paragraphs[i] = p.DiarizeParagraph
	}
	return d
}

// Document is the markup document served (GET /cus/{uid}/markup)
type Document struct {
	Version          int                    `json:"version"`
	UID              string                 `json:"uid"`
	OriginalLanguage string                 `json:"original_language"`
	Language         string                 `json:"language"`
	Media            Media                  `json:"media"`
	Transcript       *FileRef               `json:"transcript"`
	Run              DocumentRun            `json:"run"`
	Segmentation     DocumentSegmentation   `json:"segmentation"`
	Paragraphs       []Paragraph            `json:"paragraphs"`
	Chapters         []Chapter              `json:"chapters"`
	Stats            map[string]interface{} `json:"stats"`
}

type DocumentRun struct {
	ID          string `json:"id"`
	Created     string `json:"created"`
	WordsSource string `json:"words_source"`
	SttModel    string `json:"stt_model,omitempty"` // words_source stt: whisper_trainer[@<sha>] or ai-trns's local model
	Batch       string `json:"batch,omitempty"`     // the process that started the run
	Source      string `json:"source"`
}

type DocumentSegmentation struct {
	Rev     int    `json:"rev"`
	Source  string `json:"source"`
	Created string `json:"created"`
}

// AnnotationText is an annotation's title and description in one language
type AnnotationText struct {
	Title       string `json:"title"`
	Description string `json:"description"`
}

// Annotation is something tied to a span of the lesson's media: a clip, a drawing, a slide, a link, a note (Kind);
// the kind's own fields are in Data. Start / End: seconds of FileUID (End = Start: a moment).
type Annotation struct {
	ID          int64                     `json:"id"`
	CuUID       string                    `json:"cu_uid"`
	Kind        string                    `json:"kind"`
	FileUID     string                    `json:"file_uid"`
	Start       float64                   `json:"start"`
	End         float64                   `json:"end"`
	Source      string                    `json:"source"` // auto | human
	Status      string                    `json:"status"` // suggested | accepted | rejected | deleted | lost
	NeedsReview bool                      `json:"needs_review"`
	Origin      *string                   `json:"origin"` // what an automatic one was made from, e.g. mdb:<clip uid>
	Rev         int                       `json:"rev"`
	Author      *string                   `json:"author"`
	Created     string                    `json:"created"`
	Updated     string                    `json:"updated"`
	Data        map[string]interface{}    `json:"data"`
	Texts       map[string]AnnotationText `json:"texts"` // by language
}

// AnnotationRev is one state of an annotation
type AnnotationRev struct {
	Rev         int                    `json:"rev"`
	Source      string                 `json:"source"`
	FileUID     string                 `json:"file_uid"`
	Start       float64                `json:"start"`
	End         float64                `json:"end"`
	Status      string                 `json:"status"`
	NeedsReview bool                   `json:"needs_review"`
	Data        map[string]interface{} `json:"data"`
	Author      *string                `json:"author"`
	Created     string                 `json:"created"`
}

// AnnotationFilter picks a lesson's annotations: by kind and status ("" / nil: any), overlapping [From, To]
// (To < 0: to the end)
type AnnotationFilter struct {
	Kind     string
	Statuses []string
	From, To float64
}

// SpansOrNil: the spans for the speakers job; nil (not sent) without a mark or a source found
func (r *Recorded) SpansOrNil() [][2]float64 {
	if r == nil || len(r.Spans) == 0 {
		return nil
	}
	return r.Spans
}

// Segment is a part of the lesson by meaning, for a vector index (GET /cus/{uid}/segments): a chapter, adjacent
// commentary chapters merged, or a piece of a long one. Context: the title of the last reading before it
// (commentary, qa); Titles: the merged chapters' titles, when more than one; Part / Parts: its piece of a cut
// chapter (1 / 1 if not cut). PStart / PEnd as a chapter's; Text: its paragraphs' words, a line each.
type Segment struct {
	N        int      `json:"n"`
	Type     string   `json:"type"`
	Title    string   `json:"title"`
	Titles   []string `json:"titles,omitempty"`
	Context  *string  `json:"context"`
	Start    float64  `json:"start"`
	End      float64  `json:"end"`
	PStart   int      `json:"p_start"`
	PEnd     int      `json:"p_end"`
	Speakers []string `json:"speakers"`
	Words    int      `json:"words"`
	Part     int      `json:"part"`
	Parts    int      `json:"parts"`
	Text     string   `json:"text"`
	// the lesson's annotations overlapping it (clips, drawings, ...), by time
	Annotations []SegmentAnnotation `json:"annotations"`
	// where it plays an earlier lesson (a recorded lesson's spans, the Rav's recorded clips): its text is that
	// lesson's too
	Replay []SegmentReplay `json:"replay,omitempty"`
}

// SegmentAnnotation is an annotation overlapping a segment, without its data (GET /annotations/{id} has it).
// Share: the part of the segment's time it covers (a moment: 0).
type SegmentAnnotation struct {
	ID          int64                     `json:"id"`
	Kind        string                    `json:"kind"`
	Origin      *string                   `json:"origin"`
	Status      string                    `json:"status"`
	NeedsReview bool                      `json:"needs_review"`
	FileUID     string                    `json:"file_uid"`
	Start       float64                   `json:"start"`
	End         float64                   `json:"end"`
	Share       float64                   `json:"share"`
	Texts       map[string]AnnotationText `json:"texts,omitempty"`
}

// SegmentReplay is a span of an earlier lesson played in this one, overlapping a segment. Kind: recorded (a
// lesson marked "(מוקלט מתאריך …)": Source -- the earlier lesson, several by comma) or rav_clip (Source@SourceStart).
// Share: the part of the segment's time it covers.
type SegmentReplay struct {
	Kind        string   `json:"kind"`
	Source      string   `json:"source"`
	SourceStart *float64 `json:"source_start,omitempty"`
	Start       float64  `json:"start"`
	End         float64  `json:"end"`
	Share       float64  `json:"share"`
}

// SegmentParams: the segments' size in words
type SegmentParams struct {
	TargetWords int `json:"target_words"`
	MaxWords    int `json:"max_words"`
}

// Segments are the lesson's segments of a revision (GET /cus/{uid}/segments). Source: where the text is from --
// transcript (its words aligned) or audio (the heard words).
type Segments struct {
	UID        string        `json:"uid"`
	Language   string        `json:"language"`
	Rev        int           `json:"rev"`
	Source     string        `json:"source"`
	Transcript *FileRef      `json:"transcript"`
	Media      Media         `json:"media"`
	Run        DocumentRun   `json:"run"`
	Params     SegmentParams `json:"params"`
	Segments   []Segment     `json:"segments"`
}
