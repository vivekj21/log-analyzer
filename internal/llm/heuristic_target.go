package llm

import (
	"regexp"
	"strings"

	"k8s-log-analyzer/internal/protocol"
	"k8s-log-analyzer/internal/toolbox"
)

// The rule-based collector used to look only at the failing pod. When that pod cannot reach another
// Service (a typo in its name, a Service with no pods behind it, pods that are not ready), the cause is
// at the TARGET, and nothing asked about it. These functions add that look, in two bounded rounds after
// the pod's description and logs:
//
//	round 2: describe the target Service            (get_service_endpoints)
//	round 3: list the pods its selector matches     (list_pods with label_selector)
//
// The rule-based ANSWER is not changed by this: the rules still read only what they read before. The extra
// output is kept as evidence (--save-tool-output) and read by the Laya digest.
const (
	// maxTargetHosts bounds the extra work: one target, so one Service and one pod list. With one target the
	// saved evidence is unambiguous (the one extra pod list belongs to the one extra Service).
	maxTargetHosts = 1
	// maxTargetScan bounds how much log text is searched for a host (bytes), and the longest line read.
	maxTargetScan = 256 << 10
	maxTargetLine = 2000
	// maxPrior bounds the text kept between rounds, per investigation.
	maxPrior = 512 << 10
)

// targetState is what the model remembers between the rounds of one investigation.
type targetState struct {
	stage int    // 1: Service descriptions were asked for, 2: the pod list was asked for
	prior string // the text the rules read in round 1 (pod description, then logs first)
}

var (
	// bad address 'catalog-svc:8080'  (busybox wget/nslookup style)
	badAddressRe = regexp.MustCompile(`(?i)bad address '([^'\s]{1,260})'`)
	// http://catalog-svc:8080/path   https://catalog-svc
	urlHostRe = regexp.MustCompile(`(?i)\bhttps?://([a-z0-9][-a-z0-9.]{0,251})(?::[0-9]{1,5})?`)
	// A Service name in the same namespace: one DNS label. A dotted name (catalog.other-ns, example.com, an IP)
	// is not looked up: it may be another namespace, which an investigation must not leave.
	serviceNameRe   = regexp.MustCompile(`^[a-z]([-a-z0-9]{0,61}[a-z0-9])?$`)
	serviceSelector = regexp.MustCompile(`(?m)^Selector:[ \t]+(\S+)[ \t]*$`)
)

// targetHosts returns up to max Service names the logs say a call was made to, in the order they first
// appear, without repeats. Only lines that report a failure count for URLs; "bad address" is always a failure.
func targetHosts(logs string, max int) []string {
	if max <= 0 || logs == "" {
		return nil
	}
	if len(logs) > maxTargetScan {
		logs = logs[:maxTargetScan]
	}
	var out []string
	seen := map[string]struct{}{}
	add := func(host string) bool {
		if i := strings.LastIndexByte(host, ':'); i >= 0 { // host:port
			host = host[:i]
		}
		host = strings.ToLower(host)
		if host == "localhost" || !serviceNameRe.MatchString(host) {
			return false
		}
		if _, dup := seen[host]; dup {
			return false
		}
		seen[host] = struct{}{}
		out = append(out, host)
		return len(out) >= max
	}
	for len(logs) > 0 {
		line := logs
		if i := strings.IndexByte(logs, '\n'); i >= 0 {
			line, logs = logs[:i], logs[i+1:]
		} else {
			logs = ""
		}
		if len(line) > maxTargetLine {
			line = line[:maxTargetLine]
		}
		// Both patterns on one line: the one that starts first is the call that failed first.
		var hosts []string
		if m := badAddressRe.FindStringSubmatchIndex(line); m != nil {
			hosts = append(hosts, line[m[2]:m[3]])
		}
		if hasFailureWord(strings.ToLower(line)) {
			if m := urlHostRe.FindStringSubmatchIndex(line); m != nil {
				hosts = append(hosts, line[m[2]:m[3]])
			}
		}
		for _, h := range hosts {
			if add(h) {
				return out
			}
		}
	}
	return out
}

// logsOnly returns the text of the pod logs in the tool results: only the application's own output names
// the hosts it called. A host in a pod description (a start command, an event) is not a failed call.
func logsOnly(r []protocol.ToolCallResult) string {
	var sb strings.Builder
	for _, res := range r {
		if res.ToolName == "get_pod_logs" {
			sb.WriteString(res.Result)
			sb.WriteString("\n")
		}
	}
	return sb.String()
}

// selectorFromServices returns the first usable selector in the Service descriptions of the results.
// A Service with no selector, or one that could not be read, gives none.
func selectorFromServices(r []protocol.ToolCallResult) string {
	for _, res := range r {
		if res.ToolName != "get_service_endpoints" {
			continue
		}
		if m := serviceSelector.FindStringSubmatch(res.Result); m != nil && m[1] != "<none>" && toolbox.ValidSelector(m[1]) {
			return m[1]
		}
	}
	return ""
}

// nextTargetStep decides what the collector does after a round of tool results. It returns the next tool
// calls, or nil when the investigation should now be answered. text is the combined text of this round.
// The namespace is not set here: the producer fills it in, and the policy confines every call to the
// namespace of the investigation.
func (h *HeuristicModel) nextTargetStep(invID string, r []protocol.ToolCallResult, text string) (calls []FunctionCallRequest, full string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	ts := h.targets[invID]
	switch {
	case ts == nil: // round 1: the pod description and logs
		hosts := targetHosts(logsOnly(r), maxTargetHosts)
		if len(hosts) == 0 {
			return nil, text
		}
		if h.targets == nil {
			h.targets = map[string]*targetState{}
		}
		h.targets[invID] = &targetState{stage: 1, prior: capText(text, maxPrior)}
		for _, host := range hosts {
			calls = append(calls, FunctionCallRequest{Name: "get_service_endpoints", Args: map[string]string{"service": host}})
		}
		return calls, ""
	case ts.stage == 1: // round 2: the target Service
		if sel := selectorFromServices(r); sel != "" {
			ts.stage = 2
			return []FunctionCallRequest{{Name: "list_pods", Args: map[string]string{"label_selector": sel}}}, ""
		}
	}
	// The last round (or no pod list to ask for): the rules read what they read before the lookups.
	prior := ts.prior
	delete(h.targets, invID)
	return nil, prior
}

func capText(s string, n int) string {
	if len(s) > n {
		return s[:n]
	}
	return s
}
