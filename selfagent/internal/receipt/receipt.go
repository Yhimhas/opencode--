// Package receipt contains decisions shared by online processing and offline replay.
package receipt

import (
	"errors"
	"regexp"
	"strconv"
	"strings"
	"time"

	"selfagent/internal/billing"
)

const (
	Pending          = "pending"
	Processing       = "processing"
	Waiting          = "waiting_review"
	Completed        = "completed"
	Rejected         = "rejected"
	PairRulesVersion = "fixed-d-v2" // Frozen single-reader diagnostics and prior pair checks.
	RulesVersion     = "fixed-d-v3"
)

type Evidence struct {
	Raw            string   `json:"raw"`
	Label          string   `json:"label"`
	Page           int      `json:"page"`
	Box            [4]int   `json:"box"`                     // x, y, width, height in original pixels
	DetectionBox   *[4]int  `json:"detection_box,omitempty"` // value region before margin trimming
	Confidence     *float64 `json:"confidence"`
	LineIndex      *int     `json:"line_index,omitempty"` // zero is a valid index
	LabelLineIndex *int     `json:"label_line_index,omitempty"`
}

// OCRLine keeps the original detection even when it maps to no receipt field.
type OCRLine struct {
	Text       string    `json:"text"`
	Box        [4]int    `json:"box"`
	Quad       [4][2]int `json:"quad"`
	Confidence *float64  `json:"confidence"`
}

type Extraction struct {
	Version string              `json:"version"`
	Scope   string              `json:"scope"`
	Fields  map[string]Evidence `json:"fields"`
	Lines   []OCRLine           `json:"lines,omitempty"`
	Issues  []string            `json:"issues,omitempty"`
	Error   string              `json:"error,omitempty"`
}

type Values struct {
	Date      string `json:"date"`
	Number    string `json:"number"`
	PaidCents int64  `json:"paid_cents"`
}

type Check struct {
	Field   string   `json:"field"`
	OCR     string   `json:"ocr_normalized"`
	VLM     string   `json:"vlm_normalized"`
	Reasons []string `json:"reasons"`
}

type Assessment struct {
	Checks    []Check  `json:"checks"`
	Reasons   []string `json:"reasons"`
	Candidate *Values  `json:"candidate,omitempty"`
}

type State struct {
	Rules          string          `json:"rules"`
	Width          int             `json:"width"`
	Height         int             `json:"height"`
	OCR            *Extraction     `json:"ocr,omitempty"`
	VLM            *Extraction     `json:"vlm,omitempty"`
	NumberEvidence *NumberEvidence `json:"number_evidence,omitempty"`
	ImageExpired   bool            `json:"image_expired_at_check,omitempty"`
	Billing        *billing.Ledger `json:"mock_billing,omitempty"`
	Assessment     *Assessment     `json:"assessment,omitempty"`
	Review         *Review         `json:"review,omitempty"`
	Result         *Values         `json:"result,omitempty"`
}

type Job struct {
	ID      string `json:"id"`
	Version int64  `json:"version"`
	Status  string `json:"status"`
	State   State  `json:"state"`
}

type Review struct {
	Version int64   `json:"version"`
	Action  string  `json:"action"`
	Reason  string  `json:"reason"`
	Values  *Values `json:"values,omitempty"`
}

var (
	ErrConflict   = errors.New("stale version or conflicting input")
	ErrReview     = errors.New("invalid review")
	numberPattern = regexp.MustCompile("^[0-9A-Za-z-]{1,64}$")
	moneyPattern  = regexp.MustCompile("^[0-9]{1,12}([.][0-9]{1,2})?$")
)

func normalize(field, raw string) string {
	raw = strings.TrimSpace(raw)
	switch field {
	case "date":
		for _, layout := range []string{"2006-1-2", "2006/1/2", "2006.1.2"} {
			if date, err := time.Parse(layout, raw); err == nil && date.Year() > 0 {
				return date.Format(time.DateOnly)
			}
		}
	case "number":
		if numberPattern.MatchString(raw) && strings.Trim(raw, "-") != "" {
			return raw
		}
	case "paid", "amount":
		if strings.HasPrefix(raw, "￥") || strings.HasPrefix(raw, "¥") {
			raw = strings.TrimSpace(string([]rune(raw)[1:]))
		}
		if moneyPattern.MatchString(raw) {
			whole, fraction, _ := strings.Cut(raw, ".")
			cents, _ := strconv.ParseInt(whole+(fraction + "00")[:2], 10, 64)
			if cents > 0 || field == "amount" {
				return strconv.FormatInt(cents, 10)
			}
		}
	}
	return ""
}

func validBox(box [4]int, w, h int) bool {
	x, y, dx, dy := box[0], box[1], box[2], box[3]
	return x >= 0 && y >= 0 && dx > 0 && dy > 0 && x <= w-dx && y <= h-dy
}

func sameRow(a, b [4]int) bool {
	return a[1]+a[3] > b[1] && b[1]+b[3] > a[1]
}

// Verify runs the pair checks. Only Job.DecideWithImage or Job.Decide can
// authorize release after independent number verification.
func Verify(ocr, vlm Extraction, w, h int) Assessment {
	a := Assessment{Reasons: []string{}}
	if ocr.Error != "" || vlm.Error != "" || ocr.Version == "" || vlm.Version == "" {
		a.Reasons = append(a.Reasons, "extraction_incomplete")
	}
	if ocr.Scope != "single_cny_sale" || vlm.Scope != "single_cny_sale" {
		a.Reasons = append(a.Reasons, "unsupported_or_unreadable")
	}
	// Older fixture snapshots have neither source lines nor line references.
	checkSources := strings.HasPrefix(ocr.Version, "rapidocr-") || len(ocr.Lines) > 0
	for _, line := range ocr.Lines {
		if !line.valid(w, h) {
			a.Reasons = append(a.Reasons, "invalid_ocr_line")
			break
		}
	}
	a.Reasons = append(a.Reasons, RuleIssues(ocr)...)
	a.Reasons = append(a.Reasons, RuleIssues(vlm)...)
	for _, key := range amountKeys {
		l, left := ocr.Fields[key]
		r, right := vlm.Fields[key]
		if left && checkSources && (!l.hasSource(ocr.Lines) || l.Page != 1 || !validBox(l.Box, w, h)) {
			a.Reasons = append(a.Reasons, key+".invalid_source")
		}
		if left && right && normalize("amount", l.Raw) != normalize("amount", r.Raw) {
			a.Reasons = append(a.Reasons, key+".disagreement")
		}
	}
	for _, key := range []string{"date", "number", "paid"} {
		l, r := ocr.Fields[key], vlm.Fields[key]
		c := Check{Field: key, OCR: fieldValue(key, l), VLM: fieldValue(key, r), Reasons: []string{}}
		if c.OCR == "" || c.VLM == "" {
			c.Reasons = append(c.Reasons, "missing_or_invalid")
		} else if c.OCR != c.VLM {
			c.Reasons = append(c.Reasons, "disagreement")
		}
		if !validLabel(key, l.Label) || !validLabel(key, r.Label) {
			c.Reasons = append(c.Reasons, "wrong_label")
		}
		if key == "number" && c.OCR != c.VLM && looksLikeOZero(c.OCR, c.VLM) {
			c.Reasons = append(c.Reasons, "o0_conflict")
		}
		if l.Page != 1 || r.Page != 1 || !validBox(l.Box, w, h) || !validBox(r.Box, w, h) {
			c.Reasons = append(c.Reasons, "invalid_location")
		} else if !sameRow(l.Box, r.Box) {
			c.Reasons = append(c.Reasons, "different_rows")
		}
		if checkSources && !l.hasSource(ocr.Lines) {
			c.Reasons = append(c.Reasons, "invalid_source")
		}
		for _, reason := range c.Reasons {
			a.Reasons = append(a.Reasons, c.Field+"."+reason)
		}
		a.Checks = append(a.Checks, c)
	}
	if a.Checks[0].VLM != "" && a.Checks[1].VLM != "" && a.Checks[2].VLM != "" {
		cents, _ := strconv.ParseInt(a.Checks[2].VLM, 10, 64)
		a.Candidate = &Values{Date: a.Checks[0].VLM, Number: a.Checks[1].VLM, PaidCents: cents}
	}
	return a
}

// Decide replays saved evidence. Missing evidence cannot authorize release.
func (j *Job) Decide() { j.decide(nil, false) }

func (j *Job) DecideWithImage(data []byte) { j.decide(data, true) }

func (j *Job) decide(data []byte, fresh bool) {
	if j.State.ImageExpired {
		j.State.NumberEvidence = nil
		j.State.Assessment = &Assessment{Reasons: []string{"image_expired"}}
		j.State.Result = nil
		j.Status = Waiting
		return
	}
	a := Verify(*j.State.OCR, *j.State.VLM, j.State.Width, j.State.Height)
	if fresh {
		j.State.NumberEvidence = nil
	}
	if len(a.Reasons) == 0 && a.Candidate != nil {
		if fresh {
			box := j.State.OCR.Fields["number"].Box
			j.State.NumberEvidence = ReadNumber(data, box, j.State.Width, j.State.Height)
		}
		if reason := j.State.numberIssue(a.Candidate.Number); reason != "" {
			for i := range a.Checks {
				if a.Checks[i].Field == "number" {
					a.Checks[i].Reasons = append(a.Checks[i].Reasons, reason)
				}
			}
			a.Reasons = append(a.Reasons, "number."+reason)
		}
	}
	j.State.Assessment = &a
	j.State.Result = nil
	j.Status = Waiting
	if len(a.Reasons) == 0 && a.Candidate != nil {
		j.Status = Completed
		j.State.Result = a.Candidate
	}
}

func (j *Job) Apply(r Review) error {
	if j.Status != Waiting || j.Version != r.Version {
		return ErrConflict
	}
	if strings.TrimSpace(r.Reason) == "" || len(r.Reason) > 1024 {
		return ErrReview
	}
	switch r.Action {
	case "confirm":
		if r.Values != nil || j.State.Assessment == nil || j.State.Assessment.Candidate == nil {
			return ErrReview
		}
		j.State.Result = j.State.Assessment.Candidate
		j.Status = Completed
	case "correct":
		v := r.Values
		if v == nil || v.PaidCents <= 0 || v.PaidCents > 99999999999999 || v.Date == "" || normalize("date", v.Date) != v.Date || v.Number == "" || normalize("number", v.Number) != v.Number {
			return ErrReview
		}
		j.State.Result = v
		j.Status = Completed
	case "reject":
		if r.Values != nil {
			return ErrReview
		}
		j.Status = Rejected
	default:
		return ErrReview
	}
	j.State.Review = &r
	return nil
}
