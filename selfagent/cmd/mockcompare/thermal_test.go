package main

import (
	"bytes"
	"encoding/json"
	"image"
	"image/png"
	"reflect"
	"slices"
	"testing"

	"selfagent/internal/extract"
	"selfagent/internal/provider"
	"selfagent/internal/receipt"
	"selfagent/internal/store"
	"selfagent/internal/workflow"
)

// Print a separate 6x9 test font entirely above the old ink threshold,
// then blur it with a 3x3 box filter. No production templates or files.
func fadedPrint(t *testing.T, text string, ink, faded byte) []byte {
	t.Helper()
	font := map[rune][9]byte{
		'0': {30, 51, 33, 33, 33, 33, 33, 51, 30},
		'2': {30, 51, 48, 48, 24, 12, 6, 3, 63},
		'X': {33, 51, 18, 30, 12, 30, 18, 51, 33},
		'A': {12, 30, 18, 51, 33, 63, 33, 33, 33},
		'H': {33, 33, 33, 33, 63, 33, 33, 33, 33},
		'T': {63, 12, 12, 12, 12, 12, 12, 12, 12},
	}
	img := image.NewGray(image.Rect(0, 0, 240, 120))
	src := bytes.Repeat([]byte{224}, len(img.Pix))
	for k, c := range text {
		v := ink
		if c == '*' { // selectively fade a printed zero
			c, v = '0', faded
		}
		for y := range 27 {
			for x := range 18 {
				if font[c][y/3]&(1<<(x/3)) != 0 {
					src[img.PixOffset(20+k*23+x, 45+y)] = v
				}
			}
		}
	}
	copy(img.Pix, src)
	for y := 40; y < 80; y++ {
		for x := 10; x < 230; x++ {
			sum := 0
			for dy := -1; dy <= 1; dy++ {
				for dx := -1; dx <= 1; dx++ {
					sum += int(src[img.PixOffset(x+dx, y+dy)])
				}
			}
			img.Pix[img.PixOffset(x, y)] = byte(sum / 9)
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func TestThermalMock(t *testing.T) {
	ctx := t.Context()
	cfg, err := provider.Load(func(k string) string {
		if k == "VLM_MODE" {
			return provider.Mock
		}
		return ""
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name, print, raw string
		ink, faded       byte
		reason           string
	}{
		{"blurred digits", "0020", "0020", 144, 144, ""},
		{"mixed", "0X20", "0X20", 144, 144, ""},
		{"letters", "A0HT", "A0HT", 144, 144, ""},
		{"shared wrong digit", "0X20", "0X28", 144, 144, "number.pixel_mismatch"},
		{"shared wrong letter", "0X20", "0A20", 144, 144, "number.pixel_mismatch"},
		{"ambiguous letter", "0X20", "OX20", 144, 144, "number.pixel_unsupported"},
		{"weak contrast", "0X20", "0X20", 204, 204, "number.pixel_unverified"},
		{"prefix appears only at higher thresholds", "*X20", "X20", 144, 185, "number.pixel_unverified"},
		{"washed out prefix", "*X20", "X20", 144, 208, "number.pixel_unverified"},
		{"washed out prefix on dark digits", "*020", "020", 60, 195, "number.pixel_unverified"},
		{"washed out suffix", "0X2*", "0X2", 144, 208, "number.pixel_unverified"},
		{"washed out middle digit", "0*20", "020", 60, 195, "number.pixel_unverified"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			data := fadedPrint(t, tc.print, tc.ink, tc.faded)
			a := receipt.Extraction{Version: "test", Scope: "single_cny_sale", Fields: map[string]receipt.Evidence{
				"date":   {Raw: "2026-04-18", Label: "交易日期", Page: 1, Box: [4]int{16, 10, 140, 20}},
				"number": {Raw: tc.raw, Label: "小票号", Page: 1, Box: [4]int{16, 40, 98, 36}},
				"paid":   {Raw: "12.00", Label: "实付", Page: 1, Box: [4]int{16, 90, 70, 20}},
			}}
			fields := map[string]any{}
			for k, v := range a.Fields {
				fields[k] = map[string]any{"raw": v.Raw, "label": v.Label, "box": v.Box, "page": v.Page}
			}
			wire, err := json.Marshal(map[string]any{"scope": a.Scope, "fields": fields})
			if err != nil {
				t.Fatal(err)
			}
			reader, err := extract.NewMockReader(cfg, map[string]string{extract.Digest(data): string(wire)})
			if err != nil {
				t.Fatal(err)
			}
			db := store.NewMemory()
			w, err := workflow.New(ctx, db, nil, reader)
			if err != nil {
				t.Fatal(err)
			}
			in := ticket{ID: "thermal", Image: data, A: a}
			r, err := capture(ctx, db, w, cfg.Plan, in)
			if err != nil {
				t.Fatal(err)
			}
			var reasons []string
			if tc.reason != "" {
				reasons = []string{tc.reason}
			}
			if r.Snapshot.Calls != 1 || len(r.C) != 0 || !slices.Equal(r.D, reasons) || r.Number == nil || r.Number.Version != receipt.NumberVersion || r.Snapshot.B.Fields["number"].Raw != tc.raw {
				t.Fatalf("C=%v D=%v evidence=%+v B error=%v", r.C, r.D, r.Number, r.Snapshot.B.Error)
			}
			in.Snapshot = r.Snapshot
			replay, err := compare(ctx, cfg, []ticket{in}, true)
			if err != nil || !reflect.DeepEqual(*r, replay[0]) {
				t.Fatal("replay mismatch", err)
			}
		})
	}
}
