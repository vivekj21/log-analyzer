package agent

import (
	"context"
	"testing"
	"testing/synctest"
	"time"

	"k8s-log-analyzer/internal/protocol"
)

func TestOversizedBatchBackpressure(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithTimeout(context.Background(), time.Second)
		defer cancel()
		bus := protocol.NewAgentBus(1)
		f := NewFetcherAgent(bus, nil, nil)
		p := NewProducerAgent(bus, nil, nil, f)
		p.SetGitPersistence(false, "")
		result := make(chan Result, 1)
		p.SetResultHandler(func(r Result) { result <- r })
		p.investigations["x"] = protocol.NewInvestigation("x", "slow", "demo", "", "")
		calls := make([]protocol.FetchRequestPayload, 64)
		for i := range calls {
			calls[i].ToolName = "unknown"
		}
		bus.ProducerCh <- protocol.NewMessage(protocol.MsgAnalyzeResponse, "x", "analyzer", "producer", protocol.AnalyzeResponsePayload{NeedsMoreData: true, ToolCalls: calls})
		go p.Run(ctx)
		go f.Run(ctx)
		select {
		case r := <-result:
			if r.Status != StatusPartial || len(bus.FetcherCh) != 0 || len(bus.ProducerCh) != 0 {
				t.Fatal("expected rejection before dispatch")
			}
		case <-ctx.Done():
			t.Fatalf("deadline with %d queued request and %d queued response", len(bus.FetcherCh), len(bus.ProducerCh))
		}
	})
}

func TestBlockedBusCancellation(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithTimeout(context.Background(), time.Second)
		defer cancel()
		bus := protocol.NewAgentBus(1)
		p := NewProducerAgent(bus, nil, nil, nil)
		f := NewFetcherAgent(bus, nil, nil)
		bus.FetcherCh <- protocol.Message{}
		bus.ProducerCh <- protocol.Message{}
		start := protocol.NewMessage(protocol.MsgInvestigate, "x", "test", "producer", protocol.InvestigatePayload{})
		req := protocol.NewMessage(protocol.MsgFetchRequest, "x", "producer", "fetcher", protocol.FetchRequestPayload{ToolName: "unknown"})
		done := make(chan struct{}, 2)
		go func() { p.handleMessage(ctx, start); done <- struct{}{} }()
		go func() { f.handleMessage(ctx, req); done <- struct{}{} }()
		synctest.Wait()
		if len(done) != 0 {
			t.Fatal("expected both sends to block")
		}
		p.Cancel("x")
		synctest.Wait()
		if len(done) != 2 || ctx.Err() != nil {
			t.Fatal("investigation cancellation did not release both agents")
		}
		p.handleMessage(ctx, start)
		if p.investigations["x"] != nil {
			t.Fatal("queued start revived cancelled investigation")
		}
	})
}
