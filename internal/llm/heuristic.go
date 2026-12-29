package llm

import (
	"context"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"sync"

	"k8s-log-analyzer/internal/observation"
	"k8s-log-analyzer/internal/protocol"
)

// podNameRegex extracts the first pod name from kubectl output.
var podNameRegex = regexp.MustCompile(`([a-zA-Z0-9][-a-zA-Z0-9]+-[a-z0-9]+-[a-z0-9]+)`)

// HeuristicModel is a rule-based, non-AI implementation of Model using strings.Contains.
// It remembers, per investigation, what the pod table of the first prompt showed, so that the
// later tool output (which has no pod table) is judged against the same facts.
type HeuristicModel struct {
	mu      sync.Mutex
	tables  map[string]podTableState
	targets map[string]*targetState // the target-Service lookup in progress (heuristic_target.go)
}

// heuristicLogLines is how many of the newest log lines the rule-based model reads. 1000 covers far more
// of an incident than a short tail, and the report says how many lines were read.
const heuristicLogLines = "1000"

func NewHeuristicModel() *HeuristicModel {
	return &HeuristicModel{tables: map[string]podTableState{}, targets: map[string]*targetState{}}
}

// Forget releases what is kept for an investigation that ended without a final round.
func (h *HeuristicModel) Forget(invID string) {
	h.mu.Lock()
	delete(h.tables, invID)
	delete(h.targets, invID)
	h.mu.Unlock()
}

func (h *HeuristicModel) Analyze(ctx context.Context, invID, prompt string) (*AnalysisResult, error) {
	// With --service the prompt also lists every pod of the namespace. Other workloads' pods (an OOMKilled one, say)
	// must not decide the answer for this Service, so only the Service's own pod table is read.
	prompt = ownPodTables(prompt)
	tbl := tableState(prompt)
	if cat, expl, ev, ok := matchRules(prompt, tbl); ok {
		return &AnalysisResult{TextResponse: formatHeuristicReport(cat, expl, ev)}, nil
	}

	// Look into a suspicious pod. A pod is suspicious if the pod table shows it is not Running,
	// not fully ready, or has restarted (this does not depend on lucky wording), or if the text
	// mentions a failure word. Logs alone often miss the cause (an out-of-memory kill is recorded
	// in the pod description, not in its logs), so read both.
	lower := strings.ToLower(prompt)
	pod, suspicious := suspectPod(lastPodTable(prompt))
	if pod != "" && (suspicious || hasFailureWord(lower)) {
		h.mu.Lock()
		if h.tables == nil {
			h.tables = map[string]podTableState{}
		}
		h.tables[invID] = tbl
		h.mu.Unlock()
		return &AnalysisResult{
			HasToolCalls: true,
			FunctionCalls: []FunctionCallRequest{
				{Name: "describe_pod", Args: map[string]string{"pod": pod}},
				{Name: "get_pod_logs", Args: map[string]string{"pod": pod, "tail_lines": heuristicLogLines}},
			},
		}, nil
	}

	return &AnalysisResult{TextResponse: formatCannotDetermine("The rule-based model found no pod list or recognizable error text to work from.")}, nil
}

func (h *HeuristicModel) SendToolResults(ctx context.Context, invID string, r []protocol.ToolCallResult) (*AnalysisResult, error) {
	// The application's own output (get_pod_logs) goes first, so that when the same words also
	// appear in the pod description (for example inside the container's start command), the line
	// quoted as evidence is the one the application really printed.
	var combined strings.Builder
	for _, logsFirst := range []bool{true, false} {
		for _, res := range r {
			if (res.ToolName == "get_pod_logs") != logsFirst {
				continue
			}
			combined.WriteString(res.Result)
			combined.WriteString("\n")
			combined.WriteString(res.Error)
			combined.WriteString("\n")
		}
	}

	// A call to another Service that failed: look at that Service and its pods (heuristic_target.go).
	// The rules below still read only what they read before, so the answer does not change.
	calls, text := h.nextTargetStep(invID, r, combined.String())
	if len(calls) > 0 {
		return &AnalysisResult{HasToolCalls: true, FunctionCalls: calls}, nil
	}

	h.mu.Lock()
	tbl, known := h.tables[invID]
	delete(h.tables, invID)
	h.mu.Unlock()
	if !known {
		tbl = tableState(text)
	}
	if cat, expl, ev, ok := matchRules(text, tbl); ok {
		return &AnalysisResult{TextResponse: formatHeuristicReport(cat, expl, ev)}, nil
	}

	return &AnalysisResult{TextResponse: formatCannotDetermine("The rule-based model read the data but matched none of its known error patterns.")}, nil
}

// podTableState says what the pod table (kubectl get pods) in a text shows.
// seen: there is a table. pullWait: a pod row currently shows an image-pull wait status.
type podTableState struct{ seen, pullWait bool }

// tableState reads the pod table in text, if there is one.
func tableState(text string) podTableState {
	var st podTableState
	for _, m := range podRowRegex.FindAllStringSubmatch(text, -1) {
		st.seen = true
		status := strings.ToLower(m[4])
		// "ErrImagePull", "ImagePullBackOff", "Init:ImagePullBackOff", "InvalidImageName"
		if strings.Contains(status, "imagepull") || strings.Contains(status, "invalidimagename") {
			st.pullWait = true
		}
	}
	return st
}

type rule struct {
	category, explanation string
	any                   []string // one of these must be in the text ...
}

var rules = []rule{
	{CategoryImagePullFail, "Failed to pull container image from registry.", []string{"imagepullbackoff", "errimagepull", "manifest unknown", "failed to pull image"}},
	{CategoryDBLock, "Database lock contention or deadlock detected.", []string{"deadlock", "lock wait timeout", "database lock", "lock contention"}},
	{CategoryCrashLoopBadConfig, "Application crashed due to bad configuration or unhandled panic.", []string{"missing required configuration", "configuration validation failed", "syntax error", "invalid configuration", "required setting"}},
}

// evaluateRules matches text on its own (the pod table, if any, is the one inside text).
func evaluateRules(text string) (string, string, bool) {
	cat, expl, _, ok := matchRules(text, tableState(text))
	return cat, expl, ok
}

// matchRules returns the first rule that matches, and the line of text that matched (trimmed).
// An old "Failed to pull image" event stays in the namespace events after the pod recovered.
// So when a pod table is known, the image-pull rule fires only if a pod is waiting on an image
// right now. With no table (a plain log file) the words alone decide, as before.
func matchRules(text string, tbl podTableState) (category, explanation, evidence string, ok bool) {
	var panicEvidence string
	for line := range strings.SplitSeq(text, "\n") {
		if panicEvidence == "" {
			panicEvidence = observation.Panic(line)
		}
		if ev := observation.Memory(line); ev != "" {
			return CategoryOOMKilled, "Memory exhaustion or a memory limit violation was reported.", strings.Join(strings.Fields(ev), " "), true
		}
	}
	lower := strings.ToLower(text)
	for _, r := range rules {
		if r.category == CategoryImagePullFail && tbl.seen && !tbl.pullWait {
			continue
		}
		if r.category == CategoryCrashLoopBadConfig && panicEvidence != "" {
			return r.category, "Application reported a runtime failure. Check the failing operation in the logs.", panicEvidence, true
		}
		kw := firstContained(lower, r.any)
		if kw == "" {
			continue
		}
		return r.category, r.explanation, lineWith(text, kw), true
	}
	if cat, ev := probeFromPrompt(text); cat != "" {
		switch cat {
		case CategoryReadinessProbeFail:
			return cat, "The readiness probe failed.", ev, true
		case CategoryLivenessProbeKill:
			return cat, "Kubelet initiated a restart after a failed liveness probe.", ev, true
		default:
			return cat, "Cannot establish a current readiness failure or a liveness-triggered restart from these events.", ev, true
		}
	}
	// Quote a positive observation. The report independently checks all
	// scoped rows, command outcomes and the actual source of this quote.
	clearEvents := false
	for line := range strings.SplitSeq(text, "\n") {
		if observation.ClearEventLine(line) {
			clearEvents = true
			break
		}
	}
	if clearEvents && !observation.ConflictingHealth(text) {
		var ready string
		for _, row := range podRowRegex.FindAllString(text, -1) {
			if !observation.ReadyPod(row) {
				return "", "", "", false
			}
			if ready == "" {
				ready = strings.Join(strings.Fields(row), " ")
			}
		}
		if ready != "" {
			return CategoryNoFault, "No fault observed in the pod and event snapshot.", ready, true
		}
	}
	return "", "", "", false
}

func firstContained(lower string, words []string) string {
	for _, w := range words {
		if strings.Contains(lower, w) {
			return w
		}
	}
	return ""
}

// lineWith returns the first line of text that contains word (any case), trimmed and cut to 200 characters.
func lineWith(text, word string) string {
	for _, line := range strings.Split(text, "\n") {
		if strings.Contains(strings.ToLower(line), word) {
			line = strings.Join(strings.Fields(line), " ")
			if r := []rune(line); len(r) > 200 {
				line = string(r[:200]) + "..."
			}
			return line
		}
	}
	return ""
}

func formatHeuristicReport(category, explanation, evidence string) string {
	if category == CategoryCannotDetermine || category == CategoryReadinessProbeFail || category == CategoryLivenessProbeKill {
		confidence := "HIGH"
		if category == CategoryCannotDetermine {
			confidence = "LOW"
		} else if !podObject.MatchString(evidence) {
			confidence = "MEDIUM"
		}
		return fmt.Sprintf("Root Cause: %s\nConfidence: %s\nEvidence:\n- `%s`\n\nRecommendations:\n1. Describe the affected pod and compare startup, readiness and liveness settings with recent events and container restart times.\n\nROOT_CAUSE_CATEGORY: %s\n", explanation, confidence, strings.ReplaceAll(evidence, "`", "'"), category)
	}
	ev := "Matched heuristic pattern"
	if evidence != "" {
		ev += ": `" + strings.ReplaceAll(evidence, "`", "'") + "`"
	}
	return fmt.Sprintf("Root Cause: %s\nConfidence: HIGH\nEvidence:\n- %s\n\nRecommendations:\n1. Apply standard remediation for %s.\n\nROOT_CAUSE_CATEGORY: %s\n",
		explanation, ev, category, category)
}

// formatCannotDetermine is the honest answer when the rules have nothing to go on.
// It must not look like a diagnosis, and it must not say the workload is healthy.
func formatCannotDetermine(why string) string {
	return fmt.Sprintf("Root Cause: Cannot tell. %s\nConfidence: LOW\nEvidence:\n- No rule matched the data that was collected\n\nRecommendations:\n1. Check the pods and their logs by hand, or re-run with --llm live for a deeper look.\n\nROOT_CAUSE_CATEGORY: %s\n", why, CategoryCannotDetermine)
}

// failureWords are signs in free text that something is wrong.
var failureWords = []string{"crash", "error", "fail", "timeout", "latency", "slow", "5xx", "504", "backoff", "killed", "evict"}

func hasFailureWord(lower string) bool {
	for _, w := range failureWords {
		if strings.Contains(lower, w) {
			return true
		}
	}
	return false
}

// podRowRegex matches a row of a "kubectl get pods" table: NAME READY STATUS RESTARTS.
// RESTARTS may look like "3" or "3 (45s ago)"; only the number is read.
var podRowRegex = regexp.MustCompile(`(?m)^\s*([a-z0-9][-a-z0-9.]*)\s+(\d+)/(\d+)\s+(\S+)\s+(\d+)`)

// suspectPod returns the pod most worth a closer look and whether the table itself says it is
// unhealthy: not Running/Completed, not fully ready, or restarted at least once.
// With no unhealthy pod it returns the first pod (suspicious=false); with no table, "".
func suspectPod(text string) (pod string, suspicious bool) {
	first := ""
	best, bestRestarts := "", 0
	for _, m := range podRowRegex.FindAllStringSubmatch(text, -1) {
		if first == "" {
			first = m[1]
		}
		restarts, _ := strconv.Atoi(m[5])
		bad := (m[4] != "Running" && m[4] != "Completed") || (m[4] == "Running" && m[2] != m[3])
		if bad {
			return m[1], true
		}
		if restarts > bestRestarts {
			best, bestRestarts = m[1], restarts
		}
	}
	if best != "" {
		return best, true
	}
	return first, false
}

// podTableHeader starts every pod table that kubectl prints.
var podTableHeader = regexp.MustCompile(`(?m)^NAME\s+READY\s+STATUS`)

// lastPodTable returns the text from the last pod table on. An investigation of one Service lists the pods of the
// whole namespace first and the pods of the Service's selector after it, so the last table is the Service's own: the
// pod to look at is one of them, not whichever pod of the namespace happens to sort first. With one table (or
// none) this is the whole text.
func lastPodTable(text string) string {
	idx := podTableHeader.FindAllStringIndex(text, -1)
	if len(idx) < 2 {
		return text
	}
	return text[idx[len(idx)-1][0]:]
}

// podRowLine is one row of a pod table, matched on a whole line.
var podRowLine = regexp.MustCompile(`^\s*[a-z0-9][-a-z0-9.]*\s+\d+/\d+\s+\S+\s+\d+`)

// ownPodTables returns text with every pod table removed except the last one (the Service's own pods, see
// lastPodTable). A table is its header line and the pod rows right after it; the text around it is kept.
// With one table (or none) the text comes back unchanged.
func ownPodTables(text string) string {
	idx := podTableHeader.FindAllStringIndex(text, -1)
	if len(idx) < 2 {
		return text
	}
	var b strings.Builder
	prev := 0
	for _, loc := range idx[:len(idx)-1] {
		end := loc[1] // after the header text
		for end < len(text) {
			nl := strings.IndexByte(text[end:], '\n')
			if nl < 0 {
				end = len(text)
				break
			}
			end += nl + 1 // start of the next line
			line := text[end:]
			if k := strings.IndexByte(line, '\n'); k >= 0 {
				line = line[:k]
			}
			if !podRowLine.MatchString(line) {
				break
			}
		}
		b.WriteString(text[prev:loc[0]])
		prev = end
	}
	b.WriteString(text[prev:])
	return b.String()
}

// pickPod returns the pod suspectPod chooses ("" if there is no pod table).
func pickPod(text string) string {
	pod, _ := suspectPod(text)
	return pod
}
