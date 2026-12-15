package mcpserver

import (
	"fmt"
	"slices"
	"strings"

	"github.com/frontier-ai-next/Um-mem/internal/catalog"
	"github.com/frontier-ai-next/Um-mem/internal/engine"
	"github.com/frontier-ai-next/Um-mem/memory"
)

type viewPack struct {
	visibleFocus, visibleSearch       []engine.ViewItem
	deferred                          []catalog.ViewRef
	Payload                           memory.PackedEvidencePayload
	Picked                            []memory.MemoryRecord
	Full, Addresses, Omitted, Covered []catalog.ViewRef
}

func (p viewPack) meter() map[string]any {
	return map[string]any{"estimated_tokens": p.Payload.EstimatedTokens, "token_budget": p.Payload.TokenBudget,
		"full": p.Full, "addresses": p.Addresses, "omitted": p.Omitted, "covered_by_overview": p.Covered,
		"withheld_by_choice": p.deferred}
}

// Only an explicit agent choice defers a note. Include transitive summaries
// so that moving a note off the prompt cannot be undone by another selector.
type deferredIDs map[string]bool

func deferredSet(items []engine.ViewItem) deferredIDs {
	ids := deferredIDs{}
	for _, item := range items {
		ids[item.Record.BlockID] = true
	}
	return ids
}

func (ids deferredIDs) hides(item engine.ViewItem) bool {
	if ids[item.Record.BlockID] {
		return true
	}
	for _, src := range item.Sources {
		if ids[src.RecordID] {
			return true
		}
	}
	return false
}

func packViewWithDeferrals(focus, search, held []engine.ViewItem, percent, budget int) (viewPack, error) {
	ids := deferredSet(held)
	var withheld []catalog.ViewRef
	filter := func(items []engine.ViewItem) []engine.ViewItem {
		if len(ids) == 0 {
			return items
		}
		var keep []engine.ViewItem
		for _, item := range items {
			if ids.hides(item) {
				if !slices.Contains(withheld, item.Ref()) {
					withheld = append(withheld, item.Ref())
				}
				continue
			}
			keep = append(keep, item)
		}
		return keep
	}
	focus, search = filter(focus), filter(search)
	search = search[:min(4, len(search))]
	p, err := packView(focus, search, percent, budget)
	p.visibleFocus, p.visibleSearch, p.deferred = focus, search, withheld
	return p, err
}

func viewRefs(items []engine.ViewItem) []catalog.ViewRef {
	refs := make([]catalog.ViewRef, 0, len(items))
	for _, item := range items {
		refs = append(refs, item.Ref())
	}
	return refs
}

// Pack whole cards in each reservation, then lend unused space in focus order.
// A selected overview can stand in for its witnesses only when fully visible.
func packView(focus, search []engine.ViewItem, percent, budget int) (viewPack, error) {
	p := viewPack{Payload: memory.PackedEvidencePayload{TokenBudget: budget, Items: []map[string]any{}}}
	if percent == 0 {
		search = nil
	}
	if percent == 100 {
		focus = nil
	}
	groups := [2][]engine.ViewItem{focus, search}
	limits := [2]int{budget - budget*percent/100, budget * percent / 100}
	seen := map[catalog.ViewRef]bool{}
	covered := map[catalog.ViewRef]bool{}
	var raw []map[string]any
	try := func(item engine.ViewItem, maxTokens int, address bool) error {
		ref := item.Ref()
		if seen[ref] || covered[ref] || maxTokens == 0 {
			return nil
		}
		rec := item.Record
		// Never put arbitrary record metadata, traces or hidden IDs on the prompt path.
		fact := strings.TrimSpace(rec.Content)
		if address {
			fact = fmt.Sprintf("Read exact record %s revision %s", ref.RecordID, ref.RevisionID)
		}
		if fact == "" || memory.EstimateTokens(fact) > maxTokens {
			return nil
		}
		card := map[string]any{"source": rec.BlockID, "text": fact, "authority": "advisory", "metadata": map[string]any{
			"block_id": rec.BlockID, "block_membership": map[string]any{"primary_block_id": rec.BlockMembership.PrimaryBlockID},
			"sensitivity": rec.Sensitivity, "content_mode": rec.ContentMode, "operational_risk": rec.OperationalRisk,
			"authority": "advisory", "status": rec.Status, "verification_status": rec.VerificationStatus, "trust_level": rec.TrustLevel}}
		next := append(raw, card)
		packed, err := memory.PackEvidencePayload(next, memory.PackOptions{MaxTokens: maxTokens})
		if err != nil {
			return err
		}
		if len(packed.Items) != len(next) || packed.TruncatedItemCount != 0 || packed.Items[len(next)-1]["text"] != fact {
			return nil
		}
		raw = next
		packed.TokenBudget = budget
		p.Payload = packed
		p.Picked = append(p.Picked, rec)
		seen[ref] = true
		if address {
			p.Addresses = append(p.Addresses, ref)
		} else {
			p.Full = append(p.Full, ref)
			for _, src := range item.Sources {
				covered[src] = true
			}
		}
		return nil
	}
	for group, items := range groups {
		cap := min(budget, p.Payload.EstimatedTokens+limits[group])
		for _, item := range items {
			if group == 1 && slices.ContainsFunc(focus, func(f engine.ViewItem) bool { return f.Ref() == item.Ref() }) {
				continue
			}
			if err := try(item, cap, false); err != nil {
				return p, err
			}
		}
	}
	for _, items := range groups {
		for _, item := range items {
			if err := try(item, budget, false); err != nil {
				return p, err
			}
		}
	}
	for _, item := range focus {
		if err := try(item, budget, true); err != nil {
			return p, err
		}
	}
	for _, items := range groups {
		for _, item := range items {
			ref := item.Ref()
			if seen[ref] {
				continue
			}
			seen[ref] = true
			if covered[ref] {
				p.Covered = append(p.Covered, ref)
			} else {
				p.Omitted = append(p.Omitted, ref)
			}
		}
	}
	return p, nil
}
