// Package llm wraps the Gemini API for multi-turn, tool-augmented reasoning
// using the modern google.golang.org/genai SDK.
package llm

import (
	"context"
	"fmt"
	"log"
	"net/http"
	"strings"
	"sync"

	"google.golang.org/genai"

	"k8s-log-analyzer/internal/protocol"
	"k8s-log-analyzer/internal/toolbox"
)

const systemPrompt = `You are an expert Site Reliability Engineer (SRE) and Kubernetes specialist performing autonomous root cause analysis on a production microservice incident.

## Your Investigation Process
1. Review the initial evidence (pod statuses, events, logs) carefully.
2. Form hypotheses about the root cause.
3. Use the available tools to gather MORE evidence — do not guess when you can verify.
4. When you have sufficient evidence, provide your final analysis.

## Investigation Strategy
- Start broad (list pods, check events) then narrow down (specific pod logs, describe pod).
- Check for common failure patterns:
  • CrashLoopBackOff — check previous container logs and events
  • OOMKilled — check resource usage and limits
  • ImagePullBackOff — check events for registry errors
  • Pending pods — check events for scheduling failures and node conditions
  • Connection errors — check service endpoints and dependent services
  • Configuration errors — check configmaps and environment variables
- Correlate timestamps between events and log entries.
- Consider inter-service dependencies and cascading failures.
- Report the confidence you really have. Do not inflate it.
- Stop investigating when more tool calls are unlikely to change your answer.

## Categories
- OOM_KILLED: a container was killed for using more memory than its limit (OOMKilled, exit code 137).
- CRASHLOOP_BAD_CONFIG: the app starts and then exits because of wrong settings, a wrong command, or an unreadable or invalid file.
- IMAGE_PULL_FAIL: the container image cannot be pulled (wrong name or tag, registry not reachable, no permission).
- READINESS_PROBE_FAIL: the container runs, but its readiness probe fails, so it gets no traffic.
- LIVENESS_PROBE_KILL: a liveness probe fails, so Kubernetes keeps killing and restarting a container.
- DB_LOCK: database queries wait on, or time out on, locks.
- DEPENDENCY_DOWN: a service this app needs has no running pods or refuses connections, and that was the first thing to break.
- DNS_FAIL: a name lookup fails (wrong service name, wrong namespace in the name, DNS itself down).
- QUOTA_EXCEEDED: a ResourceQuota or LimitRange stops pods from being created.
- RBAC_DENIED: the Kubernetes API answers "forbidden" or "unauthorized" to the app's service account.
- UNSCHEDULABLE: a pod stays Pending because no node fits it (CPU, memory, taints, node selector, affinity).
- STORAGE_FAIL: a volume claim cannot be bound or mounted.
- SERVICE_MISROUTE: a Service does not send traffic to healthy pods (selector or port does not match).
- MISSING_CONFIG_OBJECT: a pod cannot start because a ConfigMap or Secret (or a key in it) that it references does not exist.
- If several things are wrong, give the category of the problem that explains the symptom the person reported, and mention the others in the report.
- If an app shows errors only because something it depends on broke first, give the category of what broke first, not the category of the app that shows the error.

## Honest Answers
- Only answer NO_FAULT when all workload pods are ready and Running with zero restarts, events are clear, and no check failed or contradicts this. Quote the actual ready pod row. If telemetry is incomplete, answer CANNOT_DETERMINE. A vague complaint (for example "it felt slow") is not evidence of a fault.
- If you cannot tell, because the evidence is missing or does not point to one cause, answer CANNOT_DETERMINE and say what you would need.
- Choose a fault category only when you can quote evidence for it from data you read. Never name a cause the data does not show.

## Response Format
When you have reached your conclusion, provide a clear report:

ROOT_CAUSE_CATEGORY: [One of: OOM_KILLED, CRASHLOOP_BAD_CONFIG, IMAGE_PULL_FAIL, READINESS_PROBE_FAIL, LIVENESS_PROBE_KILL, DB_LOCK, DEPENDENCY_DOWN, DNS_FAIL, QUOTA_EXCEEDED, RBAC_DENIED, UNSCHEDULABLE, STORAGE_FAIL, SERVICE_MISROUTE, MISSING_CONFIG_OBJECT, NO_FAULT, CANNOT_DETERMINE]

**Root Cause:** [Clear, specific description of what is causing the issue]

**Confidence:** [HIGH / MEDIUM / LOW]

**Evidence:**
- <tool_name>: ` + "`<exact line copied from that tool's output>`" + `
- <tool_name>: ` + "`<another exact line>`" + `
Quote 2 to 4 lines. Copy each line exactly, between backticks. Never shorten, reword or invent text between backticks, and never quote a line you did not read. A reader will check every quoted line against the tool output.

**Ruled out:**
- <CATEGORY>: <one short reason the data does not support it>
List the 2 or 3 closest alternatives you considered. Leave this section out if there were none.

**Recommendations:**
1. [Immediate action to resolve the issue]
2. [Preventive measure for the future]

**Next command:** ` + "`<one read-only kubectl command a person can run to confirm or fix this>`" + `

Do NOT provide a conclusion until you have gathered sufficient evidence. Use the tools to investigate thoroughly first.
Always ensure the last or prominent line of your final conclusion includes:
ROOT_CAUSE_CATEGORY: <CATEGORY>`

type AnalysisResult struct {
	FunctionCalls []FunctionCallRequest `json:"function_calls,omitempty"`
	HasToolCalls  bool                  `json:"has_tool_calls"`
	TextResponse  string                `json:"text_response,omitempty"`
	TotalTokens   int64                 `json:"total_tokens,omitempty"`
}

type FunctionCallRequest struct {
	Name string            `json:"name"`
	Args map[string]string `json:"args"`
}

type Client struct {
	client    *genai.Client
	modelName string
	config    *genai.GenerateContentConfig
	histories map[string][]*genai.Content
	touched   touchMap
	budget    *Budget
	mu        sync.Mutex
}

func NewClient(ctx context.Context, apiKey, modelName string, registry *toolbox.ToolRegistry) (*Client, error) {
	return newGeminiClient(ctx, apiKey, modelName, registry, false)
}

func newGeminiClient(ctx context.Context, apiKey, modelName string, registry *toolbox.ToolRegistry, allowHTTP bool) (*Client, error) {
	client, err := genai.NewClient(ctx, &genai.ClientConfig{
		APIKey:     apiKey,
		HTTPClient: &http.Client{Transport: budgetTransport{}, CheckRedirect: rejectModelRedirect},
	})
	if err != nil {
		return nil, fmt.Errorf("failed to create Gemini client: %w", err)
	}

	// The SDK resolves its own endpoint overrides independently of --base-url.
	if _, err := checkBaseURL("Gemini SDK endpoint", client.ClientConfig().HTTPOptions.BaseURL, allowHTTP); err != nil {
		return nil, err
	}

	funcDecls := toolDefsToFuncDecls(registry.AllTools())

	config := &genai.GenerateContentConfig{
		SystemInstruction: &genai.Content{
			Parts: []*genai.Part{
				genai.NewPartFromText(systemPrompt + UntrustedDataInstruction),
			},
		},
		Tools: []*genai.Tool{
			{
				FunctionDeclarations: funcDecls,
			},
		},
		ToolConfig: &genai.ToolConfig{
			FunctionCallingConfig: &genai.FunctionCallingConfig{
				Mode: genai.FunctionCallingConfigModeAuto,
			},
		},
	}

	log.Printf("[Gemini] Client initialized: model=%s, tools=%d", modelName, len(funcDecls))

	return &Client{
		client:    client,
		modelName: modelName,
		config:    config,
		histories: make(map[string][]*genai.Content),
		touched:   touchMap{},
		budget:    NewBudgetFromEnv(),
	}, nil
}

func (c *Client) Close() {
	// genai.Client handles connection lifecycle automatically
}

func (c *Client) Analyze(ctx context.Context, investigationID, prompt string) (*AnalysisResult, error) {
	userContent := &genai.Content{
		Role:  "user",
		Parts: []*genai.Part{genai.NewPartFromText(prompt)},
	}

	c.mu.Lock()
	c.histories[investigationID] = append(c.histories[investigationID], userContent)
	c.touchLocked(investigationID)
	history := make([]*genai.Content, len(c.histories[investigationID]))
	copy(history, c.histories[investigationID])
	c.mu.Unlock()

	log.Printf("[Gemini] Sending prompt for investigation %s (%d chars)", investigationID, len(prompt))

	resp, err := c.generate(ctx, investigationID, history)
	if err != nil {
		return nil, fmt.Errorf("Gemini GenerateContent failed: %w", err)
	}

	if resp != nil && len(resp.Candidates) > 0 && resp.Candidates[0].Content != nil {
		c.mu.Lock()
		c.histories[investigationID] = append(c.histories[investigationID], resp.Candidates[0].Content)
		c.mu.Unlock()
	}

	return processResponse(resp)
}

func (c *Client) SendToolResults(ctx context.Context, investigationID string, results []protocol.ToolCallResult) (*AnalysisResult, error) {
	parts := make([]*genai.Part, 0, len(results))
	for _, r := range results {
		output := r.Result
		if r.Error != "" {
			output = fmt.Sprintf("ERROR: %s\nOutput: %s", r.Error, r.Result)
		}
		parts = append(parts, genai.NewPartFromFunctionResponse(r.ToolName, map[string]any{
			"output": output,
		}))
	}

	toolContent := &genai.Content{
		Role:  "user",
		Parts: parts,
	}

	c.mu.Lock()
	c.histories[investigationID] = append(c.histories[investigationID], toolContent)
	c.touchLocked(investigationID)
	history := make([]*genai.Content, len(c.histories[investigationID]))
	copy(history, c.histories[investigationID])
	c.mu.Unlock()

	log.Printf("[Gemini] Sending %d tool results for investigation %s", len(results), investigationID)

	resp, err := c.generate(ctx, investigationID, history)
	if err != nil {
		return nil, fmt.Errorf("Gemini GenerateContent (tool results) failed: %w", err)
	}

	if resp != nil && len(resp.Candidates) > 0 && resp.Candidates[0].Content != nil {
		c.mu.Lock()
		c.histories[investigationID] = append(c.histories[investigationID], resp.Candidates[0].Content)
		c.mu.Unlock()
	}

	return processResponse(resp)
}

func processResponse(resp *genai.GenerateContentResponse) (*AnalysisResult, error) {
	if resp == nil || len(resp.Candidates) == 0 {
		return nil, fmt.Errorf("empty response from Gemini")
	}

	result := &AnalysisResult{}
	if resp.UsageMetadata != nil {
		result.TotalTokens = int64(resp.UsageMetadata.TotalTokenCount)
	}
	var textParts []string

	for _, cand := range resp.Candidates {
		if cand.Content == nil {
			continue
		}
		for _, part := range cand.Content.Parts {
			if part.FunctionCall != nil {
				fc := FunctionCallRequest{
					Name: part.FunctionCall.Name,
					Args: ArgsToStrings(part.FunctionCall.Args),
				}
				result.FunctionCalls = append(result.FunctionCalls, fc)
				result.HasToolCalls = true
				log.Printf("[Gemini] Tool invoked: %s(%v)", fc.Name, fc.Args)
			}
			if part.Text != "" {
				textParts = append(textParts, part.Text)
			}
		}
	}

	if !result.HasToolCalls {
		result.TextResponse = strings.Join(textParts, "\n")
	}

	return result, nil
}

func toolDefsToFuncDecls(tools []*toolbox.ToolDefinition) []*genai.FunctionDeclaration {
	decls := make([]*genai.FunctionDeclaration, 0, len(tools))

	for _, t := range tools {
		props := make(map[string]*genai.Schema)
		var required []string

		for _, p := range t.Parameters {
			schema := &genai.Schema{
				Type:        genai.TypeString,
				Description: p.Description,
			}
			if len(p.AllowedValues) > 0 {
				schema.Enum = p.AllowedValues
			}
			props[p.Name] = schema
			if p.Required {
				required = append(required, p.Name)
			}
		}

		decls = append(decls, &genai.FunctionDeclaration{
			Name:        t.Name,
			Description: t.Description,
			Parameters: &genai.Schema{
				Type:       genai.TypeObject,
				Properties: props,
				Required:   required,
			},
		})
	}

	return decls
}
