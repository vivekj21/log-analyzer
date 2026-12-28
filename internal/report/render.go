package report

import (
	"encoding/json"
	"fmt"
	"regexp"
	"strings"
)

// categoryToken is the machine-readable line other tools read (the eval, Git). Free text must
// never contain it, or a log line quoted as evidence could be read as the answer.
// FeedbackLine is printed at the end of every report. It is written by the program, never by the model.
const FeedbackLine = "Wrong or unhelpful? Please tell us: https://github.com/vivekj21/log-analyzer/issues/new/choose"

var categoryToken = regexp.MustCompile(`(?i)ROOT_CAUSE_CATEGORY`)

// safe makes model-written prose harmless to show as Markdown: the category token is disarmed, HTML is
// turned into text so no tag, comment or autolink gets through, and link and image syntax is broken so the text
// cannot become a clickable link that looks like trusted guidance.
func safe(s string) string {
	s = categoryToken.ReplaceAllString(s, "ROOT CAUSE CATEGORY")
	s = strings.NewReplacer("<", "&lt;", "](", "] (", "![", "! [").Replace(s)
	return s
}

// safeCode is safe for text shown inside a one-line code span. A backtick would end the span and let
// the rest be read as Markdown, so it is replaced; the span itself shows everything else as it is.
func safeCode(s string) string {
	s = categoryToken.ReplaceAllString(s, "ROOT CAUSE CATEGORY")
	return strings.NewReplacer("`", "'", "\n", " ", "\r", " ").Replace(s)
}

// Untrusted shows model text that has not been checked against the log (the --log-file answer) as a
// labelled, fenced block. Inside a fence nothing is rendered: no link, image, HTML or heading is live.
// The fence is longer than any run of backticks in the text, so the text cannot close it early.
func Untrusted(text string) string {
	text = categoryToken.ReplaceAllString(strings.TrimSpace(text), "ROOT CAUSE CATEGORY")
	run, longest := 0, 0
	for _, c := range text {
		if c == '`' {
			run++
			if run > longest {
				longest = run
			}
		} else {
			run = 0
		}
	}
	fence := strings.Repeat("`", max(3, longest+1))
	return "_Model output, not checked against the log. Treat commands and links in it as suggestions to verify, not as findings._\n\n" +
		fence + "text\n" + text + "\n" + fence + "\n"
}

// JSON returns the report as indented JSON.
func (r Report) JSON() ([]byte, error) { return json.MarshalIndent(r, "", "  ") }

func (r Report) checkLine() string {
	c := r.EvidenceCheck
	switch c.Result {
	case "verified":
		return fmt.Sprintf("%d of %d quoted lines found in the tool output", c.Verified, c.Quoted)
	case "partial", "failed":
		return fmt.Sprintf("only %d of %d quoted lines found in the tool output", c.Verified, c.Quoted)
	case "unquoted":
		return "not checked (the model quoted no lines)"
	default:
		if c.Quoted > 0 {
			return fmt.Sprintf("%d of %d quoted lines found in the tool output", c.Verified, c.Quoted)
		}
		return "not needed for this answer"
	}
}

// Markdown renders the report for people. The answer comes first; the last line is the
// machine-readable category.
func (r Report) Markdown() string {
	var b strings.Builder
	fmt.Fprintf(&b, "# Incident report: %s\n\n", r.Category)
	conf := r.Confidence
	if conf == "" {
		conf = "not stated"
	}
	fmt.Fprintf(&b, "**Confidence:** %s · **Evidence check:** %s\n\n", conf, r.checkLine())
	if support := r.DiagnosticSupport; support.Result != "" {
		fmt.Fprintf(&b, "**Diagnostic support:** %s", support.Result)
		if support.Source != nil && support.Source.InvocationID != "" {
			fmt.Fprintf(&b, " (`%s`, invocation `%s`)", safeCode(support.Source.Tool), safeCode(support.Source.InvocationID))
		}
		b.WriteString("\n\n")
	}
	fmt.Fprintf(&b, "## Why\n%s\n", safe(r.Summary))

	if len(r.Evidence) > 0 {
		b.WriteString("\n## Evidence\n")
		for _, e := range r.Evidence {
			tool := ""
			if e.Tool != "" {
				tool = "`" + safeCode(e.Tool) + "`: "
			}
			switch {
			case !e.Quoted:
				fmt.Fprintf(&b, "- %s%s (not quoted, not checked)\n", tool, safe(e.Line))
			case e.Verified:
				fmt.Fprintf(&b, "- %s`%s` ✔", tool, safeCode(e.Line))
				for _, source := range e.Sources {
					if source.InvocationID != "" {
						fmt.Fprintf(&b, " [`%s` `%s`]", safeCode(source.Tool), safeCode(source.InvocationID))
					}
				}
				b.WriteByte('\n')
			default:
				fmt.Fprintf(&b, "- %s`%s` ✘ not found in the tool output\n", tool, safeCode(e.Line))
			}
		}
	}
	if len(r.RuledOut) > 0 {
		b.WriteString("\n## Ruled out\n")
		for _, x := range r.RuledOut {
			if x.Category != "" {
				fmt.Fprintf(&b, "- %s: %s\n", x.Category, safe(x.Why))
			} else {
				fmt.Fprintf(&b, "- %s\n", safe(x.Why))
			}
		}
	}
	if len(r.Recommendations) > 0 {
		b.WriteString("\n## What to do\n")
		for i, s := range r.Recommendations {
			fmt.Fprintf(&b, "%d. %s\n", i+1, safe(s))
		}
	}
	if r.NextCommand != "" {
		b.WriteString("\n## Next command (suggested by the model; read it before you run it; this tool never runs it)\n")
		fmt.Fprintf(&b, "`%s`\n", safeCode(r.NextCommand))
	}
	if len(r.Notes) > 0 {
		b.WriteString("\n## Notes\n")
		for _, n := range r.Notes {
			fmt.Fprintf(&b, "- %s\n", safe(n))
		}
	}
	b.WriteString("\n---\n")
	fmt.Fprintf(&b, "Investigation %s · namespace %s", r.ID, r.Namespace)
	if r.Service != "" {
		fmt.Fprintf(&b, " · service %s", r.Service)
	}
	fmt.Fprintf(&b, " · %ds · %d tool calls", r.DurationSeconds, r.ToolCalls)
	if len(r.Tools) > 0 {
		fmt.Fprintf(&b, " (%s)", strings.Join(r.Tools, ", "))
	}
	b.WriteString(" · data was masked before the model saw it\n")
	if r.Symptom != "" {
		fmt.Fprintf(&b, "Symptom: %s\n", safe(r.Symptom))
	}
	b.WriteString(FeedbackLine + "\n")
	fmt.Fprintf(&b, "\nROOT_CAUSE_CATEGORY: %s\n", r.Category)
	return b.String()
}
