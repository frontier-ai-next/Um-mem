package mcpserver

import (
	"context"
	"errors"
	"slices"

	"github.com/frontier-ai-next/Um-mem/internal/catalog"
	"github.com/frontier-ai-next/Um-mem/internal/engine"
)

func recentViews(ctx context.Context, e *engine.Engine, r *engine.ProjectReader) ([]map[string]any, error) {
	events, err := r.Events(ctx)
	if err != nil {
		return nil, err
	}
	reviews := map[string]catalog.ViewEvent{}
	received := map[string]bool{}
	var out []map[string]any
	for _, event := range events {
		if event.Kind == "host_received" {
			received[event.RelatedID] = true
			continue
		}
		if event.Kind != "prepared" {
			if _, ok := reviews[event.RelatedID]; !ok {
				reviews[event.RelatedID] = event
			}
			continue
		}
		review := reviews[event.EventID]
		entry := map[string]any{"event_id": event.EventID, "revision": event.Revision, "estimated_tokens": event.Tokens, "max_tokens": event.Budget,
			"created_at": event.CreatedAt, "review": "unknown", "model_delivery": "unknown", "application": "unknown", "observation": "unknown"}
		entry["host_receipt"] = "unknown"
		if received[event.EventID] {
			entry["host_receipt"] = "received"
		}
		if review.Kind != "" {
			entry["review"] = review.Kind
		}
		refs := slices.Concat(event.Focus, event.Search, event.OnRequest, review.Focus)
		_, status, err := r.Resolve(ctx, refs)
		if err != nil {
			return nil, err
		}
		if status == "valid" {
			entry["receipt"] = event
			switch review.Kind {
			case "missed":
				entry["manually_found"] = review.Focus
			case "distracting":
				entry["distracting"] = review.Focus
			}
			if event.DecisionID != "" {
				trace, err := e.MemoryDecisionTrace(ctx, event.DecisionID)
				if err == nil {
					for _, u := range trace.UsageEvents {
						if u.UsageType == "applied" {
							entry["application"] = "reported"
						}
					}
				}
				credits, err := e.OutcomeCredits(ctx, event.DecisionID)
				if err == nil && len(credits) > 0 {
					entry["observation"] = "recorded"
				}
			}
		} else {
			entry["status"] = status
		}
		out = append(out, entry)
		if len(out) == 8 {
			break
		}
	}
	return out, nil
}

func revisitView(ctx context.Context, r *engine.ProjectReader, a MemoryViewArgs) (map[string]any, error) {
	events, err := r.Events(ctx)
	if err != nil {
		return nil, err
	}
	for _, event := range events {
		if event.Kind != "prepared" || event.EventID != a.EventID {
			continue
		}
		if a.Action == "review" {
			if !slices.Contains([]string{"unchanged", "deferred", "closed", "reopen", "missed", "distracting"}, a.Review) {
				return nil, errors.New("choose unchanged, deferred, closed, reopen, missed or distracting")
			}
			review := catalog.ViewEvent{Revision: event.Revision, RelatedID: event.EventID, Kind: a.Review}
			if a.Review == "missed" || a.Review == "distracting" {
				if a.Record == nil {
					return nil, errors.New("supply the record for this review")
				}
				items, _, err := r.Resolve(ctx, []catalog.ViewRef{*a.Record})
				if err != nil {
					return nil, err
				}
				if len(items) != 1 || slices.Contains(event.Rendered, items[0].Ref()) != (a.Review == "distracting") {
					return nil, errors.New("review does not match the available rendered revisions")
				}
				review.Focus = viewRefs(items)
			}
			previous := ""
			for _, prior := range events {
				if prior.RelatedID == event.EventID && prior.Kind != "host_received" {
					if prior.Kind == review.Kind && slices.Equal(prior.Focus, review.Focus) {
						return map[string]any{"ok": true, "event_id": prior.EventID, "review": prior.Kind}, nil
					}
					previous = prior.EventID
					break
				}
			}
			review.EventID, err = contextSnapshot([]any{previous, review})
			if err != nil {
				return nil, err
			}
			return map[string]any{"ok": true, "event_id": review.EventID, "review": review.Kind}, r.Log(ctx, review)
		}
		return replayView(ctx, r, event, a)
	}
	return nil, errors.New("view receipt unavailable")
}

// AcknowledgeView is only for the authenticated host-hook adapter. The
// adapter hashes the bytes it received. Model delivery remains unknown.
func AcknowledgeView(ctx context.Context, e *engine.Engine, project, session, id, digest string) (map[string]any, error) {
	r, err := e.ProjectReader(project, session, "")
	if err != nil {
		return nil, err
	}
	hash, err := contextSnapshot(session)
	if err != nil {
		return nil, err
	}
	events, err := r.Events(ctx)
	if err != nil {
		return nil, err
	}
	for _, event := range events {
		if event.Kind == "prepared" && event.EventID == id && event.SessionHash == hash && event.ContextHash == digest {
			ack := catalog.ViewEvent{EventID: "received:" + id, Kind: "host_received", Revision: event.Revision, RelatedID: id}
			return map[string]any{"ok": true}, r.Log(ctx, ack)
		}
	}
	return nil, errors.New("view handoff unavailable")
}

func RenderedViewHash(value string) (string, error) { return contextSnapshot(value) }

// Replay uses just the original candidate order and revisions. It never reruns
// today's search, includes a later answer, or logs a new exposure.
func replayView(ctx context.Context, r *engine.ProjectReader, event catalog.ViewEvent, a MemoryViewArgs) (map[string]any, error) {
	if (a.View == nil) == (a.Record == nil) || a.MaxTokens != nil || a.Query != "" {
		return nil, errors.New("replay requires either a proposed view or one rendered record to withhold, using the original pool and budget")
	}
	if a.View != nil {
		if a.View.Disabled || len(a.View.Questions) > 0 {
			return nil, errors.New("replay requires an enabled presentation without questions")
		}
		if err := checkView(*a.View); err != nil {
			return nil, err
		}
	}
	version, err := r.Version(ctx, event.Revision)
	if err != nil {
		return nil, err
	}
	pool, status, err := r.Resolve(ctx, slices.Concat(event.Focus, event.Search, event.OnRequest))
	if err != nil {
		return nil, err
	}
	if status != "valid" {
		return nil, errors.New("replay unavailable after source change")
	}
	endSearch := len(event.Focus) + len(event.Search)
	search := pool[len(event.Focus):endSearch]
	original, err := packViewWithDeferrals(pool[:len(event.Focus)], search, pool[endSearch:], version.View.SearchPercent, event.Budget)
	if err != nil {
		return nil, err
	}
	hash, err := contextSnapshot(original.Payload.RenderedContext)
	if err != nil || hash != event.ContextHash {
		return nil, errors.New("original context differs, replay unavailable")
	}
	// Withhold one rendered record while preserving the original session
	// selection and all other choices, including the search reservation.
	focus, held, percent := pool[:len(event.Focus)], pool[endSearch:], version.View.SearchPercent
	if a.Record != nil {
		idx := slices.IndexFunc(pool, func(item engine.ViewItem) bool {
			return item.Record.BlockID == a.Record.RecordID && (a.Record.RevisionID == "" || item.Record.RevisionID == a.Record.RevisionID)
		})
		if idx < 0 || !slices.Contains(event.Rendered, pool[idx].Ref()) {
			return nil, errors.New("only a rendered revision can be withheld")
		}
		held = append(slices.Clone(held), pool[idx])
	} else {
		var selected []engine.ViewItem
		for _, ref := range slices.Concat(a.View.Focus, a.View.OnRequest) {
			idx := slices.IndexFunc(pool, func(i engine.ViewItem) bool {
				return i.Record.BlockID == ref.RecordID && (ref.RevisionID == "" || ref.RevisionID == i.Record.RevisionID)
			})
			if idx < 0 {
				return nil, errors.New("replay restricted to original revisions")
			}
			selected = append(selected, pool[idx])
		}
		focus, held, percent = selected[:len(a.View.Focus)], selected[len(a.View.Focus):], a.View.SearchPercent
	}
	proposed, err := packViewWithDeferrals(focus, search, held, percent, event.Budget)
	if err != nil {
		return nil, err
	}
	return map[string]any{"ok": true, "origin": "recorded_candidates", "before": original.meter(), "after": proposed.meter(),
		"original_context": original.Payload.RenderedContext, "rendered_context": proposed.Payload.RenderedContext}, nil
}
