package agent

import (
	"testing"

	"k8s-log-analyzer/internal/protocol"
	"k8s-log-analyzer/internal/toolbox"
)

func TestFinishDropsStateAndRunsHook(t *testing.T) {
	p := &ProducerAgent{
		investigations: map[string]*protocol.Investigation{"a": {}, "b": {}},
		followUpCounts: map[string]int{"a": 2, "b": 1},
	}
	var got []string
	p.SetCleanup(func(id string) { got = append(got, id) })
	p.finish("a")
	if _, ok := p.investigations["a"]; ok {
		t.Fatal("investigation a leaked")
	}
	if _, ok := p.followUpCounts["a"]; ok {
		t.Fatal("follow-up count a leaked")
	}
	if len(p.investigations) != 1 || len(got) != 1 || got[0] != "a" {
		t.Fatalf("b must stay and hook must run once for a: %v %v", p.investigations, got)
	}
}

func TestWithNamespace(t *testing.T) {
	in := []protocol.FetchRequestPayload{
		{ToolName: "get_pod_logs", Parameters: map[string]string{"pod": "x"}},
		{ToolName: "list_pods", Parameters: map[string]string{"namespace": "other"}},
		{ToolName: "get_events"},
	}
	out := withNamespace(in, "la-demo", toolbox.NewToolRegistry())
	if out[0].Parameters["namespace"] != "la-demo" || out[2].Parameters["namespace"] != "la-demo" {
		t.Fatalf("namespace not filled: %+v", out)
	}
	if out[1].Parameters["namespace"] != "other" {
		t.Fatal("existing namespace must be kept (policy decides if it is allowed)")
	}
	if _, ok := in[0].Parameters["namespace"]; ok {
		t.Fatal("input must not be mutated")
	}
}

// A node is not in a namespace: adding one made get_node_conditions fail its own parameter check
// on every call, so the model could never read node conditions.
func TestWithNamespaceSkipsToolsWithoutNamespace(t *testing.T) {
	in := []protocol.FetchRequestPayload{{ToolName: "get_node_conditions", Parameters: map[string]string{"node": "n1"}}}
	out := withNamespace(in, "la-demo", toolbox.NewToolRegistry())
	if _, ok := out[0].Parameters["namespace"]; ok {
		t.Fatalf("namespace must not be added to a tool that has no namespace parameter: %v", out[0].Parameters)
	}
}

// Every registered tool must get through the same steps a model's request takes in production:
// fill in the namespace, pass the policy, pass the tool's own parameter check. A tool that cannot is dead.
func TestEveryToolIsReachable(t *testing.T) {
	sample := map[string]string{
		"namespace": "la-demo", "pod": "web-1", "container": "app", "since": "1h", "tail_lines": "50",
		"previous": "false", "label_selector": "app=web", "field_selector": "type=Warning",
		"deployment": "web", "service": "web", "node": "node-1", "configmap": "cfg", "hpa": "web",
	}
	cfg := toolbox.PolicyConfig{AllowSensitive: true, AllowClusterReads: true}
	reg := cfg.Registry()
	pol := toolbox.NewPolicy(reg, cfg)
	for _, tool := range reg.AllTools() {
		params := map[string]string{}
		for _, d := range tool.Parameters {
			v, ok := sample[d.Name]
			if !ok {
				t.Fatalf("tool %s has parameter %q with no sample value: add one to this test", tool.Name, d.Name)
			}
			if d.Name != "namespace" { // the producer fills the namespace in, as in production
				params[d.Name] = v
			}
		}
		req := withNamespace([]protocol.FetchRequestPayload{{ToolName: tool.Name, Parameters: params}}, "la-demo", reg)[0]
		if den, err := pol.Check("inv-"+tool.Name, toolbox.InvestigationScope{Namespace: "la-demo"}, req.ToolName, req.Parameters); err != nil {
			t.Errorf("%s: policy refused a valid call: %s", tool.Name, den)
		}
		if _, _, err := reg.ValidateAndBuild(req.ToolName, req.Parameters); err != nil {
			t.Errorf("%s: the tool refused a valid call: %v", tool.Name, err)
		}
	}
}

// The saver gets everything that was collected, once, and finish still drops the state.
func TestFinishHandsTheEvidenceToTheSaverOnce(t *testing.T) {
	inv := protocol.NewInvestigation("a", "sym", "ns", "", "1h")
	inv.AddEvidence(protocol.FetchResponsePayload{ToolName: "list_pods", Output: "p"})
	inv.AddEvidence(protocol.FetchResponsePayload{ToolName: "get_events", Output: "e", Error: "boom"})
	p := &ProducerAgent{
		investigations: map[string]*protocol.Investigation{"a": inv},
		followUpCounts: map[string]int{},
	}
	var calls int
	var got []protocol.FetchResponsePayload
	var gotID string
	p.SetEvidenceSaver(func(id string, ev []protocol.FetchResponsePayload) { calls++; gotID = id; got = ev })
	p.finish("a")
	p.finish("a") // a second finish of the same investigation must not save again
	if calls != 1 || gotID != "a" {
		t.Fatalf("the saver must run exactly once for investigation a: calls=%d id=%q", calls, gotID)
	}
	if len(got) != 2 || got[0].ToolName != "list_pods" || got[1].ToolName != "get_events" || got[1].Error != "boom" {
		t.Fatalf("the saver must get all the evidence, in order: %+v", got)
	}
	got[0].Output = "changed" // the saver holds a copy: changing it must not change the investigation
	if inv.EvidenceSnapshot()[0].Output != "p" {
		t.Fatal("the saver must get a copy, not the investigation's own list")
	}
	if _, ok := p.investigations["a"]; ok {
		t.Fatal("finish must still drop the investigation")
	}
}

func TestFinishWithoutASaverIsUnchanged(t *testing.T) {
	p := &ProducerAgent{
		investigations: map[string]*protocol.Investigation{"a": protocol.NewInvestigation("a", "", "ns", "", "1h")},
		followUpCounts: map[string]int{},
	}
	p.finish("a") // must not panic with no saver
}
