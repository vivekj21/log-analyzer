package report

import (
	"fmt"
	"regexp"
	"strings"
	"time"

	"k8s-log-analyzer/internal/llm"
	"k8s-log-analyzer/internal/observation"
)

// A negative finding covers only the observed snapshot. The requested log
// lookback does not imply continuous monitoring or a complete event history.
func (r *Report) checkHealth(in Input, p Parsed) {
	window := "Collection window: snapshot (timestamps unavailable)."
	if !in.StartedAt.IsZero() && !in.CompletedAt.Before(in.StartedAt) {
		window = fmt.Sprintf("Collection window: %s to %s.", in.StartedAt.UTC().Format(time.RFC3339), in.CompletedAt.UTC().Format(time.RFC3339))
	}
	if in.Since != "" {
		window += " Requested lookback: " + in.Since + "."
	}
	r.Notes = append(r.Notes, window+" Pod status is a snapshot. Events are limited to retained records.")
	var checks []string
	var ready *Source
	var events bool
	serviceChecked := in.Service == ""
	reason := ""
	if r.EvidenceCheck.Result != "verified" {
		reason = "A healthy finding needs verified quotations with no missing quotes."
	}
	for i, out := range in.Outputs {
		status := "completed"
		switch {
		case out.Failed:
			status = "failed"
		case out.Truncated:
			status = "truncated"
		case strings.TrimSpace(out.Text) == "":
			status = "empty"
		case out.ContextOnly:
			status = "namespace context only"
		case observation.ConflictingHealth(out.Text):
			status = "conflicting evidence"
		case out.Tool == "get_service_endpoints" && in.Service != "":
			if !serviceChecked {
				// A guessed app=<service> label can select unrelated pods.
				selector := serviceSelector.FindStringSubmatch(out.Text)
				serviceChecked = selector != nil && selector[1] == in.ServiceSelector && serviceEndpoint.MatchString(out.Text)
				if !serviceChecked {
					status = "unconfirmed service selector or endpoints"
				}
			}
		case out.Tool == "list_pods":
			if !readyTable(out.Text) {
				status = "incomplete or unhealthy pod list"
			} else if ready == nil && r.quotesReadyPod(i+1) {
				src := out.source(i)
				ready = &src
			}
		case out.Tool == "get_events":
			if cleanEvents(out.Text) {
				events = true
			} else {
				status = "unclear or adverse events"
			}
		}
		checks = append(checks, fmt.Sprintf("%s #%d (%s)", out.Tool, i+1, status))
		if reason == "" && status != "completed" && status != "namespace context only" {
			reason = out.Tool + " returned " + status + "."
		}
	}
	if len(checks) == 0 {
		checks = append(checks, "none")
	}
	r.Notes = append(r.Notes, "Checks performed: "+strings.Join(checks, ", ")+".")
	switch {
	case reason != "":
	case !serviceChecked:
		reason = "Service scope was not confirmed."
	case ready == nil:
		reason = "No verified ready pod row from the workload was quoted."
	case !events:
		reason = "No successful event check established a clear result."
	default:
		r.DiagnosticSupport = Support{Result: "supported", Source: ready}
		r.Summary = "No fault observed in the collected snapshot. All listed workload pods were ready and running with zero restarts, and the event check showed no warnings."
		r.clearAdvice()
		return
	}
	r.ModelClaim = &Claim{Category: p.Category, Confidence: p.Confidence, Summary: p.Summary}
	r.DiagnosticSupport.Result = "unsupported"
	r.Category = llm.CategoryCannotDetermine
	r.Confidence = "LOW"
	r.Summary = "Cannot establish workload health. " + reason
	r.clearAdvice()
}

// Every non-header row matters. Do not establish health from one good replica.
func readyTable(text string) bool {
	seen := false
	for line := range strings.SplitSeq(text, "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(norm(line), "name ready status restarts") {
			continue
		}
		if !observation.ReadyPod(line) {
			return false
		}
		seen = true
	}
	return seen
}

func (r Report) quotesReadyPod(index int) bool {
	for _, e := range r.Evidence {
		if !e.Verified || !observation.ReadyPod(e.Line) {
			continue
		}
		for _, source := range e.Sources {
			if source.OutputIndex == index {
				return true
			}
		}
	}
	return false
}

// A successful empty-result message and Normal events are distinct from a
// failed command, a header without results, or arbitrary text.
func cleanEvents(text string) bool {
	seen := false
	for line := range strings.SplitSeq(text, "\n") {
		line = norm(line)
		if line == "" || strings.HasPrefix(line, "last seen type reason") {
			continue
		}
		if !observation.ClearEventLine(line) {
			return false
		}
		seen = true
	}
	return seen
}

var serviceSelector = regexp.MustCompile(`(?m)^Selector:[ \t]+(\S+=\S+)[ \t]*$`)
var serviceEndpoint = regexp.MustCompile(`(?m)^Endpoints:[ \t]+[^\s<]+:[0-9]+`)
