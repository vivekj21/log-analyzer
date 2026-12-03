// Package report turns the model's free-text answer into a structured incident report.
//
// The report has two views of the same data: Markdown for people and JSON for programs.
// Both come from one Report value, so they cannot disagree.
//
// It also runs one cheap, deterministic check: every line the model quotes as evidence
// (written between backticks) must really appear in the tool output that was collected.
// A quoted line that is not there is marked, and a fault answer whose quoted lines are all
// missing is not trusted: it becomes CANNOT_DETERMINE.
package report

import (
	"regexp"
	"strings"
	"time"

	"k8s-log-analyzer/internal/llm"
	"k8s-log-analyzer/internal/rootcause"
)

// Output is what one tool returned (already masked, the same text the model saw).
type Output struct {
	Tool string
	Text string
}

// Input is everything Build needs besides the model's answer.
type Input struct {
	ID, Namespace, Service, Symptom string
	Duration                        time.Duration
	Outputs                         []Output
}

// Evidence is one evidence item from the model's answer.
type Evidence struct {
	Tool     string `json:"tool,omitempty"`
	Line     string `json:"line"`
	Quoted   bool   `json:"quoted"`   // the model put the line between backticks
	Verified bool   `json:"verified"` // a quoted line was found in the tool output
}

// RuledOut is a cause the model says the data does not support.
type RuledOut struct {
	Category string `json:"category"`
	Why      string `json:"why"`
}

// Claim keeps what the model originally said when the report changed it.
type Claim struct {
	Category   string `json:"category"`
	Confidence string `json:"confidence,omitempty"`
	Summary    string `json:"summary,omitempty"`
}

// Check summarises the evidence check.
type Check struct {
	Result   string `json:"result"` // verified, partial, failed, unsupported, unquoted, not_needed
	Quoted   int    `json:"quoted"`
	Verified int    `json:"verified"`
}

// Report is the structured incident report.
type Report struct {
	ID              string     `json:"id"`
	Namespace       string     `json:"namespace"`
	Service         string     `json:"service,omitempty"`
	Symptom         string     `json:"symptom"`
	Category        string     `json:"category"`
	Confidence      string     `json:"confidence,omitempty"`
	Summary         string     `json:"summary"`
	Evidence        []Evidence `json:"evidence"`
	EvidenceCheck   Check      `json:"evidence_check"`
	RuledOut        []RuledOut `json:"ruled_out,omitempty"`
	Recommendations []string   `json:"recommendations,omitempty"`
	NextCommand     string     `json:"next_command,omitempty"`
	Notes           []string   `json:"notes,omitempty"`
	ModelClaim      *Claim     `json:"model_claim,omitempty"` // set only when the check changed the answer
	ToolCalls       int        `json:"tool_calls"`
	Tools           []string   `json:"tools,omitempty"`
	DurationSeconds int        `json:"duration_s"`
}

// minQuote is the shortest quoted line that counts. A one- or two-letter quote would match anything.
const minQuote = 4

var (
	spanRe     = regexp.MustCompile("`([^`\n]+)`")
	toolPrefix = regexp.MustCompile(`^\*{0,2}([a-z][a-z0-9_]*)\*{0,2}\s*:\s*`)
	// some models write the tool name itself in backticks: - `describe_pod`: `State: Waiting`
	quotedToolPrefix = regexp.MustCompile("^\\*{0,2}`([a-z][a-z0-9_]*)`\\*{0,2}\\s*[:\\-\u2013\u2014]\\s*")
	// a shell word or a "$" in front of the command, left over from a code block
	shellPrefix = regexp.MustCompile(`^(?:(?:bash|sh|zsh|shell|console)\s+|\$\s+)(kubectl\s)`)
	bulletRe    = regexp.MustCompile(`^\s*(?:[-*•]|\d+[.)])\s+(.*)$`)
	ruledRe     = regexp.MustCompile(`^\s*([A-Z][A-Z_]{2,})\s*[:\-–—]\s*(.*)$`)
)

// Parsed is what Parse reads out of the model's text.
type Parsed struct {
	Category        string
	Confidence      string // HIGH, MEDIUM, LOW or ""
	Summary         string
	Evidence        []string
	RuledOut        []string
	Recommendations []string
	NextCommand     string
	Injection       string // what the model said about instructions hidden in the data
}

// Parse reads the sections of the model's answer. It accepts the plain form ("Evidence:") and
// the markdown form ("**Evidence:**" or "## Evidence"). Anything it cannot find stays empty.
func Parse(raw string) Parsed {
	p := Parsed{Category: finalCategory(raw)}
	section, inline := "", ""
	var lines []string
	flush := func() {
		if section != "" {
			p.assign(section, inline, lines)
		}
		section, inline, lines = "", "", nil
	}
	for _, l := range strings.Split(strings.ReplaceAll(raw, "\r\n", "\n"), "\n") {
		if name, rest, ok := header(l); ok {
			flush()
			section, inline = name, rest
			continue
		}
		if strings.Contains(strings.ToUpper(l), "ROOT_CAUSE_CATEGORY") {
			continue
		}
		if section != "" {
			lines = append(lines, l)
		}
	}
	flush()
	return p
}

var categoryLineRe = regexp.MustCompile(`(?i)ROOT_CAUSE_CATEGORY[:\s*]*([A-Z_]+)`)

// finalCategory returns the LAST valid ROOT_CAUSE_CATEGORY line: the prompt asks for it as the
// closing line, and an earlier mention (for example a quoted log line) must not outrank it.
// With no valid line it falls back to rootcause.Category.
func finalCategory(raw string) string {
	last := ""
	for _, m := range categoryLineRe.FindAllStringSubmatch(raw, -1) {
		c := strings.ToUpper(m[1])
		for _, k := range llm.AllCategories {
			if c == k {
				last = c
			}
		}
	}
	if last != "" {
		return last
	}
	return rootcause.Category(raw)
}

var sectionNames = []string{"root cause", "confidence", "evidence", "ruled out", "recommendations", "next command", "possible prompt injection"}

// header says whether l starts a section, and returns the section name and any text after the colon.
func header(l string) (name, rest string, ok bool) {
	t := strings.TrimLeft(l, " \t>")
	heading := strings.HasPrefix(t, "#")
	t = strings.TrimLeft(t, "# \t*_")
	low := strings.ToLower(t)
	for _, n := range sectionNames {
		if !strings.HasPrefix(low, n) {
			continue
		}
		after := strings.TrimLeft(t[len(n):], "*_ \t")
		if strings.HasPrefix(after, ":") {
			return n, strings.Trim(after[1:], "*_ \t"), true
		}
		if heading && after == "" {
			return n, "", true
		}
	}
	return "", "", false
}

func (p *Parsed) assign(section, inline string, lines []string) {
	body := make([]string, 0, len(lines)+1)
	if inline != "" {
		body = append(body, inline)
	}
	body = append(body, lines...)
	switch section {
	case "root cause":
		p.Summary = strings.TrimSpace(strings.Join(nonEmpty(body), " "))
	case "confidence":
		up := strings.ToUpper(strings.Join(body, " "))
		for _, c := range []string{"HIGH", "MEDIUM", "LOW"} {
			if strings.Contains(up, c) {
				p.Confidence = c
				break
			}
		}
	case "evidence":
		p.Evidence = items(body)
	case "ruled out":
		p.RuledOut = items(body)
	case "recommendations":
		p.Recommendations = items(body)
	case "next command":
		p.NextCommand = cleanNextCommand(strings.Join(nonEmpty(body), " "))
	case "possible prompt injection":
		p.Injection = strings.TrimSpace(strings.Join(nonEmpty(body), " "))
	}
}

// cleanNextCommand takes the command out of whatever the model wrapped it in: one backtick pair,
// a fenced code block (with or without a language word), or a leading "bash" or "$".
func cleanNextCommand(raw string) string {
	t := strings.TrimSpace(raw)
	if strings.HasPrefix(t, "```") {
		t = strings.TrimSpace(strings.Trim(t, "`"))
	} else if m := spanRe.FindStringSubmatch(t); m != nil {
		t = m[1]
	}
	t = strings.Trim(t, "` ")
	return shellPrefix.ReplaceAllString(t, "$1")
}

func nonEmpty(in []string) []string {
	var out []string
	for _, s := range in {
		if s = strings.TrimSpace(s); s != "" {
			out = append(out, s)
		}
	}
	return out
}

// items splits list lines into entries. A line that is not a bullet continues the previous entry.
func items(body []string) []string {
	var out []string
	for _, l := range body {
		if strings.TrimSpace(l) == "" {
			continue
		}
		if m := bulletRe.FindStringSubmatch(l); m != nil {
			out = append(out, strings.TrimSpace(m[1]))
		} else if len(out) > 0 && (strings.HasPrefix(l, " ") || strings.HasPrefix(l, "\t")) {
			out[len(out)-1] += " " + strings.TrimSpace(l)
		} else {
			out = append(out, strings.TrimSpace(l))
		}
	}
	return out
}

func norm(s string) string { return strings.ToLower(strings.Join(strings.Fields(s), " ")) }

// found says whether the quoted text appears in any tool output. Spaces and letter case do not
// matter, and a trailing "..." is ignored. This is a plain "the words are there" check: the quote
// may be part of a longer line, and it does not show that the diagnosis follows from the quote.
func found(quote string, outputs []Output) bool { return foundIn(quote, outputs, "") }

// foundIn is found, limited to the output of one tool (or any tool when tool is "").
func foundIn(quote string, outputs []Output, tool string) bool {
	q := strings.TrimSpace(quote)
	q = strings.TrimSpace(strings.TrimSuffix(strings.TrimSuffix(q, "..."), "…"))
	q = norm(q)
	if len([]rune(q)) < minQuote {
		return false
	}
	for _, o := range outputs {
		if (tool == "" || o.Tool == tool) && strings.Contains(norm(o.Text), q) {
			return true
		}
	}
	return false
}

func lower(c string) string {
	switch c {
	case "HIGH":
		return "MEDIUM"
	case "MEDIUM":
		return "LOW"
	}
	return c
}

func isFault(cat string) bool {
	return cat != llm.CategoryNoFault && cat != llm.CategoryCannotDetermine
}

// Build parses the model's answer, checks its quoted evidence against the tool output and
// returns the report.
func Build(raw string, in Input) Report {
	p := Parse(raw)
	r := Report{
		ID: in.ID, Namespace: in.Namespace, Service: in.Service, Symptom: in.Symptom,
		Category: p.Category, Confidence: p.Confidence, Summary: p.Summary,
		Recommendations: p.Recommendations, NextCommand: p.NextCommand,
		Evidence: []Evidence{}, ToolCalls: len(in.Outputs), DurationSeconds: int(in.Duration.Round(time.Second) / time.Second),
	}
	seen := map[string]bool{}
	for _, o := range in.Outputs {
		if !seen[o.Tool] {
			seen[o.Tool] = true
			r.Tools = append(r.Tools, o.Tool)
		}
	}
	if r.Category == "" {
		r.Category = llm.CategoryCannotDetermine
		r.Notes = append(r.Notes, "The model did not name a root-cause category, so this is reported as "+llm.CategoryCannotDetermine+".")
	}
	if r.Summary == "" {
		r.Summary = "The model gave no root-cause text. See the evidence below."
		r.Notes = append(r.Notes, "The model's answer had no \"Root Cause\" text.")
	}
	for _, e := range p.Evidence {
		r.Evidence = append(r.Evidence, evidenceFrom(e, in.Outputs)...)
	}
	for _, s := range p.RuledOut {
		if m := ruledRe.FindStringSubmatch(strings.Trim(s, "*_ ")); m != nil {
			r.RuledOut = append(r.RuledOut, RuledOut{Category: m[1], Why: strings.TrimSpace(m[2])})
		} else {
			r.RuledOut = append(r.RuledOut, RuledOut{Why: s})
		}
	}
	for _, e := range r.Evidence {
		if e.Quoted {
			r.EvidenceCheck.Quoted++
			if e.Verified {
				r.EvidenceCheck.Verified++
			}
		}
	}
	if note := injectionNote(p.Injection); note != "" {
		r.Notes = append(r.Notes, note)
	}
	r.applyCheck()
	r.applySupport(in.Outputs)
	return r
}

// isToolName says whether name is one of the tools that produced output. Only then is a backticked
// word in front of an evidence bullet the tool's name; otherwise it could be a quoted line.
func isToolName(name string, outputs []Output) bool {
	for _, o := range outputs {
		if o.Tool == name {
			return true
		}
	}
	return false
}

// evidenceFrom turns one evidence bullet into one item per quoted line, or one unquoted item.
func evidenceFrom(text string, outputs []Output) []Evidence {
	text = strings.TrimSpace(text)
	tool := ""
	if m := toolPrefix.FindStringSubmatch(strings.ReplaceAll(text, "`", "")); m != nil && !strings.HasPrefix(text, "`") {
		tool = m[1]
		text = strings.TrimSpace(toolPrefix.ReplaceAllString(text, ""))
	}
	if tool == "" {
		if m := quotedToolPrefix.FindStringSubmatch(text); m != nil && isToolName(m[1], outputs) {
			tool = m[1]
			text = strings.TrimSpace(text[len(m[0]):])
		}
	}
	spans := spanRe.FindAllStringSubmatch(text, -1)
	if len(spans) == 0 {
		return []Evidence{{Tool: tool, Line: text}}
	}
	var out []Evidence
	for _, s := range spans {
		out = append(out, Evidence{Tool: tool, Line: s[1], Quoted: true, Verified: foundUnderTool(s[1], outputs, tool)})
	}
	return out
}

// foundUnderTool checks a quote against the tool the model named. A quote credited to get_events
// is only found if get_events printed it; the same words in describe_pod do not count. A label that
// looks like a tool name (it has an underscore) but names a tool that produced no output is not
// found either. Any other label, or none, is not a tool claim, so the quote may be anywhere.
func foundUnderTool(quote string, outputs []Output, tool string) bool {
	if tool != "" {
		if isToolName(tool, outputs) {
			return foundIn(quote, outputs, tool)
		}
		if strings.Contains(tool, "_") {
			return false
		}
	}
	return found(quote, outputs)
}

// needsAppOutput lists causes that can only be seen in what the application itself printed, with the
// tool that reads it. A report that names such a cause must quote at least one verified line from that
// output. Cluster facts alone (an exit code, "CrashLoopBackOff", a restart count) say that a pod
// crashes, not why. The list is short on purpose: a cause is added only when real runs show it is
// needed, and each addition is measured with the accuracy scorecard.
var needsAppOutput = map[string]string{
	llm.CategoryCrashLoopBadConfig: "get_pod_logs",
}

// applySupport turns a diagnosis into "cannot tell" unless it quotes at least one verified line from the
// output that would show the cause. The model's own guess is kept in the report, never hidden. Three
// cases end here: the quoted lines that were found come from somewhere else; no line was quoted at all
// (nothing can be shown, so nothing is claimed); or the quoted lines do not exist, which applyCheck has
// already turned into "cannot tell" before this runs.
func (r *Report) applySupport(outputs []Output) {
	tool, ok := needsAppOutput[r.Category]
	if !ok {
		return
	}
	for _, e := range r.Evidence {
		if e.Quoted && e.Verified && foundIn(e.Line, outputs, tool) {
			return
		}
	}
	r.ModelClaim = &Claim{Category: r.Category, Confidence: r.Confidence, Summary: r.Summary}
	if r.EvidenceCheck.Quoted == 0 {
		r.Notes = append(r.Notes, "The model said "+r.Category+", but it quoted no evidence at all. This kind of cause shows up in the application's own output ("+tool+"), "+
			"so without a quoted line from there the answer is a guess, not a finding.")
		r.Summary = "Cannot tell why it fails. The cause would show in what the application printed, and the model quoted nothing from there."
	} else {
		r.Notes = append(r.Notes, "The model said "+r.Category+", but none of the evidence it quoted comes from the application's own output ("+tool+"). "+
			"That output is where this kind of cause shows up, so the answer is a guess, not a finding. If the application prints nothing before it stops, the cluster cannot show why.")
		r.EvidenceCheck.Result = "unsupported"
		r.Summary = "Cannot tell why it fails. The cause would show in what the application printed, and nothing the model quoted comes from there."
	}
	r.Category = llm.CategoryCannotDetermine
	r.Confidence = "LOW"
}

func (r *Report) applyCheck() {
	c := &r.EvidenceCheck
	switch {
	case !isFault(r.Category):
		c.Result = "not_needed"
	case c.Quoted == 0:
		c.Result = "unquoted"
		if _, needs := needsAppOutput[r.Category]; needs {
			return // applySupport turns this into "cannot tell": there is nothing to lower
		}
		r.Confidence = lower(r.Confidence)
		r.Notes = append(r.Notes, "The model quoted no evidence lines, so nothing could be checked against the tool output. Confidence was lowered one level.")
	case c.Verified == c.Quoted:
		c.Result = "verified"
	case c.Verified == 0:
		c.Result = "failed"
		r.ModelClaim = &Claim{Category: r.Category, Confidence: r.Confidence, Summary: r.Summary}
		r.Notes = append(r.Notes, "The model said "+r.Category+", but none of its quoted evidence lines appear in the tool output, so the answer is not trusted.")
		r.Category = llm.CategoryCannotDetermine
		r.Confidence = "LOW"
		r.Summary = "Cannot tell. The model's answer could not be backed by the data that was collected."
	default:
		c.Result = "partial"
		r.Confidence = lower(r.Confidence)
		r.Notes = append(r.Notes, "Some quoted evidence lines are not in the tool output. Confidence was lowered one level.")
	}
}
