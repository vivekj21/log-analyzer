package llm

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"k8s-log-analyzer/internal/toolbox"
)

// retryScale shrinks every wait in tests. Always time.Second in real use.
var retryScale = time.Second

const maxBodyBytes = 8 << 20

// httpCaller sends JSON to a model service and retries the failures worth retrying.
type httpCaller struct {
	tag     string // log prefix, never contains a secret
	client  *http.Client
	secrets []string // scrubbed from every error text
}

// Even same-origin redirects can replay logs and credentials to a different service.
func rejectModelRedirect(*http.Request, []*http.Request) error {
	return http.ErrUseLastResponse
}

func newHTTPCaller(tag string, secrets ...string) *httpCaller {
	return &httpCaller{
		tag:     tag,
		client:  &http.Client{Transport: budgetTransport{}, Timeout: 180 * time.Second, CheckRedirect: rejectModelRedirect},
		secrets: secrets,
	}
}

func (h *httpCaller) scrub(s string) string {
	for _, sec := range h.secrets {
		if len(sec) >= 8 {
			s = strings.ReplaceAll(s, sec, "[REDACTED]")
		}
	}
	return s
}

func excerpt(b []byte) string {
	s := strings.TrimSpace(string(b))
	if len(s) > 300 {
		s = s[:300] + "..."
	}
	return s
}

// post sends body as JSON and returns the response body of a 2xx answer.
// Rate limits (429), overload (5xx, 529) and network hiccups are retried; an invented tool name (HTTP 400) is retried twice; everything else fails at once.
func (h *httpCaller) post(ctx context.Context, url string, headers map[string]string, body any) ([]byte, error) {
	payload, err := json.Marshal(body)
	if err != nil {
		return nil, err
	}
	var lastErr error
	for attempt := 1; attempt <= maxAttempts; attempt++ {
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(payload))
		if err != nil {
			return nil, err
		}
		req.Header.Set("Content-Type", "application/json")
		for k, v := range headers {
			req.Header.Set(k, v)
		}
		resp, err := h.client.Do(req)
		if denied := budgetDenial(ctx); denied != nil {
			return nil, denied
		}
		var wait time.Duration
		var retry bool
		if err != nil {
			if ctx.Err() != nil {
				return nil, ctx.Err()
			}
			lastErr = fmt.Errorf("request failed: %s", h.scrub(err.Error()))
			wait, retry = time.Duration(3*attempt)*retryScale, attempt < 3
		} else {
			if resp.StatusCode/100 == 3 {
				resp.Body.Close()
				return nil, fmt.Errorf("HTTP %d: model redirect refused", resp.StatusCode)
			}
			data, rerr := io.ReadAll(io.LimitReader(resp.Body, maxBodyBytes))
			resp.Body.Close()
			if rerr != nil {
				lastErr = fmt.Errorf("reading the reply failed: %s", h.scrub(rerr.Error()))
				wait, retry = time.Duration(3*attempt)*retryScale, attempt < 3
			} else if resp.StatusCode/100 == 2 {
				return data, nil
			} else {
				lastErr = fmt.Errorf("HTTP %d: %s", resp.StatusCode, h.scrub(excerpt(data)))
				wait, retry = retryAfterStatus(resp.StatusCode, resp.Header.Get("Retry-After"), attempt)
				if !retry && resp.StatusCode == 400 && modelSlippedOnTools(data) {
					// The model named a tool that does not exist. Asking again usually gives a valid call.
					wait, retry = time.Duration(attempt)*retryScale, attempt < 3
				}
			}
		}
		if !retry || attempt == maxAttempts {
			break
		}
		log.Printf("[%s] transient error (attempt %d/%d), retrying in %s: %v", h.tag, attempt, maxAttempts, wait, lastErr)
		select {
		case <-time.After(wait):
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	return nil, lastErr
}

// modelSlippedOnTools spots the 400 that a service (Groq, for one) sends when the model calls a tool
// that was not offered. It is a one-off slip of the model, not a mistake in our request.
func modelSlippedOnTools(body []byte) bool {
	s := strings.ToLower(string(body))
	return strings.Contains(s, "tool call validation failed") || strings.Contains(s, "tool_use_failed")
}

// retryAfterStatus decides whether an HTTP status is worth retrying and how long to wait.
func retryAfterStatus(status int, retryAfter string, attempt int) (time.Duration, bool) {
	switch {
	case status == 429:
		if secs, err := strconv.ParseFloat(strings.TrimSpace(retryAfter), 64); err == nil {
			d := time.Duration(secs * float64(retryScale))
			if d > maxWait/time.Second*retryScale { // a long wait means a daily limit: do not sit and wait
				return 0, false
			}
			return d + retryScale, true
		}
		return time.Duration(10*attempt) * retryScale, attempt < 3
	case status == 500 || status == 502 || status == 503 || status == 504 || status == 529:
		return time.Duration(5*attempt) * retryScale, true
	}
	return 0, false
}

// Check the serialized body at dispatch, including SDK retries and tool schemas.
type budgetTransport struct{}

func (budgetTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	if t, ok := req.Context().Value(turnKey{}).(*modelTurn); ok {
		if err := t.reserve(req.ContentLength); err != nil {
			t.denied = err
			if req.Body != nil {
				req.Body.Close()
			}
			return nil, err
		}
	}
	return http.DefaultTransport.RoundTrip(req)
}

func guardedCall(ctx context.Context, b *Budget, invID string, do func(context.Context) (tokens int64, err error)) error {
	if b == nil {
		_, err := do(ctx)
		return err
	}
	turn := &modelTurn{b: b, job: b.job(ctx, invID)}
	if err := b.allow(turn.job); err != nil {
		return err
	}
	tokens, err := do(context.WithValue(ctx, turnKey{}, turn))
	if turn.denied != nil {
		return turn.denied
	}
	if err == nil {
		b.Succeed()
		turn.reconcile(tokens)
	} else if ctx.Err() == nil {
		b.Fail()
	}
	return err
}

// ---- conversation state shared by the HTTP providers ----

type pendingCall struct{ id, name string }

type convo[M any] struct {
	msgs    []M
	pending []pendingCall // tool calls the model made that still need an answer
	touched time.Time
}

type convoStore[M any] struct {
	mu sync.Mutex
	m  map[string]*convo[M]
}

func newConvoStore[M any]() *convoStore[M] { return &convoStore[M]{m: map[string]*convo[M]{}} }

// with runs f on the conversation for id, creating it if needed and dropping idle ones.
func (s *convoStore[M]) with(id string, f func(c *convo[M])) {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := time.Now()
	for k, c := range s.m {
		if now.Sub(c.touched) > historyTTL {
			delete(s.m, k)
		}
	}
	c := s.m[id]
	if c == nil {
		c = &convo[M]{}
		s.m[id] = c
	}
	c.touched = now
	f(c)
}

func (s *convoStore[M]) forget(id string) {
	s.mu.Lock()
	delete(s.m, id)
	s.mu.Unlock()
}

// matchResults pairs tool results with the calls the model made, in order, by tool name.
// Calls without a result and results without a call are both returned so the caller can still
// build a valid message list.
func matchResults(pending []pendingCall, results []toolOutput) (paired []pairedResult, unmatched []toolOutput, unanswered []pendingCall) {
	used := make([]bool, len(pending))
	for _, r := range results {
		found := -1
		for i, p := range pending {
			if !used[i] && p.name == r.name {
				found = i
				break
			}
		}
		if found < 0 {
			unmatched = append(unmatched, r)
			continue
		}
		used[found] = true
		paired = append(paired, pairedResult{call: pending[found], out: r})
	}
	for i, p := range pending {
		if !used[i] {
			unanswered = append(unanswered, p)
		}
	}
	return
}

type toolOutput struct {
	name    string
	text    string
	isError bool
}

type pairedResult struct {
	call pendingCall
	out  toolOutput
}

func toolOutputText(name, result, errText string) toolOutput {
	if errText != "" {
		return toolOutput{name: name, text: fmt.Sprintf("ERROR: %s\nOutput: %s", errText, result), isError: true}
	}
	return toolOutput{name: name, text: result}
}

// toolSchema is a tool in the JSON-schema shape both providers use.
type toolSchema struct {
	Name        string
	Description string
	Parameters  map[string]any
}

func toolSchemas(tools []*toolbox.ToolDefinition) []toolSchema {
	out := make([]toolSchema, 0, len(tools))
	for _, t := range tools {
		props := map[string]any{}
		var required []string
		for _, p := range t.Parameters {
			prop := map[string]any{"type": "string", "description": p.Description}
			if len(p.AllowedValues) > 0 {
				prop["enum"] = p.AllowedValues
			}
			if !p.Required {
				// Models often send null for an option they do not use. A strict service (Groq, for one) rejects the whole
				// call if the schema only allows a string, so an optional option may also be null. argsToStrings drops it.
				prop["type"] = []string{"string", "null"}
				if len(p.AllowedValues) > 0 {
					vals := make([]any, 0, len(p.AllowedValues)+1)
					for _, v := range p.AllowedValues {
						vals = append(vals, v)
					}
					prop["enum"] = append(vals, nil)
				}
			}
			props[p.Name] = prop
			if p.Required {
				required = append(required, p.Name)
			}
		}
		params := map[string]any{"type": "object", "properties": props}
		if len(required) > 0 {
			params["required"] = required
		}
		out = append(out, toolSchema{Name: t.Name, Description: t.Description, Parameters: params})
	}
	return out
}

// argsToStrings turns decoded JSON arguments into the string map the rest of the program uses.
// A null means "not given" and is left out (it must never become the text "<nil>"). A whole number is written
// without an exponent (200, not 2e+02), because the tool checks demand plain digits.
func argsToStrings(in map[string]any) map[string]string {
	return ArgsToStrings(in)
}

// ArgsToStrings is argsToStrings for the other providers in this package.
func ArgsToStrings(in map[string]any) map[string]string {
	out := make(map[string]string, len(in))
	for k, v := range in {
		switch x := v.(type) {
		case nil:
			continue
		case float64:
			out[k] = strconv.FormatFloat(x, 'f', -1, 64) // 200, not 2e+02
		default:
			out[k] = fmt.Sprintf("%v", v)
		}
	}
	return out
}
