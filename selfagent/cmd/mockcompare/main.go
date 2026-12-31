// Command mockcompare runs the offline A-D experiment. Truth stays in the scorer.
package main

import (
	"bytes"
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"flag"
	"image"
	_ "image/jpeg"
	_ "image/png"
	"log"
	"os"
	"time"

	"selfagent/internal/billing"
	"selfagent/internal/extract"
	"selfagent/internal/provider"
	"selfagent/internal/receipt"
	"selfagent/internal/store"
	"selfagent/internal/workflow"
)

//go:embed replies.json
var replies []byte

type ticket struct {
	ID       string             `json:"id"`
	A        receipt.Extraction `json:"a"`
	Image    []byte             `json:"image,omitempty"`
	Snapshot *snapshot          `json:"snapshot,omitempty"`
}

// Exclude volatile IDs, wall times and OCR text from the B cache.
type snapshot struct {
	Width    int                `json:"width"`
	Height   int                `json:"height"`
	B        receipt.Extraction `json:"b"`
	Calls    int                `json:"calls"`
	Status   string             `json:"status"`
	Reserved int                `json:"reserved_cents"`
	Charged  int                `json:"charged_cents"`
	Held     int                `json:"held_cents"`
	Usage    *billing.Usage     `json:"usage,omitempty"`
}

type result struct {
	ID       string                  `json:"id"`
	Snapshot *snapshot               `json:"snapshot"`
	Number   *receipt.NumberEvidence `json:"number_evidence,omitempty"`
	C        []string                `json:"c"`
	D        []string                `json:"d"`
}

func newWorker(ctx context.Context, db store.Store, cfg provider.Config) (*workflow.Worker, error) {
	var fixed map[string]json.RawMessage
	if err := json.Unmarshal(replies, &fixed); err != nil {
		return nil, err
	}
	wire := map[string]string{}
	for id, raw := range fixed {
		var compact bytes.Buffer
		if err := json.Compact(&compact, raw); err != nil {
			return nil, err
		}
		wire[id] = compact.String()
	}
	reader, err := extract.NewMockReader(cfg, wire)
	if err != nil {
		return nil, err
	}
	// A is already saved at job creation. No OCR service or persistent DB.
	return workflow.New(ctx, db, nil, reader)
}

func capture(ctx context.Context, db store.Store, worker *workflow.Worker, plan billing.Plan, t ticket) (*result, error) {
	size, _, err := image.DecodeConfig(bytes.NewReader(t.Image))
	if err != nil || size.Width <= 0 || size.Height <= 0 {
		return nil, errors.New("invalid comparison image")
	}
	now := time.Now().UTC()
	job := receipt.Job{ID: t.ID, Status: receipt.Pending, State: receipt.State{
		Rules: receipt.RulesVersion, Width: size.Width, Height: size.Height,
		OCR: &t.A, Billing: billing.New(plan, now),
	}}
	_, err = db.Create(ctx, store.Input{Job: job, Key: t.ID, Digest: extract.Digest(t.Image),
		Image: t.Image, Expires: now.Add(time.Minute)})
	if err != nil {
		return nil, err
	}
	if err = worker.Step(ctx); err != nil {
		return nil, err
	}
	j, err := db.Get(ctx, t.ID)
	if err != nil {
		return nil, err
	}
	l := j.State.Billing
	if j.State.VLM == nil || j.State.Assessment == nil || l == nil {
		return nil, errors.New("incomplete job")
	}
	released := len(j.State.Assessment.Reasons) == 0
	if (j.Status == receipt.Completed) != released || (j.State.Result != nil) != released ||
		(!released && j.Status != receipt.Waiting) {
		return nil, errors.New("decision and stored result disagree")
	}
	s := &snapshot{Width: size.Width, Height: size.Height, B: *j.State.VLM, Calls: l.Calls,
		Status: l.Status, Reserved: l.ReservedCents, Charged: l.Charged, Held: l.Held, Usage: l.Usage}
	return &result{ID: t.ID, Snapshot: s, Number: j.State.NumberEvidence, C: receipt.CandidateIssues(s.B), D: j.State.Assessment.Reasons}, nil
}

func compare(ctx context.Context, cfg provider.Config, batch []ticket, replay bool) ([]result, error) {
	seen := map[string]bool{}
	for _, t := range batch {
		if t.ID == "" || seen[t.ID] || (t.Snapshot != nil) != replay || len(t.Image) == 0 {
			return nil, errors.New("unexpected input or duplicate case")
		}
		seen[t.ID] = true
	}
	var db store.Store
	var worker *workflow.Worker
	if !replay {
		db = store.NewMemory()
		var err error
		worker, err = newWorker(ctx, db, cfg)
		if err != nil {
			return nil, err
		}
	}
	rows := make([]result, 0, len(batch))
	for _, t := range batch {
		var row *result
		if replay {
			s := t.Snapshot
			size, _, err := image.DecodeConfig(bytes.NewReader(t.Image))
			if err != nil || size.Width != s.Width || size.Height != s.Height {
				return nil, errors.New("incompatible image for cached extractions")
			}
			// Re-evaluate D against the original, without creating a reader or worker.
			j := receipt.Job{State: receipt.State{OCR: &t.A, VLM: &s.B, Width: s.Width, Height: s.Height}}
			j.DecideWithImage(t.Image)
			row = &result{ID: t.ID, Snapshot: s, Number: j.State.NumberEvidence, C: receipt.CandidateIssues(s.B), D: j.State.Assessment.Reasons}
		} else {
			var err error
			row, err = capture(ctx, db, worker, cfg.Plan, t)
			if err != nil {
				return nil, err
			}
		}
		if len(row.D) == 0 && len(row.C) > 0 {
			return nil, errors.New("D bypassed C")
		}
		rows = append(rows, *row)
	}
	return rows, nil
}

func main() {
	replay := flag.Bool("replay", false, "use cached B only")
	faults := flag.Bool("faults", false, "inject fixed failures on the synthetic normal.png only")
	flag.Parse()
	var batch []ticket
	dec := json.NewDecoder(os.Stdin)
	dec.DisallowUnknownFields()
	if dec.Decode(&batch) != nil || len(batch) == 0 || flag.NArg() != 0 || (*faults && *replay) {
		log.Fatal("invalid comparison batch")
	}
	// Deliberately ignore vendor credentials and deployment overrides.
	cfg, err := provider.Load(func(k string) string {
		if k == "VLM_MODE" {
			return provider.Mock
		}
		return ""
	})
	if err != nil {
		log.Fatal(err)
	}
	var rows []result
	var meta map[string]any
	if *faults {
		rows, err = faultCases(context.Background(), cfg, batch)
		meta = map[string]any{"mode": cfg.Mode, "faults": true}
	} else {
		rows, err = compare(context.Background(), cfg, batch, *replay)
		meta = map[string]any{"mode": cfg.Mode, "plan": cfg.Plan, "tariff": billing.Tariff, "timeout_ms": cfg.Timeout.Milliseconds(),
			"rules": receipt.RulesVersion, "number_verifier": receipt.NumberVersion,
			"prompt_sha256": extract.PromptDigest(), "fixtures_sha256": extract.Digest(replies), "temperature": 0}
	}
	if err != nil {
		log.Fatal(err)
	}
	if err = json.NewEncoder(os.Stdout).Encode(map[string]any{"config": meta, "rows": rows}); err != nil {
		log.Fatal(err)
	}
}
