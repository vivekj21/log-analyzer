package rating

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestAddAndReadRoundTrip(t *testing.T) {
	p := filepath.Join(t.TempDir(), "r.jsonl")
	l, err := Open(p)
	if err != nil {
		t.Fatal(err)
	}
	if err := l.Add(Entry{ID: "a1", Category: "OOM_KILLED", Confidence: "high", EvidenceCheck: "verified", Model: "m", Version: "v", Rating: Right, Note: "good\nfind"}); err != nil {
		t.Fatal(err)
	}
	got, skipped, err := Read(p)
	if err != nil || skipped != 0 || len(got) != 1 {
		t.Fatalf("got %v skipped=%d err=%v", got, skipped, err)
	}
	if got[0].Note != "good find" || got[0].Time == "" || got[0].Rating != Right {
		t.Fatalf("bad entry %+v", got[0])
	}
	raw, _ := os.ReadFile(p)
	if strings.Count(string(raw), "\n") != 1 {
		t.Fatalf("one rating must be exactly one line: %q", raw)
	}
	st, _ := os.Stat(p)
	if runtime.GOOS != "windows" && st.Mode().Perm() != 0o600 { // Windows has no Unix permission bits
		t.Fatalf("the file must be private, mode %v", st.Mode().Perm())
	}
}

func TestAddRejectsBadRating(t *testing.T) {
	l, _ := Open(filepath.Join(t.TempDir(), "r.jsonl"))
	for _, bad := range []string{"", "great", "RIGHT", "right "} {
		if err := l.Add(Entry{ID: "x", Rating: bad}); err == nil {
			t.Fatalf("%q must be refused", bad)
		}
	}
}

func TestNoteIsCappedAndCleaned(t *testing.T) {
	long := strings.Repeat("é", 500)
	if n := len([]rune(CleanNote(long))); n != MaxNote {
		t.Fatalf("note length %d, want %d", n, MaxNote)
	}
	if got := CleanNote("a\x00b\r\n\tc  d"); got != "a b c d" {
		t.Fatalf("got %q", got)
	}
}

func TestReadSkipsDamagedLines(t *testing.T) {
	p := filepath.Join(t.TempDir(), "r.jsonl")
	os.WriteFile(p, []byte("{\"id\":\"a\",\"rating\":\"right\"}\nnot json\n{\"id\":\"\",\"rating\":\"right\"}\n{\"id\":\"b\",\"rating\":\"great\"}\n\n{\"id\":\"c\",\"rating\":\"wrong\"}\n"), 0o600)
	got, skipped, err := Read(p)
	if err != nil || len(got) != 2 || skipped != 3 {
		t.Fatalf("got %d entries, %d skipped, err %v", len(got), skipped, err)
	}
}

func TestOpenFailsClearly(t *testing.T) {
	if _, err := Open(filepath.Join(t.TempDir(), "no", "such", "dir", "r.jsonl")); err == nil || !strings.Contains(err.Error(), "cannot write the ratings file") {
		t.Fatalf("got %v", err)
	}
	if _, err := Open("  "); err == nil {
		t.Fatal("an empty name must be refused")
	}
}

func TestScorecardNumbers(t *testing.T) {
	es := []Entry{
		{ID: "1", Category: "OOM_KILLED", Confidence: "high", EvidenceCheck: "verified", Rating: Right},
		{ID: "2", Category: "OOM_KILLED", Confidence: "HIGH", EvidenceCheck: "verified", Rating: Wrong},
		{ID: "3", Category: "CRASHLOOP_BAD_CONFIG", Confidence: "medium", EvidenceCheck: "unquoted", Rating: Partly},
		{ID: "4", Category: "CRASHLOOP_BAD_CONFIG", Confidence: "low", EvidenceCheck: "partial", Rating: Right},
		{ID: "4", Category: "CRASHLOOP_BAD_CONFIG", Confidence: "low", EvidenceCheck: "partial", Rating: Wrong}, // changed her mind: latest wins
	}
	c := Summarize(es, 1)
	if c.Reports != 4 || c.All != (Tally{Right: 1, Partly: 1, Wrong: 2}) {
		t.Fatalf("overall %+v reports=%d", c.All, c.Reports)
	}
	if c.ByCategory["OOM_KILLED"] != (Tally{Right: 1, Wrong: 1}) || c.ByCategory["CRASHLOOP_BAD_CONFIG"] != (Tally{Partly: 1, Wrong: 1}) {
		t.Fatalf("by category %+v", c.ByCategory)
	}
	if c.High != (Tally{Right: 1, Wrong: 1}) {
		t.Fatalf("high %+v", c.High)
	}
	if c.Checked != (Tally{Right: 1, Wrong: 1}) || c.NotChecked != (Tally{Partly: 1, Wrong: 1}) {
		t.Fatalf("checked %+v / %+v", c.Checked, c.NotChecked)
	}
	if c.Skipped != 1 {
		t.Fatalf("skipped %d", c.Skipped)
	}
}

func TestPartlyIsNeverCountedAsRight(t *testing.T) {
	c := Summarize([]Entry{{ID: "1", Rating: Partly}, {ID: "2", Rating: Partly}, {ID: "3", Rating: Right}, {ID: "4", Rating: Wrong}}, 0)
	out := c.Format()
	if !strings.Contains(out, "25% of reports were right") {
		t.Fatalf("right rate must be 1 of 4:\n%s", out)
	}
}

func TestFormatSmallSampleAndEmpty(t *testing.T) {
	out := Summarize([]Entry{{ID: "1", Category: "X", Rating: Right}}, 0).Format()
	for _, want := range []string{"1 report rated", "not reliable below about 20", "No report said \"high confidence\" yet"} {
		if !strings.Contains(out, want) {
			t.Fatalf("missing %q in:\n%s", want, out)
		}
	}
	empty := Summarize(nil, 2).Format()
	if !strings.Contains(empty, "No ratings yet") || !strings.Contains(empty, "2 lines of the file could not be read") {
		t.Fatalf("empty card:\n%s", empty)
	}
	var many []Entry
	for i := 0; i < MinTrusted; i++ {
		many = append(many, Entry{ID: string(rune('a' + i)), Category: "X", Rating: Right})
	}
	if strings.Contains(Summarize(many, 0).Format(), "not reliable") {
		t.Fatal("no warning expected at the threshold")
	}
}

func TestPercentRounding(t *testing.T) {
	cases := map[[2]int]string{{1, 3}: "33%", {2, 3}: "67%", {0, 0}: "-", {5, 5}: "100%", {0, 4}: "0%"}
	for in, want := range cases {
		if got := pct(in[0], in[1]); got != want {
			t.Errorf("pct(%d,%d)=%s want %s", in[0], in[1], got, want)
		}
	}
}
