package observation

import "testing"

func TestConfigurationSupport(t *testing.T) {
	for _, tc := range []struct {
		line, quote string
		want        bool
	}{
		{"configuration error resolved", "configuration error", false},
		{"invalid configuration detected=false", "invalid configuration", false},
		{"invalid configuration check passed", "invalid configuration", false},
		{"invalid configuration was fixed", "invalid configuration", false},
		{"configuration error: false", "configuration error", false},
		{"no invalid configuration; fatal invalid configuration", "no invalid configuration", false},
		{"no invalid configuration; fatal invalid configuration", "fatal invalid configuration", true},
		{"startup complete; fatal invalid configuration", "startup complete", false},
		{"fatal: required setting database_url is missing", "required setting database_url is missing", true},
		{"panic: configuration validation failed: database_url must not be empty", "configuration validation failed", true},
		{"fatal: cannot parse config", "cannot parse config", true},
		{"fatal: missing required configuration environment variable: key", "missing required configuration", true},
	} {
		if got := SupportsConfigFailure(tc.line, tc.quote); got != tc.want {
			t.Errorf("%q in %q: got %v, want %v", tc.quote, tc.line, got, tc.want)
		}
	}
}
