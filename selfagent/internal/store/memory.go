package store

import (
	"context"
	"sync"
	"time"

	"selfagent/internal/receipt"
)

// Memory is for local runs and tests. Snapshots are immutable after Save.
type Memory struct {
	mu   sync.Mutex
	jobs map[string]*record
	keys map[string]string
}

type record struct {
	Input
	lease time.Time
}

func NewMemory() *Memory {
	return &Memory{jobs: map[string]*record{}, keys: map[string]string{}}
}

func (m *Memory) Create(_ context.Context, in Input) (receipt.Job, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if id, ok := m.keys[in.Key]; ok {
		existing := m.jobs[id]
		if existing.Digest != in.Digest {
			return receipt.Job{}, receipt.ErrConflict
		}
		return existing.Job, nil
	}
	m.keys[in.Key] = in.Job.ID
	m.jobs[in.Job.ID] = &record{Input: in}
	return in.Job, nil
}

func (m *Memory) Get(_ context.Context, id string) (receipt.Job, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if r := m.jobs[id]; r != nil {
		return r.Job, nil
	}
	return receipt.Job{}, ErrNotFound
}

func (m *Memory) Image(_ context.Context, id string) ([]byte, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if r := m.jobs[id]; r != nil && time.Now().Before(r.Expires) {
		return r.Image, nil
	}
	return nil, ErrNotFound
}

func (m *Memory) Claim(_ context.Context) (receipt.Job, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	now := time.Now()
	for _, r := range m.jobs {
		if r.Job.State.Rules != receipt.RulesVersion {
			continue
		}
		if r.Job.Status == receipt.Pending || (r.Job.Status == receipt.Processing && !now.Before(r.lease)) {
			r.lease = now.Add(Lease)
			r.Job.Status = receipt.Processing
			r.Job.Version++
			return r.Job, nil
		}
	}
	return receipt.Job{}, ErrNotFound
}

func (m *Memory) Save(ctx context.Context, j *receipt.Job) error {
	return m.save(ctx, j, previousStatus(j))
}

func (m *Memory) save(ctx context.Context, j *receipt.Job, from string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return err
	}
	r := m.jobs[j.ID]
	if r == nil || r.Job.Version != j.Version || r.Job.Status != from || (r.Job.Status == receipt.Processing && !time.Now().Before(r.lease)) {
		return receipt.ErrConflict
	}
	j.Version++
	r.Job = *j
	return nil
}

func (m *Memory) PurgeImages(_ context.Context) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, r := range m.jobs {
		if !time.Now().Before(r.Expires) {
			r.Image = nil
		}
	}
	return nil
}
