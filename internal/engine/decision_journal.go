package engine

import (
	"context"
	"errors"

	"github.com/frontier-ai-next/Um-mem/internal/store"
	"github.com/frontier-ai-next/Um-mem/memory"
)

func (engine *Engine) RecordMemoryDecision(ctx context.Context, event memory.MemoryDecisionEvent) (store.DecisionJournalReceipt, error) {
	if event.ProfileID != "" && event.ProfileID != engine.config.ProfileID {
		return store.DecisionJournalReceipt{}, errors.New("decision profile mismatch")
	}
	if p := event.Prediction; p != nil {
		if event.ProfileID == "" {
			return store.DecisionJournalReceipt{}, errors.New("prediction requires a profile")
		}
		n, err := engine.ReadStored(ctx, p.Note)
		if err != nil {
			return store.DecisionJournalReceipt{}, err
		}
		if n == nil || n.RevisionID != p.Revision || n.BlockMembership == nil {
			return store.DecisionJournalReceipt{}, errors.New("prediction must name a retained note revision")
		}
		bound := false
		for _, ref := range event.EvidenceRefs {
			if ref.ProducerID == p.Producer && ref.Hash != nil && *ref.Hash != "" {
				bound = true
				break
			}
		}
		if !bound {
			return store.DecisionJournalReceipt{}, errors.New("prediction requires observation evidence from the named producer")
		}
	}
	return engine.writer.RecordMemoryDecision(ctx, event)
}

func (engine *Engine) RecordMemoryUsageEvent(ctx context.Context, event memory.MemoryUsageEvent) (store.DecisionJournalReceipt, error) {
	return engine.writer.RecordMemoryUsageEvent(ctx, event)
}

func (engine *Engine) MemoryDecisionTrace(ctx context.Context, decisionID string) (memory.MemoryDecisionTrace, error) {
	return engine.index.MemoryDecisionTrace(ctx, decisionID)
}

func (engine *Engine) RecordOutcomeCredit(ctx context.Context, event memory.OutcomeCreditEvent) (store.DecisionJournalReceipt, error) {
	return engine.writer.RecordOutcomeCredit(ctx, event)
}

func (engine *Engine) OutcomeCredits(ctx context.Context, decisionID string) ([]memory.OutcomeCreditEvent, error) {
	return engine.index.OutcomeCredits(ctx, decisionID)
}

func (engine *Engine) MemoryOperatorReport(ctx context.Context, decisionID string) (memory.MemoryOutcomeReport, error) {
	trace, err := engine.index.MemoryDecisionTrace(ctx, decisionID)
	if err != nil {
		return memory.MemoryOutcomeReport{}, err
	}
	credits, err := engine.index.OutcomeCredits(ctx, decisionID)
	if err != nil {
		return memory.MemoryOutcomeReport{}, err
	}
	return memory.BuildMemoryOutcomeReport("operator-report:"+trace.Decision.DecisionID, trace, credits)
}
