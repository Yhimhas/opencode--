package workflow

import (
	"context"
	"errors"
	"os"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"selfagent/internal/billing"
	"selfagent/internal/extract"
	"selfagent/internal/provider"
	"selfagent/internal/receipt"
	"selfagent/internal/store"
)

type countedMock struct {
	extract.Metered
	attempts  atomic.Int32
	dropReply bool
}

func (m *countedMock) ReadMetered(ctx context.Context, img []byte) (receipt.Extraction, *billing.Usage) {
	m.attempts.Add(1)
	x, u := m.Metered.ReadMetered(ctx, img)
	if m.dropReply {
		return mockFailure("vlm_timeout"), nil
	}
	return x, u
}

func setupMock(t *testing.T, db store.Store, options map[string]string) (store.Input, *countedMock) {
	t.Helper()
	c, err := provider.Load(func(k string) string {
		if k == "VLM_MODE" {
			return "mock"
		}
		return options[k]
	})
	if err != nil {
		t.Fatal(err)
	}
	reader, err := extract.NewVLM(c)
	if err != nil {
		t.Fatal(err)
	}
	img, err := os.ReadFile("../../testdata/normal.png")
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	if options["expired"] == "yes" {
		now = now.Add(-time.Hour)
	}
	ocr := (extract.FixtureVLM{}).Read(t.Context(), img)
	in := store.Input{Job: receipt.Job{ID: uuid.NewString(), Version: 1, Status: receipt.Pending, State: receipt.State{
		Width: 600, Height: 400, Rules: receipt.RulesVersion, OCR: &ocr, Billing: billing.New(c.Plan, now),
	}}, Key: uuid.NewString(), Digest: extract.Digest(img), Image: img, Expires: time.Now().Add(time.Hour)}
	if _, err = db.Create(t.Context(), in); err != nil {
		t.Fatal(err)
	}
	return in, &countedMock{Metered: reader.(extract.Metered)}
}

func TestMockLimitsAndUsage(t *testing.T) {
	for _, tc := range []struct {
		name           string
		opts           map[string]string
		reason, status string
		calls          int
	}{
		{"success", nil, "", billing.Settled, 1},
		{"output cap", map[string]string{"VLM_MAX_TOKENS": "1"}, "vlm_truncated", billing.Settled, 1},
		{"budget", map[string]string{"MOCK_BUDGET_CENTS": "1"}, "mock_budget_exceeded", billing.Denied, 0},
		{"no calls", map[string]string{"MOCK_MAX_CALLS": "0"}, "mock_call_limit", billing.Denied, 0},
		{"expired", map[string]string{"expired": "yes"}, "mock_time_limit", billing.Denied, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			db := store.NewMemory()
			ctx := t.Context()
			in, m := setupMock(t, db, tc.opts)
			w, err := New(ctx, db, extract.FixtureVLM{}, m)
			if err != nil {
				t.Fatal(err)
			}
			if err = w.Step(ctx); err != nil {
				t.Fatal(err)
			}
			j, err := db.Create(ctx, in)
			if err != nil || j.ID != in.Job.ID || j.State.VLM == nil {
				t.Fatal(j, err)
			}
			l := j.State.Billing
			if l.Status != tc.status || l.Calls != tc.calls || int(m.attempts.Load()) != tc.calls || l.Held != 0 || l.Charged+l.Available != l.Budget || j.State.VLM.Error != tc.reason {
				t.Fatal(l, j.State.VLM)
			}
			if tc.calls == 1 && (l.Usage == nil || l.Usage.Cents() != l.Charged || l.Charged <= 0 || l.Charged > l.ReservedCents || len(l.ResultDigest) != 64) {
				t.Fatal(l)
			}
			if tc.reason == "" && (j.Status != receipt.Completed || l.Available <= 0 || l.Charged >= l.ReservedCents) {
				t.Fatal(j, l)
			}
			if tc.reason != "" && j.Status != receipt.Waiting {
				t.Fatal(j)
			}
			if !errors.Is(w.Step(ctx), store.ErrNotFound) {
				t.Fatal("duplicate submission queued")
			}
			t.Logf("calls=%d reserved=%d charged=%d held=%d available=%d status=%s", l.Calls, l.ReservedCents, l.Charged, l.Held, l.Available, l.Status)
		})
	}
}

func TestDelayedMockTimeoutIsNotRetried(t *testing.T) {
	ctx := t.Context()
	db := store.NewMemory()
	in, m := setupMock(t, db, map[string]string{
		"VLM_TIMEOUT": "50ms", "MOCK_RESPONSE_DELAY": "500ms", "MOCK_BUDGET_CENTS": "6",
	})
	worker, err := New(ctx, db, nil, m)
	if err != nil {
		t.Fatal(err)
	}
	if err := worker.Step(ctx); err != nil {
		t.Fatal(err)
	}
	j, err := db.Get(ctx, in.Job.ID)
	if err != nil || j.Status != receipt.Waiting || j.State.Result != nil ||
		j.State.VLM == nil || j.State.VLM.Error != "vlm_timeout" ||
		j.State.Assessment == nil || j.State.Assessment.Candidate != nil {
		t.Fatalf("unexpected timeout state: %v, %s", err, j.Status)
	}
	l := j.State.Billing
	if l == nil || l.Status != billing.Unknown || l.CallID == "" || l.Calls != 1 ||
		l.Held != 6 || l.Charged != 0 || l.Available != 0 || l.Usage != nil {
		t.Fatal("timeout must hold the entire reservation")
	}
	if err := j.Apply(receipt.Review{Version: j.Version, Action: "confirm", Reason: "test"}); !errors.Is(err, receipt.ErrReview) {
		t.Fatal("cannot confirm a missing candidate")
	}
	// Same idempotency key after deadline, then a fresh worker on the same store.
	again, err := db.Create(ctx, in)
	if err != nil || again.Version != j.Version || again.State.Billing.CallID != l.CallID {
		t.Fatal("duplicate submission changed the call")
	}
	restarted, err := New(ctx, db, nil, m)
	if err != nil {
		t.Fatal(err)
	}
	if !errors.Is(restarted.Step(ctx), store.ErrNotFound) || m.attempts.Load() != 1 {
		t.Fatal("timed out exchange was dispatched again")
	}
}

// Exercise the same competition after a single claim, bypassing the scheduler's
// own exclusion. Only the winner of the reservation CAS can call the mock.
func raceHold(t *testing.T, db store.Store) (string, *countedMock) {
	t.Helper()
	ctx := t.Context()
	in, m := setupMock(t, db, map[string]string{"MOCK_BUDGET_CENTS": "6"})
	m.dropReply = true
	j, err := db.Claim(ctx)
	if err != nil || j.ID != in.Job.ID {
		t.Fatal(err, j)
	}
	start := make(chan struct{})
	results := make(chan error, 2)
	for range 2 {
		go func() { <-start; results <- runMetered(ctx, db, &run{job: j, image: in.Image}, m) }()
	}
	close(start)
	ok := 0
	for range 2 {
		err := <-results
		if err == nil {
			ok++
		} else if !errors.Is(err, receipt.ErrConflict) {
			t.Fatal(err)
		}
	}
	x, err := db.Get(ctx, j.ID)
	l := x.State.Billing
	if err != nil || ok != 1 || m.attempts.Load() != 1 || l.Status != billing.Unknown || l.Calls != 1 || l.Held != 6 || l.Available != 0 || l.Charged != 0 || l.Usage != nil {
		t.Fatal(l, ok, m.attempts.Load(), err)
	}
	x.Decide()
	if x.Status != receipt.Waiting {
		t.Fatal(x)
	}
	if err = db.Save(ctx, &x); err != nil {
		t.Fatal(err)
	}
	return j.ID, m
}

func raceResolve(t *testing.T, db store.Store, id string, m *countedMock) {
	t.Helper()
	ctx := t.Context()
	before, err := db.Get(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	hold := before.State.Billing
	if hold.Status != billing.Unknown || hold.Available != 0 || hold.Held != 6 || hold.Calls != 1 {
		t.Fatal(hold)
	}
	n := 50
	req := billing.Resolution{CallID: hold.CallID, Outcome: "charged", Tokens: &n}
	done := make(chan error, 8)
	for range 8 {
		go func() { _, err := store.Reconcile(ctx, db, id, req); done <- err }()
	}
	for range 8 {
		if err := <-done; err != nil {
			t.Fatal(err)
		}
	}
	j, err := db.Get(ctx, id)
	l := j.State.Billing
	if err != nil || j.Status != receipt.Waiting || j.Version != before.Version+1 || l.Status != billing.Reconciled || l.Charged != 4 || l.Available != 2 || l.Held != 0 || l.Calls != 1 || l.ReconciledAt == nil || m.attempts.Load() != 1 {
		t.Fatal(j, l, err)
	}
	if _, err = store.Reconcile(ctx, db, id, billing.Resolution{CallID: hold.CallID, Outcome: "no_charge"}); !errors.Is(err, receipt.ErrConflict) {
		t.Fatal(err)
	}
	t.Logf("2 contenders, mock calls=%d, held before=%d, 8 confirmations, version delta=%d, charged=%d, remaining=%d", m.attempts.Load(), hold.Held, j.Version-before.Version, l.Charged, l.Available)
}

func TestMockCompetition(t *testing.T) {
	db := store.NewMemory()
	id, m := raceHold(t, db)
	raceResolve(t, db, id, m)
}

type lostSave struct{ store.Store }

func (db lostSave) Save(ctx context.Context, j *receipt.Job) error {
	if j.State.VLM != nil {
		return errors.New("injected write failure after response")
	}
	return db.Store.Save(ctx, j)
}

func TestPostgresMockRecovery(t *testing.T) {
	dsn := os.Getenv("TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("requires isolated TEST_DATABASE_URL")
	}
	ctx := t.Context()
	open := func() *store.Postgres {
		db, err := store.Open(ctx, dsn)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(db.Close)
		return db
	}
	db := open()
	id, m := raceHold(t, db)
	db.Close()
	db = open()
	raceResolve(t, db, id, m)

	in, m := setupMock(t, db, nil)
	w, err := New(ctx, lostSave{db}, extract.FixtureVLM{}, m)
	if err != nil {
		t.Fatal(err)
	}
	if w.Step(ctx) == nil || m.attempts.Load() != 1 {
		t.Fatal("expected injected write failure")
	}
	first, err := db.Get(ctx, in.Job.ID)
	if err != nil || first.State.Billing.Status != billing.Reserved || first.State.VLM != nil {
		t.Fatal(first, err)
	}
	db.Close()
	// Advance only this test job's lease and make the image unavailable.
	conn, err := pgx.Connect(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close(ctx)
	for _, sql := range []string{"UPDATE jobs SET lease_until=now() WHERE id=$1", "UPDATE job_images SET expires_at=now() WHERE job_id=$1"} {
		if _, err = conn.Exec(ctx, sql, in.Job.ID); err != nil {
			t.Fatal(err)
		}
	}
	db = open()
	w, err = New(ctx, db, extract.FixtureVLM{}, m)
	if err != nil {
		t.Fatal(err)
	}
	if err = w.Step(ctx); err != nil {
		t.Fatal(err)
	}
	j, err := db.Get(ctx, in.Job.ID)
	if err != nil || m.attempts.Load() != 1 || j.Status != receipt.Waiting || j.State.Billing.Status != billing.Unknown || j.State.Billing.Held != first.State.Billing.Held || j.State.Billing.CallID != first.State.Billing.CallID || j.State.VLM.Error != "mock_interrupted" {
		t.Fatal(j, err)
	}
	if err = j.Apply(receipt.Review{Version: j.Version, Action: "reject", Reason: "test"}); err != nil {
		t.Fatal(err)
	}
	if err = db.Save(ctx, &j); err != nil {
		t.Fatal(err)
	}
	resolved, err := store.Reconcile(ctx, db, j.ID, billing.Resolution{CallID: j.State.Billing.CallID, Outcome: "no_charge"})
	if err != nil || resolved.Status != receipt.Rejected || resolved.State.Billing.Available != 100 || resolved.State.Billing.Calls != 1 {
		t.Fatal(resolved, err)
	}
	t.Log("write failure, reopened database, expired lease and image, one mock call, unknown cost frozen, confirmation preserved review")
}
