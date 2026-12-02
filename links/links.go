// Package links: clips given by links to a unit on kmedia with its time
// (https://kabbalahmedia.info/lessons/cu/<uid>?sstart=2m26s&send=4m31s), written to archive-stt as automatic
// annotations of that unit (kind clip, origin link:<uid>/<start>-<end>, data.method link): a person chose the
// place, so no search -- accepted at once.
//
// The links: a Telegram export (result.json of Telegram Desktop's "Export chat history", JSON) or a list, one per
// line (as Extract writes it: the links in the export, to choose from). The same place linked again (another message,
// another chat) is one annotation, its sources all in data.sources.
//
// The time is on the file kmedia plays; its audio and video are in sync, and the unit's markup is on its original
// audio (else video) -- the annotation's file_uid is that of the markup, or the one markup would take if there is
// none yet (clips.UnitFile): when the unit is marked up, its words are on the same scale.
package links

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/Bnei-Baruch/archive-stt/clips"
	"github.com/Bnei-Baruch/archive-stt/kmedia"
	"github.com/Bnei-Baruch/archive-stt/models"
)

const (
	// Origin's prefix
	Origin = "link:"
	agent  = "archive-stt-links"
	// EndSlackS: a link's end past the file's by no more -- taken to the file's end
	EndSlackS = 5.0
)

// Source is where a link was found
type Source struct {
	Chat    string `json:"-"`                 // telegram:<chat id>: in the list only, not in the annotation
	Message int    `json:"message,omitempty"` // the message's id in the chat
	Date    string `json:"date,omitempty"`    // the message's, YYYY-MM-DD
	Label   string `json:"-"`                 // the text before the link (e.g. "קטע 3"): in the list only
}

// Link is a place in a unit given by a link
type Link struct {
	UID        string
	Start, End float64 // seconds; End 0 -- the link has none
	URL        string  // as it was (the first one)
	Fixed      bool    // its time written loosely ("44m42", "46m6sI"): read as ParseTime does
	Sources    []Source
}

// Key is the place: uid<TAB>start-end
func (l Link) Key() string {
	return clips.Key(l.UID, sec(l.Start)+"-"+sec(l.End))
}

// Origin is the annotation's origin: link:<uid>/<start>-<end>
func (l Link) Origin() string {
	return Origin + l.UID + "/" + sec(l.Start) + "-" + sec(l.End)
}

func sec(s float64) string {
	return strconv.FormatFloat(s, 'f', -1, 64)
}

var (
	cuPath   = regexp.MustCompile(`/cu/([A-Za-z0-9]{8})/?$`)
	timePart = regexp.MustCompile(`(\d+)([hms]?)`)
)

// ParseTime is a link's time in seconds: "95", "1m35s", "1h2m3s"; written loosely -- a number with no unit after
// one is of the next smaller unit ("44m42" -- 44m42s, "1h47" -- 1h47m), anything after the seconds is dropped
// ("46m6sI", "1h19m11s3"): fixed true
func ParseTime(s string) (sec float64, fixed bool, err error) {
	t := strings.ToLower(strings.TrimSpace(s))
	if t == "" {
		return 0, false, errors.New("no time")
	}
	if i := strings.IndexByte(t, 's'); i >= 0 && i < len(t)-1 {
		t, fixed = t[:i+1], true
	}
	if i := strings.IndexFunc(t, func(r rune) bool { return !(r >= '0' && r <= '9' || r == 'h' || r == 'm' || r == 's') }); i >= 0 {
		t, fixed = t[:i], true
	}
	m := timePart.FindAllStringSubmatch(t, -1)
	if m == nil || strings.Join(flat(m), "") != t {
		return 0, false, fmt.Errorf("time %q: like 1h2m3s", s)
	}
	unit := map[string]float64{"h": 3600, "m": 60, "s": 1}
	smaller := map[string]string{"": "s", "h": "m", "m": "s", "s": "s"}
	last := ""
	for _, p := range m {
		n, _ := strconv.Atoi(p[1])
		u := p[2]
		if u == "" {
			u = smaller[last]
			fixed = fixed || last != ""
		}
		sec += float64(n) * unit[u]
		last = u
	}
	return sec, fixed, nil
}

func flat(m [][]string) []string {
	out := make([]string, len(m))
	for i, p := range m {
		out[i] = p[0]
	}
	return out
}

// ParseURL is the link's unit and time; ok false -- not a link to a kmedia unit with a start (nothing to take)
func ParseURL(raw string) (l Link, ok bool, err error) {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || !strings.HasSuffix(strings.ToLower(u.Hostname()), "kabbalahmedia.info") {
		return Link{}, false, nil
	}
	m := cuPath.FindStringSubmatch(u.Path)
	q := u.Query()
	if m == nil || q.Get("sstart") == "" {
		return Link{}, false, nil
	}
	l = Link{UID: m[1], URL: raw}
	var f1, f2 bool
	if l.Start, f1, err = ParseTime(q.Get("sstart")); err != nil {
		return l, true, err
	}
	if q.Get("send") != "" {
		if l.End, f2, err = ParseTime(q.Get("send")); err != nil {
			return l, true, err
		}
	}
	l.Fixed = f1 || f2
	return l, true, nil
}

// Bad is a link with a start that cannot be read
type Bad struct {
	URL, Reason string
	Source      Source
}

// add merges l into the links by its place (order: as first seen)
func add(links []Link, index map[string]int, l Link) []Link {
	if i, ok := index[l.Key()]; ok {
		links[i].Sources = append(links[i].Sources, l.Sources...)
		return links
	}
	index[l.Key()] = len(links)
	return append(links, l)
}

// telegram export: messages[].text -- a string, or parts: strings and {type, text[, href]}
type tgExport struct {
	ID       int64 `json:"id"`
	Messages []struct {
		ID   int             `json:"id"`
		Date string          `json:"date"`
		Text json.RawMessage `json:"text"`
	} `json:"messages"`
}

type tgPart struct {
	Type string `json:"type"`
	Text string `json:"text"`
	Href string `json:"href"`
}

// ReadTelegram is the links in a Telegram export (result.json), in the order of the messages
func ReadTelegram(path string) ([]Link, []Bad, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, nil, err
	}
	var ex tgExport
	if err := json.Unmarshal(b, &ex); err != nil {
		return nil, nil, fmt.Errorf("%s: a Telegram export (result.json): %w", path, err)
	}
	var links []Link
	var bad []Bad
	index := map[string]int{}
	for _, msg := range ex.Messages {
		var parts []json.RawMessage
		if json.Unmarshal(msg.Text, &parts) != nil {
			continue // a plain string: no links in it
		}
		before := ""
		for _, raw := range parts {
			var s string
			if json.Unmarshal(raw, &s) == nil {
				before += s
				continue
			}
			var p tgPart
			if json.Unmarshal(raw, &p) != nil {
				continue
			}
			href := ""
			switch p.Type {
			case "link":
				href = p.Text
			case "text_link":
				href = p.Href
			default:
				before += p.Text
				continue
			}
			src := Source{Chat: fmt.Sprintf("telegram:%d", ex.ID), Message: msg.ID, Date: day(msg.Date),
				Label: lastLine(before)}
			before = ""
			l, ok, err := ParseURL(href)
			if !ok {
				continue
			}
			if err != nil {
				bad = append(bad, Bad{URL: href, Reason: err.Error(), Source: src})
				continue
			}
			l.Sources = []Source{src}
			links = add(links, index, l)
		}
	}
	return links, bad, nil
}

func day(date string) string {
	if len(date) >= 10 {
		return date[:10]
	}
	return date
}

// lastLine is the text's last line with something in it, without the marks of bold and the like
func lastLine(s string) string {
	lines := strings.Split(s, "\n")
	for i := len(lines) - 1; i >= 0; i-- {
		if t := strings.Trim(lines[i], " \t*_~"); t != "" {
			return t
		}
	}
	return ""
}

// ListHeader: the columns of the list Extract writes
const ListHeader = "# uid\tstart\tend\turl\tdate\tchat/message\tlabel"

// Extract writes the links as a list, one per source, to choose from: a line deleted or commented out (#) is not
// taken; the bad ones commented out, with the reason
func Extract(w io.Writer, links []Link, bad []Bad) error {
	bw := bufio.NewWriter(w)
	fmt.Fprintln(bw, ListHeader)
	for _, l := range links {
		end := sec(l.End)
		if l.End == 0 {
			end = "-"
		}
		for _, s := range l.Sources {
			fmt.Fprintf(bw, "%s\t%s\t%s\t%s\t%s\t%s/%d\t%s\n", l.UID, sec(l.Start), end, l.URL, s.Date, s.Chat,
				s.Message, s.Label)
		}
	}
	for _, b := range bad {
		fmt.Fprintf(bw, "# bad: %s\t%s\t%s/%d\t%s\n", b.URL, b.Source.Date, b.Source.Chat, b.Source.Message, b.Reason)
	}
	return bw.Flush()
}

// ReadList is the links in a list: as Extract writes it, or a link per line (# -- a comment); the same place in
// several lines -- one link with their sources
func ReadList(path string) ([]Link, []Bad, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, nil, err
	}
	defer f.Close()
	var links []Link
	var bad []Bad
	index := map[string]int{}
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 1<<20), 1<<20)
	for n := 1; sc.Scan(); n++ {
		line := strings.TrimSpace(sc.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		cols := strings.Split(line, "\t")
		raw := cols[0]
		var src Source
		if len(cols) >= 4 { // uid start end url [date chat/message label]
			raw = cols[3]
			if len(cols) >= 6 {
				src.Date = cols[4]
				if i := strings.LastIndexByte(cols[5], '/'); i > 0 {
					src.Chat = cols[5][:i]
					src.Message, _ = strconv.Atoi(cols[5][i+1:])
				}
			}
			if len(cols) >= 7 {
				src.Label = cols[6]
			}
		}
		l, ok, err := ParseURL(raw)
		switch {
		case !ok:
			return nil, nil, fmt.Errorf("%s:%d: not a link to a kmedia unit with sstart: %q", path, n, raw)
		case err != nil:
			bad = append(bad, Bad{URL: raw, Reason: err.Error(), Source: src})
			continue
		}
		if len(cols) >= 4 { // the list's own columns win: a time fixed by hand there
			l2 := l
			if l2.UID = cols[0]; cols[1] != "" {
				if l2.Start, err = strconv.ParseFloat(cols[1], 64); err != nil {
					return nil, nil, fmt.Errorf("%s:%d: start: seconds", path, n)
				}
			}
			if cols[2] == "-" || cols[2] == "" {
				l2.End = 0
			} else if l2.End, err = strconv.ParseFloat(cols[2], 64); err != nil {
				return nil, nil, fmt.Errorf("%s:%d: end: seconds or -", path, n)
			}
			l = l2
		}
		if src != (Source{}) {
			l.Sources = []Source{src}
		}
		links = add(links, index, l)
	}
	return links, bad, sc.Err()
}

// Runner writes the links' annotations
type Runner struct {
	Base   string // archive-stt (the tunnel, or the service itself)
	HTTP   *http.Client
	Kmedia *kmedia.Client
	Again  bool // the links in the lists done again
	DryRun bool // nothing written: what would be
	// lists: uid<TAB>start-end<TAB>...; FoundPath appended, NotFoundPath rewritten
	FoundPath, NotFoundPath string
	Out                     io.Writer
	Stop                    <-chan struct{} // no next unit; this one's links are finished

	clips.Lists
}

// Prepare reads the lists and leaves out the links done (as clips.Lists.Skip), grouped by unit (in the order of
// each unit's first link)
func (r *Runner) Prepare(all []Link) ([]Link, error) {
	if err := r.Load(r.FoundPath, r.NotFoundPath, r.Out, r.DryRun); err != nil {
		return nil, err
	}
	var order []string
	by := map[string][]Link{}
	for _, l := range all {
		if r.Skip(l.Key(), r.Again) {
			continue
		}
		if by[l.UID] == nil {
			order = append(order, l.UID)
		}
		by[l.UID] = append(by[l.UID], l)
	}
	var todo []Link
	for _, uid := range order {
		todo = append(todo, by[uid]...)
	}
	return todo, nil
}

// Run writes the links (as Prepare gives them: by unit), a unit after another; an error only if a list cannot be
// written
func (r *Runner) Run(ctx context.Context, links []Link) error {
	r.SetTotal(len(links))
	for i := 0; i < len(links); {
		select {
		case <-r.Stop:
			r.Logf("stopped: %d links not done", len(links)-i)
			return nil
		case <-ctx.Done():
			return nil
		default:
		}
		j := i
		for j < len(links) && links[j].UID == links[i].UID {
			j++
		}
		if err := r.runUnit(links[i:j]); err != nil {
			return err
		}
		i = j
	}
	return nil
}

func (r *Runner) runUnit(links []Link) error {
	t0 := time.Now()
	uid := links[0].UID
	f, err := clips.UnitFile(r.HTTP, r.Base, agent, r.Kmedia, uid)
	for _, l := range links {
		var reason string
		switch {
		case errors.Is(err, kmedia.ErrNotFound):
			reason = clips.ReasonNoMatch + ": no such unit on kmedia"
		case err != nil:
			reason = clips.ReasonError + ": " + err.Error()
		case f.UID == "":
			reason = clips.ReasonNoFile + ": the unit has no audio or video in its language"
		}
		if reason != "" {
			if err := r.MarkNotFound(l.Key(), l.URL, reason, time.Since(t0)); err != nil {
				return err
			}
			continue
		}
		if err := r.runLink(l, f, t0); err != nil {
			return err
		}
	}
	return nil
}

func (r *Runner) runLink(l Link, f clips.File, t0 time.Time) error {
	end := l.End
	if end == 0 { // no send: to the end
		if f.DurationS == 0 {
			return r.MarkNotFound(l.Key(), l.URL, clips.ReasonNoMatch+": no end (send), the file's length unknown",
				time.Since(t0))
		}
		end = f.DurationS
	}
	switch {
	case end <= l.Start:
		return r.MarkNotFound(l.Key(), l.URL, fmt.Sprintf("%s: end %s not after start %s", clips.ReasonNoMatch,
			sec(end), sec(l.Start)), time.Since(t0))
	case f.DurationS > 0 && l.Start >= f.DurationS:
		return r.MarkNotFound(l.Key(), l.URL, fmt.Sprintf("%s: start %s past the file's end %.0f",
			clips.ReasonNoMatch, sec(l.Start), f.DurationS), time.Since(t0))
	case f.DurationS > 0 && end > f.DurationS+EndSlackS:
		return r.MarkNotFound(l.Key(), l.URL, fmt.Sprintf("%s: end %s past the file's end %.0f",
			clips.ReasonNoMatch, sec(end), f.DurationS), time.Since(t0))
	case f.DurationS > 0 && end > f.DurationS:
		end = f.DurationS
	}
	data := map[string]interface{}{"method": "link", "url": l.URL, "sources": l.Sources}
	for _, s := range l.Sources {
		if strings.HasPrefix(s.Chat, "telegram:") {
			data["source"] = "telegram"
		}
	}
	if l.Fixed {
		data["url_fixed"] = true // its time written loosely: read as ParseTime does
	}
	if l.End == 0 {
		data["to_end"] = true // no send: to the file's end
	} else if end != l.End {
		data["link_end"] = l.End
	}
	origin := l.Origin()
	a := &models.Annotation{Kind: "clip", FileUID: f.UID, Start: l.Start, End: end, Origin: &origin,
		Status: "accepted", Data: data}
	result := "would write"
	if !r.DryRun {
		var err error
		if result, err = clips.PutAuto(r.HTTP, r.Base, agent, l.UID, a); err != nil {
			return r.MarkNotFound(l.Key(), l.URL, clips.ReasonError+": write: "+err.Error(), time.Since(t0))
		}
	}
	marked := "no markup"
	if f.Marked {
		marked = "markup"
	}
	line := fmt.Sprintf("%s\t%.3f-%.3f\t%s\t%d sources\t%s", f.UID, l.Start, end, marked, len(l.Sources), result)
	return r.MarkFound(l.Key(), l.URL, line, time.Since(t0))
}
