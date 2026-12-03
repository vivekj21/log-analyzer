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

func TestSelectorComesFromTheService(t *testing.T) {
	out := "Name:   web\nNamespace: shop\nSelector:          tier=web,app.kubernetes.io/name=shop\nType: ClusterIP\n"
	sel, note := selectorForService("web", protocol.FetchResponsePayload{Output: out})
	if sel != "tier=web,app.kubernetes.io/name=shop" || !strings.Contains(note, "selector of Service") {
		t.Fatalf("%q %q", sel, note)
	}
}

func TestSelectorFallsBackToAppLabelAndSaysItIsAGuess(t *testing.T) {
	for name, r := range map[string]protocol.FetchResponsePayload{
		"missing":     {Error: "Error from server (NotFound): services \"web\" not found", ExitCode: 1},
		"no selector": {Output: "Name: web\nSelector:  <none>\n"},
		"hostile":     {Output: "Selector:  a=b;rm -rf /\n"},
	} {
		sel, note := selectorForService("web", r)
		if sel != "app=web" || !strings.Contains(note, "only a convention") {
			t.Fatalf("%s: %q %q", name, sel, note)
		}
	}
}

func TestPodCountIsReportedIncludingZero(t *testing.T) {
	rows := "NAME        READY   STATUS    RESTARTS   AGE\nweb-1       1/1     Running   0          2m\nweb-2       0/1     Pending   0          1m\n"
	names := podNamesFrom(rows)
	if len(names) != 2 || names[0] != "web-1" {
		t.Fatalf("%v", names)
	}
	if n := podScopeNote("tier=web", names, protocol.FetchResponsePayload{}); !strings.Contains(n, "2 pod(s) matched tier=web") {
		t.Fatal(n)
	}
	if got := podNamesFrom("No resources found in shop namespace.\n"); len(got) != 0 {
		t.Fatalf("%v", got)
	}
	if n := podScopeNote("app=web", nil, protocol.FetchResponsePayload{}); !strings.Contains(n, "No pods matched app=web") || !strings.Contains(n, "may be incomplete") {
		t.Fatal(n)
	}
}

// With --service, the producer reads the Service, lists the pods with ITS selector, keeps only the
// events about those pods, and the report says how many pods matched.
func TestServiceInvestigationUsesTheServicesSelectorEndToEnd(t *testing.T) {
	bus := protocol.NewAgentBus(50)
	p := NewProducerAgent(bus, toolbox.NewToolRegistry(), make(chan string, 1), nil)
	p.SetGitPersistence(false, "")
	svc := NewService(bus, p)
	root, stop := context.WithCancel(context.Background())
	t.Cleanup(stop)
	go p.Run(root)

	var mu sync.Mutex
	var sawSelector string
	go func() {
		for {
			select {
			case <-root.Done():
				return
			case m := <-bus.FetcherCh:
				req := m.Payload.(protocol.FetchRequestPayload)
				out := ""
				switch req.ToolName {
				case "get_service_endpoints":
					out = "Name: web\nSelector:   tier=web\n"
				case "list_pods":
					mu.Lock()
					sawSelector = req.Parameters["label_selector"]
					mu.Unlock()
					out = "NAME   READY   STATUS\nfront-7d9   1/1   Running\nfront-8f2   0/1   CrashLoopBackOff\n"
				case "get_events":
					out = "LAST SEEN  TYPE  REASON  OBJECT  MESSAGE\n1m  Warning  BackOff  pod/front-8f2  Back-off restarting\n1m  Warning  Failed  pod/other-1  unrelated\n"
				}
				bus.ProducerCh <- protocol.NewMessage(protocol.MsgFetchResponse, m.InvestigationID, "fetcher", "producer",
					protocol.FetchResponsePayload{ToolName: req.ToolName, Output: out})
			case m := <-bus.AnalyzerCh:
				req := m.Payload.(protocol.AnalyzeRequestPayload)
				var events string
				for _, e := range req.Context {
					if e.ToolName == "get_events" {
						events = e.Output
					}
				}
				if strings.Contains(events, "pod/other-1") || !strings.Contains(events, "pod/front-8f2") {
					t.Errorf("events must keep the matched pods' lines and drop the rest:\n%s", events)
				}
				bus.ProducerCh <- protocol.NewMessage(protocol.MsgAnalyzeResponse, m.InvestigationID, "analyzer", "producer",
					protocol.AnalyzeResponsePayload{RawAnalysis: "Root Cause: x\nConfidence: LOW\n\nROOT_CAUSE_CATEGORY: CANNOT_DETERMINE\n"})
			}
		}
	}()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	r, err := svc.Investigate(ctx, "s1", Request{Namespace: "shop", Service: "web", Symptom: "x", Since: "30m"})
	if err != nil || r.Report == nil {
		t.Fatalf("%+v %v", r, err)
	}
	mu.Lock()
	defer mu.Unlock()
	if sawSelector != "tier=web" {
		t.Fatalf("pods must be listed with the Service's selector, got %q", sawSelector)
	}
	joined := strings.Join(r.Report.Notes, "\n")
	if !strings.Contains(joined, "2 pod(s) matched tier=web") {
		t.Fatalf("the report must say how many pods matched: %v", r.Report.Notes)
	}
}

func TestLogWindowNoteSaysWhichLogsWereRead(t *testing.T) {
	n := logWindowNote(map[string]string{"pod": "web-1", "tail_lines": "1000", "previous": "true"})
	if !strings.Contains(n, "pod web-1") || !strings.Contains(n, "last 1000 lines") || !strings.Contains(n, "previous") {
		t.Fatal(n)
	}
	if n := logWindowNote(map[string]string{"pod": "web-1"}); !strings.Contains(n, "default window") {
		t.Fatal(n)
	}
}
