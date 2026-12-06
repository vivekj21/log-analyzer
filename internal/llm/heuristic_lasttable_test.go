package llm

import (
	"context"
	"strings"
	"testing"
)

// With --service the prompt holds two pod tables: every pod of the namespace, then the pods of the Service's selector.
// When every pod looks healthy the collector falls back to "the first pod": that must be the Service's own, not the
// pod of the namespace that sorts first (here the server `reviews`, which sorts before the caller `tracker`).
func TestHeuristicChoosesFromTheServicesOwnPods(t *testing.T) {
	const header = "NAME                      READY   STATUS    RESTARTS   AGE\n"
	prompt := "## Reported Symptom\ntracker gets connection errors\n" +
		"### [2] Tool: list_pods\n" + header +
		"reviews-c94c775bc-zdtcn   1/1     Running   0          2m27s\n" +
		"tracker-65d775849-7f9g2   1/1     Running   0          2m27s\n\n" +
		"### [3] Tool: list_pods\n" + header +
		"tracker-65d775849-7f9g2   1/1     Running   0          2m28s\n\n"
	res, err := NewHeuristicModel().Analyze(context.Background(), "i", prompt)
	if err != nil {
		t.Fatal(err)
	}
	if !res.HasToolCalls || len(res.FunctionCalls) != 2 {
		t.Fatalf("want describe_pod and get_pod_logs, got %+v", res)
	}
	for _, fc := range res.FunctionCalls {
		if fc.Args["pod"] != "tracker-65d775849-7f9g2" {
			t.Errorf("%s asked about %q, want the Service's own pod", fc.Name, fc.Args["pod"])
		}
	}
}

func TestLastPodTable(t *testing.T) {
	const h = "NAME   READY   STATUS   RESTARTS   AGE\n"
	one := "text\n" + h + "a-1   1/1   Running   0   1m\n"
	if got := lastPodTable(one); got != one {
		t.Errorf("one table must come back whole: %q", got)
	}
	if got := lastPodTable("no table here"); got != "no table here" {
		t.Errorf("no table must come back whole: %q", got)
	}
	two := h + "a-1   1/1   Running   0   1m\n" + "middle text\n" + h + "b-2   1/1   Running   0   1m\n"
	got := lastPodTable(two)
	if !strings.Contains(got, "b-2") || strings.Contains(got, "a-1") {
		t.Errorf("want only the last table, got %q", got)
	}
	// An unhealthy pod in the namespace's list does not pull the choice away from the Service's own pods.
	mixed := h + "other-1   0/1   CrashLoopBackOff   5   1m\n" + h + "mine-2   1/1   Running   0   1m\n"
	if pod := pickPod(lastPodTable(mixed)); pod != "mine-2" {
		t.Errorf("got %q, want mine-2", pod)
	}
}
