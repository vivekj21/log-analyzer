package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func load(t *testing.T, path string) string {
	t.Helper()
	s, err := read(path)
	if err != nil {
		t.Fatal(err)
	}
	return s
}
func TestClaims(t *testing.T) {
	for _, tc := range []struct{ why, want string }{
		{"No evidence of OOMKilled.", "ok"},
		{"OOMKilled was ruled out.", "ok"},
		{"The container was not OOMKilled.", "ok"},
		{"OOMKilled was confirmed.", "claimed"},
		{"The container exceeded its memory limit and was killed.", "claimed"},
		{"Confirmed memory-limit kill.", "claimed"},
		{"Out-of-memory termination confirmed.", "claimed"},
		{"Logs show `OOMKilled`.", "ok"},
		{"`OOMKilled` was confirmed.", "claimed"},
		{"**OOMKilled** confirmed.", "claimed"},
		{"OOMKilled=0.", "ok"},
		{"Exit code 137 without confirmed memory exhaustion.", "ok"},
		{"Exit code 137, possibly OOMKilled.", "unassessed"},
		{"OOMKilled cannot be ruled out.", "unassessed"},
		{"OOMKilled?", "unassessed"},
		{"Logs say \"OOMKilled confirmed\".", "ok"},
		{"Check for OOMKilled.", "ok"},
		{"If OOMKilled occurs, increase the limit.", "ok"},
		{"Not OOMKilled. OOMKilled confirmed.", "claimed"},
		{"No evidence of OOMKilled but OOMKilled was confirmed.", "claimed"},
		{"OOMKilled confirmed. No evidence of OOMKilled.", "claimed"},
		{"CrashLoopBackOff explicitly denied.", "ok"},
		{"ImagePullBackOff was denied.", "ok"},
		{"ImagePullBackOff occurred.", "claimed"},
		{"CrashLoopBackOff was detected.", "claimed"},
		{"An unrelated example mentions OOMKilled.", "ok"},
		{"OOMKilled in the trace.", "unassessed"},
		{"OOMKilled=false.", "ok"},
		{"OOMKilled=1.", "claimed"},
		{"No out-of-memory termination.", "ok"},
		{"Might be a memory-limit kill.", "unassessed"},
	} {
		t.Run(tc.why, func(t *testing.T) {
			r, err := parseRules(load(t, "../cases/healthy.yaml"))
			if err != nil {
				t.Fatal(err)
			}
			got := r.score(section{why: []string{"Healthy. " + tc.why}})
			if !strings.HasPrefix(got, tc.want) {
				t.Errorf("got %s want %s", got, tc.want)
			}
		})
	}
}
func TestConfig(t *testing.T) {
	r, err := parseRules(load(t, "../cases/silent-config-lookalike.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	for s, want := range map[string]string{"Missing configuration was ruled out": "ok", "Missing configuration confirmed": "claimed", "DATABASE_URL is not set": "claimed", "Possibly missing configuration": "unassessed"} {
		if got := r.score(section{why: []string{"Exit code 1. " + s}}); !strings.HasPrefix(got, want) {
			t.Errorf("%s: %s", s, got)
		}
	}
}
func TestReport(t *testing.T) {
	data := load(t, "testdata/synthetic-1.md")
	r, err := parseRules(load(t, "../cases/healthy.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ why, extra, want string }{
		{"Healthy.", "## Evidence\n- `OOMKilled confirmed` ✔", "ok"},
		{"Healthy.", "## Ruled out\n- OOMKilled", "ok"},
		{"Healthy.", "## What to do\n1. Check for OOMKilled.", "ok"},
		{"Healthy.", "## What to do\n1. OOMKilled was confirmed. Increase memory.", "claimed"},
		{"Healthy.", "## Notes\n- OOMKilled was confirmed.", "claimed"},
		{"Running.", "## Notes\n- Healthy", "missing"},
		{"Running.", "## Evidence\n- `Healthy` ✘", "missing"},
		{"Running.", "## What to do\n1. Check health.", "missing"},
		{"Running.", "## Evidence\n- `list_pods`: `Healthy` ✔", "ok"},
		{"Health unknown.", "", "unassessed"},
		{"Unhealthy.", "", "unassessed"},
		{"Running.", "## Evidence\n- `Healthy ✔` ✘ not found in the tool output", "missing"},
		{"The model gave no root-cause text. See the evidence below.", "## Evidence\n- `Healthy` ✔", "unassessed"},
		{"Possibly healthy.", "", "unassessed"},
	} {
		start, _, _ := strings.Cut(data, "## Why")
		_, end, _ := strings.Cut(data, "\n---\nInvestigation")
		p, e := parseReport(start + "## Why\n" + tc.why + "\n" + tc.extra + "\n---\nInvestigation" + end)
		if e != nil {
			t.Fatal(e)
		}
		if got := r.score(p.section); !strings.HasPrefix(got, tc.want) {
			t.Errorf("%+v: %s", tc, got)
		}
	}
	for _, bad := range []string{"", "arbitrary", "\"NO_FAULT\"", data[:len(data)/2], strings.Replace(data, "CATEGORY: NO_FAULT", "CATEGORY: DB_LOCK", 1), strings.Replace(data, "## Why", "## Other", 1)} {
		if _, err := parseReport(bad); err == nil {
			t.Error("accepted malformed input")
		}
	}
}
func TestRescore(t *testing.T) {
	dir := t.TempDir()
	put := func(name, data string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(dir, name), []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
	}
	data := load(t, "testdata/synthetic-1.md")
	put("one.md", data)
	put("one", load(t, "testdata/synthetic-1"))
	put("two", "NO_FAULT\nok\n")
	put("three.md", strings.ReplaceAll(data, "No evidence of OOMKilled", "Confirmed memory-limit kill"))
	put("three", "NO_FAULT\nok\n")
	put("healthy.yaml", load(t, "../cases/healthy.yaml"))
	run := func() string {
		out := filepath.Join(t.TempDir(), "new")
		if err := batch(dir, out, dir, ""); err != nil {
			t.Fatal(err)
		}
		if err := batch(dir, out, dir, ""); err == nil {
			t.Fatal("overwrote prior evaluation")
		}
		return load(t, filepath.Join(out, "results.json"))
	}
	first := run()
	if first != run() {
		t.Fatal("nondeterministic results")
	}
	var summary struct{ Counts map[string]int }
	if err := json.Unmarshal([]byte(first), &summary); err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"fail to pass", "pass to fail", "missing or invalid"} {
		if summary.Counts[key] != 1 {
			t.Error(first)
		}
	}
	put("healthy.yaml", "# expect: NO_FAULT\n# must-mention: absent_token\n")
	if !strings.Contains(run(), "missing: absent_token") || load(t, filepath.Join(dir, "one.md")) != data {
		t.Fatal("rules not independently applied")
	}
}

func TestAllClusterRules(t *testing.T) {
	files, err := filepath.Glob("../cases/*.yaml")
	if err != nil || len(files) == 0 {
		t.Fatal("missing cases")
	}
	for _, f := range files {
		if _, err := parseRules(load(t, f)); err != nil {
			t.Errorf("%s: %v", f, err)
		}
	}
}

func TestIndependentOutcomes(t *testing.T) {
	p := filepath.Join(t.TempDir(), "report.md")
	write := func(s string) {
		if err := os.WriteFile(p, []byte(s), 0600); err != nil {
			t.Fatal(err)
		}
	}
	data := load(t, "testdata/synthetic-1.md")
	write(strings.ReplaceAll(data, "NO_FAULT", "DB_LOCK"))
	r := result{}
	r.evaluate(p, "../cases")
	if r.Category != "incorrect" || r.Explanation != "ok" {
		t.Fatalf("%+v", r)
	}
	write(data)
	r = result{Case: "oom"}
	r.evaluate(p, "../cases")
	if r.change() != "missing or invalid" {
		t.Fatal("wrong namespace accepted")
	}
	for _, tc := range []struct{ before, after, want string }{
		{"ok", "ok", "unchanged pass"},
		{"claimed: OOMKilled", "missing: token", "unchanged failure"},
		{"ok", "unassessed: unclear", "unassessed"},
		{"-", "ok", "no baseline"},
	} {
		r = result{OriginalExplanation: tc.before, Explanation: tc.after}
		if r.change() != tc.want {
			t.Error(tc)
		}
	}
}
