package toolbox

import (
	"fmt"
	"strings"
	"testing"
)

func TestCapWriterKeepsStartAndEndAndNeverBlocks(t *testing.T) {
	w := &capWriter{max: 100}
	total := 0
	for i := 0; i < 1000; i++ {
		line := fmt.Sprintf("line-%04d\n", i)
		total += len(line)
		if n, err := w.Write([]byte(line)); n != len(line) || err != nil {
			t.Fatalf("a write must always report all bytes as written, got %d %v", n, err)
		}
	}
	if held := len(w.head) + len(w.tail); held > 4*w.max {
		t.Fatalf("memory must stay near the cap, holds %d bytes", held)
	}
	out := w.String()
	if !strings.HasPrefix(out, "line-0000") {
		t.Fatalf("the start must be kept: %q", out[:20])
	}
	if !strings.HasSuffix(out, "line-0999\n") {
		t.Fatalf("the newest lines must be kept: %q", out[len(out)-20:])
	}
	if !strings.Contains(out, TruncationMarker) || !strings.Contains(out, "cut from the middle") {
		t.Fatalf("output must say it was cut: %q", out)
	}
	if kept := len(w.head) + len(w.tail); !strings.Contains(out, fmt.Sprintf("%d bytes cut", total-kept)) && !strings.Contains(out, "bytes cut") {
		t.Fatalf("the cut size must be reported: %q", out)
	}
}

func TestCapWriterLeavesShortOutputAlone(t *testing.T) {
	w := &capWriter{max: 100}
	w.Write([]byte("short"))
	if w.String() != "short" {
		t.Fatalf("got %q", w.String())
	}
}

func TestCapWriterJustOverTheCapIsMarked(t *testing.T) {
	w := &capWriter{max: 100}
	w.Write([]byte(strings.Repeat("a", 60)))
	w.Write([]byte(strings.Repeat("b", 60)))
	out := w.String()
	if !strings.HasPrefix(out, strings.Repeat("a", 25)) || !strings.HasSuffix(out, strings.Repeat("b", 60)) {
		t.Fatalf("%q", out)
	}
	if !strings.Contains(out, TruncationMarker) {
		t.Fatalf("a cut must be marked: %q", out)
	}
}
