// Package billing simulates a per-job VLM ledger. No real currency is spent.
package billing

import (
	"errors"
	"time"
)

const (
	Tariff     = "mock-cny-v1"
	Ready      = "ready"
	Denied     = "denied"
	Reserved   = "reserved"
	Unknown    = "unknown"
	Settled    = "settled"
	Reconciled = "reconciled"
)

type Plan struct {
	Model         string `json:"model"`
	Budget        int    `json:"budget_cents"`
	MaxCalls      int    `json:"max_calls"`
	MaxTokens     int    `json:"max_output_tokens"`
	MaxAgeSeconds int    `json:"max_age_seconds"`
}

type Usage struct {
	Input  int `json:"prompt_tokens"`
	Image  int `json:"image_units"`
	Output int `json:"completion_tokens"`
}

// The mock tokenizer uses one token per four UTF-8 bytes, rounded up.
// A 64 KiB image block is one unit. Only the mock uses these prices.
func Estimate(promptBytes, imageBytes, maxTokens int) Usage {
	return Usage{Input: (promptBytes + 3) / 4, Image: (imageBytes + 65535) / 65536, Output: maxTokens}
}

func (u Usage) Cents() int {
	return (u.Input+255)/256 + u.Image + 2*((u.Output+255)/256)
}

// Fixed D has one logical billable step. Its ledger is part of the versioned
// job snapshot, never a separate counter that could diverge from the result.
type Ledger struct {
	Plan
	Price         string     `json:"tariff"`
	Deadline      time.Time  `json:"deadline"`
	Status        string     `json:"status"`
	Reason        string     `json:"reason,omitempty"`
	CallID        string     `json:"call_id,omitempty"`
	Calls         int        `json:"calls"`
	Estimate      Usage      `json:"estimate"`
	ReservedCents int        `json:"reserved_cents"`
	Held          int        `json:"held_cents"`
	Charged       int        `json:"charged_cents"`
	Available     int        `json:"available_cents"`
	Usage         *Usage     `json:"usage,omitempty"`
	Started       *time.Time `json:"reserved_at,omitempty"`
	Finished      *time.Time `json:"finished_at,omitempty"`
	ReconciledAt  *time.Time `json:"reconciled_at,omitempty"`
	ResultDigest  string     `json:"result_sha256,omitempty"`
}

func New(p Plan, now time.Time) *Ledger {
	return &Ledger{Plan: p, Price: Tariff, Status: Ready, Available: p.Budget, Deadline: now.Add(time.Duration(p.MaxAgeSeconds) * time.Second)}
}

// Value receivers keep previously committed snapshots immutable in Memory.
// The caller must win a version + lease CAS before invoking the transport.
func (l Ledger) Reserve(id string, current Plan, estimate Usage, now time.Time) (*Ledger, error) {
	if l.Status != Ready || l.Calls != 0 || l.CallID != "" || id == "" {
		return nil, ErrConflict
	}
	l.Estimate = estimate
	switch {
	case l.Price != Tariff || current != l.Plan || current.Model == "" || estimate.Output != l.MaxTokens || estimate.Input <= 0 || estimate.Image <= 0 || estimate.Output < 1 || estimate.Output > 2048:
		l.Reason = "mock_config_changed"
	case !now.Before(l.Deadline):
		l.Reason = "mock_time_limit"
	case l.MaxCalls < 1:
		l.Reason = "mock_call_limit"
	case estimate.Cents() > l.Available:
		l.Reason = "mock_budget_exceeded"
	default:
		l.Status = Reserved
		l.Started = &now
		l.CallID = id
		l.Calls++
		l.ReservedCents = estimate.Cents()
		l.Held = l.ReservedCents
		l.Available -= l.Held
		return &l, nil
	}
	l.Status = Denied
	return &l, nil
}

func (l Ledger) valid(u Usage) bool {
	return u == (Usage{}) || (u.Input == l.Estimate.Input && u.Image == l.Estimate.Image && u.Output >= 0 && u.Output <= l.Estimate.Output)
}

func (l Ledger) charge(u Usage) *Ledger {
	l.Usage = &u
	l.Charged = u.Cents()
	l.Held = 0
	l.Available = l.Budget - l.Charged
	return &l
}

func (l Ledger) Finish(u *Usage, reason string, now time.Time) (*Ledger, error) {
	if l.Status != Reserved {
		return nil, ErrConflict
	}
	l.Finished = &now
	l.Reason = reason
	if u == nil || *u == (Usage{}) || !l.valid(*u) || l.Price != Tariff {
		l.Status = Unknown
		if l.Reason == "" {
			l.Reason = "mock_usage_unknown"
		}
		return &l, nil
	}
	l.Status = Settled
	return l.charge(*u), nil
}

var ErrConflict = errors.New("conflicting mock settlement")
var ErrInvalid = errors.New("invalid mock settlement")

type Resolution struct {
	CallID  string `json:"call_id"`
	Outcome string `json:"outcome"`
	Tokens  *int   `json:"completion_tokens,omitempty"`
}

// Resolve accepts only the mock operator's confirmed usage. An explicit
// no_charge is different from a charged request with zero output tokens.
func (l Ledger) Resolve(r Resolution, now time.Time) (*Ledger, bool, error) {
	if l.CallID == "" || r.CallID != l.CallID || l.Price != Tariff {
		return nil, false, ErrConflict
	}
	var u Usage
	switch {
	case r.Outcome == "no_charge" && r.Tokens == nil:
	case r.Outcome == "charged" && r.Tokens != nil:
		u = l.Estimate
		u.Output = *r.Tokens
		if !l.valid(u) {
			return nil, false, ErrInvalid
		}
	default:
		return nil, false, ErrInvalid
	}
	if l.Status == Reconciled && l.Usage != nil && *l.Usage == u {
		return &l, false, nil
	}
	if l.Status != Unknown {
		return nil, false, ErrConflict
	}
	l.Status = Reconciled
	l.ReconciledAt = &now
	return l.charge(u), true, nil
}
