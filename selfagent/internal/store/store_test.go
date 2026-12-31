package store

import (
	"context"
	"errors"
	"os"
	"testing"
	"time"

	"github.com/google/uuid"
	"selfagent/internal/receipt"
)

func TestMemory(t *testing.T) { contract(t, NewMemory()) }

// Use an isolated empty test database, never a live queue.
func TestPostgres(t *testing.T) {
	dsn := os.Getenv("TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("set TEST_DATABASE_URL to an empty dedicated test database")
	}
	p, err := Open(t.Context(), dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	contract(t, p)
}

func contract(t *testing.T, db Store) {
	ctx := t.Context()
	in := Input{Job: receipt.Job{ID: uuid.NewString(), Version: 1, Status: receipt.Pending, State: receipt.State{Rules: receipt.RulesVersion}}, Key: uuid.NewString(), Digest: "same", Image: []byte("test"), Expires: time.Now().Add(time.Hour)}
	for i := 0; i < 10; i++ {
		j, err := db.Create(ctx, in)
		if err != nil || j.ID != in.Job.ID {
			t.Fatal(j, err)
		}
	}
	in.Digest = "changed"
	if _, err := db.Create(ctx, in); !errors.Is(err, receipt.ErrConflict) {
		t.Fatal(err)
	}
	if img, err := db.Image(ctx, in.Job.ID); err != nil || string(img) != "test" {
		t.Fatal(err)
	}
	first, err := db.Claim(ctx)
	if err != nil || first.ID != in.Job.ID {
		t.Fatal(first, err)
	}
	if _, err := db.Claim(ctx); !errors.Is(err, ErrNotFound) {
		t.Fatal("duplicate lease", err)
	}
	stale := first
	first.Status = receipt.Waiting
	if err = db.Save(ctx, &first); err != nil {
		t.Fatal(err)
	}
	if err = db.Save(ctx, &stale); !errors.Is(err, receipt.ErrConflict) {
		t.Fatal("stale update", err)
	}
	results := make(chan error, 2)
	for range 2 {
		go func(j receipt.Job) {
			if err := j.Apply(receipt.Review{Version: j.Version, Action: "reject", Reason: "test"}); err != nil {
				results <- err
				return
			}
			results <- db.Save(ctx, &j)
		}(first)
	}
	successes := 0
	for range 2 {
		if err := <-results; err == nil {
			successes++
		} else if !errors.Is(err, receipt.ErrConflict) {
			t.Fatal(err)
		}
	}
	final, err := db.Get(ctx, first.ID)
	if successes != 1 || err != nil || final.Status != receipt.Rejected || final.State.Review == nil || final.Version != first.Version+1 {
		t.Fatal(successes, final, err)
	}
}

func TestExpiredLeaseAndImage(t *testing.T) {
	db := NewMemory()
	ctx := context.Background()
	in := Input{Job: receipt.Job{ID: "a", Status: receipt.Pending, State: receipt.State{Rules: receipt.RulesVersion}}, Expires: time.Now().Add(-time.Hour), Image: []byte{1}}
	_, _ = db.Create(ctx, in)
	old, _ := db.Claim(ctx)
	db.jobs["a"].lease = time.Now().Add(-time.Second)
	if db.Save(ctx, &old) != receipt.ErrConflict {
		t.Fatal("expired lease was accepted")
	}
	fresh, err := db.Claim(ctx)
	if err != nil || fresh.Version <= old.Version || db.Save(ctx, &old) != receipt.ErrConflict {
		t.Fatal(fresh, err)
	}
	if _, err = db.Image(ctx, "a"); err != ErrNotFound {
		t.Fatal("expired image available")
	}
	_ = db.PurgeImages(ctx)
	if db.jobs["a"].Image != nil {
		t.Fatal("image not purged")
	}
}
