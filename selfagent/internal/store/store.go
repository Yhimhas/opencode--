// Package store owns job versions, execution leases and image retention.
package store

import (
	"context"
	"errors"
	"time"

	"selfagent/internal/billing"
	"selfagent/internal/receipt"
)

var ErrNotFound = errors.New("not found")

const Lease = 30 * time.Second

type Input struct {
	Job     receipt.Job
	Key     string
	Digest  string
	Image   []byte
	Expires time.Time
}

type Store interface {
	Create(context.Context, Input) (receipt.Job, error)
	Get(context.Context, string) (receipt.Job, error)
	Image(context.Context, string) ([]byte, error)
	Claim(context.Context) (receipt.Job, error)
	Save(context.Context, *receipt.Job) error
	save(context.Context, *receipt.Job, string) error
	PurgeImages(context.Context) error
}

// Reconcile updates only accounting, including on a reviewed job. Duplicate
// confirmations are read-only. A simultaneous review/confirmation uses the same CAS.
func Reconcile(ctx context.Context, db Store, id string, r billing.Resolution) (receipt.Job, error) {
	for range 2 {
		j, err := db.Get(ctx, id)
		if err != nil {
			return receipt.Job{}, err
		}
		if j.State.Billing == nil || j.Status == receipt.Processing || j.Status == receipt.Pending {
			return receipt.Job{}, receipt.ErrConflict
		}
		l, changed, err := j.State.Billing.Resolve(r, time.Now().UTC())
		if errors.Is(err, billing.ErrConflict) {
			return receipt.Job{}, receipt.ErrConflict
		}
		if err != nil || !changed {
			return j, err
		}
		j.State.Billing = l
		err = db.save(ctx, &j, j.Status)
		if !errors.Is(err, receipt.ErrConflict) {
			return j, err
		}
	}
	return receipt.Job{}, receipt.ErrConflict
}

func previousStatus(j *receipt.Job) string {
	if j.State.Review != nil {
		return receipt.Waiting
	}
	return receipt.Processing
}
