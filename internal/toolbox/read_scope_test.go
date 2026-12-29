package toolbox

import "testing"

func TestDefaultClusterConfinement(t *testing.T) {
	scope := InvestigationScope{Namespace: "shop"}
	for _, cfg := range []PolicyConfig{{}, {AllowSensitive: true}} {
		reg, pol := newTestPolicy(cfg)
		for _, params := range []map[string]string{{"node": "worker"}, {"namespace": "shop", "node": "worker"}} {
			if _, err := pol.Check("inv", scope, "get_node_conditions", params); err == nil {
				t.Error("node read allowed without operator approval")
			}
		}
		for _, tool := range reg.AllTools() {
			if tool.Name == "get_node_conditions" {
				t.Error("node tool advertised by default")
			}
		}
		if _, err := NewSandboxedExecutor(reg, 0, true).Execute(t.Context(), "get_node_conditions", map[string]string{"node": "worker"}); err == nil {
			t.Error("default executor built a node command")
		}
	}
}

func TestMissingReadScope(t *testing.T) {
	_, pol := newTestPolicy(PolicyConfig{})
	if _, err := pol.Check("x", InvestigationScope{Namespace: "shop"}, "list_pods", nil); err == nil {
		t.Error("missing namespace accepted")
	}
	if _, err := pol.Check("y", InvestigationScope{Namespace: "shop"}, "unknown", nil); err == nil {
		t.Error("unknown scope accepted")
	}
}

func TestReadScopePermissions(t *testing.T) {
	scope := InvestigationScope{Namespace: "shop"}
	reg, pol := newTestPolicy(PolicyConfig{AllowClusterReads: true})
	node := map[string]string{"node": "worker"}
	for _, tc := range []struct {
		tool   string
		params map[string]string
		allow  bool
	}{
		{"get_node_conditions", node, true},
		{"get_node_conditions", map[string]string{"node": "worker", "namespace": "shop"}, false},
		{"get_configmap", map[string]string{"configmap": "settings", "namespace": "shop"}, false},
		{"list_pods", map[string]string{"namespace": "other"}, false},
		{"list_pods", map[string]string{"namespace": "shop"}, true},
	} {
		if _, err := pol.Check("x", scope, tc.tool, tc.params); (err == nil) != tc.allow {
			t.Errorf("%s: %v", tc.tool, err)
		}
	}
	if _, err := pol.Check("missing", InvestigationScope{}, "get_node_conditions", node); err == nil {
		t.Error("missing investigation authorized")
	}
	if _, err := NewSandboxedExecutor(reg, 0, true).Execute(t.Context(), "get_node_conditions", node); err != nil {
		t.Fatal(err)
	}
	if _, err := NewSandboxedExecutor(reg, 0, true).Execute(t.Context(), "get_configmap", map[string]string{"configmap": "settings", "namespace": "shop"}); err == nil {
		t.Error("cluster permission enabled sensitive configuration")
	}
}

func TestReadScopeClassification(t *testing.T) {
	reg := (PolicyConfig{AllowClusterReads: true, AllowSensitive: true}).Registry()
	for name, tool := range reg.tools {
		requiredNS := false
		pod := false
		for _, p := range tool.Parameters {
			if p.Name == "namespace" {
				requiredNS = p.Required
			}
			if p.Name == "pod" {
				pod = true
			}
		}
		if (tool.Scope == WorkloadRead) != pod || (tool.Scope == ClusterRead) == requiredNS || reg.config.readDenial(tool) != "" {
			t.Errorf("%s has inconsistent read permissions", name)
		}
	}
	if reg.config.readDenial(&ToolDefinition{}) == "" {
		t.Error("unclassified tool was allowed")
	}
}

func TestServicePodScope(t *testing.T) {
	_, pol := newTestPolicy(PolicyConfig{AllowClusterReads: true, AllowSensitive: true})
	scope := InvestigationScope{Namespace: "shop", Service: "cart", ServicePods: []string{"cart-1"}}
	for _, tool := range []string{"get_pod_logs", "describe_pod", "get_resource_usage"} {
		for _, pod := range []string{"", "cart-10", "other", "cart-1"} {
			params := map[string]string{"namespace": "shop", "pod": pod}
			_, err := pol.Check(tool, scope, tool, params)
			if (err == nil) != (pod == "cart-1") {
				t.Errorf("%s %q: %v", tool, pod, err)
			}
		}
	}
}

func TestReadScopeExactDescriptions(t *testing.T) {
	reg := (PolicyConfig{AllowClusterReads: true}).Registry()
	for tool, kind := range map[string]string{"describe_pod": "pod", "get_service_endpoints": "service", "get_node_conditions": "node"} {
		params := map[string]string{kind: "web"}
		if kind != "node" {
			params["namespace"] = "shop"
		}
		_, args, err := reg.ValidateAndBuild(tool, params)
		if err != nil || len(args) < 2 || args[0] != "describe" || args[1] != kind+"/web" {
			t.Errorf("%s: %v %v", tool, args, err)
		}
	}
}
