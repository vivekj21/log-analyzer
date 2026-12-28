package observation

import (
	"regexp"
	"strings"
)

// Keep the failure and the configuration subject together. A generic panic,
// a startup line or a setting name alone does not explain a restart.
var configFailure = regexp.MustCompile(`\b(?:` +
	`invalid config(?:uration)?|configuration (?:validation failed|error)|` +
	`(?:cannot|failed to) (?:parse|load|read) config(?:uration|map)?|` +
	`missing required (?:config(?:uration)?|environment variable|setting)|` +
	`required (?:setting|environment variable) [a-z0-9_.-]+ (?:is )?(?:missing|empty|not set|unset)` +
	`)\b`)

// SupportsConfigFailure receives a case/space-normalized source line and quote.
// A failure must be inside the quote. Inspect the source around that same
// occurrence so omitting a negation or zero count cannot create support.
func SupportsConfigFailure(line, quote string) bool {
	if quote == "" || !strings.Contains(line, quote) {
		return false
	}
	matches := configFailure.FindAllStringIndex(line, -1)
	for i, m := range matches {
		start, end := m[0], m[1]
		// A quote that includes this signal must start in [end-len(quote),start].
		if len(quote) < end-start || !strings.Contains(line[max(0, end-len(quote)):min(len(line), start+len(quote))], quote) {
			continue
		}
		left, right := contextBounds(line, matches, i)
		before, after := line[left:start], line[end:right]
		if interpret(before, line[start:end], after) == affirmative && !dismissed(after) {
			return true
		}
	}
	return false
}

// An error name may refer to a check, a cleared condition or a false flag.
func dismissed(after string) bool {
	fields := words(after)
	for i, field := range fields[:min(4, len(fields))] {
		switch field {
		case "resolved", "cleared", "fixed", "recovered", "passed", "handling", "simulation", "example":
			return true
		case "detected", "observed", "present", "reported":
			if i+1 < len(fields) {
				if v, known := value(fields[i+1]); known && v != affirmative {
					return true
				}
			}
		}
	}
	return false
}
