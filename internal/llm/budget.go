package llm

import (
	"context"
	"fmt"
	"log"
	"math"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"

	"k8s-log-analyzer/internal/ttlmap"
)

// BudgetConfig sets soft accounting thresholds for one model client. A value of 0 disables that limit.
type BudgetConfig struct {
	MaxCalls                  int   // model calls per investigation
	MaxTokensPerInvestigation int64 // tokens per investigation
	MaxTotalTokens            int64 // tokens per process
	BreakerFailures           int   // consecutive failed calls that open the breaker
	BreakerCooldown           time.Duration
}

type budgetUsage struct {
	calls, attempts int
	tokens          int64
}

// Budget counts model calls and tokens and pauses calls after repeated failures.
type Budget struct {
	cfg       BudgetConfig
	mu        sync.Mutex
	now       func() time.Time
	usage     *ttlmap.Map[*budgetUsage]
	total     int64
	failures  int
	openUntil time.Time
}

func NewBudget(cfg BudgetConfig) *Budget {
	return &Budget{cfg: cfg, now: time.Now, usage: ttlmap.New[*budgetUsage](ttlmap.DefaultTTL)}
}

func budgetEnvInt(name string, def int64) int64 {
	v := strings.TrimSpace(os.Getenv(name))
	if v == "" {
		return def
	}
	n, err := strconv.ParseInt(v, 10, 64)
	if err != nil || n < 0 {
		log.Printf("[Budget] ignoring invalid %s=%q, using %d", name, v, def)
		return def
	}
	return n
}

func NewBudgetFromEnv() *Budget {
	return NewBudget(BudgetConfig{
		MaxCalls:                  int(budgetEnvInt("LOG_ANALYZER_MAX_CALLS", 30)),
		MaxTokensPerInvestigation: budgetEnvInt("LOG_ANALYZER_MAX_TOKENS", 400000),
		MaxTotalTokens:            budgetEnvInt("LOG_ANALYZER_MAX_TOTAL_TOKENS", 4000000),
		BreakerFailures:           int(budgetEnvInt("LOG_ANALYZER_BREAKER_FAILURES", 5)),
		BreakerCooldown:           time.Duration(budgetEnvInt("LOG_ANALYZER_BREAKER_COOLDOWN_SECONDS", 60)) * time.Second,
	})
}

// Allow must be called before each model call.
func (b *Budget) Allow(id string) error {
	return b.allow(b.usage.GetOrSet(id, &budgetUsage{}))
}

func (b *Budget) allow(u *budgetUsage) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	now := b.now()
	c := b.cfg
	if c.BreakerFailures > 0 && b.failures >= c.BreakerFailures && now.Before(b.openUntil) {
		return fmt.Errorf("circuit breaker open: %d model calls failed in a row; pausing until %s", b.failures, b.openUntil.Format("15:04:05"))
	}
	if c.MaxCalls > 0 && u.calls >= c.MaxCalls {
		return fmt.Errorf("budget exceeded: this investigation already made %d model calls (limit %d)", u.calls, c.MaxCalls)
	}
	if c.MaxTokensPerInvestigation > 0 && u.tokens >= c.MaxTokensPerInvestigation {
		return fmt.Errorf("budget exceeded: this investigation already used %d tokens (limit %d)", u.tokens, c.MaxTokensPerInvestigation)
	}
	if c.MaxTotalTokens > 0 && b.total >= c.MaxTotalTokens {
		return fmt.Errorf("budget exceeded: this process already used %d tokens (limit %d)", b.total, c.MaxTotalTokens)
	}
	u.calls++
	return nil
}

func (b *Budget) Record(id string, tokens int64) {
	u := b.usage.GetOrSet(id, &budgetUsage{})
	b.mu.Lock()
	defer b.mu.Unlock()
	b.charge(u, tokens)
}

func (b *Budget) Fail() {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.failures++
	if b.cfg.BreakerFailures > 0 && b.failures >= b.cfg.BreakerFailures {
		b.openUntil = b.now().Add(b.cfg.BreakerCooldown)
	}
}

func (b *Budget) Succeed() {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.failures = 0
}

func (b *Budget) Forget(id string) { b.usage.Delete(id) }

// WithBudgetJob shares accounting across independent conversations. Forget
// can release each history immediately. The job expires with its context.
func WithBudgetJob(ctx context.Context) context.Context {
	return context.WithValue(ctx, jobKey{}, &sync.Map{})
}

type jobKey struct{}
type turnKey struct{}

func (b *Budget) job(ctx context.Context, id string) *budgetUsage {
	if jobs, ok := ctx.Value(jobKey{}).(*sync.Map); ok {
		u, _ := jobs.LoadOrStore(b, &budgetUsage{})
		return u.(*budgetUsage)
	}
	return b.usage.GetOrSet(id, &budgetUsage{})
}

// A turn can make several sequential HTTP attempts. Only the final
// successful attempt can be reconciled with provider usage.
type modelTurn struct {
	b            *Budget
	job          *budgetUsage
	lastEstimate int64
	denied       error
}

func (t *modelTurn) reserve(size int64) error {
	b, u := t.b, t.job
	b.mu.Lock()
	defer b.mu.Unlock()
	if size <= 0 {
		return fmt.Errorf("budget: unknown model request size")
	}
	estimate := 1 + (size-1)/4
	if limit := b.cfg.MaxTokensPerInvestigation; limit > 0 && estimate > limit-u.tokens {
		return fmt.Errorf("budget exceeded: estimated input %d tokens, investigation has %d remaining", estimate, max(0, limit-u.tokens))
	}
	if limit := b.cfg.MaxTotalTokens; limit > 0 && estimate > limit-b.total {
		return fmt.Errorf("budget exceeded: estimated input %d tokens, process has %d remaining", estimate, max(0, limit-b.total))
	}
	u.attempts++
	t.lastEstimate = estimate
	b.charge(u, estimate)
	log.Printf("[Budget] turns=%d attempts=%d estimated_input=%d", u.calls, u.attempts, estimate)
	return nil
}

// Caller holds b.mu. Saturate on oversized provider totals.
func (b *Budget) charge(u *budgetUsage, delta int64) {
	u.tokens += min(delta, math.MaxInt64-u.tokens)
	b.total += min(delta, math.MaxInt64-b.total)
}

func (t *modelTurn) reconcile(tokens int64) {
	if tokens <= 0 {
		log.Printf("[Budget] usage unavailable, retaining estimated_input=%d", t.lastEstimate)
		return
	}
	t.b.mu.Lock()
	defer t.b.mu.Unlock()
	t.b.charge(t.job, tokens-t.lastEstimate)
	log.Printf("[Budget] reported_tokens=%d", tokens)
}

func budgetDenial(ctx context.Context) error {
	if t, ok := ctx.Value(turnKey{}).(*modelTurn); ok {
		return t.denied
	}
	return nil
}
