package llm

import (
	"context"
	"strings"
	"testing"

	"k8s-log-analyzer/internal/protocol"
)

const (
	crashTable = "NAME                      READY   STATUS             RESTARTS      AGE\nstorefront-6d9f7c-abcde   0/1     CrashLoopBackOff   4 (30s ago)   3m\n"
	badAddrLog = "INFO starting storefront\nERROR catalog lookup failed: wget: bad address 'catalog-svc:8080'\n"
)

func TestTargetHostsReadsFailedCallsOnly(t *testing.T) {
	for name, tc := range map[string]struct {
		logs string
		want []string
	}{
		"bad address with port":        {"wget: bad address 'catalog-svc:8080'\n", []string{"catalog-svc"}},
		"bad address without port":     {"wget: bad address 'catalog-svc'\n", []string{"catalog-svc"}},
		"url in an error line":         {"ERROR GET http://catalog-svc:8080/items failed: connection refused\n", []string{"catalog-svc"}},
		"https url, no port":           {"ERROR: request to https://billing failed\n", []string{"billing"}},
		"url in a plain info line":     {"INFO calling http://catalog-svc:8080/items\n", nil},
		"dotted name is not looked up": {"ERROR GET http://catalog-svc.other-ns:8080/ failed\nwget: bad address 'catalog-svc.other-ns:8080'\n", nil},
		"fully qualified name":         {"wget: bad address 'catalog-svc.shop.svc.cluster.local:8080'\n", nil},
		"ip address":                   {"ERROR GET http://10.43.7.9:8080/ failed\nwget: bad address '10.43.7.9:80'\n", nil},
		"localhost":                    {"ERROR GET http://localhost:8080/ failed\n", nil},
		"upper case is lowered":        {"wget: bad address 'Catalog-Svc:80'\n", []string{"catalog-svc"}},
		"name that is not a label":     {"wget: bad address '-evil;rm -rf'\nwget: bad address 'a_b:80'\n", nil},
		"repeats counted once":         {"wget: bad address 'a-svc:80'\nwget: bad address 'a-svc:80'\n", []string{"a-svc"}},
		"first failed call wins":       {"wget: bad address 'first-svc:80'\nwget: bad address 'second-svc:80'\n", []string{"first-svc"}},
		"no logs":                      {"", nil},
	} {
		got := targetHosts(tc.logs, maxTargetHosts)
		if strings.Join(got, ",") != strings.Join(tc.want, ",") {
			t.Errorf("%s: want %v, got %v", name, tc.want, got)
		}
	}
}

func TestTargetHostsIsBounded(t *testing.T) {
	logs := "wget: bad address 'a-svc:80'\nwget: bad address 'b-svc:80'\nwget: bad address 'c-svc:80'\n"
	if got := targetHosts(logs, 2); len(got) != 2 || got[0] != "a-svc" || got[1] != "b-svc" {
		t.Errorf("max 2: got %v", got)
	}
	if got := targetHosts(logs, 0); got != nil {
		t.Errorf("max 0: got %v", got)
	}
	// A host after the scan limit is not read; a huge line does not slow or break the search.
	big := strings.Repeat("x", maxTargetScan) + "\nwget: bad address 'late-svc:80'\n"
	if got := targetHosts(big, 1); got != nil {
		t.Errorf("text past the scan limit was read: %v", got)
	}
	long := "wget: bad address 'a-svc:80' " + strings.Repeat("y", 10*maxTargetLine) + "\n"
	if got := targetHosts(long, 1); len(got) != 1 || got[0] != "a-svc" {
		t.Errorf("long line: got %v", got)
	}
}

// The first round after the pod's description and logs asks about the target Service. Every call carries no
// namespace of its own: the producer sets the investigation's namespace and the policy confines the call to it.
func TestHeuristicLooksUpTheTargetServiceThenItsPods(t *testing.T) {
	ctx := context.Background()
	h := NewHeuristicModel()
	if _, err := h.Analyze(ctx, "i", "Symptom: storefront keeps failing\n"+crashTable); err != nil {
		t.Fatal(err)
	}
	round1 := []protocol.ToolCallResult{
		{ToolName: "describe_pod", Result: "Name: storefront-6d9f7c-abcde\nState: Waiting\n  Reason: CrashLoopBackOff\n"},
		{ToolName: "get_pod_logs", Result: badAddrLog},
	}
	res, err := h.SendToolResults(ctx, "i", round1)
	if err != nil {
		t.Fatal(err)
	}
	if !res.HasToolCalls || len(res.FunctionCalls) != 1 || res.FunctionCalls[0].Name != "get_service_endpoints" ||
		res.FunctionCalls[0].Args["service"] != "catalog-svc" {
		t.Fatalf("round 2: want one get_service_endpoints for catalog-svc, got %+v", res)
	}
	for _, fc := range res.FunctionCalls {
		if _, has := fc.Args["namespace"]; has {
			t.Errorf("a call names a namespace itself: %+v", fc)
		}
	}

	round2 := []protocol.ToolCallResult{{ToolName: "get_service_endpoints", Result: "Name: catalog-svc\nSelector:   app=catalog\nEndpoints:   <none>\n"}}
	res, err = h.SendToolResults(ctx, "i", round2)
	if err != nil {
		t.Fatal(err)
	}
	if !res.HasToolCalls || len(res.FunctionCalls) != 1 || res.FunctionCalls[0].Name != "list_pods" ||
		res.FunctionCalls[0].Args["label_selector"] != "app=catalog" {
		t.Fatalf("round 3: want list_pods with the Service's selector, got %+v", res)
	}
	if _, has := res.FunctionCalls[0].Args["namespace"]; has {
		t.Errorf("list_pods names a namespace itself: %+v", res.FunctionCalls[0])
	}

	round3 := []protocol.ToolCallResult{{ToolName: "list_pods", Result: "No resources found in shop namespace.\n"}}
	res, err = h.SendToolResults(ctx, "i", round3)
	if err != nil {
		t.Fatal(err)
	}
	if res.HasToolCalls || !strings.Contains(res.TextResponse, "ROOT_CAUSE_CATEGORY:") {
		t.Fatalf("after the pod list the investigation must be answered, got %+v", res)
	}
	if len(h.targets) != 0 || len(h.tables) != 0 {
		t.Errorf("state was not released: targets %d, tables %d", len(h.targets), len(h.tables))
	}
}

// The lookups add evidence only. What the rules answer is what they answered before.
func TestTargetLookupDoesNotChangeTheRuleAnswer(t *testing.T) {
	ctx := context.Background()
	round1 := []protocol.ToolCallResult{
		{ToolName: "describe_pod", Result: "Last State: Terminated\n  Reason: OOMKilled\n  Exit Code: 137\n"},
		{ToolName: "get_pod_logs", Result: badAddrLog},
	}
	plain := NewHeuristicModel()
	want, err := plain.SendToolResults(ctx, "a", []protocol.ToolCallResult{round1[0], {ToolName: "get_pod_logs", Result: "INFO nothing here\n"}})
	if err != nil {
		t.Fatal(err)
	}

	h := NewHeuristicModel()
	if _, err := h.Analyze(ctx, "b", "Symptom: x\n"+crashTable); err != nil {
		t.Fatal(err)
	}
	res, err := h.SendToolResults(ctx, "b", round1)
	if err != nil || !res.HasToolCalls {
		t.Fatalf("want the lookup, got %+v %v", res, err)
	}
	// The Service is missing (NotFound): no pod list is asked for, and the answer follows at once.
	res, err = h.SendToolResults(ctx, "b", []protocol.ToolCallResult{{ToolName: "get_service_endpoints", Error: "Error from server (NotFound): services \"catalog-svc\" not found"}})
	if err != nil {
		t.Fatal(err)
	}
	if res.HasToolCalls {
		t.Fatalf("no selector, so no pod list: got %+v", res)
	}
	if !strings.Contains(res.TextResponse, "ROOT_CAUSE_CATEGORY: OOM_KILLED") || !strings.Contains(want.TextResponse, "ROOT_CAUSE_CATEGORY: OOM_KILLED") {
		t.Errorf("the rule answer changed:\nwith lookup: %s\nwithout:     %s", res.TextResponse, want.TextResponse)
	}
	// Words that only the target's output carries must not steer the rules.
	h2 := NewHeuristicModel()
	if _, err := h2.Analyze(ctx, "c", "Symptom: x\n"+crashTable); err != nil {
		t.Fatal(err)
	}
	if _, err := h2.SendToolResults(ctx, "c", []protocol.ToolCallResult{round1[0], round1[1]}); err != nil {
		t.Fatal(err)
	}
	res, _ = h2.SendToolResults(ctx, "c", []protocol.ToolCallResult{{ToolName: "get_service_endpoints", Result: "Selector: app=catalog\nEvents: <none>\n"}})
	res, _ = h2.SendToolResults(ctx, "c", []protocol.ToolCallResult{{ToolName: "list_pods", Result: "catalog-1   0/1   ImagePullBackOff   0   1m\n"}})
	if strings.Contains(res.TextResponse, "IMAGE_PULL_FAIL") {
		t.Errorf("the target's pod list steered the rules: %s", res.TextResponse)
	}
}

func TestHeuristicDoesNotLookUpWhenNoHostIsNamed(t *testing.T) {
	ctx := context.Background()
	for name, logs := range map[string]string{
		"no host":           "ERROR something broke\n",
		"another namespace": "ERROR GET http://catalog-svc.other-ns:8080/ failed\n",
		"an ip":             "ERROR GET http://10.43.1.1:8080/ failed\n",
		"host only in info": "INFO calling http://catalog-svc:8080/\n",
	} {
		h := NewHeuristicModel()
		res, err := h.SendToolResults(ctx, "i", []protocol.ToolCallResult{{ToolName: "get_pod_logs", Result: logs}})
		if err != nil {
			t.Fatal(err)
		}
		if res.HasToolCalls {
			t.Errorf("%s: asked for more: %+v", name, res.FunctionCalls)
		}
	}
	// A host in the pod DESCRIPTION (a start command, an event) is not a failed call either.
	h := NewHeuristicModel()
	res, _ := h.SendToolResults(ctx, "i", []protocol.ToolCallResult{
		{ToolName: "describe_pod", Result: "Command: wget http://catalog-svc:8080/ failed\n"},
		{ToolName: "get_pod_logs", Result: "INFO started\n"},
	})
	if res.HasToolCalls {
		t.Errorf("a host in the description started a lookup: %+v", res.FunctionCalls)
	}
}

func TestTargetLookupIgnoresAHostileSelector(t *testing.T) {
	ctx := context.Background()
	h := NewHeuristicModel()
	if _, err := h.SendToolResults(ctx, "i", []protocol.ToolCallResult{{ToolName: "get_pod_logs", Result: badAddrLog}}); err != nil {
		t.Fatal(err)
	}
	res, _ := h.SendToolResults(ctx, "i", []protocol.ToolCallResult{{ToolName: "get_service_endpoints", Result: "Selector:   a=b;rm -rf /\n"}})
	if res.HasToolCalls {
		t.Fatalf("a selector that the tools refuse must not be passed on: %+v", res.FunctionCalls)
	}
	if len(h.targets) != 0 {
		t.Errorf("state was not released")
	}
}

// However the results come back, the lookup never needs more than three rounds, and Forget releases a
// lookup that was cut short.
func TestTargetLookupIsBoundedAndForgettable(t *testing.T) {
	ctx := context.Background()
	h := NewHeuristicModel()
	res, _ := h.SendToolResults(ctx, "i", []protocol.ToolCallResult{{ToolName: "get_pod_logs", Result: badAddrLog}})
	rounds := 1
	svc := []protocol.ToolCallResult{{ToolName: "get_service_endpoints", Result: "Selector: app=catalog\n"}}
	for res.HasToolCalls && rounds < 10 {
		res, _ = h.SendToolResults(ctx, "i", svc) // the same answer, whatever was asked
		rounds++
	}
	if res.HasToolCalls || rounds > 3 {
		t.Fatalf("the lookup did not stop within 3 rounds (rounds %d)", rounds)
	}

	h.SendToolResults(ctx, "j", []protocol.ToolCallResult{{ToolName: "get_pod_logs", Result: badAddrLog}})
	if len(h.targets) != 1 {
		t.Fatalf("want one lookup in progress, got %d", len(h.targets))
	}
	h.Forget("j")
	if len(h.targets) != 0 {
		t.Errorf("Forget left state behind")
	}
}
