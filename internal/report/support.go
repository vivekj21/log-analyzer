package report

import (
	"strings"

	"k8s-log-analyzer/internal/llm"
	"k8s-log-analyzer/internal/observation"
)

// Support describes the original diagnosis independently of quotation accuracy.
type Support struct {
	Result string  `json:"result"` // supported, unsupported, not_assessed, not_needed
	Source *Source `json:"source,omitempty"`
}

type supportRule struct {
	tool    string
	accepts func(line, quote string) bool
}

var supportRules = map[string]supportRule{
	llm.CategoryCrashLoopBadConfig: {"get_pod_logs", observation.SupportsConfigFailure},
}

// Identical text can also appear in a pod's command. Require independent
// corroboration in the prescribed tool, and record that specific invocation.
func (rule supportRule) corroborate(evidence []Evidence, outputs []Output) *Source {
	var quotes []string
	for _, e := range evidence {
		if e.Verified {
			quotes = append(quotes, normalizedQuote(e.Line))
		}
	}
	if len(quotes) == 0 {
		return nil
	}
	for i, out := range outputs {
		if out.Failed || out.Tool != rule.tool {
			continue
		}
		for line := range strings.SplitSeq(out.Text, "\n") {
			normalized := norm(line)
			for _, quote := range quotes {
				if rule.accepts(normalized, quote) {
					source := out.source(i)
					return &source
				}
			}
		}
	}
	return nil
}

func (r *Report) applySupport(outputs []Output, originalConfidence string) {
	if r.EvidenceCheck.Result == "not_needed" {
		r.DiagnosticSupport.Result = "not_needed"
		return
	}
	if r.EvidenceCheck.Result == "failed" {
		r.DiagnosticSupport.Result = "not_assessed"
		if _, ok := supportRules[r.ModelClaim.Category]; ok {
			r.DiagnosticSupport.Result = "unsupported"
		}
		r.clearAdvice()
		return // applyCheck already retained the claim and explained the failure
	}
	rule, ok := supportRules[r.Category]
	if !ok {
		r.DiagnosticSupport.Result = "not_assessed"
		return
	}
	if source := rule.corroborate(r.Evidence, outputs); source != nil {
		r.DiagnosticSupport = Support{Result: "supported", Source: source}
		return
	}
	r.DiagnosticSupport.Result = "unsupported"
	r.ModelClaim = &Claim{Category: r.Category, Confidence: originalConfidence, Summary: r.Summary}
	if r.EvidenceCheck.Quoted == 0 {
		r.Notes = append(r.Notes, "The model said "+r.Category+", but it quoted no evidence at all. This diagnosis requires a configuration failure in "+rule.tool+".")
		r.Summary = "Cannot tell why it fails. The model quoted nothing from the application's output."
	} else {
		r.Notes = append(r.Notes, "The model said "+r.Category+", but no verified quote shows a configuration failure in "+rule.tool+".")
		r.Summary = "Cannot tell why it fails. Check the application's startup logs for a specific configuration error."
	}
	r.Category = llm.CategoryCannotDetermine
	r.Confidence = "LOW"
	r.clearAdvice()
}

// Advice and exclusions based on an overruled claim are not actionable.
func (r *Report) clearAdvice() {
	r.Recommendations = nil
	r.NextCommand = ""
	r.RuledOut = nil
}
