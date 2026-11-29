package agent

import (
	"strings"
	"unicode"
)

// MaxSymptom is the longest symptom text (in characters) that reaches the model.
const MaxSymptom = 500

const noSymptom = "No specific symptom was given."

// CleanText makes untrusted text safe to put in a prompt or a report: control characters and
// line breaks become spaces, runs of spaces collapse, and the length is capped. One line of
// text cannot fake a heading or a delimiter line.
func CleanText(s string, max int) string {
	var b strings.Builder
	for _, r := range s {
		if unicode.IsControl(r) || r == '\u2028' || r == '\u2029' {
			r = ' '
		}
		b.WriteRune(r)
	}
	out := strings.Join(strings.Fields(b.String()), " ")
	if rs := []rune(out); len(rs) > max {
		out = string(rs[:max])
	}
	return out
}
