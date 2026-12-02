package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// A cluster investigation with --save-tool-output leaves one file per tool call, and the report
// is on the screen as usual. The files exist by the time the program exits.
func TestSaveToolOutputInClusterMode(t *testing.T) {
	e := newEnv(t)
	dir := filepath.Join(e.work, "out")
	r := run(t, e.work, e.home, e.noGit, "--llm", "heuristic", "--namespace", "demo", "--dry-run", "--timeout", "60s", "--save-tool-output", dir)
	if r.code != 0 {
		t.Fatalf("exit %d\n%s", r.code, r.stderr)
	}
	if !strings.Contains(r.stdout, "Incident report:") {
		t.Fatalf("the report must still be on the screen:\n%s", r.stdout)
	}
	entries, err := os.ReadDir(dir)
	if err != nil || len(entries) < 2 {
		t.Fatalf("expected at least the pods and events outputs in %s: %v %v", dir, entries, err)
	}
	var names []string
	for _, en := range entries {
		names = append(names, en.Name())
		b, _ := os.ReadFile(filepath.Join(dir, en.Name()))
		if len(strings.TrimSpace(string(b))) == 0 {
			t.Errorf("%s is empty", en.Name())
		}
	}
	joined := strings.Join(names, " ")
	if !strings.Contains(joined, "list_pods") || !strings.Contains(joined, "get_events") {
		t.Fatalf("the first two tool calls of every investigation must be saved, got %v", names)
	}
	if !strings.Contains(r.stderr, "Inputs :") || !strings.Contains(r.stderr, "tool outputs saved in "+dir) {
		t.Fatalf("the end-of-run note must say where the tool output went:\n%s", r.stderr)
	}
}

// A folder that already holds files is refused before anything runs, and its files are left alone.
func TestSaveToolOutputRefusesAFolderWithFiles(t *testing.T) {
	e := newEnv(t)
	dir := filepath.Join(e.work, "out")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	keep := filepath.Join(dir, "keep.txt")
	if err := os.WriteFile(keep, []byte("mine"), 0o600); err != nil {
		t.Fatal(err)
	}
	r := run(t, e.work, e.home, e.noGit, "--llm", "heuristic", "--namespace", "demo", "--dry-run", "--timeout", "60s", "--save-tool-output", dir)
	if r.code != 2 || !strings.Contains(r.stderr, "already has files") {
		t.Fatalf("want exit 2 and a plain refusal, got %d:\n%s", r.code, r.stderr)
	}
	if strings.Contains(r.stdout, "Incident report:") {
		t.Fatal("nothing may run when the folder is refused")
	}
	if b, _ := os.ReadFile(keep); string(b) != "mine" {
		t.Fatal("an existing file must never be touched")
	}
}

// With --log-file the log itself is the input. Saying so beats silently saving nothing.
func TestSaveToolOutputIsRefusedWithLogFile(t *testing.T) {
	e := newEnv(t)
	dir := filepath.Join(e.work, "out")
	r := e.logRun(t, e.noGit, "--save-tool-output", dir)
	if r.code != 2 || !strings.Contains(r.stderr, "--save-tool-output") || !strings.Contains(r.stderr, "--log-file") {
		t.Fatalf("want a refusal naming both flags, got %d:\n%s", r.code, r.stderr)
	}
	if _, err := os.Stat(dir); err == nil {
		t.Fatal("no folder may be created when the flag is refused")
	}
}

// With --server the work is done by the server, which does not hand its tool output to the client.
func TestSaveToolOutputIsRefusedWithServer(t *testing.T) {
	e := newEnv(t)
	r := run(t, e.work, e.home, e.noGit, "--server", "127.0.0.1:1", "--save-tool-output", filepath.Join(e.work, "out"))
	if r.code == 0 || !strings.Contains(r.stdout+r.stderr, "save-tool-output") {
		t.Fatalf("want a refusal naming --save-tool-output, got exit %d:\n%s%s", r.code, r.stdout, r.stderr)
	}
}
