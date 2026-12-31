package receipt

import (
	"regexp"
	"slices"
	"strconv"
	"strings"
)

var labels = map[string][]string{
	"date":     {"交易日期", "交易时间", "销售时间", "日期", "时间"},
	"number":   {"小票号", "流水号", "单号"},
	"paid":     {"实付", "实付金额", "实付款"},
	"received": {"实收", "实收金额", "实收人民币"},
	"due":      {"应收", "应收金额", "应付", "应付款", "应付金额"},
	"total":    {"总金额", "合计"},
	"change":   {"找零", "找零金额", "回找"},
	"subtotal": {"小计"},
	"discount": {"优惠", "优惠金额"},
}

var amountKeys = []string{"received", "due", "total", "change", "subtotal", "discount"}
var shortSaleDate = regexp.MustCompile("^[0-9]{2}-[0-9]{1,2}-[0-9]{1,2}$")
var posConfusion = regexp.MustCompile("^P0S[0-9]{18}$")
var fullReceived = regexp.MustCompile("^[¥￥]?[ ]*[0-9]{1,12}[.][0-9]{2}$")

func validLabel(key, label string) bool {
	return slices.Contains(labels[key], label) || key == "paid" && slices.Contains(labels["received"], label)
}

func fieldValue(key string, e Evidence) string {
	raw := strings.TrimSpace(e.Raw)
	if key == "date" && e.Label == "销售时间" && shortSaleDate.MatchString(raw) {
		raw = "20" + raw
	}
	return normalize(key, raw)
}

// Compare only to explain a conflict. Never replace any character of a ticket ID.
func looksLikeOZero(a, b string) bool {
	return a != b && strings.ReplaceAll(a, "O", "0") == strings.ReplaceAll(b, "O", "0")
}

// CandidateIssues is group C. It has no OCR input or position checks.
func CandidateIssues(x Extraction) []string {
	issues := []string{}
	if x.Error != "" || x.Version == "" {
		return []string{"extraction_incomplete"}
	}
	if x.Scope != "single_cny_sale" {
		issues = append(issues, "unsupported_or_unreadable")
	}
	issues = append(issues, RuleIssues(x)...)
	for _, key := range []string{"date", "number", "paid"} {
		e := x.Fields[key]
		if fieldValue(key, e) == "" {
			issues = append(issues, key+".missing_or_invalid")
		}
		if !validLabel(key, e.Label) {
			issues = append(issues, key+".wrong_label")
		}
	}
	return issues
}

// RuleIssues checks one extraction in isolation. No cross-reader completion or inferred payment.
func RuleIssues(x Extraction) []string {
	issues := slices.Clone(x.Issues)
	number := x.Fields["number"]
	if number.Label == "小票号" && posConfusion.MatchString(strings.TrimSpace(number.Raw)) {
		issues = append(issues, "number.ambiguous_o0")
	}
	if e, ok := x.Fields["date"]; ok && e.Label == "" {
		issues = append(issues, "date.unlabelled")
	}

	amounts := make(map[string]int64)
	for _, key := range amountKeys {
		e, ok := x.Fields[key]
		if !ok {
			continue
		}
		cents, err := strconv.ParseInt(normalize("amount", e.Raw), 10, 64)
		if err != nil || !validLabel(key, e.Label) {
			issues = append(issues, key+".invalid_amount_or_label")
			continue
		}
		amounts[key] = cents
	}
	payment := x.Fields["paid"]
	paid, err := strconv.ParseInt(normalize("paid", payment.Raw), 10, 64)
	if err != nil {
		return issues
	}
	change, hasChange := amounts["change"]
	received, hasReceived := amounts["received"]
	due, hasDue := amounts["due"]
	total, hasTotal := amounts["total"]
	discount, hasDiscount := amounts["discount"]
	subtotal, hasSubtotal := amounts["subtotal"]

	if validLabel("received", payment.Label) {
		if !hasChange || change != 0 || !fullReceived.MatchString(strings.TrimSpace(payment.Raw)) {
			issues = append(issues, "paid.unproven_received")
		}
		if !hasDue && !hasTotal {
			issues = append(issues, "paid.missing_total")
		}
	}
	if hasReceived && hasChange && received-change != paid {
		issues = append(issues, "paid.change_mismatch")
	}
	if hasDue && due != paid {
		issues = append(issues, "paid.due_mismatch")
	}
	// An unqualified total may precede a discount. Never subtract the discount twice.
	if hasTotal && !hasDiscount && total != paid {
		issues = append(issues, "paid.total_mismatch")
	}
	if hasSubtotal && hasDiscount && subtotal-discount != paid {
		issues = append(issues, "paid.discount_mismatch")
	}
	return issues
}
