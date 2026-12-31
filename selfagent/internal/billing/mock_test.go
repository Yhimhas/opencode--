package billing

import (
	"errors"
	"testing"
	"time"
)

func TestHoldAndUnknownUsage(t *testing.T) {
	now := time.Now()
	p := Plan{Model: "mock-receipt", Budget: 6, MaxCalls: 1, MaxTokens: 512, MaxAgeSeconds: 20}
	ready := New(p, now)
	estimate := Estimate(10, 65536, 512)
	if estimate.Cents() != 6 || Estimate(10, 65537, 512).Cents() != 7 {
		t.Fatal(estimate)
	}
	changed := p
	changed.Budget++
	denied, err := ready.Reserve("id", changed, estimate, now)
	if err != nil || denied.Status != Denied || denied.Reason != "mock_config_changed" {
		t.Fatal(denied, err)
	}
	held, err := ready.Reserve("id", p, estimate, now)
	if err != nil || held.Available != 0 || held.Held != 6 || ready.Available != 6 {
		t.Fatal(held, err)
	}
	if _, err := held.Reserve("other", p, estimate, now); !errors.Is(err, ErrConflict) {
		t.Fatal(err)
	}
	for _, u := range []*Usage{nil, {}, {Input: 3, Image: 1, Output: 513}, {Input: 3, Image: 1, Output: -1}, {Input: 3, Image: 2, Output: 1}} {
		x, err := held.Finish(u, "", now)
		if err != nil || x.Status != Unknown || x.Held != 6 || x.Available != 0 || x.Charged != 0 || x.Usage != nil {
			t.Fatal(x, err)
		}
		if _, err = x.Finish(u, "", now); !errors.Is(err, ErrConflict) {
			t.Fatal(err)
		}
		if _, _, err = x.Resolve(Resolution{CallID: "id", Outcome: "charged"}, now); !errors.Is(err, ErrInvalid) {
			t.Fatal(err)
		}
		zero := 0
		y, changed, err := x.Resolve(Resolution{CallID: "id", Outcome: "charged", Tokens: &zero}, now)
		if err != nil || !changed || y.Charged != 2 || y.Held != 0 || y.Available != 4 || x.Held != 6 {
			t.Fatal(y, err)
		}
	}
}
