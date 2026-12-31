package receipt

import (
	"slices"
	"testing"
)

func valid() Extraction {
	return Extraction{Version: "test", Scope: "single_cny_sale", Fields: map[string]Evidence{
		"date":   {Raw: "2024-02-29", Label: "交易日期", Page: 1, Box: [4]int{1, 1, 50, 20}},
		"number": {Raw: "000123", Label: "小票号", Page: 1, Box: [4]int{1, 25, 50, 20}},
		"paid":   {Raw: "￥138.00", Label: "实付", Page: 1, Box: [4]int{1, 50, 50, 20}},
	}}
}

func TestVerify(t *testing.T) {
	a := Verify(valid(), valid(), 100, 100)
	if len(a.Reasons) > 0 || a.Candidate == nil || a.Candidate.PaidCents != 13800 || a.Candidate.Number != "000123" {
		t.Fatal(a)
	}
	for _, tc := range []struct {
		key, reason string
		change      func(*Evidence)
	}{
		{"date", "missing_or_invalid", func(e *Evidence) { e.Raw = "2025-02-29" }},
		{"number", "missing_or_invalid", func(e *Evidence) { e.Raw = "" }},
		{"paid", "missing_or_invalid", func(e *Evidence) { e.Raw = "0.001" }},
		{"paid", "disagreement", func(e *Evidence) { e.Raw = "183.00" }},
		{"paid", "wrong_label", func(e *Evidence) { e.Label = "小计" }},
		{"paid", "invalid_location", func(e *Evidence) { e.Box[2] = 200 }},
		{"paid", "different_rows", func(e *Evidence) { e.Box[1] = 10 }},
	} {
		t.Run(tc.key+"."+tc.reason, func(t *testing.T) {
			left, right := valid(), valid()
			evidence := right.Fields[tc.key]
			tc.change(&evidence)
			right.Fields[tc.key] = evidence
			if tc.reason == "wrong_label" {
				left.Fields[tc.key] = evidence
			}
			a := Verify(left, right, 100, 100)
			if !slices.Contains(a.Reasons, tc.key+"."+tc.reason) {
				t.Fatal(a)
			}
		})
	}
}

func TestUnsupportedReceipt(t *testing.T) {
	o, v := valid(), valid()
	o.Scope = "refund"
	j := Job{State: State{OCR: &o, VLM: &v, Width: 100, Height: 100}}
	j.Decide()
	if j.Status != Waiting || j.State.Result != nil {
		t.Fatal(j)
	}
}

func TestReview(t *testing.T) {
	for _, action := range []string{"confirm", "reject", "correct"} {
		j := Job{Status: Waiting, Version: 5, State: State{Assessment: &Assessment{Candidate: &Values{Date: "2026-11-01", Number: "00023", PaidCents: 999}}}}
		r := Review{Version: 5, Action: action, Reason: "核对原图"}
		if action == "correct" {
			r.Values = &Values{Date: "2026-11-01", Number: "00023", PaidCents: 888}
		}
		if err := j.Apply(r); err != nil {
			t.Fatal(err)
		}
		if action == "reject" && (j.Status != Rejected || j.State.Result != nil) {
			t.Fatal(j)
		}
		if action == "confirm" && j.State.Result.PaidCents != 999 {
			t.Fatal(j)
		}
		if action == "correct" && (j.State.Result.PaidCents != 888 || j.State.Assessment.Candidate.PaidCents != 999) {
			t.Fatal(j)
		}
		if j.Apply(r) != ErrConflict {
			t.Fatal("duplicate accepted")
		}
	}
}
