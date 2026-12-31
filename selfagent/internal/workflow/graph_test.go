package workflow

import (
	"context"
	"testing"
	"time"

	"selfagent/internal/receipt"
	"selfagent/internal/store"
)

type counter struct{ calls int }

func (c *counter) Read(_ context.Context, _ []byte) receipt.Extraction {
	c.calls++
	return receipt.Extraction{Version: "test", Error: "no_fixture"}
}

func TestReuseOCR(t *testing.T) {
	ctx := t.Context()
	db := store.NewMemory()
	ocr, vlm := &counter{}, &counter{}
	worker, err := New(ctx, db, ocr, vlm)
	if err != nil {
		t.Fatal(err)
	}
	_, err = db.Create(ctx, store.Input{
		Job:   receipt.Job{ID: "resumed", Version: 3, Status: receipt.Pending, State: receipt.State{Rules: receipt.RulesVersion, OCR: &receipt.Extraction{Version: "saved"}}},
		Image: []byte{1}, Expires: time.Now().Add(time.Hour),
	})
	if err != nil {
		t.Fatal(err)
	}
	if err = worker.Step(ctx); err != nil {
		t.Fatal(err)
	}
	j, err := db.Get(ctx, "resumed")
	if err != nil || j.Status != receipt.Waiting || j.State.OCR.Version != "saved" || ocr.calls != 0 || vlm.calls != 1 {
		t.Fatal(err, j, ocr.calls, vlm.calls)
	}
	if err = worker.Step(ctx); err != store.ErrNotFound {
		t.Fatal(err)
	}
}
