package workflow

import (
	"context"
	"encoding/json"
	"time"

	"github.com/google/uuid"
	"selfagent/internal/billing"
	"selfagent/internal/extract"
	"selfagent/internal/provider"
	"selfagent/internal/receipt"
	"selfagent/internal/store"
)

func mockFailure(reason string) receipt.Extraction {
	return receipt.Extraction{Version: "mock-chat-v1", Scope: "unknown", Error: reason, Issues: []string{reason}}
}

func runMetered(ctx context.Context, db store.Store, r *run, reader extract.Metered) error {
	j := &r.job
	l := j.State.Billing
	if l == nil {
		// Legacy tasks have no frozen authorization. Never invent one on restart.
		out := mockFailure("mock_missing_plan")
		j.State.VLM = &out
		return db.Save(ctx, j)
	}
	var p billing.Plan
	var estimate billing.Usage
	if reader != nil {
		p, estimate = reader.Quote(len(r.image))
	}
	next, err := l.Reserve(uuid.NewString(), p, estimate, time.Now().UTC())
	if err != nil {
		return err
	}
	j.State.Billing = next
	if next.Status == billing.Denied {
		out := mockFailure(next.Reason)
		j.State.VLM = &out
		return db.Save(ctx, j)
	}
	// Commit the call ID, frozen price and hold before any transport work.
	// A failed or ambiguous write never grants permission to send.
	if err := db.Save(ctx, j); err != nil {
		return err
	}
	callCtx, cancel := context.WithDeadline(ctx, next.Deadline)
	defer cancel()
	if provider.DeadlineError(callCtx) != nil {
		return finishMock(ctx, db, j, mockFailure("mock_time_limit"), nil)
	}
	out, usage := reader.ReadMetered(callCtx, r.image)
	if provider.DeadlineError(callCtx) != nil {
		out, usage = mockFailure("vlm_timeout"), nil
	}
	return finishMock(ctx, db, j, out, usage)
}

func finishMock(ctx context.Context, db store.Store, j *receipt.Job, out receipt.Extraction, usage *billing.Usage) error {
	next, err := j.State.Billing.Finish(usage, out.Error, time.Now().UTC())
	if err != nil {
		return err
	}
	if next.Status == billing.Unknown {
		out = mockFailure(next.Reason)
		out.Issues = append(out.Issues, "mock_cost_unknown")
	}
	// Hash exactly the VLM snapshot we commit, including the review reason.
	result, err := json.Marshal(out)
	if err != nil {
		return err
	}
	next.ResultDigest = extract.Digest(result)
	j.State.Billing = next
	j.State.VLM = &out
	// Commit accounting and the corresponding VLM snapshot together.
	return db.Save(ctx, j)
}
