// Package observation interprets individual observations, not incident severity.
package observation

import (
	"encoding/json"
	"regexp"
	"strconv"
	"strings"
)

var (
	memory         = regexp.MustCompile(`(?i)\b(OOMKilled|OutOfMemory(Error)?|oom-killer|memory limit exceeded|cgroup out of memory|out of memory: (kill|killed) process)\b`)
	disk           = regexp.MustCompile(`(?i)\b(ENOSPC|no space left on device|read-only file system|DiskPressure)\b`)
	crashLoop      = regexp.MustCompile(`(?i)\b(CrashLoopBackOff|back-off restarting failed container)\b`)
	runtimeFailure = regexp.MustCompile(`(?i)\b(panic|fatal error|NullPointerException)\b|\btraceback \(most recent call last\)`)
	clause         = regexp.MustCompile(`(?i)[;,\n]|\.\s+|\s+(and|but|however|then)\s+`)
	windowUnit     = regexp.MustCompile(`^[0-9]*(s|m|h|d|seconds?|minutes?|hours?|days?)$`)
	readyColumn    = regexp.MustCompile(`\b[0-9]+/[0-9]+\s+$`)
)

type verdict uint8

const (
	ambiguous verdict = iota
	negative
	affirmative
)

// Only affirmative observations can be cited by a diagnosis. A signal, exit
// code or generic stack trace alone does not establish any of these causes.
func Memory(line string) string  { return evidence(line, memory) }
func Disk(line string) bool      { return evidence(line, disk) != "" || diskCondition(line) }
func CrashLoop(line string) bool { return evidence(line, crashLoop) != "" }
func Panic(line string) string   { return evidence(line, runtimeFailure) }

// Match each occurrence independently. Bound context even for a single very
// long line, and never let a qualifier cross another occurrence of the signal.
func evidence(line string, pattern *regexp.Regexp) string {
	matches := pattern.FindAllStringIndex(line, -1)
	for i, m := range matches {
		start, end := m[0], m[1]
		left, right := contextBounds(line, matches, i)
		if interpret(line[left:start], line[start:end], line[end:right]) != affirmative {
			continue
		}
		if right-left > 200 {
			return line[start:end]
		}
		return strings.TrimSpace(line[left:right])
	}
	return ""
}

// contextBounds keeps qualifiers local to a clause and a single occurrence.
func contextBounds(line string, matches [][]int, i int) (int, int) {
	const contextBytes = 128
	start, end := matches[i][0], matches[i][1]
	left, right := max(0, start-contextBytes), min(len(line), end+contextBytes)
	if i > 0 {
		left = max(left, matches[i-1][1])
	}
	if i+1 < len(matches) {
		right = min(right, matches[i+1][0])
	}
	if cuts := clause.FindAllStringIndex(line[left:start], -1); len(cuts) > 0 {
		left += cuts[len(cuts)-1][1]
	}
	if cut := clause.FindStringIndex(line[end:right]); cut != nil {
		right = end + cut[0]
	}
	return left, right
}

// Split punctuation used by text logs, key=value counters and quoted JSON fields.
func words(s string) []string {
	return strings.FieldsFunc(strings.ToLower(s), func(r rune) bool {
		return strings.ContainsRune(" \t\r\n:=\"'()[]{}", r)
	})
}

// Decode only the Kubernetes condition shapes we support. Never associate
// a status with a type from a neighboring condition.
type condition struct {
	Type   string
	Status string
}

func diskCondition(line string) bool {
	if !strings.Contains(line, "DiskPressure") || !strings.Contains(line, `"status"`) {
		return false
	}
	var obj struct {
		Type       string
		Status     json.RawMessage
		Conditions []condition
	}
	if json.Unmarshal([]byte(line), &obj) != nil {
		return false
	}
	if obj.Type == "DiskPressure" && string(obj.Status) == `"True"` {
		return true
	}
	if len(obj.Status) > 0 && obj.Status[0] == '{' {
		var status struct{ Conditions []condition }
		if json.Unmarshal(obj.Status, &status) == nil {
			obj.Conditions = status.Conditions
		}
	}
	for _, c := range obj.Conditions {
		if c.Type == "DiskPressure" && c.Status == "True" {
			return true
		}
	}
	return false
}

func interpret(before, signal, after string) verdict {
	name := strings.ToLower(signal)
	// A logfmt reason assignment begins its own observation.
	if strings.HasSuffix(strings.ToLower(before), " reason=") &&
		(runtimeFailure.MatchString(before) || memory.MatchString(before) || disk.MatchString(before) || crashLoop.MatchString(before)) {
		before = "reason="
	}
	prefix := words(before)
	for i := len(prefix) - 1; i >= max(0, len(prefix)-6); i-- {
		switch prefix[i] {
		case "no", "not", "never", "without", "zero", "neither":
			return negative
		case "possible", "possibly", "suspected", "maybe", "if", "check", "checking", "example", "simulate", "simulated", "test", "whether", "documentation", "monitoring", "tutorial", "hypothetical":
			return ambiguous
		case "0":
			if i == len(prefix)-1 && !strings.Contains(before, "=") {
				return negative
			}
		}
	}
	// A condition type is a label. Its status may be in another field.
	if len(prefix) > 0 && prefix[len(prefix)-1] == "type" {
		return ambiguous
	}
	after = strings.TrimSpace(after)
	if strings.HasPrefix(after, "?") {
		return ambiguous
	}
	suffix := words(after)
	// A panic payload can start with a word like "no" or "unknown".
	// Only a standalone value or a named counter should be treated as such.
	if (name == "panic" || name == "fatal error") && strings.HasPrefix(after, ":") && len(suffix) > 1 {
		switch suffix[0] {
		case "in", "over", "during", "within", "last", "past":
			return counter(suffix)
		case "detected", "reported", "observed", "present":
			// A runtime message may itself describe what was detected.
			if _, known := value(suffix[1]); known {
				return counter(suffix)
			}
			switch suffix[1] {
			case "in", "over", "during", "within", "last", "past", "count", "events", "errors":
				return counter(suffix)
			}
			return affirmative
		case "not":
			if suffix[1] == "implemented" {
				return affirmative
			}
			return negative
		case "count", "events", "errors", "total", "occurrences":
			return counter(suffix)
		}
		if v, known := value(suffix[0]); known && v == negative && suffix[0] != "no" {
			return negative
		}
		return affirmative
	}
	// In kubectl rows the number after STATUS counts restarts, not occurrences.
	if readyColumn.MatchString(before) && len(suffix) > 0 {
		if _, err := strconv.ParseUint(suffix[0], 10, 64); err == nil {
			return affirmative
		}
	}
	if len(suffix) > 0 {
		switch suffix[0] {
		case "observed", "reported", "occurred", "detected", "present", "events", "event", "errors", "error", "count", "occurrences", "failures", "total", "in", "over", "during", "within", "last", "past":
			return counter(suffix)
		case "is", "was", "were", "are":
			return counter(suffix[1:])
		}
		if v, known := value(suffix[0]); known {
			return v
		}
	}
	switch name {
	case "panic", "fatal error":
		// A runtime diagnostic carries a message. Plain mentions are inconclusive.
		if !strings.HasPrefix(after, ":") || len(suffix) == 0 {
			return ambiguous
		}
	case "oomkilled", "diskpressure", "crashloopbackoff", "enospc":
		// A bare status, named reason or observed failure is evidence. Avoid
		// promoting arbitrary prose (e.g. documentation) to a status.
		if len(suffix) > 0 {
			switch suffix[0] {
			case "restarting", "back-off", "restartcount", "exitcode":
				return affirmative
			}
			if name == "enospc" && strings.HasPrefix(after, ":") {
				return affirmative
			}
			if name == "oomkilled" && strings.HasPrefix(after, ")") {
				return affirmative
			}
			return ambiguous
		}
		if strings.HasPrefix(after, "=") {
			return ambiguous
		}
	}
	return affirmative
}

// Consume the counter label and optional window in order. Stop at the first
// reading or unrecognized field so a clock or unrelated metric cannot win.
func counter(fields []string) verdict {
	window := false
	for i, word := range fields {
		if i >= 10 {
			return ambiguous
		}
		switch word {
		case "events", "event", "errors", "error", "count", "occurrences", "failures", "total", "is", "was", "were", "are":
			continue
		case "in", "over", "during", "within", "last", "past", "previous", "the":
			window = true
			continue
		}
		if window {
			if windowUnit.MatchString(word) {
				window = false
				continue
			}
			if _, err := strconv.ParseUint(word, 10, 64); err == nil {
				continue
			}
			return ambiguous
		}
		switch word {
		case "observed", "reported", "occurred", "detected", "present":
			if i == len(fields)-1 {
				return affirmative
			}
			switch fields[i+1] {
			case "on", "by", "at", "for":
				return affirmative
			}
			continue
		}
		v, _ := value(word)
		return v
	}
	return ambiguous
}

func value(word string) (verdict, bool) {
	word = strings.TrimSuffix(word, ".")
	switch word {
	case "false", "none", "absent", "not", "never", "zero", "off", "disabled", "no":
		return negative, true
	case "maybe", "unknown", "null", "pending", "unavailable", "n/a", "possible", "suspected", "?":
		return ambiguous, true
	case "true", "detected", "present":
		return affirmative, true
	}
	if len(word) == 0 || word[0] < '0' || word[0] > '9' {
		return ambiguous, false
	}
	n, err := strconv.ParseFloat(word, 64)
	if err != nil {
		return ambiguous, false
	}
	if n == 0 {
		return negative, true
	}
	return affirmative, true
}
