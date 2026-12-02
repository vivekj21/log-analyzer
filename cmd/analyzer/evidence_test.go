package main

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"k8s-log-analyzer/internal/protocol"
)

func TestPrepareEvidenceDir(t *testing.T) {
	base := t.TempDir()

	fresh := filepath.Join(base, "new", "deeper")
	if err := prepareEvidenceDir(fresh); err != nil {
		t.Fatalf("a new folder must be accepted: %v", err)
	}
	if runtime.GOOS != "windows" {
		if info, err := os.Stat(fresh); err != nil || info.Mode().Perm() != 0o700 {
			t.Fatalf("the folder must be private to the owner (0700): %v %v", info, err)
		}
	}
	if err := prepareEvidenceDir(fresh); err != nil {
		t.Fatalf("an empty folder must be accepted: %v", err)
	}

	if err := os.WriteFile(filepath.Join(fresh, "old.txt"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	err := prepareEvidenceDir(fresh)
	if err == nil || !strings.Contains(err.Error(), "already has files") {
		t.Fatalf("a folder with files in it must be refused, so nothing is overwritten: %v", err)
	}

	file := filepath.Join(base, "afile")
	if werr := os.WriteFile(file, []byte("x"), 0o600); werr != nil {
		t.Fatal(werr)
	}
	if err := prepareEvidenceDir(file); err == nil || !strings.Contains(err.Error(), "is a file") {
		t.Fatalf("a file must be refused: %v", err)
	}
	if err := prepareEvidenceDir("  "); err == nil {
		t.Fatal("an empty name must be refused")
	}
}

func TestEvidenceFileNameIsSafeAndOrdered(t *testing.T) {
	cases := map[string]string{
		"list_pods":          "01-list_pods.txt",
		"../../etc/passwd":   "01-______etc_passwd.txt",
		"":                   "01-tool.txt",
		"get events; rm -rf": "01-get_events__rm_-rf.txt",
	}
	for in, want := range cases {
		if got := evidenceFileName(1, in); got != want {
			t.Errorf("evidenceFileName(1, %q) = %q, want %q", in, got, want)
		}
		if strings.ContainsAny(evidenceFileName(1, in), `/\`) {
			t.Errorf("a file name must never hold a path separator: %q", evidenceFileName(1, in))
		}
	}
	long := evidenceFileName(12, strings.Repeat("a", 200))
	if len(long) != len("12-.txt")+40 {
		t.Errorf("a long tool name must be cut to 40 characters: %q", long)
	}
}

func TestEvidenceSaverWritesEachOutputInOrder(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "ev")
	if err := prepareEvidenceDir(dir); err != nil {
		t.Fatal(err)
	}
	s := &evidenceSaver{dir: dir}
	s.save("id1", []protocol.FetchResponsePayload{
		{ToolName: "list_pods", Output: "NAME READY\nweb-1 0/1"},
		{ToolName: "get_events", Output: "Warning OOMKilled\n"},
		{ToolName: "get_pod_logs", Output: "partial", Error: "container not found"},
	})
	files, failed := s.result()
	if files != 3 || failed {
		t.Fatalf("want 3 files and no failure, got %d %v", files, failed)
	}
	want := map[string]string{
		"01-list_pods.txt":    "NAME READY\nweb-1 0/1\n",
		"02-get_events.txt":   "Warning OOMKilled\n",
		"03-get_pod_logs.txt": "partial\n[error from the tool] container not found\n",
	}
	for name, content := range want {
		path := filepath.Join(dir, name)
		got, err := os.ReadFile(path)
		if err != nil || string(got) != content {
			t.Errorf("%s: got %q (%v), want %q", name, got, err, content)
		}
		if runtime.GOOS != "windows" {
			if info, _ := os.Stat(path); info == nil || info.Mode().Perm() != 0o600 {
				t.Errorf("%s must be readable only by the owner (0600)", name)
			}
		}
	}
	entries, _ := os.ReadDir(dir)
	if len(entries) != 3 {
		t.Errorf("exactly the three outputs must be saved, found %d files", len(entries))
	}
}

func TestEvidenceSaverReportsAFailureInsteadOfHidingIt(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "gone")
	s := &evidenceSaver{dir: dir} // the folder does not exist, so writing must fail
	s.save("id1", []protocol.FetchResponsePayload{{ToolName: "list_pods", Output: "x"}})
	if files, failed := s.result(); files != 0 || !failed {
		t.Fatalf("a failed write must be reported: files=%d failed=%v", files, failed)
	}
}
