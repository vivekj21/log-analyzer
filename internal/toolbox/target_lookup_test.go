package toolbox

import "testing"

// The rule-based collector looks up the Service a failing pod called, then the pods behind it. Both calls
// must stay in the namespace of the investigation, and the whole investigation must stay inside the call budget.
func TestTargetLookupCallsStayInTheNamespace(t *testing.T) {
	_, pol := newTestPolicy(PolicyConfig{})
	scope := InvestigationScope{Namespace: "shop"}
	calls := []struct {
		tool   string
		params map[string]string
	}{
		{"get_service_endpoints", map[string]string{"namespace": "shop", "service": "catalog-svc"}},
		{"list_pods", map[string]string{"namespace": "shop", "label_selector": "app=catalog"}},
	}
	for _, c := range calls {
		if _, err := pol.Check("inv", scope, c.tool, c.params); err != nil {
			t.Errorf("%s in the investigation's namespace was denied: %v", c.tool, err)
		}
		other := map[string]string{}
		for k, v := range c.params {
			other[k] = v
		}
		other["namespace"] = "payments"
		if denial, err := pol.Check("inv-other", scope, c.tool, other); err == nil {
			t.Errorf("%s in another namespace was allowed", c.tool)
		} else if len(denial) < 7 || denial[:7] != "DENIED:" {
			t.Errorf("%s: denial %q", c.tool, denial)
		}
	}
}

// Five calls are made before the lookup (caller Service, pod list, events, pod description, pod logs); the
// lookup adds two. That must fit the default budget with room to spare.
func TestTargetLookupFitsTheDefaultCallBudget(t *testing.T) {
	const before, lookup = 5, 2
	if before+lookup > defaultMaxCalls {
		t.Fatalf("%d calls do not fit the default budget", before+lookup)
	}
}
