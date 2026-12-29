package agent

import (
	"strings"
	"unicode"

	"k8s-log-analyzer/internal/redact"
)

// MaxSymptom is the longest symptom text (in characters) that reaches the model.
const MaxSymptom = 500

const noSymptom = "No specific symptom was given."

// MaskText scans the complete original field before flattening multiline
// secrets or cutting through credentials. Normalization can also reveal a
// match (for example a custom phrase separated by tabs).
func MaskText(s string, max int) string {
	_, line := maskField(s)
	return limitText(line, max)
}

// MaskForTransport keeps line breaks and the entire field available to
// server-side rules unless normalization reveals additional sensitive text.
func MaskForTransport(s string) string {
	wire, _ := maskField(s)
	return wire
}

func maskField(s string) (wire, normalized string) {
	masked := redact.Redact(s)
	line := singleLine(masked)
	if line != masked {
		if safe := redact.Redact(line); safe != line {
			// Flattening could defeat a server-only multiline rule.
			// Withhold this exceptional field on the wire.
			if strings.ContainsAny(masked, "\r\n\u2028\u2029") {
				return "[REDACTED]", safe
			}
			return safe, safe
		}
	}
	return masked, line
}

// CleanText formats already masked text for a prompt or report. Control characters and
// line breaks become spaces, runs of spaces collapse, and the length is capped. One line of
// text cannot fake a heading or a delimiter line.
func CleanText(s string, max int) string {
	return limitText(singleLine(s), max)
}

func singleLine(s string) string {
	var b strings.Builder
	for _, r := range s {
		if unicode.IsControl(r) || r == '\u2028' || r == '\u2029' {
			r = ' '
		}
		b.WriteRune(r)
	}
	return strings.Join(strings.Fields(b.String()), " ")
}

func limitText(out string, max int) string {
	if rs := []rune(out); len(rs) > max {
		out = string(rs[:max])
	}
	return out
}
