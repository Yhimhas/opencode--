package workflow

import (
	"context"
	"os"
	"slices"
	"testing"
	"time"

	"selfagent/internal/extract"
	"selfagent/internal/receipt"
	"selfagent/internal/store"
)

// A worker can stop just after the second reader committed. Reuse both
// snapshots but still require independent pixels before automatic release.
func TestResumeBeforeNumberCheck(t *testing.T) {
	data, err := os.ReadFile("../../testdata/normal.png")
	if err != nil {
		t.Fatal(err)
	}
	ctx := t.Context()
	for _, tt := range []struct {
		number string
		age    time.Duration
		reason string
	}{
		{"000123", time.Hour, ""},
		{"000128", time.Hour, "number.pixel_mismatch"},
		{"000123", -time.Hour, "image_expired"},
	} {
		db := store.NewMemory()
		a := (extract.FixtureVLM{}).Read(ctx, data)
		b := (extract.FixtureVLM{}).Read(ctx, data)
		e := a.Fields["number"]
		e.Raw = tt.number
		a.Fields["number"], b.Fields["number"] = e, e
		j := receipt.Job{ID: "resume", Status: receipt.Pending, State: receipt.State{
			Rules: receipt.RulesVersion, Width: 560, Height: 360, OCR: &a, VLM: &b,
		}}
		_, err := db.Create(ctx, store.Input{Job: j, Key: j.ID, Image: data, Expires: time.Now().Add(tt.age)})
		if err != nil {
			t.Fatal(err)
		}
		reads := &counter{}
		worker, err := New(ctx, db, reads, reads)
		if err != nil {
			t.Fatal(err)
		}
		if err = worker.Step(ctx); err != nil {
			t.Fatal(err)
		}
		got, err := db.Get(ctx, j.ID)
		if err != nil || reads.calls != 0 || got.State.Assessment == nil {
			t.Fatal(err, reads.calls)
		}
		if tt.reason == "" {
			if got.Status != receipt.Completed || got.State.NumberEvidence == nil || got.State.NumberEvidence.Digits != tt.number {
				t.Fatal("valid resumed receipt not verified")
			}
		} else if got.Status != receipt.Waiting || got.State.Result != nil || !slices.Contains(got.State.Assessment.Reasons, tt.reason) {
			t.Fatal(got.Status, got.State.Assessment)
		}
		replay := receipt.Job{State: got.State}
		replay.Decide()
		if replay.Status != got.Status || !slices.Equal(replay.State.Assessment.Reasons, got.State.Assessment.Reasons) {
			t.Fatal("resumed decision is not replayable")
		}
	}
}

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
