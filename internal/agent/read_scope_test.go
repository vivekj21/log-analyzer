package agent

import (
	"strings"
	"testing"

	"k8s-log-analyzer/internal/protocol"
	"k8s-log-analyzer/internal/toolbox"
)

func TestDeniedBeforeClusterExecution(t *testing.T) {
	for _, pol := range []*toolbox.Policy{nil, toolbox.NewPolicy(toolbox.NewToolRegistry(), toolbox.PolicyConfig{})} {
		bus := protocol.NewAgentBus(2)
		f := NewFetcherAgent(bus, toolbox.NewCannedExecutor(map[string]string{"get_node_conditions": "private node state"}), pol)
		f.RegisterInvestigation("x", toolbox.InvestigationScope{Namespace: "shop"})
		req := protocol.NewMessage(protocol.MsgFetchRequest, "x", "producer", "fetcher", protocol.FetchRequestPayload{ToolName: "get_node_conditions", Parameters: map[string]string{"node": "worker"}})
		f.handleMessage(t.Context(), req)
		resp := (<-bus.ProducerCh).Payload.(protocol.FetchResponsePayload)
		if resp.ExitCode == 0 || !strings.HasPrefix(resp.Output, "DENIED:") || resp.InvocationID != req.ID {
			t.Errorf("unexpected response: %+v", resp)
		}
	}
}

func TestServicePodScopeDiscovery(t *testing.T) {
	for _, tc := range []struct {
		name, service string
		list          protocol.FetchResponsePayload
		allow         bool
	}{
		{"confirmed", "Name: web\nSelector: app=web", protocol.FetchResponsePayload{Output: "web-1 1/1 Running 0 1h"}, true},
		{"prefix match", "Name: web-other\nSelector: app=other", protocol.FetchResponsePayload{Output: "web-1 1/1 Running 0 1h"}, false},
		{"workload", `Error from server (NotFound): services "web" not found`, protocol.FetchResponsePayload{Output: "web-1 1/1 Running 0 1h"}, true},
		{"forbidden", "Error from server (Forbidden): denied", protocol.FetchResponsePayload{Output: "web-1 1/1 Running 0 1h"}, false},
		{"guessed", "Selector: <none>", protocol.FetchResponsePayload{Output: "web-1 1/1 Running 0 1h"}, false},
		{"failed", "Name: web\nSelector: app=web", protocol.FetchResponsePayload{Output: "web-1 1/1 Running 0 1h", ExitCode: 1}, false},
		{"truncated", "Name: web\nSelector: app=web", protocol.FetchResponsePayload{Output: "web-1 1/1 Running 0 1h\n" + toolbox.TruncationMarker}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			bus := protocol.NewAgentBus(8)
			reg := toolbox.NewToolRegistry()
			f := NewFetcherAgent(bus, toolbox.NewCannedExecutor(map[string]string{"get_pod_logs": "allowed"}), toolbox.NewPolicy(reg, toolbox.PolicyConfig{}))
			p := NewProducerAgent(bus, reg, nil, f)
			p.startInvestigation(t.Context(), protocol.NewMessage(protocol.MsgInvestigate, "x", "client", "producer", protocol.InvestigatePayload{Namespace: "shop", Service: "web"}))
			// Namespace discovery and the selector-scoped list deliberately disagree.
			for i := 0; i < 3; i++ {
				select {
				case m := <-bus.FetcherCh:
					req := m.Payload.(protocol.FetchRequestPayload)
					resp := protocol.FetchResponsePayload{Output: "other 1/1 Running 0 1h"}
					if req.ToolName == "get_service_endpoints" {
						resp.Output = tc.service
						if strings.HasPrefix(tc.service, "Error from server") {
							resp = protocol.FetchResponsePayload{Error: tc.service, ExitCode: 1}
						}
					}
					if req.Parameters["label_selector"] != "" {
						resp = tc.list
					}
					resp.ToolName = req.ToolName
					p.handleFetchResponse(t.Context(), protocol.NewMessage(protocol.MsgFetchResponse, "x", "fetcher", "producer", resp))
				default:
					t.Fatal("missing discovery request")
				}
			}
			for _, pod := range []string{"other", "web-1"} {
				req := protocol.FetchRequestPayload{ToolName: "get_pod_logs", Parameters: map[string]string{"namespace": "shop", "pod": pod}}
				f.handleMessage(t.Context(), protocol.NewMessage(protocol.MsgFetchRequest, "x", "producer", "fetcher", req))
				resp := (<-bus.ProducerCh).Payload.(protocol.FetchResponsePayload)
				if (resp.Output == "allowed") != (tc.allow && pod == "web-1") {
					t.Errorf("pod %s: %+v", pod, resp)
				}
			}
		})
	}
}
