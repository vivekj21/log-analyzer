package agent

import (
	"context"
	"fmt"
	"log"
	"strings"
	"sync"

	"k8s-log-analyzer/internal/llm"
	"k8s-log-analyzer/internal/protocol"
	"k8s-log-analyzer/internal/report"
	"k8s-log-analyzer/internal/toolbox"
)

const MaxFollowUpRounds = 10

type ProducerAgent struct {
	bus            *protocol.AgentBus
	registry       *toolbox.ToolRegistry
	investigations map[string]*protocol.Investigation
	followUpCounts map[string]int
	reportCh       chan<- string
	enableGit      bool
	repoDir        string
	createBranch   bool
	onFinish       func(string)
	onEvidence     func(id string, evidence []protocol.FetchResponsePayload)
	onResult       func(Result)
	fetcher        *FetcherAgent
	mu             sync.Mutex
}

func NewProducerAgent(bus *protocol.AgentBus, registry *toolbox.ToolRegistry, reportCh chan<- string, fetcher *FetcherAgent) *ProducerAgent {
	return &ProducerAgent{
		bus:            bus,
		registry:       registry,
		investigations: make(map[string]*protocol.Investigation),
		followUpCounts: make(map[string]int),
		reportCh:       reportCh,
		enableGit:      true,
		repoDir:        ".",
		fetcher:        fetcher,
	}
}

// SetGitPersistence configures whether final reports are committed into Git.
func (p *ProducerAgent) SetGitPersistence(enable bool, repoDir string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.enableGit = enable
	if repoDir != "" {
		p.repoDir = repoDir
	}
}

func (p *ProducerAgent) Run(ctx context.Context) {
	log.Println("[Producer] ▶ Agent started — orchestrating investigations")
	for {
		select {
		case <-ctx.Done():
			log.Println("[Producer] ■ Agent shutting down")
			return
		case msg := <-p.bus.ProducerCh:
			p.handleMessage(ctx, msg)
		}
	}
}

func (p *ProducerAgent) handleMessage(ctx context.Context, msg protocol.Message) {
	switch msg.Type {
	case protocol.MsgInvestigate:
		p.startInvestigation(ctx, msg)
	case protocol.MsgFetchResponse:
		p.handleFetchResponse(ctx, msg)
	case protocol.MsgAnalyzeResponse:
		p.handleAnalyzeResponse(ctx, msg)
	case protocol.MsgGitPersistResponse:
		p.handleGitPersistResponse(ctx, msg)
	case protocol.MsgError:
		p.handleError(ctx, msg)
	}
}

func (p *ProducerAgent) startInvestigation(ctx context.Context, msg protocol.Message) {
	payload, ok := msg.Payload.(protocol.InvestigatePayload)
	if !ok {
		log.Printf("[Agent] Ignoring a message with the wrong payload type (%T) for investigation %s", msg.Payload, msg.InvestigationID)
		return
	}
	inv := protocol.NewInvestigation(msg.InvestigationID, MaskText(payload.Symptom, MaxSymptom), payload.Namespace, payload.Service, payload.Since)

	p.mu.Lock()
	if p.cancels().Context(ctx, inv.ID).Err() != nil {
		p.mu.Unlock()
		return
	}
	p.investigations[inv.ID] = inv
	p.followUpCounts[inv.ID] = 0
	p.mu.Unlock()

	// Register the investigation scope with the Fetcher so that the
	// policy engine can enforce namespace confinement.
	if p.fetcher != nil {
		p.fetcher.RegisterInvestigation(inv.ID, toolbox.InvestigationScope{
			Namespace: payload.Namespace, Service: payload.Service,
		})
	}

	if payload.Service != "" {
		// Read the Service first: its own selector says which pods it fronts. Guessing app=<name>
		// misses workloads that use other labels.
		// The pods of the whole namespace are listed beside it, because a failing call to ANOTHER Service
		// (a wrong selector, a workload scaled to zero) can only be told apart by what runs in the namespace. This is
		// the list an investigation without --service already starts with. It names pods and their state, nothing else.
		inv.SetPhase(protocol.PhaseResolveService)
		p.dispatchFetches(ctx, inv.ID, []protocol.FetchRequestPayload{
			{ToolName: "get_service_endpoints", Parameters: map[string]string{"namespace": payload.Namespace, "service": payload.Service}},
			{ToolName: "list_pods", Parameters: map[string]string{"namespace": payload.Namespace}},
		})
		return
	}

	inv.SetPhase(protocol.PhaseContextGathering)
	p.dispatchFetches(ctx, inv.ID, []protocol.FetchRequestPayload{
		{ToolName: "list_pods", Parameters: map[string]string{"namespace": payload.Namespace}},
		{ToolName: "get_events", Parameters: map[string]string{"namespace": payload.Namespace}},
	})
}

func (p *ProducerAgent) handleFetchResponse(ctx context.Context, msg protocol.Message) {
	payload, ok := msg.Payload.(protocol.FetchResponsePayload)
	if !ok {
		log.Printf("[Agent] Ignoring a message with the wrong payload type (%T) for investigation %s", msg.Payload, msg.InvestigationID)
		return
	}

	p.mu.Lock()
	inv := p.investigations[msg.InvestigationID]
	p.mu.Unlock()

	if inv == nil {
		return
	}

	payload.ContextOnly = inv.GetPhase() == protocol.PhaseResolveService && payload.ToolName == "list_pods"
	payload.Truncated = strings.Contains(payload.Output, toolbox.TruncationMarker)
	if payload.ToolName == "get_events" {
		payload.Output = filterEventsForService(payload.Output, inv.Service, inv.PodNames())
	}
	// Say in the report when data was cut or a pod list came back empty: a quiet result from partial data
	// must not read as a clean one.
	if payload.Truncated {
		inv.AddScopeNote(fmt.Sprintf("The output of %s was too long and was cut in the middle (its start and end were kept).", payload.ToolName))
	}
	if payload.ToolName == "list_pods" && inv.Service == "" {
		inv.AddScopeNote(fmt.Sprintf("%d pod(s) listed in namespace %s.", len(podNamesFrom(payload.Output)), inv.Namespace))
	}
	inv.AddEvidence(payload)
	if !inv.AddPendingResult(payload) {
		return
	}

	results := inv.DrainPendingResults()
	phase := inv.GetPhase()

	switch phase {
	case protocol.PhaseResolveService:
		// Two answers arrive in this phase, in any order: take the Service by its tool name.
		svcResult := protocol.FetchResponsePayload{ToolName: "get_service_endpoints", Error: "the Service was not described", ExitCode: 1}
		for _, r := range results {
			if r.ToolName == "get_service_endpoints" {
				svcResult = r
				break
			}
		}
		selector, note := selectorForService(inv.Service, svcResult)
		inv.AddScopeNote(note)
		inv.SetSelector(selector)
		inv.SetPhase(protocol.PhaseListPods)
		p.dispatchFetches(ctx, inv.ID, []protocol.FetchRequestPayload{
			{ToolName: "list_pods", Parameters: map[string]string{"namespace": inv.Namespace, "label_selector": selector}},
		})
	case protocol.PhaseListPods:
		names := podNamesFrom(payload.Output)
		inv.SetPodNames(names)
		if p.fetcher != nil && workloadDiscoveryAllowed(inv, payload) {
			p.fetcher.RegisterInvestigation(inv.ID, toolbox.InvestigationScope{
				Namespace: inv.Namespace, Service: inv.Service, ServicePods: names,
			})
		}
		inv.AddScopeNote(podScopeNote(inv.Selector(), names, payload))
		inv.SetPhase(protocol.PhaseContextGathering)
		p.dispatchFetches(ctx, inv.ID, []protocol.FetchRequestPayload{
			{ToolName: "get_events", Parameters: map[string]string{"namespace": inv.Namespace}},
		})
	case protocol.PhaseContextGathering:
		inv.SetPhase(protocol.PhaseAnalysis)
		sendMessage(p.cancels().Context(ctx, inv.ID), p.bus.AnalyzerCh, protocol.NewMessage(
			protocol.MsgAnalyzeRequest,
			inv.ID, "producer", "analyzer",
			protocol.AnalyzeRequestPayload{Symptom: inv.Symptom, Context: inv.Evidence},
		))
	case protocol.PhaseFollowUp:
		inv.SetPhase(protocol.PhaseAnalysis)
		toolResults := make([]protocol.ToolCallResult, 0, len(results))
		for _, r := range results {
			toolResults = append(toolResults, protocol.ToolCallResult{ToolName: r.ToolName, Result: r.Output, Error: r.Error})
		}
		sendMessage(p.cancels().Context(ctx, inv.ID), p.bus.AnalyzerCh, protocol.NewMessage(
			protocol.MsgAnalyzeRequest,
			inv.ID, "producer", "analyzer",
			protocol.AnalyzeRequestPayload{IsFollowUp: true, ToolResults: toolResults},
		))
	}
}

func (p *ProducerAgent) handleAnalyzeResponse(ctx context.Context, msg protocol.Message) {
	payload, ok := msg.Payload.(protocol.AnalyzeResponsePayload)
	if !ok {
		log.Printf("[Agent] Ignoring a message with the wrong payload type (%T) for investigation %s", msg.Payload, msg.InvestigationID)
		return
	}

	p.mu.Lock()
	inv := p.investigations[msg.InvestigationID]
	rounds := p.followUpCounts[msg.InvestigationID]
	p.mu.Unlock()

	if inv == nil {
		return
	}

	// A whole follow-up must fit in the request queue without waiting for
	// the fetcher to deliver replies. Never send a prefix of a model turn.
	limit := min(12, max(1, cap(p.bus.FetcherCh)))
	if payload.NeedsMoreData && (len(payload.ToolCalls) == 0 || len(payload.ToolCalls) > limit) {
		p.forceComplete(ctx, inv, fmt.Sprintf("Model requested %d tool calls in one round (expected 1 to %d).", len(payload.ToolCalls), limit))
		return
	}
	inv.AddAnalysis(payload)

	if payload.NeedsMoreData {
		if rounds >= MaxFollowUpRounds {
			p.forceComplete(ctx, inv, "Maximum rounds reached. Providing partial root cause report.")
			return
		}

		p.mu.Lock()
		p.followUpCounts[msg.InvestigationID] = rounds + 1
		p.mu.Unlock()

		inv.SetPhase(protocol.PhaseFollowUp)
		p.dispatchFetches(ctx, inv.ID, payload.ToolCalls)
		return
	}

	inv.Complete()
	rep := buildReport(inv, payload)
	md := rep.Markdown()
	inv.FinalReport = md

	if p.enableGit {
		// The Git commit must carry the checked category and summary, not the model's raw claim.
		p.persistToGit(ctx, inv, rep.Summary, "ROOT_CAUSE_CATEGORY: "+rep.Category, md)
		return
	}

	p.finish(inv.ID)
	p.deliver(ctx, Result{ID: inv.ID, Status: StatusDone, Markdown: md, Report: &rep}, md)
}

func (p *ProducerAgent) handleError(ctx context.Context, msg protocol.Message) {
	payload, ok := msg.Payload.(protocol.ErrorPayload)
	if !ok {
		log.Printf("[Agent] Ignoring a message with the wrong payload type (%T) for investigation %s", msg.Payload, msg.InvestigationID)
		return
	}
	p.mu.Lock()
	inv := p.investigations[msg.InvestigationID]
	p.mu.Unlock()

	if inv != nil {
		inv.Fail()
		p.finish(inv.ID)
		text := fmt.Sprintf("Investigation Failed: [%s] %s\n", payload.Code, payload.Message)
		p.deliver(ctx, Result{ID: inv.ID, Status: StatusFailed, Markdown: text, Error: fmt.Sprintf("[%s] %s", payload.Code, payload.Message)}, text)
	}
}

func (p *ProducerAgent) dispatchFetches(ctx context.Context, investigationID string, requests []protocol.FetchRequestPayload) {
	p.mu.Lock()
	inv := p.investigations[investigationID]
	p.mu.Unlock()

	if inv == nil {
		return
	}

	requests = withNamespace(requests, inv.Namespace, p.registry)
	for _, r := range requests {
		if r.ToolName == "get_pod_logs" {
			inv.AddScopeNote(logWindowNote(r.Parameters))
		}
	}
	inv.SetPendingFetches(len(requests))
	ctx = p.cancels().Context(ctx, inv.ID)
	for _, req := range requests {
		if ctx.Err() != nil {
			return
		}
		sendMessage(ctx, p.bus.FetcherCh, protocol.NewMessage(protocol.MsgFetchRequest, investigationID, "producer", "fetcher", req))
	}
}

func (p *ProducerAgent) forceComplete(ctx context.Context, inv *protocol.Investigation, reason string) {
	inv.Complete()
	// The partial report goes through the same structured, escaped renderer as a finished one. The
	// model's raw answers from the unfinished rounds are not pasted into it: they were never checked
	// against the tool output, and they stay in the saved evidence for anyone who wants to read them.
	pr := partialReport(inv, reason)
	md := pr.Markdown()
	inv.FinalReport = md

	if p.enableGit {
		// The investigation did not finish, so the category is CANNOT_DETERMINE, never blank.
		p.persistToGit(ctx, inv, "Partial Investigation", "ROOT_CAUSE_CATEGORY: "+llm.CategoryCannotDetermine, md)
		return
	}

	p.finish(inv.ID)
	p.deliver(ctx, Result{ID: inv.ID, Status: StatusPartial, Markdown: md, Report: &pr}, md)
}

func (p *ProducerAgent) persistToGit(ctx context.Context, inv *protocol.Investigation, rootCause, raw, report string) {
	p.mu.Lock()
	createBranch := p.createBranch
	p.mu.Unlock()
	sendMessage(p.cancels().Context(ctx, inv.ID), p.bus.GitCh, protocol.NewMessage(protocol.MsgGitPersistRequest, inv.ID, "producer", "git",
		buildGitRequest(inv, rootCause, raw, report, p.repoDir, createBranch)))
}

func (p *ProducerAgent) handleGitPersistResponse(ctx context.Context, msg protocol.Message) {
	payload, ok := msg.Payload.(protocol.GitPersistResponsePayload)
	if !ok {
		log.Printf("[Agent] Ignoring a message with the wrong payload type (%T) for investigation %s", msg.Payload, msg.InvestigationID)
		return
	}

	p.mu.Lock()
	inv := p.investigations[msg.InvestigationID]
	p.mu.Unlock()

	if inv == nil {
		return
	}

	if payload.Success {
		inv.GitCommit = payload.CommitHash
		inv.GitFilePath = payload.FilePath
		inv.FinalReport = fmt.Sprintf("%s\n\n[GitOps] ✔ Recorded & committed incident to Git:\n  • File:   %s\n  • Commit: %s\n  • Branch: %s\n",
			inv.FinalReport, payload.FilePath, payload.CommitHash, payload.Branch)
	} else {
		inv.FinalReport = fmt.Sprintf("%s\n\n[GitOps] ⚠ Git persistence failed: %s\n", inv.FinalReport, payload.Error)
	}

	p.finish(inv.ID)
	p.deliver(ctx, Result{ID: inv.ID, Status: StatusDone, Markdown: inv.FinalReport}, inv.FinalReport)
}

// Result statuses.
const (
	StatusDone    = "done"    // the investigation finished and produced a report
	StatusPartial = "partial" // it ran out of rounds; the report says it cannot tell
	StatusFailed  = "failed"  // a tool or the model failed; there is no report
)

// Result is how an investigation ended. The command line prints the text; the REST service
// (internal/serve) uses the structured report.
type Result struct {
	ID       string
	Status   string
	Markdown string
	Report   *report.Report // nil when Status is failed, or when Git is on
	Error    string         // set when Status is failed
}

// SetResultHandler sends every finished investigation to fn instead of the report channel.
func (p *ProducerAgent) SetResultHandler(fn func(Result)) {
	p.mu.Lock()
	p.onResult = fn
	p.mu.Unlock()
}

// deliver hands a finished investigation to the result handler if there is one, else to the
// report channel the command line reads.
func (p *ProducerAgent) deliver(ctx context.Context, r Result, text string) {
	p.mu.Lock()
	fn := p.onResult
	p.mu.Unlock()
	if fn != nil {
		fn(r)
		return
	}
	select {
	case p.reportCh <- text:
	case <-ctx.Done():
	}
}

// Cancel stops an investigation that is still running (for example, one that timed out).
// Later messages for it are ignored, and its state is released.
func (p *ProducerAgent) Cancel(id string) {
	p.mu.Lock()
	inv := p.investigations[id]
	// Mark cancellation before a queued start can register this ID.
	p.cancels().Cancel(id)
	p.mu.Unlock()
	if inv == nil {
		return
	}
	inv.Fail()
	p.release(id, true)
}

// partialReport is the structured form of a run that did not finish.
func partialReport(inv *protocol.Investigation, reason string) report.Report {
	return report.Report{
		ID: inv.ID, Namespace: inv.Namespace, Service: inv.Service, Symptom: inv.Symptom,
		Category: llm.CategoryCannotDetermine, Confidence: "LOW",
		Summary:           "Cannot tell. The investigation did not finish: " + reason,
		Evidence:          []report.Evidence{},
		EvidenceCheck:     report.Check{Result: "not_needed"},
		DiagnosticSupport: report.Support{Result: "not_needed"},
		Notes:             append([]string{"The investigation stopped before it reached a conclusion."}, inv.ScopeNotes()...),
		ToolCalls:         len(inv.Evidence),
	}
}

// buildReport turns the model's answer into the structured report and checks its quoted
// evidence against the tool output that was collected.
func buildReport(inv *protocol.Investigation, analysis protocol.AnalyzeResponsePayload) report.Report {
	outs := make([]report.Output, 0, len(inv.Evidence))
	for _, ev := range inv.Evidence {
		// Collection errors and policy denials are not workload observations.
		out := report.Output{Tool: ev.ToolName, InvocationID: ev.InvocationID, Failed: ev.ExitCode != 0 || ev.Error != "", Truncated: ev.Truncated, ContextOnly: ev.ContextOnly}
		if !out.Failed {
			out.Text = ev.Output
		}
		outs = append(outs, out)
	}
	rep := report.Build(analysis.RawAnalysis, report.Input{
		ID: inv.ID, Namespace: inv.Namespace, Service: inv.Service, Symptom: inv.Symptom,
		Since: inv.Since, ServiceSelector: inv.Selector(), StartedAt: inv.StartedAt, CompletedAt: inv.CompletedAt,
		Duration: inv.CompletedAt.Sub(inv.StartedAt), Outputs: outs,
	})
	// How the data was collected (selector used, pods matched) belongs in the report, so a reader can
	// tell a finding from an investigation that looked at nothing.
	rep.Notes = append(rep.Notes, inv.ScopeNotes()...)
	return rep
}

// sendMessage lets an agent exit even when its peer has stopped draining the queue.
func sendMessage(ctx context.Context, ch chan<- protocol.Message, msg protocol.Message) {
	if ctx.Err() != nil {
		return
	}
	select {
	case ch <- msg:
	case <-ctx.Done():
	}
}
