package main

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"selfagent/internal/extract"
	"selfagent/internal/provider"
	"selfagent/internal/store"
	"selfagent/internal/workflow"
)

// Keep fault injection out of the API, ordinary comparison and private cases.
// B is scripted independently of OCR, including the intentionally shared errors.
const normalDigest = "c843c9661f8e379fba8cad0e85b3cd15305e0fc12e104dc4b30fc0280e95396f"

func faultReply(id string, cfg *provider.Config) (string, error) {
	fields := map[string]map[string]any{
		"date":   {"raw": "2026-12-20", "label": "交易日期", "page": 1, "box": [4]int{300, 80, 150, 36}},
		"number": {"raw": "000123", "label": "小票号", "page": 1, "box": [4]int{300, 128, 100, 36}},
		"paid":   {"raw": "138.00", "label": "实付", "page": 1, "box": [4]int{300, 272, 100, 36}},
	}
	switch id {
	case "timeout":
		cfg.Timeout = 50 * time.Millisecond
		cfg.MockDelay = 500 * time.Millisecond
	case "invalid-json":
		return `{"scope":"single_cny_sale","fields":{"paid":{"raw":"DO_NOT_LOG"`, nil
	case "missing-date", "missing-number", "missing-paid":
		delete(fields, id[len("missing-"):])
	case "empty-paid":
		fields["paid"]["raw"] = " "
	case "missing-box":
		delete(fields["paid"], "box")
	case "shared-amount":
		fields["paid"]["raw"] = "188.00"
	case "shared-number", "stale-source":
		fields["number"]["raw"] = "000128"
	case "trailing-json":
		// Append a second document after an otherwise complete answer below.
	default:
		return "", errors.New("unknown fault case")
	}
	b, err := json.Marshal(map[string]any{"scope": "single_cny_sale", "fields": fields})
	if err != nil {
		return "", err
	}
	if id == "trailing-json" {
		return string(b) + `{"extra":"DO_NOT_LOG"}`, nil
	}
	return string(b), nil
}

func faultCases(ctx context.Context, cfg provider.Config, batch []ticket) ([]result, error) {
	rows := make([]result, 0, len(batch))
	seen := map[string]bool{}
	for _, t := range batch {
		if seen[t.ID] || t.Snapshot != nil || extract.Digest(t.Image) != normalDigest {
			return nil, errors.New("invalid synthetic fault input")
		}
		seen[t.ID] = true
		local := cfg
		reply, err := faultReply(t.ID, &local)
		if err != nil {
			return nil, err
		}
		reader, err := extract.NewMockReader(local, map[string]string{normalDigest: reply})
		if err != nil {
			return nil, err
		}
		db := store.NewMemory()
		w, err := workflow.New(ctx, db, nil, reader)
		if err != nil {
			return nil, err
		}
		row, err := capture(ctx, db, w, local.Plan, t)
		if err != nil {
			return nil, err
		}
		if !errors.Is(w.Step(ctx), store.ErrNotFound) {
			return nil, errors.New("fault case unexpectedly queued again")
		}
		rows = append(rows, *row)
	}
	return rows, nil
}
