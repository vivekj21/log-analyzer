package agent

import (
	"context"
	"log"

	"k8s-log-analyzer/internal/protocol"
	"k8s-log-analyzer/internal/redact"
	"k8s-log-analyzer/internal/toolbox"
	"k8s-log-analyzer/internal/ttlmap"
)

type FetcherAgent struct {
	bus      *protocol.AgentBus
	executor toolbox.ToolExecutor
	policy   *toolbox.Policy

	// investigations maps investigation IDs to their scope so the policy
	// can enforce namespace confinement.
	investigations *ttlmap.Map[toolbox.InvestigationScope]
}

func NewFetcherAgent(bus *protocol.AgentBus, executor toolbox.ToolExecutor, policy *toolbox.Policy) *FetcherAgent {
	if policy == nil {
		policy = toolbox.NewPolicy(toolbox.NewToolRegistry(), toolbox.PolicyConfig{})
	}
	return &FetcherAgent{
		bus:            bus,
		executor:       executor,
		policy:         policy,
		investigations: ttlmap.New[toolbox.InvestigationScope](ttlmap.DefaultTTL),
	}
}

// RegisterInvestigation records the scope (namespace) for a new
// investigation so the policy can enforce namespace confinement.
func (f *FetcherAgent) RegisterInvestigation(id string, scope toolbox.InvestigationScope) {
	f.investigations.Set(id, scope)
}

func (f *FetcherAgent) Run(ctx context.Context) {
	log.Println("[Fetcher] ▶ Agent started — awaiting tool requests")
	for {
		select {
		case <-ctx.Done():
			log.Println("[Fetcher] ■ Agent shutting down")
			return
		case msg := <-f.bus.FetcherCh:
			f.handleMessage(ctx, msg)
		}
	}
}

func (f *FetcherAgent) handleMessage(ctx context.Context, msg protocol.Message) {
	if msg.Type != protocol.MsgFetchRequest {
		return
	}

	payload, ok := msg.Payload.(protocol.FetchRequestPayload)
	if !ok {
		log.Printf("[Agent] Ignoring a message with the wrong payload type (%T) for investigation %s", msg.Payload, msg.InvestigationID)
		return
	}

	// One context per investigation: a stopped investigation does not start new tool calls and
	// interrupts the one that is running.
	ctx = f.bus.Cancels.Context(ctx, msg.InvestigationID)
	if ctx.Err() != nil {
		log.Printf("[Fetcher] Skipping investigation %s: it was stopped", msg.InvestigationID)
		return
	}

	// --- Policy check (before any execution) ---
	scope, _ := f.investigations.Get(msg.InvestigationID)
	if denial, err := f.policy.Check(msg.InvestigationID, scope, payload.ToolName, payload.Parameters); err != nil {
		// Return the denial as the tool result so the model can adapt.
		sendMessage(ctx, f.bus.ProducerCh, protocol.NewMessage(
			protocol.MsgFetchResponse,
			msg.InvestigationID, "fetcher", "producer",
			protocol.FetchResponsePayload{
				InvocationID: msg.ID,
				ToolName:     payload.ToolName,
				Output:       denial,
				ExitCode:     -1,
			},
		))
		return
	}

	result, err := f.executor.Execute(ctx, payload.ToolName, payload.Parameters)
	if ctx.Err() != nil {
		return // stopped while the tool ran; nobody is waiting for the output
	}

	response := protocol.FetchResponsePayload{InvocationID: msg.ID, ToolName: payload.ToolName}
	if err != nil {
		response.Error = err.Error()
		response.ExitCode = -1
		if result != nil {
			response.Duration = result.Duration
		}
	} else {
		// Redact secrets from tool output BEFORE it becomes evidence.
		response.Output = redact.Redact(result.Stdout)
		response.Error = redact.Redact(result.Error)
		response.ExitCode = result.ExitCode
		response.Duration = result.Duration
	}

	sendMessage(ctx, f.bus.ProducerCh, protocol.NewMessage(
		protocol.MsgFetchResponse,
		msg.InvestigationID, "fetcher", "producer",
		response,
	))
}
