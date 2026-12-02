package main

import (
	"fmt"
	"log"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"

	"k8s-log-analyzer/internal/protocol"
)

// evidenceSaver keeps a copy of the tool output an investigation collected (--save-tool-output). In the code it is
// called "evidence"; to people it is "tool output", because the report's own "Evidence" section means the quoted lines.
// The text is the same masked text the analysis is built from, so a person can see exactly what
// the model was shown, and a later tool (for example an evaluation of a second opinion) can reuse it.
type evidenceSaver struct {
	dir string

	mu     sync.Mutex
	files  int
	failed bool
}

// prepareEvidenceDir makes sure DIR is a place where nothing can be overwritten or mixed up:
// it must not exist yet, or be an empty folder. It is created private (only the owner can read it),
// because the text, although masked, still describes a real system.
func prepareEvidenceDir(dir string) error {
	if strings.TrimSpace(dir) == "" {
		return fmt.Errorf("--save-tool-output needs a folder name, for example --save-tool-output ./evidence")
	}
	info, err := os.Stat(dir)
	switch {
	case err == nil && !info.IsDir():
		return fmt.Errorf("--save-tool-output %q is a file. Give a folder name", dir)
	case err == nil:
		entries, rerr := os.ReadDir(dir)
		if rerr != nil {
			return fmt.Errorf("--save-tool-output %q cannot be read: %v", dir, rerr)
		}
		if len(entries) > 0 {
			return fmt.Errorf("--save-tool-output %q already has files in it. Give a new or empty folder, so nothing is overwritten or mixed up", dir)
		}
		return nil
	case os.IsNotExist(err):
		if merr := os.MkdirAll(dir, 0o700); merr != nil {
			return fmt.Errorf("--save-tool-output %q cannot be created: %v", dir, merr)
		}
		return nil
	default:
		return fmt.Errorf("--save-tool-output %q cannot be used: %v", dir, err)
	}
}

var unsafeNameChars = regexp.MustCompile(`[^A-Za-z0-9_-]`)

// evidenceFileName is "01-list_pods.txt": the order the output arrived in, then the tool.
func evidenceFileName(n int, tool string) string {
	tool = unsafeNameChars.ReplaceAllString(tool, "_")
	if len(tool) > 40 {
		tool = tool[:40]
	}
	if tool == "" {
		tool = "tool"
	}
	return fmt.Sprintf("%02d-%s.txt", n, tool)
}

// save is the function the Producer calls when an investigation ends.
func (s *evidenceSaver) save(_ string, evidence []protocol.FetchResponsePayload) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for i, ev := range evidence {
		text := ev.Output
		if ev.Error != "" {
			text += "\n[error from the tool] " + ev.Error
		}
		if !strings.HasSuffix(text, "\n") {
			text += "\n"
		}
		name := filepath.Join(s.dir, evidenceFileName(i+1, ev.ToolName))
		if err := os.WriteFile(name, []byte(text), 0o600); err != nil {
			if !s.failed {
				log.Printf("[Tool output] WARNING: the tool output was NOT fully saved: %v. The report is not affected.", err)
			}
			s.failed = true
			return
		}
		s.files++
	}
}

// result says how many files were written and whether anything went wrong.
func (s *evidenceSaver) result() (files int, failed bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.files, s.failed
}
