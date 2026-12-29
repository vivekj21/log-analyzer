package main

import (
	"bytes"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"testing"
)

// These tests build the real analyzer program and run it, so they check what a user sees:
// what is printed, which files appear, the exit code, and what happens when git is missing.

var binPath, goTool string

func TestMain(m *testing.M) {
	dir, err := os.MkdirTemp("", "analyzer-e2e")
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	binPath = filepath.Join(dir, "analyzer")
	if runtime.GOOS == "windows" {
		binPath += ".exe"
	}
	goTool, err = exec.LookPath("go")
	if err != nil {
		goTool = filepath.Join(runtime.GOROOT(), "bin", "go")
	}
	if out, err := exec.Command(goTool, "build", "-o", binPath, ".").CombinedOutput(); err != nil {
		fmt.Fprintf(os.Stderr, "cannot build the analyzer: %v\n%s", err, out)
		os.Exit(1)
	}
	code := m.Run()
	os.RemoveAll(dir)
	os.Exit(code)
}

type result struct {
	stdout, stderr string
	code           int
}

// run starts the analyzer with a clean environment. path is the whole PATH it gets.
func run(t *testing.T, work, home, path string, args ...string) result {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("these tests use a POSIX PATH")
	}
	cmd := exec.Command(binPath, args...)
	cmd.Dir = work
	cmd.Env = []string{"PATH=" + path, "HOME=" + home, "USERPROFILE=" + home}
	var so, se bytes.Buffer
	cmd.Stdout, cmd.Stderr = &so, &se
	err := cmd.Run()
	code := 0
	if ee, ok := err.(*exec.ExitError); ok {
		code = ee.ExitCode()
	} else if err != nil {
		t.Fatalf("cannot run the analyzer: %v", err)
	}
	return result{so.String(), se.String(), code}
}

const oomLog = "2026-10-27T05:05:13Z kernel: Out of memory: Kill process 99 (java) score 850 or sacrifice child\n" +
	"2026-10-27T05:05:14Z terminated with exit code 137\n"

type env struct {
	work, home, noGit, logFile string
}

func newEnv(t *testing.T) env {
	t.Helper()
	e := env{work: t.TempDir(), home: t.TempDir(), noGit: t.TempDir(), logFile: filepath.Join(t.TempDir(), "app.log")}
	if err := os.WriteFile(e.logFile, []byte(oomLog), 0o600); err != nil {
		t.Fatal(err)
	}
	return e
}

func (e env) logRun(t *testing.T, path string, extra ...string) result {
	args := append([]string{"--log-file", e.logFile, "--llm", "heuristic"}, extra...)
	return run(t, e.work, e.home, path, args...)
}

func mustHaveReport(t *testing.T, r result) {
	t.Helper()
	for _, want := range []string{"## Autonomous Log Analysis", "OOM", "Remediation Guidance"} {
		if !strings.Contains(r.stdout, want) {
			t.Fatalf("stdout does not hold the full report (missing %q):\n%s\nstderr:\n%s", want, r.stdout, r.stderr)
		}
	}
}

func empty(t *testing.T, dir string) {
	t.Helper()
	entries, _ := os.ReadDir(dir)
	if len(entries) != 0 {
		var names []string
		for _, e := range entries {
			names = append(names, e.Name())
		}
		t.Fatalf("%s should be empty, found %v", dir, names)
	}
}

func needGit(t *testing.T) string {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git is not installed")
	}
	return os.Getenv("PATH")
}

func TestLogFileDefaultPrintsReportAndNeedsNothing(t *testing.T) {
	e := newEnv(t)
	r := e.logRun(t, e.noGit) // no git on PATH at all
	if r.code != 0 {
		t.Fatalf("exit %d\n%s", r.code, r.stderr)
	}
	mustHaveReport(t, r)
	empty(t, e.work)
	empty(t, e.home) // nothing saved anywhere unless asked
}

func TestOutputFileHoldsTheSameReportAsTheScreen(t *testing.T) {
	e := newEnv(t)
	for _, flagName := range []string{"--output", "-o"} {
		target := filepath.Join(e.work, "out", flagName[len(flagName)-1:]+".md")
		r := e.logRun(t, e.noGit, flagName, target)
		if r.code != 0 {
			t.Fatalf("%s: exit %d\n%s", flagName, r.code, r.stderr)
		}
		mustHaveReport(t, r)
		got, err := os.ReadFile(target)
		if err != nil {
			t.Fatalf("%s: %v", flagName, err)
		}
		if strings.TrimRight(string(got), "\n") != strings.TrimRight(r.stdout, "\n") {
			t.Fatalf("%s: file and screen differ.\nfile:\n%s\nscreen:\n%s", flagName, got, r.stdout)
		}
	}
}

func TestOutputFolderGetsOneNamedFile(t *testing.T) {
	e := newEnv(t)
	dir := filepath.Join(e.work, "reports") + "/"
	r := e.logRun(t, e.noGit, "--output", dir)
	if r.code != 0 {
		t.Fatalf("exit %d\n%s", r.code, r.stderr)
	}
	mustHaveReport(t, r)
	files, _ := filepath.Glob(filepath.Join(e.work, "reports", "*.md"))
	if len(files) != 1 || !strings.Contains(files[0], "oom") {
		t.Fatalf("expected one .md file named after the issue, got %v", files)
	}
}

func TestUnwritableOutputOnlyWarns(t *testing.T) {
	e := newEnv(t)
	blocker := filepath.Join(e.work, "afile")
	os.WriteFile(blocker, []byte("x"), 0o600)
	r := e.logRun(t, e.noGit, "--output", filepath.Join(blocker, "r.md"))
	if r.code != 0 {
		t.Fatalf("a failed save must not change the exit code, got %d\n%s", r.code, r.stderr)
	}
	mustHaveReport(t, r)
	if !strings.Contains(r.stderr, "WARNING: the report was NOT saved") {
		t.Fatalf("no clear warning:\n%s", r.stderr)
	}
}

func TestGitMissingOnlyWarnsAndCreatesNothing(t *testing.T) {
	e := newEnv(t)
	repo := filepath.Join(e.work, "repo")
	for _, args := range [][]string{{"--git"}, {"--git-repo", repo}} {
		r := e.logRun(t, e.noGit, append(args, "--output", filepath.Join(e.work, "kept.md"))...)
		if r.code != 0 {
			t.Fatalf("%v: exit %d\n%s", args, r.code, r.stderr)
		}
		mustHaveReport(t, r)
		if !strings.Contains(r.stderr, "git is not installed") {
			t.Fatalf("%v: no clear git warning:\n%s", args, r.stderr)
		}
		if _, err := os.Stat(repo); err == nil {
			t.Fatalf("%v: the repo folder was created although git is missing", args)
		}
		if _, err := os.Stat(filepath.Join(e.work, "kept.md")); err != nil {
			t.Fatalf("%v: the file output must still be written: %v", args, err)
		}
	}
	empty(t, e.home)
}

func TestGitRepoFlagTurnsGitOnAndStillPrints(t *testing.T) {
	path := needGit(t)
	e := newEnv(t)
	repo := filepath.Join(e.work, "repo")
	r := e.logRun(t, path, "--git-repo", repo)
	if r.code != 0 {
		t.Fatalf("exit %d\n%s", r.code, r.stderr)
	}
	mustHaveReport(t, r)
	out, err := exec.Command("git", "-C", repo, "log", "--oneline").CombinedOutput()
	if err != nil || len(strings.TrimSpace(string(out))) == 0 {
		t.Fatalf("expected one commit in %s: %v\n%s", repo, err, out)
	}
	files, _ := filepath.Glob(filepath.Join(repo, ".log-analyzer", "incidents", "*.md"))
	if len(files) != 1 {
		t.Fatalf("expected one incident file, got %v", files)
	}
}

func TestGitFlagUsesDefaultRepoInHome(t *testing.T) {
	path := needGit(t)
	e := newEnv(t)
	r := e.logRun(t, path, "--git")
	if r.code != 0 {
		t.Fatalf("exit %d\n%s", r.code, r.stderr)
	}
	mustHaveReport(t, r)
	if _, err := os.Stat(filepath.Join(e.home, "log-analyzer-incidents", ".git")); err != nil {
		t.Fatalf("expected the default repo under HOME: %v", err)
	}
}

func TestExplicitGitFalseWins(t *testing.T) {
	path := needGit(t)
	e := newEnv(t)
	repo := filepath.Join(e.work, "repo")
	r := e.logRun(t, path, "--git-repo", repo, "--git=false")
	if r.code != 0 {
		t.Fatalf("exit %d\n%s", r.code, r.stderr)
	}
	mustHaveReport(t, r)
	if _, err := os.Stat(repo); err == nil {
		t.Fatal("--git=false must win over --git-repo")
	}
}

func TestGitFailureOnlyWarns(t *testing.T) {
	path := needGit(t)
	e := newEnv(t)
	blocker := filepath.Join(e.work, "afile")
	os.WriteFile(blocker, []byte("x"), 0o600)
	r := e.logRun(t, path, "--git-repo", filepath.Join(blocker, "repo"))
	if r.code != 0 {
		t.Fatalf("a failed commit must not change the exit code, got %d\n%s", r.code, r.stderr)
	}
	mustHaveReport(t, r)
	if !strings.Contains(r.stderr, "WARNING: the report was NOT committed to Git") {
		t.Fatalf("no clear warning:\n%s", r.stderr)
	}
}

func TestClusterModeDefaultPrintsAndSavesNothing(t *testing.T) {
	e := newEnv(t)
	r := run(t, e.work, e.home, e.noGit, "--llm", "heuristic", "--namespace", "demo", "--dry-run", "--timeout", "60s")
	if r.code != 0 {
		t.Fatalf("exit %d\n%s", r.code, r.stderr)
	}
	if !strings.Contains(r.stdout, "Incident report:") {
		t.Fatalf("report missing on screen:\n%s", r.stdout)
	}
	empty(t, e.work)
	empty(t, e.home)
}

func TestClusterModeOutputFile(t *testing.T) {
	e := newEnv(t)
	target := filepath.Join(e.work, "cluster.md")
	r := run(t, e.work, e.home, e.noGit, "--llm", "heuristic", "--namespace", "demo", "--dry-run", "--timeout", "60s", "--output", target)
	if r.code != 0 {
		t.Fatalf("exit %d\n%s", r.code, r.stderr)
	}
	got, err := os.ReadFile(target)
	if err != nil || !strings.Contains(string(got), "Incident report:") {
		t.Fatalf("report file missing or wrong: %v\n%s", err, got)
	}
	if !strings.Contains(r.stdout, "Incident report:") {
		t.Fatal("report must also be on screen")
	}
}

func TestGitRequested(t *testing.T) {
	cases := []struct {
		name string
		set  map[string]bool
		git  bool
		repo string
		want bool
	}{
		{"nothing given", map[string]bool{}, false, "", false},
		{"--git", map[string]bool{"git": true}, true, "", true},
		{"--git=false", map[string]bool{"git": true}, false, "", false},
		{"--git-repo", map[string]bool{"git-repo": true}, false, "/r", true},
		{"--git-repo with empty value", map[string]bool{"git-repo": true}, false, "", false},
		{"--git=false beats --git-repo", map[string]bool{"git": true, "git-repo": true}, false, "/r", false},
	}
	for _, c := range cases {
		if got := gitRequested(c.set, c.git, c.repo); got != c.want {
			t.Errorf("%s: got %v, want %v", c.name, got, c.want)
		}
	}
}

func TestNoteGoesToStderrAndStdoutStaysClean(t *testing.T) {
	e := newEnv(t)
	r := e.logRun(t, e.noGit)
	if strings.Contains(r.stdout, "Where things went") {
		t.Fatal("the note must not be on stdout: `analyzer > report.md` must hold only the report")
	}
	for _, want := range []string{"Where things went", "--output report.md", "--git-repo", "No log text was sent anywhere", "--help"} {
		if !strings.Contains(r.stderr, want) {
			t.Fatalf("note is missing %q:\n%s", want, r.stderr)
		}
	}
}

func TestNoteSaysWhereTheFileWent(t *testing.T) {
	e := newEnv(t)
	target := filepath.Join(e.work, "kept.md")
	r := e.logRun(t, e.noGit, "-o", target)
	if !strings.Contains(r.stderr, "saved to "+target) || strings.Contains(r.stderr, "To keep a copy") {
		t.Fatalf("note should name the file and not suggest --output again:\n%s", r.stderr)
	}
}

func TestNoteSaysGitWasNotCommittedWhenGitIsMissing(t *testing.T) {
	e := newEnv(t)
	r := e.logRun(t, e.noGit, "--git")
	if !strings.Contains(r.stderr, "NOT committed (see the warning above)") {
		t.Fatalf("note must say the commit did not happen:\n%s", r.stderr)
	}
}

func TestNoteSaysWhichCommitWasMade(t *testing.T) {
	path := needGit(t)
	e := newEnv(t)
	r := e.logRun(t, path, "--git-repo", filepath.Join(e.work, "repo"))
	if !regexp.MustCompile(`committed .*\.md \(commit [0-9a-f]{7}\)`).MatchString(r.stderr) {
		t.Fatalf("note should name the file and a short commit:\n%s", r.stderr)
	}
}

func TestNoteAdmitsTheModelServiceWasContacted(t *testing.T) {
	e := newEnv(t)
	keyFile := filepath.Join(e.work, "key")
	os.WriteFile(keyFile, []byte("fake-key\n"), 0o600)
	// A local address with nothing listening: the model call fails fast.
	r := e.logRun(t, e.noGit, "--llm", "live", "--provider", "openai", "--model", "m", "--base-url", "http://127.0.0.1:1", "--api-key-file", keyFile)
	if r.code != 1 {
		t.Fatalf("a failed model call must exit 1, got %d\n%s", r.code, r.stderr)
	}
	mustHaveReport(t, r)
	if !strings.Contains(r.stderr, "tried to send the log text to openai (m)") {
		t.Fatalf("the privacy line must admit the attempt:\n%s", r.stderr)
	}
	if strings.Contains(r.stderr, "No log text was sent anywhere") {
		t.Fatal("must not claim nothing was sent")
	}
}

func TestNoArgumentsExplainsInsteadOfFailingOddly(t *testing.T) {
	e := newEnv(t)
	r := run(t, e.work, e.home, e.noGit)
	if r.code != 2 {
		t.Fatalf("exit %d, want 2", r.code)
	}
	for _, want := range []string{"Nothing to analyze yet", "--log-file app.log", "--help"} {
		if !strings.Contains(r.stderr, want) {
			t.Fatalf("missing %q:\n%s", want, r.stderr)
		}
	}
	if strings.Contains(r.stderr, "API key") {
		t.Fatal("a newcomer should not be told about API keys first")
	}
}

// Every flag defined in main.go and setup.go must appear in --help, so help can never fall behind.
func TestHelpListsEveryFlag(t *testing.T) {
	var src []byte
	for _, f := range []string{"main.go", "setup.go"} { // the model flags live in setup.go
		b, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		src = append(src, b...)
	}
	re := regexp.MustCompile(`(?:flag|fs)\.(?:String|Bool|Duration|Int)\("([a-z-]+)"`)
	names := re.FindAllStringSubmatch(string(src), -1)
	if len(names) < 15 {
		t.Fatalf("expected to find the flags in main.go and setup.go, found %d", len(names))
	}
	e := newEnv(t)
	r := run(t, e.work, e.home, e.noGit, "--help")
	if r.code != 0 {
		t.Fatalf("--help exit %d", r.code)
	}
	help := r.stdout + r.stderr
	for _, m := range names {
		if !strings.Contains(help, "--"+m[1]) {
			t.Errorf("flag --%s is not described in --help", m[1])
		}
	}
	if !strings.Contains(help, "-o FILE") {
		t.Error("short flag -o is not in --help")
	}
}

func TestVersionFlag(t *testing.T) {
	e := newEnv(t)
	// A plain build still prints a clear one-line version.
	r := run(t, e.work, e.home, e.noGit, "--version")
	want := runtime.GOOS + "/" + runtime.GOARCH
	if r.code != 0 || !strings.HasPrefix(r.stdout, "log-analyzer ") || !strings.Contains(r.stdout, want) {
		t.Fatalf("exit %d, stdout %q, stderr %q", r.code, r.stdout, r.stderr)
	}
	if strings.Count(strings.TrimRight(r.stdout, "\n"), "\n") != 0 {
		t.Fatalf("version must be one line: %q", r.stdout)
	}
	empty(t, e.work)
	empty(t, e.home)

	// A release build stamps the exact version, commit and date.
	stamped := filepath.Join(t.TempDir(), "log-analyzer-stamped")
	flags := "-X main.version=9.9.9 -X main.commit=0123456789abcdef -X main.date=2026-01-02T03:04:05Z"
	if out, err := exec.Command(goTool, "build", "-ldflags", flags, "-o", stamped, ".").CombinedOutput(); err != nil {
		t.Fatalf("build: %v\n%s", err, out)
	}
	cmd := exec.Command(stamped, "--version")
	cmd.Env = []string{"PATH=" + e.noGit, "HOME=" + e.home}
	out, err := cmd.Output()
	if err != nil {
		t.Fatal(err)
	}
	wantLine := "log-analyzer 9.9.9 (" + runtime.Version() + " " + want + ", commit 0123456, committed 2026-01-02T03:04:05Z)\n"
	if string(out) != wantLine {
		t.Fatalf("got %q, want %q", out, wantLine)
	}
}

// The program is made of several files (main.go, help.go, summary.go, ...). `go run cmd/analyzer/main.go`
// compiles only that one file and fails. Every script, doc and workflow must use the package path
// `./cmd/analyzer`. (This once broke the cluster end-to-end test.)
func TestNothingRunsTheSingleMainFile(t *testing.T) {
	root := filepath.Join("..", "..")
	const bad = "cmd/analyzer/main.go"
	var offenders []string
	for _, dir := range []string{"scripts", "docs", ".github", "deploy"} {
		filepath.WalkDir(filepath.Join(root, dir), func(path string, d os.DirEntry, err error) error {
			if err != nil || d.IsDir() {
				return nil
			}
			if b, rerr := os.ReadFile(path); rerr == nil && strings.Contains(string(b), bad) {
				offenders = append(offenders, path)
			}
			return nil
		})
	}
	for _, f := range []string{"README.md", "CONTRIBUTING.md", "Makefile", "Dockerfile", ".goreleaser.yaml"} {
		if b, err := os.ReadFile(filepath.Join(root, f)); err == nil && strings.Contains(string(b), bad) {
			offenders = append(offenders, f)
		}
	}
	if len(offenders) > 0 {
		t.Fatalf("these files use %q; use ./cmd/analyzer instead: %v", bad, offenders)
	}
}

// A dry run reads nothing from the cluster, so its report can only say "cannot tell". The program must
// say that plainly, or a dry run looks like a failure.
func TestDryRunExplainsItself(t *testing.T) {
	e := newEnv(t)
	r := run(t, e.work, e.home, e.noGit, "--llm", "heuristic", "--namespace", "la-demo", "--service", "config-demo",
		"--symptom", "pod in CrashLoopBackOff right after deploy", "--dry-run")
	if r.code != 0 {
		t.Fatalf("exit %d\n%s%s", r.code, r.stdout, r.stderr)
	}
	for _, want := range []string{"DRY RUN: no command was run", "[Executor]", "without --dry-run"} {
		if !strings.Contains(r.stderr, want) {
			t.Errorf("a dry run must say %q:\n%s", want, r.stderr)
		}
	}
}

// What a person sees when they make a mistake must say what is wrong, in plain words, and never claim
// that nothing is wrong.
func TestEmptyLogFileIsRefused(t *testing.T) {
	e := newEnv(t)
	if err := os.WriteFile(e.logFile, []byte("  \n\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	r := run(t, e.work, e.home, e.noGit, "--log-file", e.logFile)
	if r.code != 1 || !strings.Contains(r.stderr, "is empty") || strings.Contains(r.stdout, "Healthy") {
		t.Fatalf("want exit 1 and \"is empty\", got exit %d\n%s%s", r.code, r.stdout, r.stderr)
	}
}

// A log file over the size limit is refused with a way out, not read whole into memory.
func TestHugeLogFileIsRefusedWithAWayOut(t *testing.T) {
	e := newEnv(t)
	f, err := os.Create(e.logFile)
	if err != nil {
		t.Fatal(err)
	}
	if err := f.Truncate(maxLogFileBytes + 1<<20); err != nil { // a sparse file: no disk is used
		t.Skip("cannot make a sparse file here")
	}
	f.Close()
	r := run(t, e.work, e.home, e.noGit, "--log-file", e.logFile)
	if r.code != 1 || !strings.Contains(r.stderr, "limit") || !strings.Contains(r.stderr, "tail -c") {
		t.Fatalf("want exit 1 with the limit and a way out, got exit %d\n%s%s", r.code, r.stdout, r.stderr)
	}
}

func TestUnknownLLMModeIsRefused(t *testing.T) {
	e := newEnv(t)
	r := run(t, e.work, e.home, e.noGit, "--llm", "heurstic", "--log-file", e.logFile)
	if r.code != 2 || !strings.Contains(r.stderr, "Unknown --llm") || !strings.Contains(r.stderr, "heuristic") {
		t.Fatalf("want exit 2 naming the choices, got exit %d\n%s%s", r.code, r.stdout, r.stderr)
	}
}

func TestFlagMistakeShowsShortHintNotAllHelp(t *testing.T) {
	e := newEnv(t)
	for _, args := range [][]string{{"--bogus-flag"}, {"--timeout", "abc", "--log-file", e.logFile}} {
		r := run(t, e.work, e.home, e.noGit, args...)
		if r.code != 2 || !strings.Contains(r.stderr, "log-analyzer --help") || strings.Contains(r.stderr, "WHAT TO ANALYZE") {
			t.Errorf("%v: want exit 2 and a short hint, got exit %d\n%s", args, r.code, r.stderr)
		}
	}
	if r := run(t, e.work, e.home, e.noGit, "--help"); r.code != 0 || !strings.Contains(r.stderr+r.stdout, "WHAT TO ANALYZE") {
		t.Errorf("--help must still print everything (exit %d)", r.code)
	}
}

func TestClusterModeChecksBeforeStarting(t *testing.T) {
	e := newEnv(t)
	r := run(t, e.work, e.home, e.noGit, "--llm", "heuristic", "--namespace", "shop", "--since", "abc")
	if r.code != 2 || !strings.Contains(r.stderr, "--since must be a length of time") {
		t.Errorf("bad --since: got exit %d\n%s", r.code, r.stderr)
	}
	r = run(t, e.work, e.home, e.noGit, "--llm", "heuristic", "--namespace", "shop")
	if r.code != 1 || !strings.Contains(r.stderr, "kubectl was not found") || !strings.Contains(r.stderr, "--log-file") {
		t.Errorf("no kubectl: got exit %d\n%s", r.code, r.stderr)
	}
}

func TestCriticalObservations(t *testing.T) {
	e := newEnv(t)
	if err := os.WriteFile(e.logFile, []byte("No OOMKilled events\nOOMKilled=0\nNo SIGTERM received\nENOSPC=0\nterminated with exit code 137\n"), 0600); err != nil {
		t.Fatal(err)
	}
	r := e.logRun(t, e.noGit)
	if r.code != 0 || !strings.Contains(r.stdout, "Not determined") || strings.Contains(r.stdout, "CrashLoopBackOff") {
		t.Fatalf("exit %d: %s %s", r.code, r.stdout, r.stderr)
	}
}

func TestUnsupportedCriticalCLI(t *testing.T) {
	e := newEnv(t)
	for _, line := range []string{
		"No signs of an OOMKilled event",
		"No evidence of an OOMKilled event",
		"OOMKilled events in last hour: 0",
		"INFO no panic: all checks passed",
	} {
		if err := os.WriteFile(e.logFile, []byte(line+"\n"), 0600); err != nil {
			t.Fatal(err)
		}
		r := e.logRun(t, e.noGit)
		if r.code != 0 || strings.Contains(r.stdout, "**Severity:** P0") || !strings.Contains(r.stdout, "Not determined") {
			t.Errorf("%q: exit %d: %.145s %s", line, r.code, r.stdout, r.stderr)
		}
	}
}

func TestSymptomMaskingCLI(t *testing.T) {
	e := newEnv(t)
	rules := filepath.Join(e.work, "rules")
	if err := os.WriteFile(rules, []byte("text: internalClient\n"), 0600); err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(e.work, "report.md")
	r := run(t, e.work, e.home, e.noGit, "--llm", "heuristic", "--namespace", "demo", "--dry-run", "--mask-file", rules, "--symptom", "checkout slow internalClient owner@example.org password=syntheticValue", "--output", target)
	b, err := os.ReadFile(target)
	if err != nil || r.code != 0 {
		t.Fatalf("run failed %d %v", r.code, err)
	}
	for _, out := range []string{r.stderr, r.stdout, string(b)} {
		if strings.Contains(out, "syntheticValue") || strings.Contains(out, "owner@") || strings.Contains(out, "internalClient") {
			t.Error("sensitive symptom in CLI output")
		}
	}
	if !strings.Contains(r.stderr, "checkout slow") {
		t.Error("diagnostic information lost")
	}
}

// Replay an explicit model request, even though a disabled tool is omitted
// from live model schemas. Dry-run is downstream of authorization.
func TestClusterReadOperatorFlag(t *testing.T) {
	e := newEnv(t)
	dir := filepath.Join(e.work, "scope")
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	for file, data := range map[string]string{
		"round-1.json": `{"function_calls":[{"name":"get_node_conditions","args":{"node":"worker"}}],"has_tool_calls":true}`,
		"round-2.json": `{"text_response":"Root Cause: unknown.\nConfidence: LOW\nROOT_CAUSE_CATEGORY: CANNOT_DETERMINE"}`,
	} {
		if err := os.WriteFile(filepath.Join(dir, file), []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
	}
	for _, enabled := range []bool{false, true} {
		args := []string{"--namespace", "shop", "--llm", "replay", "--recordings-dir", e.work, "--case-id", "scope", "--dry-run"}
		if enabled {
			args = append(args, "--allow-cluster-reads")
		}
		r := run(t, e.work, e.home, e.noGit, args...)
		if r.code != 0 || strings.Contains(r.stderr, "[Executor] Tool=get_node_conditions") != enabled || strings.Contains(r.stderr, "cluster-scoped reads are disabled") == enabled {
			t.Errorf("enabled=%v exit=%d: %s", enabled, r.code, r.stderr)
		}
	}
	r := run(t, e.work, e.home, e.noGit, "--server", "127.0.0.1:1", "--allow-cluster-reads")
	if r.code != 2 || !strings.Contains(r.stderr, "--allow-cluster-reads") {
		t.Error("remote client must not configure server permissions")
	}
}
