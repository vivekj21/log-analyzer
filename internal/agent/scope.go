package agent

import (
	"fmt"
	"regexp"
	"strings"

	"k8s-log-analyzer/internal/protocol"
	"k8s-log-analyzer/internal/toolbox"
)

var serviceSelectorRe = regexp.MustCompile(`(?m)^Selector:[ \t]+(\S+)[ \t]*$`)

var serviceNameRe = regexp.MustCompile(`(?m)^Name:[ \t]+(\S+)[ \t]*$`)

// kubectl describe can return multiple prefix matches. Only the requested
// Service may supply a selector for workload reads.
func confirmedSelector(svc string, r protocol.FetchResponsePayload) string {
	if r.ExitCode != 0 || r.Error != "" || r.Truncated {
		return ""
	}
	names := serviceNameRe.FindAllStringSubmatch(r.Output, 2)
	if len(names) != 1 || names[0][1] != svc {
		return ""
	}
	if m := serviceSelectorRe.FindStringSubmatch(r.Output); m != nil && strings.Contains(m[1], "=") && toolbox.ValidSelector(m[1]) {
		return m[1]
	}
	return ""
}

// A deployment without a Service can be requested by its app label. Never
// interpret permission errors, timeouts or selectorless Services as absence.
func missingService(svc string, r protocol.FetchResponsePayload) bool {
	return r.ExitCode == 1 && !r.Truncated && strings.TrimSpace(r.Error) == fmt.Sprintf(`Error from server (NotFound): services %q not found`, svc)
}

// selectorForService reads the Service's own selector from `kubectl describe service` output. When the
// Service cannot be read, or has no selector, it falls back to the label app=<service> and says so,
// because that label is only a convention and may match nothing.
func selectorForService(svc string, r protocol.FetchResponsePayload) (selector, note string) {
	if sel := confirmedSelector(svc, r); sel != "" {
		return sel, fmt.Sprintf("Pods were chosen with the selector of Service %q: %s.", svc, sel)
	}
	if missingService(svc, r) {
		return "app=" + svc, fmt.Sprintf("Service %q was not found. Workload reads use the label app=%s. That label is only a convention.", svc, svc)
	}
	why := "it has no usable selector"
	if r.Error != "" || r.ExitCode != 0 {
		why = "it could not be read"
	}
	return "app=" + svc, fmt.Sprintf("No usable Service named %q was found (%s), so pods were chosen with the label app=%s. "+
		"That label is only a convention. Pod logs, descriptions and metrics are withheld.", svc, why, svc)
}

// podNamesFrom returns the pod names in `kubectl get pods` output (the first column of each row).
func podNamesFrom(out string) []string {
	var names []string
	for _, l := range strings.Split(out, "\n") {
		f := strings.Fields(l)
		if len(f) == 0 || f[0] == "NAME" || strings.HasPrefix(l, "No resources") || strings.HasPrefix(l, "Error") || strings.HasPrefix(l, "[") {
			continue
		}
		names = append(names, f[0])
	}
	return names
}

// podScopeNote says how many pods the selector matched, including none.
func podScopeNote(selector string, names []string, r protocol.FetchResponsePayload) string {
	if len(names) == 0 {
		msg := fmt.Sprintf("No pods matched %s. A wrong service name or a different labelling convention looks like this, "+
			"so the report is built from namespace events only and may be incomplete.", selector)
		if r.Error != "" {
			msg += " The pod list returned an error: " + firstLine(r.Error)
		}
		return msg
	}
	return fmt.Sprintf("%d pod(s) matched %s.", len(names), selector)
}

func firstLine(s string) string {
	s = strings.TrimSpace(s)
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		s = s[:i]
	}
	if len(s) > 200 {
		s = s[:200] + "…"
	}
	return s
}

// logWindowNote says which logs were read and how much of them, so a reader knows the window.
func logWindowNote(params map[string]string) string {
	msg := fmt.Sprintf("Logs read from pod %s", params["pod"])
	if c := params["container"]; c != "" {
		msg += " (container " + c + ")"
	}
	if params["previous"] == "true" {
		msg += ", previous container instance"
	}
	if v := params["tail_lines"]; v != "" {
		msg += ", last " + v + " lines"
	} else {
		msg += ", kubectl's default window"
	}
	if v := params["since"]; v != "" {
		msg += ", newer than " + v
	}
	return msg + "."
}

// Only the initial discovery phase can grant pod access. A later tool
// response, including a dependency lookup, must never expand the pod set.
func workloadDiscoveryAllowed(inv *protocol.Investigation, list protocol.FetchResponsePayload) bool {
	if list.ToolName != "list_pods" || list.ExitCode != 0 || list.Error != "" || list.Truncated {
		return false
	}
	for _, ev := range inv.EvidenceSnapshot() {
		if ev.ToolName != "get_service_endpoints" {
			continue
		}
		if missingService(inv.Service, ev) {
			return inv.Selector() == "app="+inv.Service
		}
		sel := confirmedSelector(inv.Service, ev)
		return sel != "" && sel == inv.Selector()
	}
	return false
}
