package agent

import (
	"strings"
	"testing"
	"time"

	"k8s-log-analyzer/internal/protocol"
	"k8s-log-analyzer/internal/toolbox"
)

func invWith(output string) *protocol.Investigation {
	inv := protocol.NewInvestigation("inv-t", "pods restart", "shop", "checkout", "1h")
	inv.AddEvidence(protocol.FetchResponsePayload{ToolName: "describe_pod", Output: output})
	inv.Complete()
	inv.CompletedAt = inv.StartedAt.Add(5 * time.Second)
	return inv
}

// A rule-based answer quotes a line that came from the tool output, so it must pass the check.
func TestBuildReportKeepsAnswerWhoseEvidenceIsReal(t *testing.T) {
	inv := invWith("Name: checkout\n  Reason:   OOMKilled\n  Exit Code: 137\n")
	raw := "Root Cause: memory limit.\nConfidence: HIGH\nEvidence:\n- Matched heuristic pattern: `Reason: OOMKilled`\n\nROOT_CAUSE_CATEGORY: OOM_KILLED\n"
	rep := buildReport(inv, protocol.AnalyzeResponsePayload{RawAnalysis: raw})
	if rep.Category != "OOM_KILLED" || rep.EvidenceCheck.Result != "verified" || rep.DurationSeconds != 5 {
		t.Fatalf("%+v", rep)
	}
}

// A model that quotes lines the tools never returned must not get its fault category through.
func TestBuildReportRejectsAnswerWhoseEvidenceWasInvented(t *testing.T) {
	inv := invWith("Name: checkout\n  Reason:   Completed\n")
	raw := "Root Cause: db lock.\nConfidence: HIGH\nEvidence:\n- describe_pod: `deadlock detected on table orders`\n\nROOT_CAUSE_CATEGORY: DB_LOCK\n"
	rep := buildReport(inv, protocol.AnalyzeResponsePayload{RawAnalysis: raw})
	if rep.Category != "CANNOT_DETERMINE" || !strings.HasSuffix(strings.TrimSpace(rep.Markdown()), "ROOT_CAUSE_CATEGORY: CANNOT_DETERMINE") {
		t.Fatalf("%+v", rep)
	}
}

func TestReportUsesFetchRequestIDAndOnlySuccessfulStdout(t *testing.T) {
	const line = "FATAL invalid configuration"
	bus := protocol.NewAgentBus(2)
	fetch := NewFetcherAgent(bus, toolbox.NewCannedExecutor(map[string]string{"get_pod_logs": line}), nil)
	inv := invWith("unrelated")
	raw := protocol.AnalyzeResponsePayload{RawAnalysis: "Root Cause: bad config.\nConfidence: HIGH\nEvidence:\n- get_pod_logs: `" + line + "`\nROOT_CAUSE_CATEGORY: CRASHLOOP_BAD_CONFIG\n"}
	inv.AddEvidence(protocol.FetchResponsePayload{InvocationID: "failed", ToolName: "get_pod_logs", Output: line, ExitCode: 1})
	inv.AddEvidence(protocol.FetchResponsePayload{InvocationID: "stderr", ToolName: "get_pod_logs", Error: line})
	if r := buildReport(inv, raw); r.Category != "CANNOT_DETERMINE" || r.EvidenceCheck.Verified != 0 {
		t.Fatalf("collection error counted: %+v", r)
	}
	req := protocol.NewMessage(protocol.MsgFetchRequest, inv.ID, "producer", "fetcher", protocol.FetchRequestPayload{ToolName: "get_pod_logs"})
	fetch.handleMessage(t.Context(), req)
	res := <-bus.ProducerCh
	inv.AddEvidence(res.Payload.(protocol.FetchResponsePayload))
	r := buildReport(inv, raw)
	src := r.DiagnosticSupport.Source
	if r.DiagnosticSupport.Result != "supported" || src == nil || src.InvocationID != req.ID || src.OutputIndex != 4 || len(r.Evidence[0].Sources) != 1 || r.Evidence[0].Sources[0] != *src || !strings.Contains(r.Markdown(), req.ID) {
		t.Fatalf("wrong provenance: %+v", r)
	}
}
