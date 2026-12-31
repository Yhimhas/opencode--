// Package workflow runs the fixed D pipeline. Only local, replay-safe readers are wired.
package workflow

import (
	"context"
	"errors"
	"log"
	"time"

	"github.com/cloudwego/eino/compose"
	"selfagent/internal/billing"
	"selfagent/internal/extract"
	"selfagent/internal/receipt"
	"selfagent/internal/store"
)

type run struct {
	job   receipt.Job
	image []byte
}

type Worker struct {
	db    store.Store
	graph compose.Runnable[*run, *run]
}

func New(ctx context.Context, db store.Store, ocr, vlm extract.Reader) (*Worker, error) {
	g := compose.NewGraph[*run, *run]()
	steps := []struct {
		name  string
		apply func(context.Context, *run) error
	}{
		{"ocr", func(ctx context.Context, r *run) error {
			if r.job.State.OCR != nil {
				return nil
			}
			out := ocr.Read(ctx, r.image)
			r.job.State.OCR = &out
			return db.Save(ctx, &r.job)
		}},
		{"vlm", func(ctx context.Context, r *run) error {
			if r.job.State.VLM != nil {
				return nil
			}
			metered, ok := vlm.(extract.Metered)
			if ok || r.job.State.Billing != nil {
				return runMetered(ctx, db, r, metered)
			}
			out := vlm.Read(ctx, r.image)
			r.job.State.VLM = &out
			return db.Save(ctx, &r.job)
		}},
		{"verify", func(ctx context.Context, r *run) error { r.job.DecideWithImage(r.image); return db.Save(ctx, &r.job) }},
	}
	prev := compose.START
	for _, step := range steps {
		node := compose.InvokableLambda(func(ctx context.Context, r *run) (*run, error) {
			return r, step.apply(ctx, r)
		})
		if err := g.AddLambdaNode(step.name, node); err != nil {
			return nil, err
		}
		if err := g.AddEdge(prev, step.name); err != nil {
			return nil, err
		}
		prev = step.name
	}
	if err := g.AddEdge(prev, compose.END); err != nil {
		return nil, err
	}
	graph, err := g.Compile(ctx)
	if err != nil {
		return nil, err
	}
	return &Worker{db: db, graph: graph}, nil
}

// Step resumes at the first extraction missing from the committed snapshot.
func (w *Worker) Step(ctx context.Context) error {
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	j, err := w.db.Claim(ctx)
	if err != nil {
		return err
	}
	r := &run{job: j}
	// A committed reservation is a dispatch barrier, even after a mode switch
	// or image expiry. A different worker must never repeat the exchange.
	if l := j.State.Billing; l != nil && l.Status == billing.Reserved {
		if err := finishMock(ctx, w.db, &r.job, mockFailure("mock_interrupted"), nil); err != nil {
			return err
		}
		r.job.Decide()
		return w.db.Save(ctx, &r.job)
	}
	// Even after both readers committed, the final pixel check needs the original.
	// A resumed worker must never reissue either completed extraction.
	r.image, err = w.db.Image(ctx, j.ID)
	if errors.Is(err, store.ErrNotFound) {
		r.job.State.ImageExpired = true
		r.job.Decide()
		return w.db.Save(ctx, &r.job)
	}
	if err != nil {
		return err
	}
	_, err = w.graph.Invoke(ctx, r)
	return err
}

func (w *Worker) Run(ctx context.Context) {
	poll := time.NewTicker(300 * time.Millisecond)
	defer poll.Stop()
	cleanup := time.NewTicker(time.Minute)
	defer cleanup.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-poll.C:
			if err := w.Step(ctx); err != nil && !errors.Is(err, store.ErrNotFound) && ctx.Err() == nil {
				log.Print("worker step failed, lease recovery pending")
			}
		case <-cleanup.C:
			if err := w.db.PurgeImages(ctx); err != nil {
				log.Print("image cleanup failed")
			}
		}
	}
}
