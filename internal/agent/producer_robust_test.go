package agent

import (
	"context"
	"strings"
	"testing"

	"k8s-log-analyzer/internal/llm"
	"k8s-log-analyzer/internal/protocol"
	"k8s-log-analyzer/internal/rootcause"
	"k8s-log-analyzer/internal/toolbox"
)

// A message with the wrong payload type must be ignored, not crash the whole program.
func TestWrongPayloadTypeIsIgnored(t *testing.T) {
	bus := protocol.NewAgentBus(4)
	wrong := protocol.Message{Type: protocol.MsgFetchResponse, InvestigationID: "x", Payload: "not a payload"}
	p := NewProducerAgent(bus, toolbox.NewToolRegistry(), make(chan string, 1), nil)
	for _, typ := range []protocol.MessageType{protocol.MsgInvestigate, protocol.MsgFetchResponse, protocol.MsgAnalyzeResponse, protocol.MsgError, protocol.MsgGitPersistResponse} {
		m := wrong
		m.Type = typ
		p.handleMessage(context.Background(), m)
	}
	f := NewFetcherAgent(bus, nil, nil)
	m := wrong
	m.Type = protocol.MsgFetchRequest
	f.handleMessage(context.Background(), m)
	a := NewAnalyzerAgent(bus, nil)
	m.Type = protocol.MsgAnalyzeRequest
	a.handleMessage(context.Background(), m)
}

// When the investigation runs out of rounds, the report still carries a category, never a blank one.
func TestPartialReportHasACategory(t *testing.T) {
	bus := protocol.NewAgentBus(4)
	p := NewProducerAgent(bus, toolbox.NewToolRegistry(), make(chan string, 1), nil)
	inv := protocol.NewInvestigation("inv-partial", "crash loop", "demo", "web", "1h")
	inv.AddAnalysis(protocol.AnalyzeResponsePayload{RawAnalysis: "still looking"})
	p.forceComplete(t.Context(), inv, "Maximum rounds reached.")
	req := (<-bus.GitCh).Payload.(protocol.GitPersistRequestPayload)
	if c, ok := llm.ValidCategoryLine(req.ReportMarkdown); !ok || c != llm.CategoryCannotDetermine {
		t.Fatalf("the report text must end with a valid category line, got:\n%s", req.ReportMarkdown)
	}
	if len(req.ErrorSignatures) != 1 || req.ErrorSignatures[0] != llm.CategoryCannotDetermine || req.Severity != rootcause.Severity(llm.CategoryCannotDetermine) {
		t.Fatalf("category and severity must be recorded: %+v", req)
	}
}

// A partial report goes through the same escaped, structured renderer as a finished one. The model's raw
// text from unfinished rounds (here a planted link and tag) must not appear in it.
func TestPartialReportDoesNotPasteRawModelText(t *testing.T) {
	bus := protocol.NewAgentBus(4)
	p := NewProducerAgent(bus, toolbox.NewToolRegistry(), make(chan string, 1), nil)
	p.SetGitPersistence(false, "")
	got := make(chan Result, 1)
	p.SetResultHandler(func(r Result) { got <- r })
	inv := protocol.NewInvestigation("inv-p2", "crash loop", "demo", "web", "1h")
	inv.AddAnalysis(protocol.AnalyzeResponsePayload{RawAnalysis: "[Run this](http://evil.example/x) <img src=x onerror=alert(1)>"})
	p.forceComplete(t.Context(), inv, "Maximum rounds reached.")
	r := <-got
	if r.Status != StatusPartial || r.Report == nil || r.Report.Category != llm.CategoryCannotDetermine {
		t.Fatalf("%+v", r)
	}
	for _, bad := range []string{"evil.example", "<img", "Run this"} {
		if strings.Contains(r.Markdown, bad) {
			t.Fatalf("raw model text %q leaked into the partial report:\n%s", bad, r.Markdown)
		}
	}
	if c, ok := llm.ValidCategoryLine(r.Markdown); !ok || c != llm.CategoryCannotDetermine || !strings.Contains(r.Markdown, "Maximum rounds reached.") {
		t.Fatalf("the partial report must say why and end with a category line:\n%s", r.Markdown)
	}
}
