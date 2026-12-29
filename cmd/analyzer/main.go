package main

import (
	"context"
	"flag"
	"fmt"
	"log"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"
	"unicode/utf8"

	"k8s-log-analyzer/internal/agent"
	"k8s-log-analyzer/internal/llm"
	"k8s-log-analyzer/internal/protocol"
	"k8s-log-analyzer/internal/redact"
	"k8s-log-analyzer/internal/report"
	"k8s-log-analyzer/internal/reportout"
	"k8s-log-analyzer/internal/toolbox"
)

func main() {
	if len(os.Args) > 1 {
		switch os.Args[1] {
		case "serve":
			runServe(os.Args[2:])
			return
		case "rate":
			os.Exit(runRate(os.Args[2:]))
		case "ratings":
			os.Exit(runRatings(os.Args[2:]))
		}
	}
	var (
		logFile      = flag.String("log-file", "", "Path to a raw log file to analyze (offline rules, plus a model service if a key is set)")
		namespace    = flag.String("namespace", "default", "Kubernetes namespace to investigate")
		service      = flag.String("service", "", "Target microservice/workload name (optional)")
		symptom      = flag.String("symptom", "CrashLoopBackOff and high 5xx error rate observed in logs", "Incident symptom description")
		since        = flag.String("since", "1h", "Time window for investigation logs and events (e.g., 30m, 1h, 24h)")
		clusterReads = flag.Bool("allow-cluster-reads", false, "Permit cluster-scoped node descriptions across namespace boundaries")
		caseID       = flag.String("case-id", "", "Case ID for recordings/replay naming (defaults to generated ID)")
		timeout      = flag.Duration("timeout", 10*time.Minute, "Overall investigation timeout")
		enableGit    = flag.Bool("git", false, "Also commit the report into a Git repository. Off by default. Needs git on your PATH. Giving --git-repo turns it on")
		gitRepo      = flag.String("git-repo", "", "Git repository for the commit (default with --git: ~/log-analyzer-incidents). Giving this flag turns --git on")
		output       = flag.String("output", "", "Also save the report as a markdown file. A folder (existing, or ending in /) gets a new, named file; any other value is the file to write")
		showVersion  = flag.Bool("version", false, "Print the version and exit")
		serverHTTP   = flag.Bool("allow-server-http", false, "Allow unencrypted remote HTTP for --server, including the bearer token")
		server       = flag.String("server", os.Getenv("LOG_ANALYZER_SERVER"), "Ask a running `log-analyzer serve` instead of investigating here, for example 127.0.0.1:8080 (env LOG_ANALYZER_SERVER)")
		tokenFile    = flag.String("token-file", "", "File holding the token for --server (env LOG_ANALYZER_TOKEN_FILE or LOG_ANALYZER_TOKEN do the same)")
		maskFile     = flag.String("mask-file", os.Getenv("LOG_ANALYZER_MASK_FILE"), "File with extra masking rules (lines \"text: ...\" or \"regex: ...\"). Only adds masking")
		logChunk     = flag.Int("log-chunk-chars", agent.DefaultLogChunkChars, "With a model: a long log file is read in parts of this many characters")
		logMaxParts  = flag.Int("log-max-parts", agent.DefaultLogMaxParts, "With a model: the most parts to read. A longer log is not sent at all, and you are told")
		saveEvidence = flag.String("save-tool-output", "", "Also save the tool output the investigation collected (masked) into this new or empty folder, one file per tool call. Cluster investigations only")
		createBranch = flag.Bool("branch", false, "Create a separate git branch for the incident (default false: commit to current branch)")
	)
	mf := registerModelFlags(flag.CommandLine)
	provider, modelName, llmMode, recordDir, dryRun := mf.provider, mf.modelName, mf.llmMode, mf.recordDir, mf.dryRun
	flag.StringVar(output, "o", "", "Short for --output")
	flag.Usage = usage
	if noArguments() {
		fmt.Fprint(os.Stderr, noArgumentsNote)
		os.Exit(2)
	}
	flag.Parse()
	if *showVersion {
		fmt.Println(versionString())
		return
	}
	if *server != "" {
		if flagsSet()["symptom"] {
			loadMaskFile(*maskFile)
		} else if flagsSet()["mask-file"] {
			fmt.Fprintln(os.Stderr, "With --server, --mask-file applies only to a supplied --symptom. Configure tool output masking on the server.")
			os.Exit(2)
		}
		os.Exit(runClient(clientArgs{server: *server, allowServerHTTP: *serverHTTP, tokenFile: *tokenFile, output: *output,
			namespace: *namespace, service: *service, symptom: *symptom, since: *since, timeout: *timeout, set: flagsSet()}))
	}
	if *saveEvidence != "" && *logFile != "" {
		fmt.Fprintln(os.Stderr, "--save-tool-output saves what a cluster investigation collected with kubectl. With --log-file the log is the input, and you already have it.")
		os.Exit(2)
	}
	if flagsSet()["save-tool-output"] {
		if err := prepareEvidenceDir(*saveEvidence); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(2)
		}
	}
	loadMaskFile(*maskFile)
	*symptom = agent.MaskText(*symptom, agent.MaxSymptom)
	gitOn := gitRequested(flagsSet(), *enableGit, *gitRepo)

	rs := mf.resolve()
	apiKey, cfg := rs.APIKey, rs.Cfg

	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()

	ctx, timeoutCancel := context.WithTimeout(ctx, *timeout)
	defer timeoutCancel()

	log.Println("================================================================================")
	log.Println("      Autonomous K8s Root-Cause Deductor & Log Analysis System (Go)             ")
	log.Println("================================================================================")

	// Mode 1: Direct Raw Log File Analysis
	if *logFile != "" {
		logCfg := cfg
		if *llmMode == "heuristic" || *llmMode == "replay" {
			logCfg.APIKey = "" // these modes must never send anything to a model service, key or no key
		}
		if *logChunk < 1000 || *logMaxParts < 1 {
			log.Fatalf("--log-chunk-chars must be at least 1000 and --log-max-parts at least 1 (got %d and %d)", *logChunk, *logMaxParts)
		}
		opt := logModelOptions{ChunkChars: *logChunk, MaxParts: *logMaxParts}
		if modelFailed := handleDirectLogFile(ctx, *logFile, *gitRepo, *output, gitOn, *createBranch, logCfg, opt); modelFailed {
			os.Exit(1) // the report was written, but the model analysis you asked for is missing
		}
		return
	}

	// Mode 2: Multi-Agent Kubernetes Cluster Investigation
	needsAPIKey := *llmMode == "live" || *llmMode == "record"
	if needsAPIKey && apiKey == "" {
		log.Fatalf("No API key found for provider %s. Required for --llm=%s. Use --api-key-file, or set LLM_API_KEY_FILE or LLM_API_KEY (or the provider's own variable: GEMINI_API_KEY, OPENAI_API_KEY, ANTHROPIC_API_KEY), or use --llm=heuristic or --llm=replay.", *provider, *llmMode)
	}

	checkClusterMode(*since, *dryRun, *llmMode)

	log.Printf("Target Namespace : %s", *namespace)
	if *service != "" {
		log.Printf("Target Service   : %s", *service)
	}
	log.Printf("Symptom          : %s", *symptom)
	log.Printf("Time Window      : %s", *since)
	log.Printf("LLM Engine / Mode: %s", *llmMode)
	if *llmMode != "heuristic" {
		log.Printf("Model            : %s (%s)", *modelName, *provider)
		log.Printf("Recordings Dir   : %s", *recordDir)
	}
	log.Printf("Dry-Run Mode     : %v", *dryRun)
	log.Printf("Git commit       : %v", gitOn)
	if *output != "" {
		log.Printf("Save report to   : %s", *output)
	}
	if *saveEvidence != "" {
		log.Printf("Save tool output: %s", *saveEvidence)
	}
	log.Println("================================================================================")

	// 1. Tool Schema & Default-Deny Allowlist
	permissions := toolbox.PolicyConfig{AllowClusterReads: *clusterReads}
	toolRegistry := permissions.Registry()
	log.Printf("[Security] Initialized tool allowlist (%d read-only kubectl tools)", len(toolRegistry.AllTools()))

	// 2. Sandboxed Executor (No shell, 30s timeout, 1MB output truncate)
	executor := toolbox.NewSandboxedExecutor(toolRegistry, 30*time.Second, *dryRun)

	// 3. Agent Communication Bus
	bus := protocol.NewAgentBus(100)

	// 4. Model Selection (live, record, replay, heuristic)
	model, closeModel := buildModel(ctx, *llmMode, cfg, toolRegistry, *recordDir)
	defer closeModel()

	// 5. Instantiate and Launch 4 Agents
	reportChan := make(chan string, 1)

	policy := toolbox.NewPolicy(toolRegistry, permissions)
	fetcherAgent := agent.NewFetcherAgent(bus, executor, policy)
	producerAgent := agent.NewProducerAgent(bus, toolRegistry, reportChan, fetcherAgent)
	producerAgent.SetCreateBranch(*createBranch)
	producerAgent.SetGitPersistence(gitOn, *gitRepo)
	evidence := &evidenceSaver{dir: *saveEvidence}
	if *saveEvidence != "" {
		producerAgent.SetEvidenceSaver(evidence.save)
	}

	analyzerAgent := agent.NewAnalyzerAgent(bus, model)
	producerAgent.SetCleanup(func(id string) {
		fetcherAgent.Forget(id)
		analyzerAgent.Forget(id)
		policy.ResetInvestigation(id)
	})

	gitConfig := agent.DefaultGitAgentConfig()
	gitConfig.RepoDir = *gitRepo
	gitAgent := agent.NewGitAgent(bus, gitConfig)

	go producerAgent.Run(ctx)
	go fetcherAgent.Run(ctx)
	go analyzerAgent.Run(ctx)
	go gitAgent.Run(ctx)

	// 6. Dispatch Incident Investigation Request
	investigationID := *caseID
	if investigationID == "" {
		investigationID = protocol.GenerateID()
	}
	log.Printf("[System] Launching investigation %s...", investigationID)

	bus.ProducerCh <- protocol.NewMessage(
		protocol.MsgInvestigate,
		investigationID,
		"cli",
		"producer",
		protocol.InvestigatePayload{
			Symptom:   *symptom,
			Namespace: *namespace,
			Service:   *service,
			Since:     *since,
		},
	)

	// 7. Await Result or Signal Cancellation.
	// The exit code matters: a Kubernetes Job or a script must be able to tell a failed
	// investigation from a finished one.
	select {
	case <-ctx.Done():
		if ctx.Err() == context.DeadlineExceeded {
			log.Println("\n[System] Investigation timed out.")
			os.Exit(1)
		}
		log.Println("\n[System] Interrupted by user. Exiting...")
		os.Exit(130)
	case report := <-reportChan:
		if *dryRun {
			fmt.Fprint(os.Stderr, dryRunNote)
		}
		fmt.Println(report) // the report is always shown first
		if strings.HasPrefix(report, "Investigation Failed") {
			os.Exit(1)
		}
		sum := runSummary{
			SentToModel: (*llmMode == "live" || *llmMode == "record") && apiKey != "",
			Provider:    *provider, Model: *modelName,
			OutputAsked: *output != "",
		}
		if *saveEvidence != "" {
			sum.ToolOutputDir = *saveEvidence
			sum.ToolOutputFiles, sum.ToolOutputFailed = evidence.result()
		}
		if *output != "" {
			sum.OutputPath, sum.OutputFailed = saveReport(*output, "k8s "+*namespace+" "+*service, report)
		}
		// In cluster mode the Git result is written into the report text by the Producer.
		switch {
		case strings.Contains(report, "[GitOps] ✔"):
			sum.Git, sum.GitDetail = gitCommitted, "(details in the report above)"
		case strings.Contains(report, "[GitOps] ⚠"):
			sum.Git = gitFailed
		}
		fmt.Fprint(os.Stderr, sum)
	}
}

// saveReport writes the report to a file and returns the path, or failed=true. A failure prints one
// warning and the tool carries on: the report was already shown, so nothing is lost.
func saveReport(target, slug, content string) (path string, failed bool) {
	path, err := reportout.Save(target, slug, content, time.Now())
	if err != nil {
		log.Printf("[Output] WARNING: the report was NOT saved: %v. The report above is complete.", err)
		return "", true
	}
	log.Printf("[Output] Report saved to %s", path)
	return path, false
}

// shortHash shortens a commit hash for display.
func shortHash(h string) string {
	if len(h) > 7 {
		return h[:7]
	}
	return h
}

// flagsSet returns the names of the flags the user actually gave.
func flagsSet() map[string]bool {
	set := map[string]bool{}
	flag.Visit(func(f *flag.Flag) { set[f.Name] = true })
	return set
}

// gitRequested says whether to commit the report to Git. Git is off unless asked for:
// --git turns it on, giving --git-repo turns it on, and an explicit --git=false always wins.
func gitRequested(set map[string]bool, gitFlag bool, repo string) bool {
	if set["git"] {
		return gitFlag
	}
	return set["git-repo"] && repo != ""
}

// envOr returns the environment variable's value, or def when it is unset or empty.
func envOr(name, def string) string {
	if v := strings.TrimSpace(os.Getenv(name)); v != "" {
		return v
	}
	return def
}

// logModelOptions says how a long log is read: parts of ChunkChars characters, at most MaxParts of them.
type logModelOptions struct{ ChunkChars, MaxParts int }

// askLogModel sends one request as its own conversation (id) and returns the model's written answer.
// There is no cluster to look at in log-file mode: if the model asks for a tool anyway, it is told so
// (a few times at most) and left to answer from the text. The conversation is released afterwards.
func askLogModel(ctx context.Context, client llm.Model, id, prompt string) (string, error) {
	if f, ok := client.(llm.Forgetter); ok {
		defer f.Forget(id)
	}
	res, err := client.Analyze(ctx, id, prompt)
	for round := 0; err == nil && res.HasToolCalls && round < 3; round++ {
		var results []protocol.ToolCallResult
		for _, fc := range res.FunctionCalls {
			results = append(results, protocol.ToolCallResult{ToolName: fc.Name, Error: "tools are not available when analysing a log file; answer from the log text you were given"})
		}
		res, err = client.SendToolResults(ctx, id, results)
	}
	if err != nil {
		return "", err
	}
	return res.TextResponse, nil
}

// analyzeLogWithModel asks the model about masked log text and returns its written answer and how many
// parts the log was read in. The log is untrusted, so it goes to the model fenced as data (see
// agent.BuildLogFilePrompt). A log that fits in one part is one request. A longer log is read part by
// part, each part as its own request for notes, then one more request combines the notes. Nothing is
// left out. The caller has already checked that the number of parts is allowed.
func analyzeLogWithModel(ctx context.Context, client llm.Model, maskedLog string, opt logModelOptions) (string, int, error) {
	ctx = llm.WithBudgetJob(ctx)
	parts := agent.SplitLog(maskedLog, opt.ChunkChars)
	if len(parts) <= 1 {
		prompt, err := agent.BuildLogFilePrompt(maskedLog)
		if err != nil {
			return "", 1, err
		}
		text, err := askLogModel(ctx, client, "direct-log", prompt)
		return text, 1, err
	}
	notes := make([]string, 0, len(parts))
	for i, part := range parts {
		prompt, err := agent.BuildLogPartPrompt(part, i+1, len(parts))
		if err != nil {
			return "", len(parts), err
		}
		note, err := askLogModel(ctx, client, fmt.Sprintf("direct-log-part-%d", i+1), prompt)
		if err != nil {
			return "", len(parts), fmt.Errorf("part %d of %d: %w", i+1, len(parts), err)
		}
		if strings.TrimSpace(note) == "" {
			return "", len(parts), fmt.Errorf("part %d of %d: it returned no answer", i+1, len(parts))
		}
		notes = append(notes, note)
	}
	prompt, err := agent.BuildLogSummaryPrompt(notes)
	if err != nil {
		return "", len(parts), err
	}
	text, err := askLogModel(ctx, client, "direct-log-summary", prompt)
	return text, len(parts), err
}

// maxLogFileBytes is the largest log file read directly. The whole file is held in memory (and copied when
// secrets are masked), so a file of many gigabytes would take the machine down instead of being analyzed.
const maxLogFileBytes = 256 << 20

// handleDirectLogFile analyzes one log file. It returns true if a model service was asked to help and failed:
// the report is still shown (with the rule-based part and a note), but the caller must exit non-zero.
// The report is printed first. Saving it to a file or to Git comes after and never stops the tool.
func handleDirectLogFile(ctx context.Context, filePath, repoDir, outputPath string, enableGit, createBranch bool, cfg llm.ProviderConfig, opt logModelOptions) (modelFailed bool) {
	displayPath := agent.MaskText(filePath, agent.MaxSymptom)
	log.Printf("[LogReader] Reading log file: %s", displayPath)
	if fi, statErr := os.Stat(filePath); statErr == nil && fi.Size() > maxLogFileBytes {
		log.Fatalf("The log file %s is %d MiB, over the %d MiB limit: it would be read into memory whole. "+
			"Cut it to the part that covers the problem first, for example: tail -c %d %s > part.log",
			displayPath, fi.Size()>>20, maxLogFileBytes>>20, maxLogFileBytes/2, displayPath)
	}
	content, err := os.ReadFile(filePath)
	if err != nil {
		log.Fatalf("Failed to read log file %s: %s", displayPath, agent.MaskText(err.Error(), agent.MaxSymptom))
	}
	if strings.TrimSpace(string(content)) == "" {
		log.Fatalf("The log file %s is empty, so there is nothing to analyze.", displayPath)
	}

	// Mask secrets and email addresses first: the text below goes to the model service (if a key is set) and into the report.
	rawLogs := redact.Redact(string(content))
	log.Printf("[LogReader] Ingested %d bytes of log data. Extracting issues...", len(rawLogs))

	// 1. Figure out issues using heuristic error signature clustering
	issue := agent.AnalyzeRawLogs(rawLogs)
	log.Printf("[Deductor] Figure out issue: [%s] %s", issue.Severity, issue.Title)
	log.Printf("[Deductor] Deduced Root Cause: %s", issue.RootCause)

	reportMarkdown := fmt.Sprintf(`## Autonomous Log Analysis
- **Diagnosed Issue:** %s
- **Severity:** %s
- **Root Cause Deduction:** %s

### Remediation Guidance
`, issue.Title, issue.Severity, issue.RootCause)

	for _, rec := range issue.Recommendations {
		reportMarkdown += fmt.Sprintf("1. %s\n", rec)
	}

	// 2. If a model service is available, enhance with LLM reasoning
	sentToModel, logParts := cfg.APIKey != "", 0
	if cfg.APIKey != "" {
		parts := len(agent.SplitLog(rawLogs, opt.ChunkChars))
		if parts > opt.MaxParts {
			// Nothing is sent, nothing is cut: the person decides.
			modelFailed, sentToModel = true, false
			log.Printf("[LLM] This log has %d parts of %d characters, and the limit is %d parts. Nothing was sent.", parts, opt.ChunkChars, opt.MaxParts)
			reportMarkdown += tooLongNote(parts, opt)
		} else {
			calls := 1
			if parts > 1 {
				calls = parts + 1
				log.Printf("[LLM] This log is long: it will be read in %d parts (%d requests to the model service).", parts, calls)
			}
			log.Printf("[LLM] An API key is set: sending this log file (secrets and email addresses masked, all %d characters, %d request(s)) to %s model %s. It leaves this machine unless the server is local.", utf8.RuneCountInString(rawLogs), calls, cfg.Provider, cfg.Model)
			registry := toolbox.NewToolRegistry()
			client, err := llm.NewLive(ctx, cfg, registry)
			if err != nil {
				modelFailed = true
				log.Printf("[LLM] Could not start the model client: %v", err)
				reportMarkdown += modelFailureNote(err)
			} else {
				defer client.Close()
				text, n, err := analyzeLogWithModel(ctx, client, rawLogs, opt)
				logParts = n
				switch {
				case err != nil:
					modelFailed = true
					log.Printf("[LLM] The model service failed: %v", err)
					reportMarkdown += modelFailureNote(err)
				case text == "":
					modelFailed = true
					log.Printf("[LLM] The model service returned no answer")
					reportMarkdown += modelFailureNote(fmt.Errorf("it returned no answer"))
				default:
					reportMarkdown += "\n\n### LLM Deep Diagnostics\n" + report.Untrusted(text)
					if n > 1 {
						reportMarkdown += fmt.Sprintf("\n\n_The log was long, so it was read in %d parts and the notes were combined._\n", n)
					}
				}
			}
		}
	}

	// 3. Show the report. This always happens first, so the result is never lost.
	fmt.Println(reportMarkdown)

	// 4. Optional: save it as a markdown file. A failure only prints a warning.
	sum := runSummary{
		SentToModel: sentToModel,
		ModelFailed: modelFailed,
		LogParts:    logParts,
		Provider:    cfg.Provider, Model: cfg.Model,
		OutputAsked: outputPath != "",
	}
	if outputPath != "" {
		sum.OutputPath, sum.OutputFailed = saveReport(outputPath, issue.Title, reportMarkdown)
	}

	// 5. Optional: commit it to Git. A failure only prints a warning.
	if enableGit {
		log.Printf("[GitAgent] Committing the report to the Git repository at %s...", repoDir)
		gitConfig := agent.DefaultGitAgentConfig()
		gitConfig.RepoDir = repoDir
		gitConfig.CreateBranch = createBranch
		gitAgent := agent.NewGitAgent(nil, gitConfig)

		req := protocol.GitPersistRequestPayload{
			InvestigationID: protocol.GenerateID(),
			Title:           issue.Title,
			Severity:        issue.Severity,
			Symptom:         fmt.Sprintf("Discovered in log file %s", displayPath),
			RootCause:       issue.RootCause,
			ErrorSignatures: issue.ErrorSignatures,
			ReportMarkdown:  reportMarkdown,
			RawLogs:         rawLogs,
			RepoDir:         repoDir,
			CreateBranch:    createBranch,
		}

		res, err := gitAgent.PersistIssue(ctx, req)
		if err != nil {
			log.Printf("[GitAgent] WARNING: the report was NOT committed to Git: %v. The report above is complete.", err)
			sum.Git = gitFailed
		} else {
			log.Printf("[GitAgent] Committed. File: %s  Commit: %s  Branch: %s", res.FilePath, res.CommitHash, res.Branch)
			sum.Git = gitCommitted
			sum.GitDetail = fmt.Sprintf("%s (commit %s)", res.FilePath, shortHash(res.CommitHash))
		}
	}
	fmt.Fprint(os.Stderr, sum)
	return modelFailed
}

// modelFailureNote is added to the report when the model service was asked to help and failed,
// so nobody mistakes a rule-based-only report for a model-checked one.
func tooLongNote(parts int, opt logModelOptions) string {
	return fmt.Sprintf("\n\n### LLM Deep Diagnostics\nNot available: this log is long. It would be read in %d parts of %d characters (%d requests to the model service), and the limit is %d parts. "+
		"Nothing was sent, and nothing was cut off. The diagnosis above comes from the built-in rules only. "+
		"To read all of it, add: --log-max-parts %d (or make the parts bigger with --log-chunk-chars).\n", parts, opt.ChunkChars, parts+1, opt.MaxParts, parts)
}

func modelFailureNote(err error) string {
	msg := err.Error()
	if len(msg) > 200 {
		msg = msg[:200] + "..."
	}
	return "\n\n### LLM Deep Diagnostics\nNot available: the model service failed (" + msg + "). The diagnosis above comes from the built-in rules only.\n"
}
