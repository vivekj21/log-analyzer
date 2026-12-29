package llm

import (
	"context"
	"strings"
	"testing"

	"k8s-log-analyzer/internal/protocol"
)

func TestHeuristicModel_Categories(t *testing.T) {
	tests := []struct {
		name             string
		prompt           string
		toolResults      []protocol.ToolCallResult
		expectedCategory string
	}{
		{
			name:             "OOM killed in prompt",
			prompt:           "payment pod terminated with exit code 137 and OOMKilled",
			expectedCategory: CategoryOOMKilled,
		},
		{
			name:             "Image pull failure",
			prompt:           "orders pod has status ImagePullBackOff manifest unknown",
			expectedCategory: CategoryImagePullFail,
		},
		{
			name:             "Database deadlock in tool result",
			prompt:           "billing pod is running but API requests failing\n" + podTable,
			toolResults:      []protocol.ToolCallResult{{ToolName: "get_pod_logs", Result: "ERROR: deadlock detected; Process 14 waits for ExclusiveLock"}},
			expectedCategory: CategoryDBLock,
		},
		{
			name:             "Readiness probe failure",
			prompt:           "pod in CrashLoopBackOff: Readiness probe failed: HTTP 503",
			expectedCategory: CategoryReadinessProbeFail,
		},
		{
			name:             "Bad configuration panic",
			prompt:           "CrashLoopBackOff\n" + podTable,
			toolResults:      []protocol.ToolCallResult{{ToolName: "get_pod_logs", Result: "panic: missing required configuration environment variable: DB_URL"}},
			expectedCategory: CategoryCrashLoopBadConfig,
		},
		{
			name: "Generic success cannot establish readiness", prompt: "No events found\nPods running 200 OK", expectedCategory: CategoryCannotDetermine,
		}, {
			name: "Normal events with ready pods", prompt: "web-a 1/1 Running 0 2d\n45s Normal Scheduled pod/web-a Assigned", expectedCategory: CategoryNoFault,
		}, {
			name:             "Healthy no fault",
			prompt:           "NAME READY STATUS RESTARTS AGE\nweb-a 1/1 Running 0 2d\nNo events found in default namespace.",
			expectedCategory: CategoryNoFault,
		},
	}

	h := NewHeuristicModel()
	ctx := context.Background()

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			res, err := h.Analyze(ctx, "case-1", tc.prompt)
			if err != nil {
				t.Fatalf("Analyze error: %v", err)
			}

			var finalReport string
			if res.HasToolCalls {
				followUp, err := h.SendToolResults(ctx, "case-1", tc.toolResults)
				if err != nil {
					t.Fatalf("SendToolResults error: %v", err)
				}
				finalReport = followUp.TextResponse
			} else {
				finalReport = res.TextResponse
			}

			expectedTag := "ROOT_CAUSE_CATEGORY: " + tc.expectedCategory
			if !strings.Contains(finalReport, expectedTag) {
				t.Errorf("expected report to contain %q, got:\n%s", expectedTag, finalReport)
			}
		})
	}
}

// podTable is what "kubectl get pods" prints; the heuristic reads the pod name from it.
const podTable = "NAME                       READY   STATUS             RESTARTS   AGE\n" +
	"billing-7d9f8c6b5-abcde    0/1     CrashLoopBackOff   4          5m\n"

// With nothing to work from, the rule-based model must say "cannot tell", never "healthy".
func TestHeuristicModel_NoDataIsNotHealthy(t *testing.T) {
	h := NewHeuristicModel()
	ctx := context.Background()

	// 1. Symptom mentions a crash but there is no pod table to pick a pod from.
	res, err := h.Analyze(ctx, "n1", "pod in CrashLoopBackOff right after deploy")
	if err != nil {
		t.Fatal(err)
	}
	if res.HasToolCalls || !strings.Contains(res.TextResponse, "ROOT_CAUSE_CATEGORY: CANNOT_DETERMINE") {
		t.Errorf("no pod table: want CANNOT_DETERMINE, got:\n%s", res.TextResponse)
	}

	// 2. Tool output with no known pattern.
	res, err = h.SendToolResults(ctx, "n2", []protocol.ToolCallResult{{ToolName: "get_pod_logs", Result: "all quiet"}})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(res.TextResponse, "ROOT_CAUSE_CATEGORY: CANNOT_DETERMINE") {
		t.Errorf("unknown logs: want CANNOT_DETERMINE, got:\n%s", res.TextResponse)
	}
	for _, r := range []string{res.TextResponse} {
		if strings.Contains(r, "NO_FAULT") || strings.Contains(r, "HIGH") || strings.Contains(r, "healthy") {
			t.Errorf("answer must not claim healthy or high confidence:\n%s", r)
		}
	}
}

func TestProbeEvidence(t *testing.T) {
	const row = "web-a 0/1 Running 3 12m\n"
	const warning = "32s Warning Unhealthy pod/web-a "
	const ready = warning + "Readiness probe failed: HTTP 503"
	const live = warning + "Liveness probe failed: HTTP 503"
	const kill = "30s Normal Killing pod/web-a Container web failed liveness probe, will be restarted"
	const unknown = CategoryCannotDetermine
	for _, tc := range []struct{ name, text, want, quote string }{
		{"readiness", row + ready, CategoryReadinessProbeFail, ready},
		{"kill", row + live + "\n" + kill, CategoryLivenessProbeKill, kill},
		{"failure only", row + live, unknown, live},
		{"startup", row + warning + "Startup probe failed", unknown, "Startup probe failed"},
		{"generic", row + warning + "HTTP probe failed", unknown, "HTTP probe failed"},
		{"unhealthy", row + warning + "unknown", unknown, "Unhealthy"},
		{"recovered", "web-a 1/1 Running 0 12m\n" + ready + "\nNormal Ready pod/web-a recovered", unknown, ready},
		{"mixed", row + ready + "\n" + live + "\n" + kill, CategoryLivenessProbeKill, kill},
		{"other", "Investigate web-a\n" + row + "db-b 0/1 Running 2 1h\n" + strings.ReplaceAll(ready, "web-a", "db-b") + "\n" + live, unknown, live},
		{"other kill", row + live + "\n" + strings.ReplaceAll(kill, "web-a", "db-b"), unknown, live},
		{"negative value", row + warning + "Readiness probe failed: false", unknown, "false"},
		{"embedded", row + "Normal Scheduled pod/web-a Readiness probe failed: HTTP 503", unknown, "Scheduled"},
		{"mixed without kill", row + ready + "\n" + live, unknown, live},
		{"negative", row + warning + "No readiness probe failed", unknown, "No readiness"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r, _ := NewHeuristicModel().Analyze(context.Background(), "id", tc.text)
			if tc.want != unknown && !strings.Contains(r.TextResponse, "Confidence: HIGH") {
				t.Fatal(r.TextResponse)
			}
			if !strings.Contains(r.TextResponse, "ROOT_CAUSE_CATEGORY: "+tc.want) || !strings.Contains(r.TextResponse, tc.quote) || (tc.want == unknown && !strings.Contains(r.TextResponse, "Confidence: LOW")) {
				t.Fatal(r.TextResponse)
			}
		})
	}
}
