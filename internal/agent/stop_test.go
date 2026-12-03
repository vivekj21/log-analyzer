package agent

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"time"

	"k8s-log-analyzer/internal/llm"
	"k8s-log-analyzer/internal/protocol"
	"k8s-log-analyzer/internal/toolbox"
)

// stuckModel blocks every request until the context it was given ends, like a slow model service.
// The first investigation's request hangs; later ones answer at once.
type stuckModel struct {
	started   chan string
	interrupt chan string
	hang      string
	calls     atomic.Int32
}

func (m *stuckModel) Analyze(ctx context.Context, id, prompt string) (*llm.AnalysisResult, error) {
	m.calls.Add(1)
	if id == m.hang {
		m.started <- id
		<-ctx.Done()
		m.interrupt <- id
		return nil, ctx.Err()
	}
	return &llm.AnalysisResult{TextResponse: "Root Cause: x\nConfidence: LOW\n\nROOT_CAUSE_CATEGORY: CANNOT_DETERMINE\n"}, nil
}

func (m *stuckModel) SendToolResults(ctx context.Context, id string, r []protocol.ToolCallResult) (*llm.AnalysisResult, error) {
	return m.Analyze(ctx, id, "")
}

// A timed-out investigation must interrupt the model request that is running for it, and the
// analyzer must then be free for the next investigation. Before, the model call kept running on
// the server-wide context and the analyzer stayed busy until the model's own timeout.
func TestTimeoutInterruptsTheModelAndFreesTheAnalyzer(t *testing.T) {
	bus := protocol.NewAgentBus(50)
	model := &stuckModel{started: make(chan string, 1), interrupt: make(chan string, 1), hang: "slow"}
	p := NewProducerAgent(bus, toolbox.NewToolRegistry(), make(chan string, 1), nil)
	p.SetGitPersistence(false, "")
	svc := NewService(bus, p)
	an := NewAnalyzerAgent(bus, model)
	root, stop := context.WithCancel(context.Background())
	t.Cleanup(stop)
	go p.Run(root)
	go an.Run(root)
	go func() { // a fetcher that answers every tool request at once
		for {
			select {
			case <-root.Done():
				return
			case m := <-bus.FetcherCh:
				req := m.Payload.(protocol.FetchRequestPayload)
				bus.ProducerCh <- protocol.NewMessage(protocol.MsgFetchResponse, m.InvestigationID, "fetcher", "producer",
					protocol.FetchResponsePayload{ToolName: req.ToolName, Output: "ok"})
			}
		}
	}()

	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()
	_, err := svc.Investigate(ctx, "slow", Request{Namespace: "shop", Symptom: "x", Since: "30m"})
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("want a deadline error, got %v", err)
	}
	select {
	case <-model.interrupt:
	case <-time.After(2 * time.Second):
		t.Fatal("the model request was not interrupted when the investigation timed out")
	}

	ctx2, cancel2 := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel2()
	r, err := svc.Investigate(ctx2, "next", Request{Namespace: "shop", Symptom: "x", Since: "30m"})
	if err != nil || r.Report == nil {
		t.Fatalf("the next investigation must not wait behind the stopped one: %+v %v", r, err)
	}
}

// A message that is still queued for a stopped investigation is dropped, not sent to the model.
func TestQueuedWorkForAStoppedInvestigationIsDropped(t *testing.T) {
	bus := protocol.NewAgentBus(50)
	model := &stuckModel{started: make(chan string, 1), interrupt: make(chan string, 1), hang: "never"}
	an := NewAnalyzerAgent(bus, model)
	bus.Cancels.Cancel("gone")
	an.handleMessage(context.Background(), protocol.NewMessage(protocol.MsgAnalyzeRequest, "gone", "producer", "analyzer",
		protocol.AnalyzeRequestPayload{Symptom: "x"}))
	if model.calls.Load() != 0 {
		t.Fatal("a stopped investigation must not reach the model")
	}
	select {
	case m := <-bus.ProducerCh:
		t.Fatalf("nothing should be sent for a stopped investigation, got %v", m.Type)
	default:
	}
}
