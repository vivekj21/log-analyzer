// Package observation recognizes affirmative signals in individual log lines.
// Callers decide severity, follow-up collection and report wording.
package observation

import (
	"regexp"
	"strings"
)

var (
	memory    = regexp.MustCompile(`(?i)\b(OOMKilled|OutOfMemory(Error)?|oom-killer|memory limit exceeded|cgroup out of memory|out of memory: (kill|killed) process)\b`)
	disk      = regexp.MustCompile(`(?i)\b(ENOSPC|no space left on device|read-only file system|DiskPressure)\b`)
	crashLoop = regexp.MustCompile(`(?i)\b(CrashLoopBackOff|back-off restarting failed container)\b`)

	// Check the immediate context of each occurrence. In particular, the "no"
	// in "no space left on device" is part of the signal itself.
	negativeBefore = regexp.MustCompile(`(?i)(\b(no|not|never|without|zero)|(^|\s)0)(\s+(signs? of|evidence of|any|reported|detected|observed|recent|new))?\s+["']?$`)
	// A bare number after a pod status can be the RESTARTS column.
	negativeAfter = regexp.MustCompile(`(?i)^["']?(\s+(events?|errors?|count|occurrences?|total|failures?))*(\s+(is|was|were|are))?(` +
		`(\s*[:=]\s*|\s+)["']?(false|none|absent|not|never|zero)\b|` +
		`\s*[:=]\s*["']?0+(\.0+)?(\s|["',;}]|$)|` +
		`\s+0+(\.0+)?(\s*$|[,;}]))`)
)

// Memory returns the matching evidence, or an empty string. A signal or
// exit status alone does not identify what caused a process to terminate.
func Memory(line string) string  { return affirmative(line, memory) }
func Disk(line string) bool      { return affirmative(line, disk) != "" }
func CrashLoop(line string) bool { return affirmative(line, crashLoop) != "" }

func affirmative(line string, pattern *regexp.Regexp) string {
	previous := 0
	for _, match := range pattern.FindAllStringIndex(line, -1) {
		start, end := match[0], match[1]
		before, after := line[previous:start], line[end:]
		previous = end
		if negativeBefore.MatchString(before) || negativeAfter.MatchString(after) {
			continue
		}
		// Keep the cited observation even if an earlier clause was negated
		// or a very long prefix would push the match beyond the report limit.
		left := strings.LastIndexAny(line[:start], ";,") + 1
		right := len(line)
		if i := strings.IndexAny(line[end:], ";,"); i >= 0 {
			right = end + i
		}
		if right-left > 200 {
			return line[start:end]
		}
		return strings.TrimSpace(line[left:right])
	}
	return ""
}
