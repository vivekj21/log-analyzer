package agent

import (
	"context"
	"strings"
	"sync"
	"testing"
	"time"

	"k8s-log-analyzer/internal/protocol"
	"k8s-log-analyzer/internal/toolbox"
)

// With --service the producer also lists every pod of the namespace, beside the Service. The two answers can
// arrive in either order; the selector must come from the Service whichever arrives last, and the pods must
// then be listed with that selector. Both lists stay in the investigation's own namespace.
func TestServiceInvestigationAlsoListsTheNamespacesPods(t *testing.T) {
	for _, serviceFirst := range []bool{true, false} {
		bus := protocol.NewAgentBus(50)
		p := NewProducerAgent(bus, toolbox.NewToolRegistry(), make(chan string, 1), nil)
		p.SetGitPersistence(false, "")
		svc := NewService(bus, p)
		root, stop := context.WithCancel(context.Background())
		go p.Run(root)

		var mu sync.Mutex
		var reqs []protocol.FetchRequestPayload
		go func() {
			var held []protocol.Message // the two answers of the first phase, answered in the order the test wants
			answer := func(m protocol.Message) {
				req := m.Payload.(protocol.FetchRequestPayload)
				out := ""
				switch req.ToolName {
				case "get_service_endpoints":
					out = "Name: web\nSelector:   tier=web\n"
				case "list_pods":
					out = "NAME   READY   STATUS\nfront-7d9   1/1   Running\nfront-8f2   0/1   CrashLoopBackOff\n"
				case "get_events":
					out = "LAST SEEN  TYPE  REASON  OBJECT  MESSAGE\n"
				}
				bus.ProducerCh <- protocol.NewMessage(protocol.MsgFetchResponse, m.InvestigationID, "fetcher", "producer",
					protocol.FetchResponsePayload{ToolName: req.ToolName, Output: out})
			}
			for {
				select {
				case <-root.Done():
					return
				case m := <-bus.FetcherCh:
					req := m.Payload.(protocol.FetchRequestPayload)
					mu.Lock()
					reqs = append(reqs, req)
					mu.Unlock()
					first := req.ToolName == "get_service_endpoints" || (req.ToolName == "list_pods" && req.Parameters["label_selector"] == "")
					if !first {
						answer(m)
						continue
					}
					held = append(held, m)
					if len(held) == 2 {
						if (held[0].Payload.(protocol.FetchRequestPayload).ToolName == "get_service_endpoints") != serviceFirst {
							held[0], held[1] = held[1], held[0]
						}
						answer(held[0])
						answer(held[1])
					}
				case m := <-bus.AnalyzerCh:
					bus.ProducerCh <- protocol.NewMessage(protocol.MsgAnalyzeResponse, m.InvestigationID, "analyzer", "producer",
						protocol.AnalyzeResponsePayload{RawAnalysis: "Root Cause: x\nConfidence: LOW\n\nROOT_CAUSE_CATEGORY: CANNOT_DETERMINE\n"})
				}
			}
		}()
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		r, err := svc.Investigate(ctx, "s1", Request{Namespace: "shop", Service: "web", Symptom: "x", Since: "30m"})
		cancel()
		stop()
		if err != nil || r.Report == nil {
			t.Fatalf("service first=%v: %+v %v", serviceFirst, r, err)
		}
		mu.Lock()
		var wide, bySelector int
		for _, q := range reqs {
			if q.ToolName != "list_pods" {
				continue
			}
			if q.Parameters["namespace"] != "shop" {
				t.Errorf("service first=%v: a pod list left the namespace: %v", serviceFirst, q.Parameters)
			}
			switch q.Parameters["label_selector"] {
			case "":
				wide++
			case "tier=web":
				bySelector++
			}
		}
		mu.Unlock()
		if wide != 1 || bySelector != 1 {
			t.Errorf("service first=%v: want one namespace-wide pod list and one with the Service's selector, got %d and %d", serviceFirst, wide, bySelector)
		}
		if !strings.Contains(strings.Join(r.Report.Notes, "\n"), "2 pod(s) matched tier=web") {
			t.Errorf("service first=%v: the report must say how many pods matched the selector: %v", serviceFirst, r.Report.Notes)
		}
	}
}
