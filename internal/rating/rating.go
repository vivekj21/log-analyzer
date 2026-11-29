// Package rating keeps what people say about the reports: was the answer right, partly right, or wrong?
//
// Every rating is one line of JSON in one file. The line holds no log text and no report text, only
// what is needed to measure the software, so the file is safe to share with a trial team.
// The scorecard (Summarize) is computed from that file alone. No server and no cluster are needed.
package rating

import (
	"bufio"
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"sync"
	"time"
	"unicode"
)

// The three answers a person can give.
const (
	Right  = "right"
	Partly = "partly"
	Wrong  = "wrong"
)

// MaxNote is the longest note kept, in characters.
const MaxNote = 300

// Valid says whether r is one of the three answers.
func Valid(r string) bool { return r == Right || r == Partly || r == Wrong }

// Entry is one line of the ratings file.
type Entry struct {
	Time          string `json:"time"`
	ID            string `json:"id"`
	Category      string `json:"category"`
	Confidence    string `json:"confidence,omitempty"`
	EvidenceCheck string `json:"evidence_check,omitempty"`
	Model         string `json:"model,omitempty"`
	Version       string `json:"version,omitempty"`
	Rating        string `json:"rating"`
	Note          string `json:"note,omitempty"`
}

// CleanNote makes a note safe to store and to print: control characters and line breaks become
// spaces, runs of spaces collapse, and the length is capped.
func CleanNote(s string) string {
	var b strings.Builder
	for _, r := range s {
		if unicode.IsControl(r) || r == '\u2028' || r == '\u2029' {
			r = ' '
		}
		b.WriteRune(r)
	}
	out := strings.Join(strings.Fields(b.String()), " ")
	if rs := []rune(out); len(rs) > MaxNote {
		out = string(rs[:MaxNote])
	}
	return out
}

// Log is the ratings file, opened for adding lines.
type Log struct {
	path string
	mu   sync.Mutex
}

// Open checks that the file can be written (creating it if needed) and returns a Log for it.
func Open(path string) (*Log, error) {
	if strings.TrimSpace(path) == "" {
		return nil, fmt.Errorf("the ratings file name is empty")
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		return nil, fmt.Errorf("cannot write the ratings file %s: %w", path, err)
	}
	if err := f.Close(); err != nil {
		return nil, err
	}
	return &Log{path: path}, nil
}

// Path is the file the ratings go to.
func (l *Log) Path() string { return l.path }

// Add appends one rating. A later rating for the same report replaces the earlier one in the
// scorecard; both lines stay in the file.
func (l *Log) Add(e Entry) error {
	if !Valid(e.Rating) {
		return fmt.Errorf("rating must be right, partly or wrong")
	}
	e.Note = CleanNote(e.Note)
	if e.Time == "" {
		e.Time = time.Now().UTC().Format(time.RFC3339)
	}
	line, err := json.Marshal(e)
	if err != nil {
		return err
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	f, err := os.OpenFile(l.path, os.O_APPEND|os.O_WRONLY|os.O_CREATE, 0o600)
	if err != nil {
		return err
	}
	if _, err := f.Write(append(line, '\n')); err != nil {
		f.Close()
		return err
	}
	if err := f.Sync(); err != nil {
		f.Close()
		return err
	}
	return f.Close()
}

// Read returns every valid line of a ratings file, in order, and how many lines were skipped
// because they could not be read.
func Read(path string) (entries []Entry, skipped int, err error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, 0, err
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 64<<10), 1<<20)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" {
			continue
		}
		var e Entry
		if json.Unmarshal([]byte(line), &e) != nil || e.ID == "" || !Valid(e.Rating) {
			skipped++
			continue
		}
		entries = append(entries, e)
	}
	return entries, skipped, sc.Err()
}
