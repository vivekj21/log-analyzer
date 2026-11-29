package main

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

func TestParsePublicURL(t *testing.T) {
	for in, want := range map[string]string{
		"https://la.example.com":       "https://la.example.com",
		"https://la.example.com/":      "https://la.example.com",
		" https://la.example.com:8443": "https://la.example.com:8443",
		"http://localhost:8080":        "http://localhost:8080",
	} {
		got, err := parsePublicURL(in)
		if err != nil || got != want {
			t.Errorf("%q: got %q, %v want %q", in, got, err, want)
		}
	}
	for _, bad := range []string{"", "la.example.com", "ftp://x.com", "https://", "https://x.com/prefix", "https://x.com/?a=1", "https://u:p@x.com", "https://x.com/#f"} {
		if _, err := parsePublicURL(bad); err == nil {
			t.Errorf("%q should be refused", bad)
		}
	}
}

func TestServeChatAndRatingOptionsAreCheckedBeforeStarting(t *testing.T) {
	dir := t.TempDir()
	addr := filepath.Join(dir, "addr")
	os.WriteFile(addr, []byte("https://hooks.slack.com/services/T000/B000/SECRETSECRET\n"), 0o600)
	rf := filepath.Join(dir, "ratings.jsonl")
	cases := []struct {
		name string
		args []string
		want string
	}{
		{"public url alone", []string{"--public-url", "https://la.example.com"}, "needs both --notify-url-file and --ratings-file"},
		{"public url without ratings", []string{"--notify-url-file", addr, "--public-url", "https://la.example.com"}, "needs both"},
		{"public url with a path", []string{"--notify-url-file", addr, "--ratings-file", rf, "--public-url", "https://la.example.com/x"}, "nothing after it"},
		{"missing address file", []string{"--notify-url-file", filepath.Join(dir, "nope")}, "does not exist or is not readable"},
		{"ratings file in a missing folder", []string{"--ratings-file", filepath.Join(dir, "no", "such", "r.jsonl")}, "cannot write the ratings file"},
	}
	for _, c := range cases {
		r := run(t, dir, t.TempDir(), t.TempDir(), append([]string{"serve", "--llm", "heuristic"}, c.args...)...)
		if r.code == 0 || !strings.Contains(r.stderr, c.want) || strings.Contains(r.stderr, "panic") {
			t.Errorf("%s: exit %d, want %q in:\n%s", c.name, r.code, c.want, r.stderr)
		}
		if strings.Contains(r.stderr, "SECRETSECRET") {
			t.Errorf("%s: the secret address leaked:\n%s", c.name, r.stderr)
		}
	}
	// A plain-http address to another machine is refused, and the address is not repeated.
	bad := filepath.Join(dir, "bad")
	os.WriteFile(bad, []byte("http://chat.internal.example/hook/SECRETSECRET"), 0o600)
	r := run(t, dir, t.TempDir(), t.TempDir(), "serve", "--llm", "heuristic", "--notify-url-file", bad)
	if r.code == 0 || !strings.Contains(r.stderr, "must start with https://") || strings.Contains(r.stderr, "SECRETSECRET") {
		t.Fatalf("exit %d\n%s", r.code, r.stderr)
	}
}

// The whole loop with the real program: an alert is posted to the chat address, the report is
// rated from the terminal, and the scorecard reads the file.
func TestChatRateAndScorecardEndToEnd(t *testing.T) {
	posts := make(chan string, 4)
	recv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		posts <- string(b)
	}))
	defer recv.Close()
	dir := t.TempDir()
	addr := filepath.Join(dir, "addr")
	os.WriteFile(addr, []byte(recv.URL+"/hook\n"), 0o600)
	rf := filepath.Join(dir, "ratings.jsonl")
	base, logs := startServe(t, "--notify-url-file", addr, "--ratings-file", rf)
	// The start message is printed line by line: wait until its last lines have arrived.
	for i := 0; i < 100 && !strings.Contains(logs(), "Ctrl+C stops it"); i++ {
		time.Sleep(50 * time.Millisecond)
	}
	if l := logs(); !strings.Contains(l, "posted to 127.0.0.1 (JSON)") || !strings.Contains(l, "Ratings: "+rf) || strings.Contains(l, "/hook") {
		t.Fatalf("start message:\n%s", l)
	}
	code, body := call(t, "POST", base+"/v1/alertmanager", `{"alerts":[{"status":"firing","labels":{"alertname":"CartDown","namespace":"shop","service":"cart"}}]}`, nil)
	if code != 202 {
		t.Fatalf("%d %s", code, body)
	}
	var msg map[string]any
	select {
	case p := <-posts:
		if err := json.Unmarshal([]byte(p), &msg); err != nil {
			t.Fatalf("not JSON: %s", p)
		}
	case <-time.After(30 * time.Second):
		t.Fatalf("nothing was posted:\n%s", logs())
	}
	id, _ := msg["id"].(string)
	if id == "" || msg["event"] != "investigation.finished" || msg["category"] == "" {
		t.Fatalf("message: %v", msg)
	}
	if _, has := msg["rate_urls"]; has {
		t.Fatalf("no public address was given, so no rating links: %v", msg)
	}
	dirRun := func(args ...string) result { return run(t, dir, t.TempDir(), t.TempDir(), args...) }
	// Flags may come before or after the id and the answer.
	if r := dirRun("rate", id, "partly", "--server", base, "--note", "close, but it was the database"); r.code != 0 || !strings.Contains(r.stdout, "Recorded") {
		t.Fatalf("rate: exit %d\n%s%s", r.code, r.stdout, r.stderr)
	}
	if r := dirRun("rate", "--server", base, id, "right"); r.code != 0 {
		t.Fatalf("rate (flags first): exit %d\n%s%s", r.code, r.stdout, r.stderr)
	}
	r := dirRun("ratings", rf)
	if r.code != 0 || !strings.Contains(r.stdout, "1 report rated") || !strings.Contains(r.stdout, "100% of reports were right") {
		t.Fatalf("scorecard (the second rating replaces the first): exit %d\n%s%s", r.code, r.stdout, r.stderr)
	}
	raw, _ := os.ReadFile(rf)
	if n := strings.Count(string(raw), "\n"); n != 2 || !strings.Contains(string(raw), "close, but it was the database") {
		t.Fatalf("the file keeps both lines:\n%s", raw)
	}
	if st, _ := os.Stat(rf); runtime.GOOS != "windows" && st.Mode().Perm() != 0o600 { // Windows has no Unix permission bits
		t.Fatalf("mode %v", st.Mode().Perm())
	}
}

func TestRateCommandExplainsMistakes(t *testing.T) {
	d := t.TempDir()
	for name, c := range map[string]struct {
		args []string
		want string
	}{
		"nothing":      {[]string{"rate"}, "Say which report"},
		"one word":     {[]string{"rate", "abc123"}, "Say which report"},
		"bad answer":   {[]string{"rate", "abc123", "great", "--server", "127.0.0.1:1"}, "Use right, partly or wrong"},
		"bad id":       {[]string{"rate", "../x", "right", "--server", "127.0.0.1:1"}, "not a report id"},
		"no server":    {[]string{"rate", "abc123", "right"}, "Say which server"},
		"unreachable":  {[]string{"rate", "abc123", "right", "--server", "127.0.0.1:1"}, "Cannot reach the server"},
		"unknown flag": {[]string{"rate", "abc123", "right", "--bogus"}, "Cannot read the options"},
	} {
		r := run(t, d, t.TempDir(), t.TempDir(), c.args...)
		if r.code == 0 || !strings.Contains(r.stderr, c.want) {
			t.Errorf("%s: exit %d, want %q in:\n%s", name, r.code, c.want, r.stderr)
		}
	}
	if r := run(t, d, t.TempDir(), t.TempDir(), "rate", "--help"); r.code != 0 || !strings.Contains(r.stdout, "right|partly|wrong") {
		t.Errorf("rate --help: exit %d\n%s", r.code, r.stdout)
	}
}

func TestRateAgainstAServerWithoutRatingsSaysHowToTurnThemOn(t *testing.T) {
	base, _ := startServe(t)
	_, body := call(t, "POST", base+"/v1/investigations?wait=true", `{"namespace":"shop"}`, nil)
	var m map[string]any
	json.Unmarshal([]byte(body), &m)
	id, _ := m["id"].(string)
	r := run(t, t.TempDir(), t.TempDir(), t.TempDir(), "rate", id, "right", "--server", base)
	if r.code == 0 || !strings.Contains(r.stderr, "--ratings-file") {
		t.Fatalf("exit %d\n%s", r.code, r.stderr)
	}
}

func TestRatingsCommand(t *testing.T) {
	d := t.TempDir()
	if r := run(t, d, t.TempDir(), t.TempDir(), "ratings"); r.code != 2 || !strings.Contains(r.stderr, "Give the ratings file") {
		t.Errorf("no file: exit %d\n%s", r.code, r.stderr)
	}
	if r := run(t, d, t.TempDir(), t.TempDir(), "ratings", filepath.Join(d, "missing")); r.code != 1 || !strings.Contains(r.stderr, "Cannot read") {
		t.Errorf("missing: exit %d\n%s", r.code, r.stderr)
	}
	empty := filepath.Join(d, "empty.jsonl")
	os.WriteFile(empty, nil, 0o600)
	if r := run(t, d, t.TempDir(), t.TempDir(), "ratings", empty); r.code != 0 || !strings.Contains(r.stdout, "No ratings yet") {
		t.Errorf("empty: exit %d\n%s", r.code, r.stdout)
	}
	if r := run(t, d, t.TempDir(), t.TempDir(), "ratings", "--help"); r.code != 0 || !strings.Contains(r.stdout, "scorecard") {
		t.Errorf("help: exit %d\n%s", r.code, r.stdout)
	}
}

func TestHelpMentionsTheNewCommands(t *testing.T) {
	r := run(t, t.TempDir(), t.TempDir(), t.TempDir(), "--help")
	for _, want := range []string{"log-analyzer rate ID right|partly|wrong", "log-analyzer ratings FILE"} {
		if !strings.Contains(r.stdout+r.stderr, want) {
			t.Errorf("--help lacks %q", want)
		}
	}
	r = run(t, t.TempDir(), t.TempDir(), t.TempDir(), "serve", "--help")
	for _, want := range []string{"--notify-url-file", "--ratings-file", "--public-url"} {
		if !strings.Contains(r.stdout+r.stderr, want) {
			t.Errorf("serve --help lacks %q", want)
		}
	}
}
