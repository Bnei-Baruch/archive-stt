// Package drawings: where the drawings attached to a lesson (MDB's image files: a zip of the pictures, or a picture)
// are seen on its video, written to archive-stt as automatic annotations (kind drawing) through its API. The
// pictures are found on the video by find.py (next to this file; SuperPoint+LightGlue on the GPU host), run for a
// lesson at a time; this package fetches the video and the pictures, checks the time scale and writes.
//
// An annotation is a board (the stages of one drawing, a picture each) from its first showing to its last (+ a
// tail); the same board shown again after a long gap with another between is another annotation (origin with #2,
// #3). The time is the video's, the same as the sound's: the annotation is on the file of the unit's markup (else as
// markup would take it); when their lengths differ, the time is carried over by the sound (Timeline).
package drawings

import (
	"archive/zip"
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/Bnei-Baruch/archive-stt/clips"
	"github.com/Bnei-Baruch/archive-stt/kmedia"
	"github.com/Bnei-Baruch/archive-stt/models"
)

const (
	// MaxScaleDiffS: the video and the annotation's file differ in length by more -- not the same time scale
	MaxScaleDiffS = 2.0
	// SureInliers: a board matched by fewer keypoints at its best -- a person should look
	SureInliers = 50
)

// Reasons a unit has no drawing annotations (drawings-failed.txt); clips.ReasonError -- tried again by the next pass
const (
	ReasonNoFile   = "no file"
	ReasonScale    = "scale"
	ReasonNoImages = "no pictures"
	ReasonNotSeen  = "not seen"
	ReasonError    = clips.ReasonError
)

// Unit is a lesson with drawings (scripts/drawings-units.sql)
type Unit struct {
	UID, Type, Date  string
	Video, VideoName string
	Images           []Image
}

// Image is an image file of the unit: a zip of pictures or a picture
type Image struct {
	UID, Name string
}

// ReadUnits reads the units: unit, type, film date, video file, its name, images (file:name, comma separated) by
// TABs, a line each (# -- a comment), from a file or stdin ("-")
func ReadUnits(path string, stdin io.Reader) ([]Unit, error) {
	in := stdin
	if path != "-" {
		f, err := os.Open(path)
		if err != nil {
			return nil, err
		}
		defer f.Close()
		in = f
	}
	var out []Unit
	sc := bufio.NewScanner(in)
	sc.Buffer(make([]byte, 64*1024), 4*1024*1024)
	for n := 1; sc.Scan(); n++ {
		line := strings.TrimSpace(sc.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		f := strings.Split(line, "\t")
		bad := fmt.Errorf("%s:%d: unit, type, date, video file, its name, images -- by TABs", path, n)
		if len(f) != 6 || !kmedia.UIDRe.MatchString(f[0]) || !kmedia.UIDRe.MatchString(f[3]) {
			return nil, bad
		}
		u := Unit{UID: f[0], Type: f[1], Date: f[2], Video: f[3], VideoName: f[4]}
		for _, im := range strings.Split(f[5], ",") {
			uid, name, ok := strings.Cut(im, ":")
			if !ok || !kmedia.UIDRe.MatchString(uid) {
				return nil, bad
			}
			u.Images = append(u.Images, Image{UID: uid, Name: name})
		}
		out = append(out, u)
	}
	return out, sc.Err()
}

// Pic is a picture as find.py tells it: the MDB file (a zip or the picture), its name there, the short name
type Pic struct {
	FileUID string `json:"file_uid"`
	Name    string `json:"name"`
	Short   string `json:"short"`
}

type Span struct {
	Start float64 `json:"start"`
	End   float64 `json:"end"`
}

type Stage struct {
	Pic
	Span
}

// Board is a board's annotation as find.py finds it
type Board struct {
	Board   int      `json:"board"`
	Start   float64  `json:"start"`
	End     float64  `json:"end"`
	Shows   []Span   `json:"shows"`
	Stages  []Stage  `json:"stages"`
	Images  []Pic    `json:"images"` // the board's stages, all
	Image   Pic      `json:"image"`  // to show: the last stage seen
	Missing []string `json:"missing"`
	Inliers int      `json:"inliers"`
}

// Result is what find.py writes
type Result struct {
	Duration    float64    `json:"duration"`
	Pictures    []Pic      `json:"pictures"`
	Boards      [][]string `json:"boards"`
	Annotations []Board    `json:"annotations"`
	NotFound    []Pic      `json:"not_found"`
	Frames      int        `json:"frames"`
	Took        float64    `json:"took"`
	GPU         float64    `json:"gpu_gib"`
}

type Runner struct {
	Base   string // archive-stt (the tunnel, or the service itself)
	HTTP   *http.Client
	Kmedia *kmedia.Client
	Python string   // the python with torch, lightglue, opencv
	Script string   // find.py
	Args   []string // more arguments to it
	Work   string   // a directory for a unit's video and pictures (removed after it)
	Keep   bool     // leave them there
	// Decode: a media file's sound (audiomatch.Decode), to carry the video's time over to the annotation file's when
	// their lengths differ (Timeline); nil -- such a unit fails (scale)
	Decode func(ctx context.Context, source string) ([]float32, error)
	Again  bool // the units in the lists done again
	DryRun bool // nothing fetched or written: what would be done
	// lists: unit<TAB>video<TAB>...; FoundPath appended, NotFoundPath rewritten
	FoundPath, NotFoundPath string
	Out                     io.Writer
	Stop                    <-chan struct{} // no next unit

	clips.Lists
}

const agent = "archive-stt-drawings"

// Prepare reads the lists and leaves out the units done (unless Again)
func (r *Runner) Prepare(units []Unit) ([]Unit, error) {
	if err := r.Load(r.FoundPath, r.NotFoundPath, r.Out, r.DryRun); err != nil {
		return nil, err
	}
	var todo []Unit
	for _, u := range units {
		if !r.Skip(clips.Key(u.UID, u.Video), r.Again) {
			todo = append(todo, u)
		}
	}
	return todo, nil
}

// Run does the units one after another; an error only if a list cannot be written
func (r *Runner) Run(ctx context.Context, units []Unit) error {
	r.SetTotal(len(units))
	for i, u := range units {
		select {
		case <-r.Stop:
			r.Logf("stopped: %d units not done", len(units)-i)
			return nil
		default:
		}
		if err := r.runUnit(ctx, u); err != nil {
			return err
		}
	}
	return nil
}

// pictures: the image files to look at -- not the _orig_ ones (the originals of the same drawings, unpublished
// stages)
func pictures(u Unit) []Image {
	var out []Image
	for _, im := range u.Images {
		if !strings.Contains(im.Name, "_orig_") {
			out = append(out, im)
		}
	}
	return out
}

func (r *Runner) runUnit(ctx context.Context, u Unit) error {
	t0 := time.Now()
	key := clips.Key(u.UID, u.Video)
	what := u.UID + " (" + u.Date + ")"
	notFound := func(reason string) error { return r.MarkNotFound(key, what, reason, time.Since(t0)) }
	images := pictures(u)
	if len(images) == 0 {
		return notFound(ReasonNoImages + ": only _orig_")
	}
	file, err := r.unitFile(ctx, u.UID)
	switch {
	case err != nil:
		return notFound(ReasonError + ": unit: " + err.Error())
	case file.UID == "":
		return notFound(ReasonNoFile)
	}
	if r.DryRun {
		return r.MarkFound(key, what, fmt.Sprintf("would look for %d image files on video %s, annotations on %s "+
			"(markup %v)", len(images), u.VideoName, file.UID, file.Marked), time.Since(t0))
	}

	dir := filepath.Join(r.Work, u.UID)
	if err := os.RemoveAll(dir); err != nil {
		return notFound(ReasonError + ": " + err.Error())
	}
	if !r.Keep {
		defer os.RemoveAll(dir)
	}
	if err := r.fetch(ctx, u, images, dir); err != nil {
		return notFound(ReasonError + ": fetch: " + err.Error())
	}
	res, err := r.find(ctx, dir)
	if err != nil {
		return notFound(ReasonError + ": find: " + err.Error())
	}
	if len(res.Annotations) == 0 {
		return notFound(fmt.Sprintf("%s: %d pictures (%.0fs)", ReasonNotSeen, len(res.Pictures), res.Took))
	}
	// the time scale: the video's is the annotation file's when their lengths agree, else carried over by the sound
	tl, why, err := r.timeline(ctx, filepath.Join(dir, "video.mp4"), u, file, res.Duration)
	switch {
	case err != nil:
		return notFound(ReasonError + ": " + err.Error())
	case why != "":
		return notFound(why)
	case tl != nil:
		tl.Apply(res)
	}

	seen := map[string]int{}
	results := map[string]int{}
	statuses := map[string]int{}
	for _, b := range res.Annotations {
		first := b.Images[0]
		origin := "mdb:" + first.FileUID + "/" + first.Name
		seen[origin]++
		if n := seen[origin]; n > 1 {
			origin += "#" + strconv.Itoa(n)
		}
		var why []string
		if len(b.Missing) > 0 {
			why = append(why, "stages not seen: "+strings.Join(b.Missing, " "))
		}
		if b.Inliers < SureInliers {
			why = append(why, fmt.Sprintf("inliers %d", b.Inliers))
		}
		status := "accepted"
		data := map[string]interface{}{"method": "video", "video_file_uid": u.Video, "images": b.Images,
			"image": b.Image, "stages": b.Stages, "shows": b.Shows, "inliers": b.Inliers}
		if tl != nil {
			data["video_time"] = tl.Pieces // video -> file: the times here are the file's
		}
		if len(b.Missing) > 0 {
			data["missing"] = b.Missing
		}
		if len(why) > 0 {
			status = "suggested"
			data["review"] = strings.Join(why, ", ")
		}
		a := &models.Annotation{Kind: "drawing", FileUID: file.UID, Start: b.Start, End: b.End, Origin: &origin,
			Status: status, NeedsReview: len(why) > 0, Data: data}
		result, err := clips.PutAuto(r.HTTP, r.Base, agent, u.UID, a)
		if err != nil {
			return notFound(ReasonError + ": write: " + err.Error())
		}
		results[result]++
		statuses[status]++
	}
	found := len(res.Pictures) - len(res.NotFound)
	line := fmt.Sprintf("%d\t%d\t%d/%d\t%s\t%s\t%.0fs", len(res.Annotations), len(res.Boards), found,
		len(res.Pictures), counts(statuses), counts(results), res.Took)
	if len(res.NotFound) > 0 {
		var nf []string
		for _, p := range res.NotFound {
			nf = append(nf, p.Short)
		}
		line += "\tnot seen: " + strings.Join(nf, " ")
	}
	if tl != nil {
		a, b := tl.Offsets()
		line += fmt.Sprintf("\ttime by the sound: %d pieces, offset %+.1f..%+.1fs", len(tl.Pieces), a, b)
	}
	return r.MarkFound(key, what, line, time.Since(t0))
}

// unitFile: clips.UnitFile, tried again on an error (kmedia answered 503 for 3 minutes on 2026-12-02 and ~2 300
// units failed at once in them)
func (r *Runner) unitFile(ctx context.Context, uid string) (clips.File, error) {
	for try := 1; ; try++ {
		file, err := clips.UnitFile(r.HTTP, r.Base, agent, r.Kmedia, uid)
		if err == nil || try == unitFileTries {
			return file, err
		}
		wait := time.Duration(try) * unitFileWait
		r.Logf("%s: %v -- again in %s", uid, err, wait)
		select {
		case <-ctx.Done():
			return file, err
		case <-time.After(wait):
		}
	}
}

// unitFile's tries, waiting 1, 2, 3 ... times unitFileWait between them (~10 min in all)
var unitFileTries, unitFileWait = 5, time.Minute

func counts(m map[string]int) string {
	var out []string
	for _, k := range []string{"accepted", "suggested", "created", "updated", "unchanged", "kept"} {
		if m[k] > 0 {
			out = append(out, fmt.Sprintf("%s %d", k, m[k]))
		}
	}
	return strings.Join(out, ", ")
}

// fetch puts the video into dir/video.mp4 and the pictures into dir/pics/<file uid>/ (a zip's pictures, by their
// base names; a picture file by its name)
func (r *Runner) fetch(ctx context.Context, u Unit, images []Image, dir string) error {
	if err := os.MkdirAll(filepath.Join(dir, "pics"), 0o755); err != nil {
		return err
	}
	if err := r.download(ctx, u.Video, filepath.Join(dir, "video.mp4")); err != nil {
		return fmt.Errorf("video %s: %w", u.Video, err)
	}
	for _, im := range images {
		to := filepath.Join(dir, "pics", im.UID)
		if err := os.MkdirAll(to, 0o755); err != nil {
			return err
		}
		if !strings.HasSuffix(strings.ToLower(im.Name), ".zip") {
			if err := r.download(ctx, im.UID, filepath.Join(to, filepath.Base(im.Name))); err != nil {
				return fmt.Errorf("image %s: %w", im.UID, err)
			}
			continue
		}
		z := filepath.Join(dir, im.UID+".zip")
		if err := r.download(ctx, im.UID, z); err != nil {
			return fmt.Errorf("zip %s: %w", im.UID, err)
		}
		if err := unzip(z, to); err != nil {
			return fmt.Errorf("zip %s: %w", im.UID, err)
		}
		os.Remove(z)
	}
	return nil
}

func (r *Runner) download(ctx context.Context, uid, path string) error {
	var last error
	for try := 0; try < 3; try++ {
		if try > 0 {
			time.Sleep(time.Duration(try*10) * time.Second)
		}
		if last = r.downloadOnce(ctx, uid, path); last == nil {
			return nil
		}
	}
	return last
}

func (r *Runner) downloadOnce(ctx context.Context, uid, path string) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, r.Kmedia.AudioURL(uid), nil)
	if err != nil {
		return err
	}
	req.Header.Set("User-Agent", agent)
	res, err := (&http.Client{Timeout: 30 * time.Minute}).Do(req)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return fmt.Errorf("cdn: %d", res.StatusCode)
	}
	f, err := os.Create(path)
	if err != nil {
		return err
	}
	if _, err := io.Copy(f, res.Body); err != nil {
		f.Close()
		return err
	}
	return f.Close()
}

// unzip writes the zip's pictures into dir by their base names (folders inside it, __MACOSX left out)
func unzip(path, dir string) error {
	z, err := zip.OpenReader(path)
	if err != nil {
		return err
	}
	defer z.Close()
	for _, f := range z.File {
		name := filepath.Base(strings.ReplaceAll(f.Name, "\\", "/"))
		low := strings.ToLower(name)
		if f.FileInfo().IsDir() || strings.Contains(f.Name, "__MACOSX") || strings.HasPrefix(name, ".") ||
			!(strings.HasSuffix(low, ".jpg") || strings.HasSuffix(low, ".jpeg") || strings.HasSuffix(low, ".png")) {
			continue
		}
		rc, err := f.Open()
		if err != nil {
			return err
		}
		out, err := os.Create(filepath.Join(dir, name))
		if err != nil {
			rc.Close()
			return err
		}
		_, err = io.Copy(out, io.LimitReader(rc, 200<<20))
		rc.Close()
		if cerr := out.Close(); err == nil {
			err = cerr
		}
		if err != nil {
			return err
		}
	}
	return nil
}

// find runs find.py on dir; its log goes to dir/find.log (its end in the error)
func (r *Runner) find(ctx context.Context, dir string) (*Result, error) {
	ctx, cancel := context.WithTimeout(ctx, 2*time.Hour)
	defer cancel()
	cmd := exec.CommandContext(ctx, r.Python, append(append([]string{r.Script}, r.Args...), dir)...)
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	err := cmd.Run()
	os.WriteFile(filepath.Join(dir, "find.log"), stderr.Bytes(), 0o644)
	if err != nil {
		tail := strings.TrimSpace(stderr.String())
		if len(tail) > 300 {
			tail = tail[len(tail)-300:]
		}
		return nil, fmt.Errorf("%v: %s", err, tail)
	}
	var res Result
	if err := json.Unmarshal(stdout.Bytes(), &res); err != nil {
		return nil, fmt.Errorf("its answer: %w", err)
	}
	return &res, nil
}

// probeDuration is a media file's length by ffprobe (by its URL)
func probeDuration(ctx context.Context, url string) (float64, error) {
	ctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	out, err := exec.CommandContext(ctx, "ffprobe", "-v", "error", "-show_entries", "format=duration", "-of",
		"csv=p=0", url).Output()
	if err != nil {
		return 0, err
	}
	return strconv.ParseFloat(strings.TrimSpace(string(out)), 64)
}
