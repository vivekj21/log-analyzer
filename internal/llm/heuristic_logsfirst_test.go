package llm

import (
	"context"
	"strings"
	"testing"

	"k8s-log-analyzer/internal/protocol"
)

// The pod description repeats the start command, which contains the error words. The line quoted
// as evidence must be the one from the application's logs, whatever order the tools came back in.
func TestHeuristicQuotesPodLogsBeforeDescription(t *testing.T) {
	describe := protocol.ToolCallResult{ToolName: "describe_pod", Result: "Command: sh -c echo 'FATAL: required setting DATABASE_URL is missing, invalid configuration' >&2; exit 1"}
	logs := protocol.ToolCallResult{ToolName: "get_pod_logs", Result: "FATAL: required setting DATABASE_URL is missing, invalid configuration"}
	for _, order := range [][]protocol.ToolCallResult{{describe, logs}, {logs, describe}} {
		got, err := NewHeuristicModel().SendToolResults(context.Background(), "inv", order)
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(got.TextResponse, "echo ") || !strings.Contains(got.TextResponse, "invalid configuration") {
			t.Fatalf("evidence was not taken from the pod logs: %s", got.TextResponse)
		}
	}
}
