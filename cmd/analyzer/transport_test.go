package main

import (
	"context"
	"net"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestRESTServerPolicy(t *testing.T) {
	for input, want := range map[string]string{
		"api.example.org:8443":            "https://api.example.org:8443",
		"https://api.example.org/prefix/": "https://api.example.org/prefix",
		"[::1]:8080":                      "http://[::1]:8080",
		"127.0.0.2:8080":                  "http://127.0.0.2:8080",
		"LOCALHOST:8080":                  "http://localhost:8080",
		"[2001:db8::1]:8080":              "https://[2001:db8::1]:8080",
	} {
		got, err := normalizeServer(input, false)
		if err != nil || got != want {
			t.Errorf("%s: got %q, %v", input, got, err)
		}
	}
	for _, input := range []string{"http://api.example.org", "http://localhost.example.org", "http://192.0.2.1", "http://[2001:db8::1]", "http://0.0.0.0", "http://localhost@remote.example.org", "https://user:private@api.example.org", "https://api.example.org/?token=private", "https://api.example.org/#private", "http://:80"} {
		if _, err := normalizeServer(input, false); err == nil || strings.Contains(err.Error(), "private") {
			t.Errorf("unsafe address accepted or echoed: %s", input)
		}
	}
}

func TestRESTRejectsBeforeTokenLoad(t *testing.T) {
	e := newEnv(t)
	for _, prefix := range [][]string{nil, {"rate", "abc123", "right"}} {
		args := append(prefix, "--server", "http://remote.invalid", "--token-file", filepath.Join(e.work, "missing"))
		r := run(t, e.work, e.home, e.noGit, args...)
		if r.code != 2 || !strings.Contains(r.stderr, "https") || strings.Contains(r.stderr, "missing") {
			t.Errorf("expected refusal before token load: %d %s", r.code, r.stderr)
		}
	}
}

func TestRESTNoRedirect(t *testing.T) {
	var hits atomic.Int32
	dst := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { hits.Add(1) }))
	defer dst.Close()
	src := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, dst.URL, http.StatusTemporaryRedirect)
	}))
	defer src.Close()
	e := newEnv(t)
	for _, prefix := range [][]string{nil, {"rate", "abc123", "right"}} {
		r := run(t, e.work, e.home, e.noGit, append(prefix, "--server", src.URL)...)
		if r.code != 1 || !strings.Contains(r.stderr, "redirect") || hits.Load() != 0 {
			t.Errorf("redirect not refused: %d hits %d", r.code, hits.Load())
		}
	}
}

func TestRESTOptIn(t *testing.T) {
	for _, tc := range []struct{ input, want string }{
		{"http://api.example.org:8080", "http://api.example.org:8080"},
		{"api.example.org", "https://api.example.org"},
		{"https://api.example.org", "https://api.example.org"},
	} {
		got, err := normalizeServer(tc.input, true)
		if err != nil || got != tc.want {
			t.Fatalf("got %s %v", got, err)
		}
	}
	e := newEnv(t)
	for _, prefix := range [][]string{nil, {"rate", "abc123", "right"}} {
		r := run(t, e.work, e.home, e.noGit, append(prefix, "--server", "http://remote.invalid", "--allow-server-http", "--token-file", filepath.Join(e.work, "missing"))...)
		if r.code == 0 || !strings.Contains(r.stderr, "unencrypted") || !strings.Contains(r.stderr, "Cannot load the token") {
			t.Fatalf("expected explicit warning before token load: %s", r.stderr)
		}
	}
}

func TestRESTHTTPSAndDowngrade(t *testing.T) {
	var hits atomic.Int32
	dst := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { hits.Add(1) }))
	defer dst.Close()
	src := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.TLS == nil || r.Header.Get("Authorization") != "Bearer synthetic" {
			t.Error("expected authenticated TLS request")
		}
		if r.URL.Path == "/redirect" {
			http.Redirect(w, r, dst.URL, http.StatusPermanentRedirect)
		}
	}))
	defer src.Close()
	// Use the test certificate's DNS name and route only the socket to loopback.
	tr := src.Client().Transport.(*http.Transport).Clone()
	tr.DialContext = func(ctx context.Context, network, addr string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, network, src.Listener.Addr().String())
	}
	c := restClient(5 * time.Second)
	c.Transport = tr
	defer c.CloseIdleConnections()
	base, err := normalizeServer("example.com", false)
	if err != nil {
		t.Fatal(err)
	}
	for path, status := range map[string]int{"/": 200, "/redirect": 308} {
		req, err := http.NewRequest(http.MethodPost, base+path, strings.NewReader("synthetic"))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Authorization", "Bearer synthetic")
		resp, err := c.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		if resp.StatusCode != status || hits.Load() != 0 {
			t.Fatalf("status %d, plaintext requests %d", resp.StatusCode, hits.Load())
		}
	}
}
