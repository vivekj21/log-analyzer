package agent

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"k8s-log-analyzer/internal/protocol"
)

func TestAnalyzeRawLogs_OOM(t *testing.T) {
	logs := `
2026-10-27T05:00:01Z [info] Server starting up on port 8080
2026-10-27T05:05:10Z [warn] High memory pressure detected
2026-10-27T05:05:12Z java.lang.OutOfMemoryError: Java heap space
2026-10-27T05:05:13Z kernel: [12345.67] Out of memory: Kill process 99 (java) score 850 or sacrifice child
2026-10-27T05:05:14Z terminated with exit code 137
`
	issue := AnalyzeRawLogs(logs)
	if issue.Severity != "P0" {
		t.Fatalf("expected P0 severity for OOM, got %s", issue.Severity)
	}
	if !strings.Contains(issue.Title, "OOM") {
		t.Fatalf("expected title to mention OOM, got %s", issue.Title)
	}
	if !strings.Contains(issue.RootCause, "memory") {
		t.Fatalf("expected root cause to mention memory, got %s", issue.RootCause)
	}
}

func TestAnalyzeRawLogs_Panic(t *testing.T) {
	logs := `
panic: runtime error: invalid memory address or nil pointer dereference
[signal SIGSEGV: segmentation violation code=0x1 addr=0x0 pc=0x123456]
goroutine 42 [running]:
main.processOrder(0x0)
	/app/order.go:88 +0x3a
`
	issue := AnalyzeRawLogs(logs)
	if issue.Severity != "P0" {
		t.Fatalf("expected P0 severity for Panic, got %s", issue.Severity)
	}
	if !strings.Contains(issue.Title, "Panic") {
		t.Fatalf("expected title to mention Panic, got %s", issue.Title)
	}
}

func TestAnalyzeRawLogs_Http5xxAndTimeouts(t *testing.T) {
	var sb strings.Builder
	for i := 0; i < 10; i++ {
		sb.WriteString("2026-10-27 05:00:00 [error] upstream gateway timeout context deadline exceeded HTTP 504\n")
	}

	issue := AnalyzeRawLogs(sb.String())
	if issue.Severity != "P2" {
		t.Fatalf("expected P2 severity for timeouts, got %s", issue.Severity)
	}
}

func TestGitAgent_PersistIssueToRepo(t *testing.T) {
	tempDir, err := os.MkdirTemp("", "git-agent-test-*")
	if err != nil {
		t.Fatalf("failed to create temp dir: %v", err)
	}
	defer os.RemoveAll(tempDir)

	// Ensure git init works in temp dir
	initCmd := exec.Command("git", "init", "-b", "main")
	initCmd.Dir = tempDir
	if out, err := initCmd.CombinedOutput(); err != nil {
		t.Fatalf("git init failed: %s (%v)", string(out), err)
	}

	// Create an initial commit so branch switching is valid
	dummyFile := filepath.Join(tempDir, "README.md")
	_ = os.WriteFile(dummyFile, []byte("# Test Repo\n"), 0644)
	_ = exec.Command("git", "-C", tempDir, "config", "user.name", "Test").Run()
	_ = exec.Command("git", "-C", tempDir, "config", "user.email", "test@test.local").Run()
	_ = exec.Command("git", "-C", tempDir, "add", "README.md").Run()
	_ = exec.Command("git", "-C", tempDir, "commit", "-m", "initial commit").Run()

	bus := protocol.NewAgentBus(10)
	cfg := DefaultGitAgentConfig()
	cfg.RepoDir = tempDir
	cfg.CreateBranch = true

	gitAgent := NewGitAgent(bus, cfg)

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	sampleLogs := `
2026-10-27T01:00:00Z [fatal] OutOfMemoryError: Java heap space
2026-10-27T01:00:01Z [error] container died with exit code 137
`

	req := protocol.GitPersistRequestPayload{
		InvestigationID: "test-inv-001",
		Title:           "Payment Service OOM Crash",
		Namespace:       "production",
		Service:         "payment-service",
		Symptom:         "Pods crashing with exit code 137",
		RawLogs:         sampleLogs,
		RepoDir:         tempDir,
		CreateBranch:    true,
	}

	res, err := gitAgent.PersistIssue(ctx, req)
	if err != nil {
		t.Fatalf("PersistIssue failed: %v", err)
	}

	if res.CommitHash == "" {
		t.Fatalf("expected commit hash to be non-empty")
	}

	if !strings.HasPrefix(res.FilePath, ".log-analyzer/incidents") {
		t.Fatalf("expected incident file path in .log-analyzer/incidents dir, got %s", res.FilePath)
	}
	//if !strings.HasPrefix(res.FilePath, "incidents") {
	//	t.Fatalf("expected incident file path in incidents dir, got %s", res.FilePath)
	//}

	// Verify file on disk exists and contains YAML frontmatter
	fullPath := filepath.Join(tempDir, res.FilePath)
	content, err := os.ReadFile(fullPath)
	if err != nil {
		t.Fatalf("failed to read persisted incident file: %v", err)
	}

	if !strings.Contains(string(content), "id: \"test-inv-001\"") {
		t.Fatalf("persisted file missing investigation id: %s", string(content))
	}

	if !strings.Contains(string(content), "severity: \"P0\"") {
		t.Fatalf("expected P0 severity in frontmatter: %s", string(content))
	}

	// Verify git log contains commit
	logCmd := exec.Command("git", "-C", tempDir, "log", "-n", "1", "--oneline")
	out, err := logCmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git log failed: %v", err)
	}

	if !strings.Contains(string(out), "Payment Service OOM Crash") {
		t.Fatalf("git log does not contain commit message: %s", string(out))
	}
}

func TestAllTestdataScenarios(t *testing.T) {
	testCases := []struct {
		fileName         string
		expectedSeverity string
		expectedKeyword  string
	}{
		{"01-jvm-heap-oom-crash.log", "P0", "OOM"},
		{"02-go-panic-nil-pointer.log", "P0", "Panic"},
		{"03-k8s-crashloop-probe-failure.log", "P1", "CrashLoop"},
		{"04-database-deadlock-connection-pool.log", "P1", "Deadlock"},
		{"05-microservice-cascade-504-timeout.log", "P2", "Timeout"},
		{"06-tls-certificate-expiry.log", "P1", "TLS"},
		{"07-disk-pressure-read-only-fs.log", "P0", "Disk"},
		{"08-auth-security-bruteforce-jwt-tampering.log", "P1", "Security"},
		{"09-python-fastapi-unhandled-traceback.log", "P0", "Panic"},
		{"10-healthy-production-baseline.log", "P3", "No Known Fault"},
	}

	testdataDir := filepath.Join("..", "..", "testdata", "logs")

	for _, tc := range testCases {
		t.Run(tc.fileName, func(t *testing.T) {
			path := filepath.Join(testdataDir, tc.fileName)
			data, err := os.ReadFile(path)
			if err != nil {
				t.Fatalf("failed to read test file %s: %v", path, err)
			}

			issue := AnalyzeRawLogs(string(data))
			if issue.Severity != tc.expectedSeverity {
				t.Errorf("%s: expected severity %s, got %s", tc.fileName, tc.expectedSeverity, issue.Severity)
			}
			if !strings.Contains(issue.Title, tc.expectedKeyword) && !strings.Contains(issue.Summary, tc.expectedKeyword) {
				t.Errorf("%s: expected keyword %s in title (%s) or summary (%s)", tc.fileName, tc.expectedKeyword, issue.Title, issue.Summary)
			}
		})
	}
}

func TestRealProductionLogs(t *testing.T) {
	testCases := []struct {
		fileName         string
		expectedSeverity string
		expectedKeyword  string
	}{
		{"prod-k8s-payment-service-oom-storm.log", "P0", "OOM"},
		{"prod-k8s-ecommerce-panic-under-load.log", "P0", "Panic"},
		{"prod-k8s-envoy-gateway-cascade-504.log", "P2", "Timeout"},
		{"real-linux-syslog.log", "P1", "Security"},
		{"real-openssh-auth.log", "P1", "Security"},
		{"real-zookeeper.log", "P1", "Consensus"},
		{"real-openstack.log", "P2", "Cloud"},
	}

	prodDir := filepath.Join("..", "..", "testdata", "production_logs")

	for _, tc := range testCases {
		t.Run(tc.fileName, func(t *testing.T) {
			path := filepath.Join(prodDir, tc.fileName)
			data, err := os.ReadFile(path)
			if err != nil {
				if os.IsNotExist(err) && strings.HasPrefix(tc.fileName, "real-") && os.Getenv("LOG_ANALYZER_REQUIRE_SAMPLES") != "1" {
					t.Skipf("%s is a third-party Loghub sample and is not in the repo: run scripts/fetch-loghub-samples.sh", tc.fileName)
				}
				t.Fatalf("failed to read production log %s: %v", path, err)
			}

			issue := AnalyzeRawLogs(string(data))
			if issue.Severity != tc.expectedSeverity {
				t.Errorf("%s: expected severity %s, got %s", tc.fileName, tc.expectedSeverity, issue.Severity)
			}
			if !strings.Contains(issue.Title, tc.expectedKeyword) && !strings.Contains(issue.Summary, tc.expectedKeyword) {
				t.Errorf("%s: expected keyword %s in title (%s) or summary (%s)", tc.fileName, tc.expectedKeyword, issue.Title, issue.Summary)
			}
		})
	}
}

// A log that only looks quiet must not be called healthy: errors the simple rules do not know are reported
// as errors with an unknown cause. A log with no error lines still counts as healthy.
func TestUnknownErrorsAreNotCalledHealthy(t *testing.T) {
	quiet := AnalyzeRawLogs("INFO started\nINFO listening on :8080\nINFO request ok\n")
	if !strings.Contains(quiet.Title, "No Known Fault") || strings.Contains(quiet.Title+quiet.Summary+quiet.RootCause, "Healthy") {
		t.Errorf("a quiet log: got %q", quiet.Title)
	}
	odd := AnalyzeRawLogs("INFO started\nERROR billing: ledger checksum mismatch for batch 77\nERROR billing: giving up\n")
	if strings.Contains(odd.Title, "No Known Fault") || !strings.Contains(odd.Title, "Cause Not Recognized") || odd.Severity != "P2" {
		t.Errorf("a log with unknown errors: got %q %s", odd.Title, odd.Severity)
	}
	if !strings.Contains(odd.Summary, "2 lines") {
		t.Errorf("the summary must count the lines: %q", odd.Summary)
	}
}

// A very long line must not hide the lines after it. A bufio.Scanner stops at its first line over 64 KiB
// and the result would look complete; the lines after it were never checked.
func TestVeryLongLineDoesNotHideLaterLines(t *testing.T) {
	logs := strings.Repeat("x", 300<<10) + "\nroutine line\npanic: runtime error: invalid memory address\n"
	got := AnalyzeRawLogs(logs)
	if !strings.Contains(got.Title, "Panic") {
		t.Fatalf("the panic after the long line must be found, got %q", got.Title)
	}
}

func TestCriticalObservations(t *testing.T) {
	for _, line := range []string{
		"No OOMKilled events", "OOMKilled=0", "No SIGTERM received", "SIGTERM received", "SIGKILL",
		"container died with exit code 137", "terminated with exit code 137", "No CrashLoopBackOff",
		"ENOSPC=0", "DiskPressure: False", "ENOSPC errors: 0", "no space left on device errors=0",
	} {
		issue := AnalyzeRawLogs(line)
		if issue.Severity == "P0" || issue.Severity == "P1" || !strings.Contains(issue.RootCause, "Not determined") {
			t.Errorf("%q: %s %s", line, issue.Severity, issue.Title)
		}
	}
	for line, want := range map[string]string{
		"No OOMKilled events\nReason: OOMKilled": "OOM", "OOMKilled=0; OOMKilled=2": "OOM",
		"kernel: Out of memory: Kill process 99": "OOM", "ENOSPC=0\nwrite: no space left on device": "Disk",
		"No SIGTERM received\nCrashLoopBackOff": "CrashLoop",
	} {
		if got := AnalyzeRawLogs(line); !strings.Contains(got.Title, want) {
			t.Errorf("%q: got %s, want %s", line, got.Title, want)
		}
	}
}

func TestUnsupportedCriticalLogs(t *testing.T) {
	for _, line := range []string{
		"No signs of an OOMKilled event",
		"No evidence of an OOMKilled event",
		"OOMKilled events in last hour: 0",
		"INFO no panic: all checks passed",
		"OOMKilled detected=false",
		"panic: 0.00 retries=5",
		"NullPointerException observed=false",
		"ENOSPC errors in the last 5 minutes: 0",
		"No signs of a CrashLoopBackOff",
		"SIGSEGV",
		"stack trace:",
		"possible panic: check logs",
		"DiskPressure Unknown",
		"fatal error: false",
	} {
		if got := AnalyzeRawLogs(line); got.Severity == "P0" || got.Severity == "P1" {
			t.Errorf("%q: %s %s", line, got.Severity, got.Title)
		}
	}
}

func TestNegatedPanicFallback(t *testing.T) {
	const clear = "INFO no panic: all checks passed"
	if issue := AnalyzeRawLogs(clear); issue.Severity != "P3" {
		t.Fatal(issue)
	}
	if issue := AnalyzeRawLogs(clear + "\nERROR request failed"); issue.Severity != "P2" {
		t.Fatal(issue)
	}
	for s, want := range map[string]int{clear: 0, clear + "\nERROR request failed": 1, clear + " ERROR timeout": 1, "panic: bad index": 1, "PANIC database unavailable": 1} {
		if got := errorLines(s); got != want {
			t.Errorf("%q got %d want %d", s, got, want)
		}
	}
}
