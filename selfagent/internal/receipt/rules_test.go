package receipt

import (
	"slices"
	"testing"
)

func setField(x Extraction, key, label, raw string) {
	e := x.Fields[key]
	e.Raw, e.Label = raw, label
	x.Fields[key] = e
}

func TestCandidateIssuesWithoutOCR(t *testing.T) {
	x := valid()
	e := x.Fields["paid"]
	e.Box = [4]int{}
	x.Fields["paid"] = e
	if len(CandidateIssues(x)) != 0 || !slices.Contains(Verify(valid(), x, 100, 100).Reasons, "paid.invalid_location") {
		t.Fatal("location checks belong to D")
	}
	setField(x, "date", "交易日期", "2025-02-29")
	setField(x, "paid", "小计", "138.00")
	setField(x, "due", "应付", "138.01")
	delete(x.Fields, "number")
	for _, reason := range []string{"date.missing_or_invalid", "number.missing_or_invalid", "paid.wrong_label", "paid.due_mismatch"} {
		if !slices.Contains(CandidateIssues(x), reason) {
			t.Error(reason)
		}
	}
}

func TestDateAliases(t *testing.T) {
	for _, tt := range []struct{ label, raw, want string }{
		{"交易时间", "2024.2.29", "2024-02-29"},
		{"日期", "2024/2/29", "2024-02-29"},
		{"销售时间", "24-02-29", "2024-02-29"},
		{"日期", "24-02-29", ""},
		{"交易时间", "2023.2.29", ""},
		{"日期", "2024/02-29", ""},
	} {
		if got := fieldValue("date", Evidence{Raw: tt.raw, Label: tt.label}); got != tt.want {
			t.Errorf("%v got %s", tt, got)
		}
	}
	a := valid()
	setField(a, "date", "", "2024.2.29")
	if !slices.Contains(Verify(a, valid(), 100, 100).Reasons, "date.unlabelled") {
		t.Fatal("unlabelled date")
	}
}

func TestPreserveOZero(t *testing.T) {
	a, b := valid(), valid()
	setField(a, "number", "小票号", "P0S001234567890123456")
	setField(b, "number", "小票号", "POS001234567890123456")
	result := Verify(a, b, 100, 100)
	if !slices.Contains(result.Reasons, "number.o0_conflict") || result.Checks[1].OCR != a.Fields["number"].Raw ||
		!slices.Contains(Verify(a, a, 100, 100).Reasons, "number.ambiguous_o0") {
		t.Fatal(result)
	}
	setField(a, "number", "单号", "00O0-A")
	if r := Verify(a, a, 100, 100); len(r.Reasons) > 0 || r.Candidate.Number != "00O0-A" {
		t.Fatal(r)
	}
}

func TestAmountRelations(t *testing.T) {
	a := valid()
	setField(a, "received", "实收", "150.00")
	setField(a, "change", "回找", "12")
	setField(a, "due", "应付款", "138.0")
	setField(a, "subtotal", "小计", "188")
	setField(a, "discount", "优惠", "50.00")
	if r := Verify(a, valid(), 100, 100); len(r.Reasons) > 0 {
		t.Fatal(r)
	}
	for _, tt := range []struct{ key, label, raw, reason string }{
		{"change", "回找", "11.99", "paid.change_mismatch"},
		{"due", "应付款", "138.01", "paid.due_mismatch"},
		{"discount", "优惠", "49.99", "paid.discount_mismatch"},
		{"change", "回找", "-12", "change.invalid_amount_or_label"},
		{"due", "小计", "138.00", "due.invalid_amount_or_label"},
	} {
		old := a.Fields[tt.key]
		setField(a, tt.key, tt.label, tt.raw)
		if r := Verify(a, valid(), 100, 100); !slices.Contains(r.Reasons, tt.reason) {
			t.Error(tt, r)
		}
		a.Fields[tt.key] = old
	}
	delete(a.Fields, "paid")
	if r := Verify(a, a, 100, 100); r.Candidate != nil || len(r.Reasons) == 0 {
		t.Fatal("inferred missing payment")
	}
}

func TestReceivedOnlyWithZeroChange(t *testing.T) {
	a := valid()
	setField(a, "paid", "实收人民币", "138.00")
	setField(a, "total", "总金额", "138.00")
	for _, raw := range []string{"", "0", "0.00", "0.01", "0.001"} {
		if raw != "" {
			setField(a, "change", "找零金额", raw)
		}
		r := Verify(a, valid(), 100, 100)
		if (len(r.Reasons) == 0) != (raw == "0" || raw == "0.00") {
			t.Error(raw, r)
		}
	}
	setField(a, "change", "找零", "0")
	setField(a, "total", "合计", "138.01")
	if !slices.Contains(RuleIssues(a), "paid.total_mismatch") {
		t.Fatal("mismatch")
	}
	delete(a.Fields, "total")
	if !slices.Contains(RuleIssues(a), "paid.missing_total") {
		t.Fatal("missing total")
	}
}
