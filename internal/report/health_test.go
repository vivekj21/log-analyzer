package report

import (
	"strings"
	"testing"
	"time"
)

const readyRow = "web-abc 1/1 Running 0 3d"

func healthyInput() Input {
	return Input{ID: "inv-health", Outputs: []Output{
		{Tool: "list_pods", InvocationID: "pods", Text: "NAME READY STATUS RESTARTS AGE\n" + readyRow},
		{Tool: "get_events", InvocationID: "events", Text: "No events found in default namespace."},
	}}
}

func healthyClaim(quote string) string {
	return "Root Cause: All workloads are healthy.\nConfidence: HIGH\nEvidence:\n- " + quote + "\nRecommendations:\n1. Close the alert.\nROOT_CAUSE_CATEGORY: NO_FAULT\n"
}

func TestNoFaultRequiresEvidence(t *testing.T) {
	for _, tc := range []struct{ name, quote, pods, events string }{
		{"invented probe", "get_events: `Readiness probe succeeded`", readyRow, "Readiness probe failed"},
		{"partly fabricated", "`" + readyRow + "` and `probe succeeded`", readyRow, "No events found"},
		{"unquoted", "everything is fine", readyRow, "No events found"},
		{"missing pods", "`No events found`", "", "No events found"},
		{"no events response", "`" + readyRow + "`", readyRow, ""},
		{"unready replica", "`" + readyRow + "`", readyRow + "\nweb-b 0/1 Running 0 5m", "No events found"},
		{"contradiction", "`" + readyRow + "`", readyRow, "Warning Unhealthy web-abc Readiness probe failed"},
		{"unknown status", "`No events found`", "web-a 1/1 Unknown 0 1h", "No events found"},
		{"recent restart", "`No events found`", "web-a 1/1 Running 3 1h", "No events found"},
		{"generic quote", "`NAME READY`", readyRow, "No events found"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			in := healthyInput()
			in.Outputs[0].Text = "NAME READY STATUS RESTARTS AGE\n" + tc.pods
			in.Outputs[1].Text = tc.events
			r := Build(healthyClaim(tc.quote), in)
			if r.Category != "CANNOT_DETERMINE" || r.Confidence != "LOW" || r.ModelClaim == nil || r.ModelClaim.Category != "NO_FAULT" || r.EvidenceCheck.Result == "not_needed" || r.DiagnosticSupport.Result != "unsupported" || len(r.Recommendations) != 0 {
				t.Errorf("%s %s check=%+v support=%+v", r.Category, r.Confidence, r.EvidenceCheck, r.DiagnosticSupport)
			}
		})
	}
}

func TestKnownHealthyWorkload(t *testing.T) {
	r := Build(healthyClaim("list_pods: `"+readyRow+"`"), healthyInput())
	if r.Category != "NO_FAULT" || r.DiagnosticSupport.Result != "supported" || r.EvidenceCheck.Result != "verified" || !strings.Contains(r.Markdown(), "list_pods") {
		t.Fatalf("%+v", r)
	}
}

func TestHealthCoverage(t *testing.T) {
	for _, tc := range []struct {
		extra Output
		want  string
	}{
		{Output{Tool: "get_events", Text: "No events found", Failed: true}, "CANNOT_DETERMINE"},
		{Output{Tool: "get_events", Text: "No events found", Truncated: true}, "CANNOT_DETERMINE"},
		{Output{Tool: "get_pod_logs", Text: "GET /healthz 503"}, "CANNOT_DETERMINE"},
		{Output{Tool: "get_pod_logs", Text: "HTTP 503"}, "CANNOT_DETERMINE"},
		{Output{Tool: "get_pod_logs", Text: "java.lang.OutOfMemoryError"}, "CANNOT_DETERMINE"},
		{Output{Tool: "get_service_endpoints", Text: "Selector: <none>\nEndpoints: <none>"}, "CANNOT_DETERMINE"},
		{Output{Tool: "get_service_endpoints", Text: "Selector: app=web\nEndpoints: 10.0.0.1:80"}, "NO_FAULT"},
		{Output{Tool: "get_service_endpoints", Text: "Selector: app=other\nEndpoints: 10.0.0.1:80"}, "CANNOT_DETERMINE"},
	} {
		in := healthyInput()
		if tc.extra.Tool == "get_service_endpoints" {
			in.Service = "web"
			in.ServiceSelector = "app=web"
		}
		in.Outputs = append(in.Outputs, tc.extra)
		r := Build(healthyClaim("`"+readyRow+"`"), in)
		if r.Category != tc.want {
			t.Errorf("%+v: %+v", tc.extra, r)
		}
	}
}

func TestHealthWindow(t *testing.T) {
	in := healthyInput()
	in.Since = "30m"
	in.StartedAt = time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	in.CompletedAt = in.StartedAt.Add(2 * time.Second)
	in.Outputs[1].Text = "45s Normal Scheduled pod/web Assigned"
	r := Build(healthyClaim("`"+readyRow+"`"), in)
	for _, want := range []string{"2026-01-02T03:04:05Z", "03:04:07Z", "30m", "list_pods #1", "get_events #2"} {
		if r.Category != "NO_FAULT" || !strings.Contains(r.Markdown(), want) {
			t.Fatalf("%s: %s", want, r.Markdown())
		}
	}
	in.Outputs[0].ContextOnly = true
	if Build(healthyClaim("`"+readyRow+"`"), in).Category != "CANNOT_DETERMINE" {
		t.Fatal("namespace context counted as workload")
	}
}
