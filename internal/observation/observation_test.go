package observation

import "testing"

func TestMemory(t *testing.T) {
	for line, want := range map[string]string{
		"No evidence of OOMKilled":               "",
		"OOMKilled events were not observed":     "",
		"OOMKilled=0 ENOSPC=0":                   "",
		`{"OOMKilled": 0}`:                       "",
		"Reason: OOMKilled":                      "Reason: OOMKilled",
		"web 0/1 OOMKilled 0 5m":                 "web 0/1 OOMKilled 0 5m",
		"No OOMKilled events; Reason: OOMKilled": "Reason: OOMKilled",
		"OOMKilled=1, OOMKilled=0":               "OOMKilled=1",
		"OOMKilled=0.5":                          "OOMKilled=0.5",
	} {
		if got := Memory(line); got != want {
			t.Errorf("%q: got %q, want %q", line, got, want)
		}
	}
}
