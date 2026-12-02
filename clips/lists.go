package clips

import (
	"bufio"
	"fmt"
	"io"
	"os"
	"sort"
	"strings"
	"sync"
	"time"
)

// Lists: what a pass found and did not find, by key (two TAB separated fields: a clip and its lesson, an excerpt
// and its day); the found list appended, the not found one rewritten (a key found later leaves it). A key in them
// is not done again, but one not found by an error (ReasonError) -- unless again. Also the pass's log and counts.
type Lists struct {
	foundPath, notFoundPath string
	out                     io.Writer
	dryRun                  bool

	mu       sync.Mutex
	found    map[string]bool
	notFound map[string]string
	total    int
	done     int
	Found    int
	NotFound int
	Errors   int
	Skipped  int
}

// Key is a list's key of two fields
func Key(a, b string) string {
	return a + "\t" + b
}

// Load reads the lists (none: empty); a dry run writes nothing to them
func (l *Lists) Load(foundPath, notFoundPath string, out io.Writer, dryRun bool) error {
	l.foundPath, l.notFoundPath, l.out, l.dryRun = foundPath, notFoundPath, out, dryRun
	found, err := readList(foundPath)
	if err != nil {
		return err
	}
	if l.notFound, err = readList(notFoundPath); err != nil {
		return err
	}
	l.found = map[string]bool{}
	for k := range found {
		l.found[k] = true
	}
	return nil
}

// Skip: the key is done (found, or not found for a reason other than an error) and not to be done again; counted
func (l *Lists) Skip(k string, again bool) bool {
	reason, notFound := l.notFound[k]
	if !again && (l.found[k] || notFound && !strings.HasPrefix(reason, ReasonError)) {
		l.Skipped++
		return true
	}
	return false
}

// SetTotal: the keys this pass does, for the progress
func (l *Lists) SetTotal(n int) {
	l.total = n
}

// readList is key (two fields) -> the rest of the line, from a list; empty if there is none
func readList(path string) (map[string]string, error) {
	out := map[string]string{}
	f, err := os.Open(path)
	if os.IsNotExist(err) {
		return out, nil
	}
	if err != nil {
		return nil, err
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 64*1024), 1024*1024)
	for sc.Scan() {
		parts := strings.SplitN(sc.Text(), "\t", 3)
		if len(parts) < 2 || strings.HasPrefix(parts[0], "#") {
			continue
		}
		rest := ""
		if len(parts) == 3 {
			rest = parts[2]
		}
		out[Key(strings.TrimSpace(parts[0]), strings.TrimSpace(parts[1]))] = rest
	}
	return out, sc.Err()
}

func (l *Lists) Logf(format string, a ...interface{}) {
	l.mu.Lock()
	defer l.mu.Unlock()
	fmt.Fprintf(l.out, "%s %s\n", time.Now().Format("15:04:05"), fmt.Sprintf(format, a...))
}

func (l *Lists) saveNotFound() error {
	keys := make([]string, 0, len(l.notFound))
	for k := range l.notFound {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	var b strings.Builder
	for _, k := range keys {
		fmt.Fprintf(&b, "%s\t%s\n", k, l.notFound[k])
	}
	if err := os.WriteFile(l.notFoundPath+".tmp", []byte(b.String()), 0o644); err != nil {
		return err
	}
	return os.Rename(l.notFoundPath+".tmp", l.notFoundPath)
}

func (l *Lists) progress() string {
	return fmt.Sprintf("[%d/%d]", l.done, l.total)
}

// MarkFound logs (what: e.g. "<clip> in <lesson>") and lists the key as found, with line
func (l *Lists) MarkFound(k, what, line string, took time.Duration) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.done++
	l.Found++
	fmt.Fprintf(l.out, "%s %s: %s (%.0fs) %s\n", time.Now().Format("15:04:05"), what, line, took.Seconds(),
		l.progress())
	if l.dryRun {
		return nil
	}
	if !l.found[k] {
		l.found[k] = true
		f, err := os.OpenFile(l.foundPath, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
		if err != nil {
			return err
		}
		_, err = fmt.Fprintf(f, "%s\t%s\n", k, line)
		f.Close()
		if err != nil {
			return err
		}
	}
	if _, was := l.notFound[k]; was {
		delete(l.notFound, k)
		return l.saveNotFound()
	}
	return nil
}

// MarkNotFound logs and lists the key as not found and why (ReasonError...: an error, done again by the next pass)
func (l *Lists) MarkNotFound(k, what, reason string, took time.Duration) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.done++
	if strings.HasPrefix(reason, ReasonError) {
		l.Errors++
	} else {
		l.NotFound++
	}
	reason = strings.Join(strings.Fields(reason), " ")
	fmt.Fprintf(l.out, "%s %s: NOT FOUND -- %s (%.0fs) %s\n", time.Now().Format("15:04:05"), what, reason,
		took.Seconds(), l.progress())
	if l.dryRun {
		return nil
	}
	l.notFound[k] = reason
	return l.saveNotFound()
}

// Summary prints what this pass did
func (l *Lists) Summary() {
	l.Logf("done: %d found, %d not found, %d errors (tried again by the next pass), %d skipped (in the lists)",
		l.Found, l.NotFound, l.Errors, l.Skipped)
	if !l.dryRun {
		fmt.Fprintf(l.out, "lists: %d in %s, %d in %s\n", len(l.found), l.foundPath, len(l.notFound), l.notFoundPath)
	}
}
