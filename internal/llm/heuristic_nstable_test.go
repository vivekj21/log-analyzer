package llm

import (
	"context"
	"strings"
	"testing"
)

const nsHeader = "NAME   READY   STATUS   RESTARTS   AGE\n"

func TestOwnPodTablesKeepsOnlyTheLast(t *testing.T) {
	one := "x\n" + nsHeader + "a-1   1/1   Running   0   1m\n"
	if got := ownPodTables(one); got != one {
		t.Errorf("one table must come back unchanged: %q", got)
	}
	two := "### [2] Tool: list_pods\n" + nsHeader + "oom-1   0/1   OOMKilled   3 (5s ago)   1m\n### [3] Tool: list_pods\n" + nsHeader + "mine-2   0/1   Error   3   1m\n"
	got := ownPodTables(two)
	if strings.Contains(got, "OOMKilled") || strings.Contains(got, "oom-1") || !strings.Contains(got, "mine-2") || !strings.Contains(got, "### [3] Tool") {
		t.Errorf("want only the last table and the text around it, got %q", got)
	}
}

// The namespace's list names another workload's OOMKilled pod; the answer for this Service must not become OOM_KILLED,
// and the pod to look at is the Service's own.
func TestAnalyzeIgnoresOtherWorkloadsInTheNamespaceList(t *testing.T) {
	prompt := "## Reported Symptom\nconfig-demo crashes\n### [2] Tool: list_pods\n" + nsHeader +
		"config-demo-1   0/1   Error   3   1m\noom-demo-1   0/1   OOMKilled   3   1m\n\n### [3] Tool: list_pods\n" + nsHeader +
		"config-demo-1   0/1   Error   3   1m\n\n"
	res, err := NewHeuristicModel().Analyze(context.Background(), "i", prompt)
	if err != nil {
		t.Fatal(err)
	}
	if !res.HasToolCalls || len(res.FunctionCalls) != 2 || res.FunctionCalls[0].Args["pod"] != "config-demo-1" {
		t.Fatalf("want describe_pod and get_pod_logs for config-demo-1, got %+v", res)
	}
}
