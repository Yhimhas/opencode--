package receipt

import (
	"bytes"
	"encoding/json"
	"image"
	"os"
	"reflect"
	"slices"
	"testing"
)

// Reproduce the light digit masks from non-number rows without OCR or model output.
func TestDigitMaskSources(t *testing.T) {
	const normal = "normal.png"
	const inline = "ocr/inline.png"
	for n, src := range []struct {
		file string
		box  image.Rectangle
	}{
		{normal, image.Rect(319, 87, 331, 105)},
		{normal, image.Rect(307, 279, 313, 297)},
		{normal, image.Rect(305, 87, 317, 105)},
		{normal, image.Rect(320, 279, 330, 297)},
		{"ocr/reordered.jpg", image.Rect(559, 182, 578, 208)},
		{normal, image.Rect(306, 231, 316, 249)},
		{normal, image.Rect(347, 87, 359, 105)},
		{inline, image.Rect(107, 252, 120, 272)},
		{normal, image.Rect(333, 279, 345, 297)},
		{inline, image.Rect(286, 68, 299, 88)},
	} {
		data, err := os.ReadFile("../../testdata/" + src.file)
		if err != nil {
			t.Fatal(err)
		}
		img, _, err := image.Decode(bytes.NewReader(data))
		if err != nil {
			t.Fatal(err)
		}
		if got := glyphMask(img, src.box); got != digitMasks[n] {
			t.Errorf("digit %d: %x", n, got)
		}
	}
}

func TestNumberDifferentColumns(t *testing.T) {
	j := numberJob("000123", [4]int{300, 128, 100, 36})
	e := j.State.VLM.Fields["number"]
	e.Box[0] = 420
	j.State.VLM.Fields["number"] = e
	img, err := os.ReadFile("../../testdata/normal.png")
	if err != nil {
		t.Fatal(err)
	}
	j.DecideWithImage(img)
	if j.Status != Waiting || !slices.Contains(j.State.Assessment.Reasons, "number.pixel_region_conflict") {
		t.Fatal(j.State.Assessment)
	}
}

func numberJob(raw string, box [4]int) Job {
	a, b := valid(), valid()
	for _, x := range []Extraction{a, b} {
		x.Fields["number"] = Evidence{Raw: raw, Label: "小票号", Page: 1, Box: box}
	}
	return Job{State: State{Rules: RulesVersion, Width: 560, Height: 360, OCR: &a, VLM: &b}}
}

func TestNumberPixels(t *testing.T) {
	normal, err := os.ReadFile("../../testdata/normal.png")
	if err != nil {
		t.Fatal(err)
	}
	conflict, err := os.ReadFile("../../testdata/conflict.png")
	if err != nil {
		t.Fatal(err)
	}
	full := [4]int{300, 128, 100, 36}
	for _, tt := range []struct {
		name                 string
		data                 []byte
		box                  [4]int
		raw, reading, reason string
	}{
		{"unchanged", normal, full, "000123", "000123", ""},
		{"tight OCR box", normal, [4]int{304, 134, 83, 20}, "000123", "000123", ""},
		{"same candidates different pixels", conflict, full, "000123", "000124", "number.pixel_mismatch"},
		{"different number matching pixels", conflict, full, "000124", "000124", ""},
		{"both wrong", normal, full, "000128", "000123", "number.pixel_mismatch"},
		{"lost leading zero", normal, full, "00123", "000123", "number.pixel_mismatch"},
		{"missing original", nil, full, "000123", "", "number.pixel_unverified"},
		{"broken image", normal[:50], full, "000123", "", "number.pixel_unverified"},
		{"cropped prefix", normal, [4]int{319, 134, 68, 20}, "00123", "", "number.pixel_unverified"},
		{"blank region", normal, [4]int{300, 310, 100, 36}, "000123", "", "number.pixel_unverified"},
		{"multiple rows", normal, [4]int{300, 80, 150, 80}, "000123", "", "number.pixel_unverified"},
		{"unrecognized format", normal, full, "OOO123", "000123", "number.pixel_unsupported"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			j := numberJob(tt.raw, tt.box)
			j.DecideWithImage(tt.data)
			e := j.State.NumberEvidence
			if e == nil || e.Digits != tt.reading || e.Box != tt.box || e.Version != NumberVersion {
				t.Fatal(e)
			}
			a := j.State.Assessment
			if a.Candidate == nil || a.Candidate.Number != tt.raw || j.State.OCR.Fields["number"].Raw != tt.raw || j.State.VLM.Fields["number"].Raw != tt.raw {
				t.Fatal("pixel check rewrote the original candidate")
			}
			if tt.reason == "" {
				if j.Status != Completed || j.State.Result == nil || j.State.Result.Number != tt.raw {
					t.Fatal(j)
				}
			} else if j.Status != Waiting || j.State.Result != nil || !slices.Equal(a.Reasons, []string{tt.reason}) {
				t.Fatal(j.Status, a.Reasons)
			}
			// Persist and replay without original bytes, including failure outcomes.
			data, err := json.Marshal(j)
			if err != nil {
				t.Fatal(err)
			}
			var clone Job
			if err := json.Unmarshal(data, &clone); err != nil {
				t.Fatal(err)
			}
			clone.Decide()
			if clone.Status != j.Status || !reflect.DeepEqual(clone.State.Assessment, a) {
				t.Fatal("replay mismatch")
			}
		})
	}
}

func TestReplayRequiresCompatibleNumberEvidence(t *testing.T) {
	box := [4]int{300, 128, 100, 36}
	for _, e := range []*NumberEvidence{
		nil,
		{Version: "other", Box: box, Digits: "000123"},
		{Version: NumberVersion, Box: [4]int{300, 272, 100, 36}, Digits: "000123"},
	} {
		j := numberJob("000123", box)
		j.State.NumberEvidence = e
		j.Decide()
		if j.Status != Waiting || j.State.Result != nil || !slices.Contains(j.State.Assessment.Reasons, "number.pixel_unverified") {
			t.Fatal(j)
		}
	}
}

func TestReplayLegacyDigitsOnly(t *testing.T) {
	box := [4]int{300, 128, 100, 36}
	for _, raw := range []string{"000123", "00X123"} {
		j := numberJob(raw, box)
		j.State.NumberEvidence = &NumberEvidence{Version: previousNumberVersion, Box: box, Digits: raw}
		j.Decide()
		if raw == "000123" && j.Status != Completed ||
			raw == "00X123" && (j.Status != Waiting || !slices.Contains(j.State.Assessment.Reasons, "number.pixel_unsupported")) {
			t.Fatal(raw, j.Status, j.State.Assessment)
		}
	}
}
