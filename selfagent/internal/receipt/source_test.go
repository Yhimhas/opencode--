package receipt

import (
	"slices"
	"testing"
)

func detectedLine(text string, box [4]int) OCRLine {
	x, y, w, h := box[0], box[1], box[2], box[3]
	return OCRLine{
		Text: text, Box: box,
		Quad: [4][2]int{{x, y}, {x + w, y}, {x + w, y + h}, {x, y + h}},
	}
}

func detectedReceipt() Extraction {
	o := valid()
	o.Version = "rapidocr-test"
	for i, key := range []string{"date", "number"} {
		e := o.Fields[key]
		e.LineIndex, e.LabelLineIndex = &i, &i
		o.Fields[key] = e
		o.Lines = append(o.Lines, detectedLine(e.Label+"："+e.Raw, e.Box))
	}
	label, value := 2, 3
	e := o.Fields["paid"]
	e.Box = [4]int{50, 50, 50, 20}
	e.LineIndex, e.LabelLineIndex = &value, &label
	o.Fields["paid"] = e
	o.Lines = append(o.Lines,
		detectedLine("实 付", [4]int{0, 50, 30, 20}),
		detectedLine("￥ 138.00", e.Box))
	return o
}

func TestOCREvidence(t *testing.T) {
	if a := Verify(detectedReceipt(), valid(), 100, 100); len(a.Reasons) != 0 {
		t.Fatal(a)
	}
	for _, tc := range []struct {
		name        string
		reason      string
		breakSource func(*Extraction, *Evidence)
	}{
		{"missing lines", "paid.invalid_source", func(o *Extraction, _ *Evidence) { o.Lines = nil }},
		{"missing value reference", "paid.invalid_source", func(_ *Extraction, e *Evidence) { e.LineIndex = nil }},
		{"invalid label reference", "paid.invalid_source", func(_ *Extraction, e *Evidence) { *e.LabelLineIndex = -1 }},
		{"unrelated label", "paid.invalid_source", func(o *Extraction, _ *Evidence) { o.Lines[2].Text = "小计" }},
		{"different value", "paid.invalid_source", func(o *Extraction, _ *Evidence) { o.Lines[3].Text = "￥188.00" }},
		{"substring only", "paid.invalid_source", func(o *Extraction, _ *Evidence) { o.Lines[3].Text = "￥138.001" }},
		{"detection outside line", "paid.invalid_source", func(_ *Extraction, e *Evidence) { e.DetectionBox = &[4]int{49, 50, 51, 20} }},
		{"label on other row", "paid.invalid_source", func(o *Extraction, _ *Evidence) { o.Lines[2] = detectedLine("实付", [4]int{0, 80, 30, 20}) }},
		{"field outside source", "paid.invalid_source", func(_ *Extraction, e *Evidence) { e.Box[0]-- }},
		{"quad out of frame", "invalid_ocr_line", func(o *Extraction, _ *Evidence) { o.Lines[3].Quad[1][0]++ }},
		{"collapsed quad", "invalid_ocr_line", func(o *Extraction, _ *Evidence) { o.Lines[3].Quad[0] = o.Lines[3].Quad[1] }},
		{"invalid confidence", "invalid_ocr_line", func(o *Extraction, _ *Evidence) { c := 1.01; o.Lines[3].Confidence = &c }},
		{"OCR service failure", "extraction_incomplete", func(o *Extraction, _ *Evidence) { o.Error = "ocr_timeout" }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			o, v := detectedReceipt(), valid()
			e := o.Fields["paid"]
			tc.breakSource(&o, &e)
			o.Fields["paid"] = e
			j := Job{State: State{OCR: &o, VLM: &v, Width: 100, Height: 100}}
			j.Decide()
			if j.Status != Waiting || j.State.Result != nil || !slices.Contains(j.State.Assessment.Reasons, tc.reason) {
				t.Fatalf("%s: %v", j.Status, j.State.Assessment)
			}
		})
	}
}
