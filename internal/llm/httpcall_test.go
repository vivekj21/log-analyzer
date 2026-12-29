package llm

import (
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"google.golang.org/genai"
	"k8s-log-analyzer/internal/toolbox"
)

func TestModelRedirects(t *testing.T) {
	for _, tc := range []struct {
		name   string
		status int
	}{
		{"cross-origin", 301}, {"cross-origin", 302}, {"cross-origin", 303},
		{"cross-origin", 307}, {"cross-origin", 308}, {"downgrade", 307}, {"same-origin", 308},
	} {
		t.Run(fmt.Sprintf("%s-%d", tc.name, tc.status), func(t *testing.T) {
			var sent, forwarded atomic.Int32
			sink := http.HandlerFunc(func(http.ResponseWriter, *http.Request) { forwarded.Add(1) })
			target := httptest.NewServer(sink)
			defer target.Close()
			location := target.URL
			if tc.name == "same-origin" {
				location = "/other"
			}
			mux := http.NewServeMux()
			mux.Handle("/other", sink)
			mux.HandleFunc("/model", func(w http.ResponseWriter, r *http.Request) {
				sent.Add(1)
				body, err := io.ReadAll(r.Body)
				if err != nil || r.Method != "POST" || !strings.Contains(string(body), "synthetic-log") || r.Header.Get("Authorization") != "Bearer synthetic-key" {
					t.Error("missing original authenticated log POST")
				}
				w.Header().Set("Location", location)
				http.Error(w, "synthetic-log", tc.status)
			})
			start := httptest.NewServer
			if tc.name == "downgrade" {
				start = httptest.NewTLSServer
			}
			origin := start(mux)
			defer origin.Close()
			caller := newHTTPCaller("test", "synthetic-key")
			caller.client.Transport = origin.Client().Transport
			_, err := caller.post(t.Context(), origin.URL+"/model", map[string]string{"Authorization": "Bearer synthetic-key"}, map[string]string{"log": "synthetic-log"})
			if err == nil || err.Error() != fmt.Sprintf("HTTP %d: model redirect refused", tc.status) {
				t.Errorf("unexpected redirect result: %v", err)
			}
			if sent.Load() != 1 || forwarded.Load() != 0 {
				t.Errorf("original requests %d, redirected requests %d", sent.Load(), forwarded.Load())
			}
		})
	}
}

func TestGeminiRejectsRedirect(t *testing.T) {
	var sent, forwarded atomic.Int32
	target := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { forwarded.Add(1) }))
	defer target.Close()
	origin := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		sent.Add(1)
		http.Redirect(w, r, target.URL, http.StatusTemporaryRedirect)
	}))
	defer origin.Close()
	t.Setenv("GOOGLE_GENAI_USE_VERTEXAI", "false")
	t.Setenv("GOOGLE_GEMINI_BASE_URL", origin.URL)
	c, err := NewClient(t.Context(), "synthetic-key", "gemini-test", toolbox.NewToolRegistry())
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	if url := c.client.ClientConfig().HTTPOptions.BaseURL; strings.TrimRight(url, "/") != origin.URL {
		t.Fatalf("unexpected SDK base URL %q", url)
	}
	_, err = c.client.Models.GenerateContent(t.Context(), c.modelName, genai.Text("synthetic-log"), nil)
	if err == nil || sent.Load() == 0 || forwarded.Load() != 0 {
		t.Fatalf("original requests %d, redirected requests %d, error %v", sent.Load(), forwarded.Load(), err)
	}
}

func TestGeminiInputBudget(t *testing.T) {
	var sent atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { sent.Add(1) }))
	defer srv.Close()
	t.Setenv("GOOGLE_GENAI_USE_VERTEXAI", "false")
	t.Setenv("GOOGLE_GEMINI_BASE_URL", srv.URL)
	c, err := NewClient(t.Context(), "synthetic-key", "gemini-test", toolbox.NewToolRegistry())
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	c.budget = NewBudget(BudgetConfig{MaxTokensPerInvestigation: 503})
	_, err = c.Analyze(t.Context(), "inv", strings.Repeat("x", 3000))
	if err == nil || !strings.Contains(err.Error(), "budget exceeded") || sent.Load() != 0 {
		t.Fatalf("sent=%d err=%v", sent.Load(), err)
	}
}

func TestGeminiSDKTransportPolicy(t *testing.T) {
	t.Setenv("GOOGLE_GENAI_USE_VERTEXAI", "false")
	t.Setenv("GOOGLE_GEMINI_BASE_URL", "http://model.invalid/secret-path")
	cfg := ProviderConfig{Provider: ProviderGemini, APIKey: "synthetic-key", Model: "gemini-test"}
	for _, allow := range []bool{false, true} {
		cfg.AllowHTTP = allow
		c, err := NewLive(t.Context(), cfg, toolbox.NewToolRegistry())
		if err == nil {
			c.Close()
		}
		if allow && err != nil {
			t.Fatal(err)
		}
		if !allow && (err == nil || !strings.Contains(err.Error(), "--allow-http") || strings.Contains(err.Error(), "secret-path")) {
			t.Errorf("unexpected SDK endpoint validation result: %v", err)
		}
	}
}
