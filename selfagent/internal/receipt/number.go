package receipt

import (
	"bytes"
	"image"
	_ "image/jpeg"
	_ "image/png"
	"math/bits"
	"strings"
)

// NumberEvidence is a veto only. Digits retains its original JSON name
// for replay, including when a v2 reading contains uppercase letters.
// An empty reading means the pixels could not reliably distinguish the number.
type NumberEvidence struct {
	Version string `json:"version"`
	Box     [4]int `json:"box"`
	Digits  string `json:"digits,omitempty"`
}

const NumberVersion = "glyph-mask-v2"
const previousNumberVersion = "digit-mask-v1"

// 8x12 binary glyphs sampled from date and amount rows of the public synthetic
// receipts. Each byte is one row, leftmost pixel in bit 0. No ticket IDs,
// image hashes, model responses or evaluation labels are lookup keys.
var digitMasks = [10][12]byte{
	{0x38, 0x66, 0x42, 0xc3, 0x81, 0x81, 0x81, 0x81, 0xc3, 0x42, 0x66, 0x18},
	{0x80, 0xfe, 0xef, 0xe0, 0xe0, 0xe0, 0xe0, 0xe0, 0xe0, 0xe0, 0xe0, 0xe0},
	{0x1c, 0x62, 0x40, 0x40, 0x40, 0x60, 0x30, 0x0c, 0x06, 0x02, 0x02, 0xff},
	{0x3c, 0x63, 0x40, 0x40, 0x40, 0x3c, 0x3c, 0xc0, 0xc0, 0xc0, 0x61, 0x3e},
	{0x20, 0x30, 0x30, 0x38, 0x28, 0x24, 0x26, 0x23, 0xff, 0x20, 0x20, 0x20},
	{0x7e, 0x02, 0x02, 0x02, 0x02, 0x7f, 0xe0, 0xc0, 0xc0, 0xc0, 0x61, 0x3f},
	{0x78, 0x0c, 0x06, 0x02, 0x02, 0x7a, 0x67, 0x82, 0x82, 0xc2, 0x66, 0x38},
	{0xff, 0x40, 0x40, 0x60, 0x30, 0x30, 0x10, 0x08, 0x0c, 0x0c, 0x0c, 0x0c},
	{0x18, 0x66, 0x42, 0x42, 0x66, 0x3c, 0x66, 0x83, 0x81, 0xc2, 0x66, 0x3c},
	{0x3c, 0x62, 0x42, 0x43, 0xc3, 0xc2, 0xfe, 0x40, 0x40, 0x40, 0x30, 0x0c},
}

// A second set of fixed, heavy strokes for thermal printing. Rows are ordered
// by digit, never by receipt layout or by position within a number.
var boldMasks = [10][12]byte{
	{0x7e, 0xff, 0xe7, 0xc3, 0xc3, 0xc3, 0xc3, 0xc3, 0xc3, 0xe7, 0xff, 0x7e},
	{0xe0, 0xf8, 0xff, 0xf8, 0xf0, 0xf0, 0xe0, 0xe0, 0xe0, 0xe0, 0xe0, 0xe0},
	{0x7e, 0xff, 0xc3, 0xc0, 0xe0, 0x70, 0x38, 0x1c, 0x0e, 0x07, 0xff, 0xff},
	{0x7e, 0xff, 0xe3, 0xc3, 0xf0, 0x78, 0xe0, 0xc0, 0xc3, 0xe7, 0xff, 0x7e},
	{0x70, 0x78, 0x78, 0x7c, 0x7e, 0x76, 0x73, 0xff, 0xff, 0x7f, 0x70, 0x70},
	{0x7e, 0x7e, 0x06, 0x06, 0x7e, 0xfe, 0xc6, 0xc0, 0xc3, 0xe7, 0xff, 0x7e},
	{0x7e, 0xff, 0xc3, 0x03, 0x7f, 0xff, 0xc3, 0xc3, 0xc3, 0xc3, 0xff, 0x7e},
	{0xff, 0xff, 0xe0, 0x70, 0x30, 0x38, 0x18, 0x1c, 0x1c, 0x1c, 0x1c, 0x0c},
	{0x7e, 0xff, 0xc3, 0xc3, 0xff, 0x7e, 0xe7, 0xc3, 0xc3, 0xc3, 0xff, 0x7e},
	{0x7e, 0xff, 0xc3, 0xc3, 0xc3, 0xff, 0xff, 0xc0, 0xc0, 0xe7, 0xff, 0x7e},
}

func ink(img image.Image, x, y int) bool {
	r, g, b, a := img.At(x, y).RGBA()
	return a == 0xffff && r+g+b < 384*257
}

func glyphMask(img image.Image, box image.Rectangle) [12]byte {
	w, h := box.Dx(), box.Dy()
	var mask [12]byte
	for y := range mask {
		for x := range 8 {
			if ink(img, box.Min.X+(2*x+1)*w/16, box.Min.Y+(2*y+1)*h/24) {
				mask[y] |= 1 << x
			}
		}
	}
	return mask
}

func digit(img image.Image, box image.Rectangle) byte {
	w, h := box.Dx(), box.Dy()
	if h < 12 || w < 5 || w*4 < h || w > h {
		return 0
	}
	mask := glyphMask(img, box)
	best, second, index, limit := 97, 97, 0, 0
	for n, ref := range digitMasks {
		light, bold := 0, 0
		for i, row := range mask {
			light += bits.OnesCount8(row ^ ref[i])
			bold += bits.OnesCount8(row ^ boldMasks[n][i])
		}
		dist := min(light, bold)
		if dist < best {
			best, second, index = dist, best, n
			limit = 12
			if bold < light {
				limit = 16
			}
		} else if dist < second {
			second = dist
		}
	}
	// Reject unfamiliar glyphs and close competitors rather than guessing.
	if best > limit || second-best < 6 {
		return 0
	}
	return byte('0' + index)
}

// Isolate the dominant continuous row. Expand only strokes touching the
// boundary, never jump a blank column to incorporate an adjacent digit.
func numberBand(img image.Image, box [4]int) image.Rectangle {
	x, y, w, h := box[0], box[1], box[2], box[3]
	top, bottom, start := 0, 0, y
	inkRows := 0
	for j := y; j < y+h; j++ {
		found := false
		for i := x; i < x+w; i++ {
			if ink(img, i, j) {
				found = true
				break
			}
		}
		if !found {
			start = j + 1
			continue
		}
		inkRows++
		if j+1-start > bottom-top {
			top, bottom = start, j+1
		}
	}
	// A wide white margin is harmless. A competing text row is not.
	if bottom-top < 12 || 2*(bottom-top) < h || 3*(bottom-top) < 2*inkRows {
		return image.Rectangle{}
	}
	darkColumn := func(i int) bool {
		for j := top; j < bottom; j++ {
			if ink(img, i, j) {
				return true
			}
		}
		return false
	}
	left, right := x, x+w
	limit := (bottom - top) / 6
	for left > max(0, x-limit) && darkColumn(left) && darkColumn(left-1) {
		left--
	}
	for right < min(img.Bounds().Max.X, x+w+limit) && darkColumn(right-1) && darkColumn(right) {
		right++
	}
	return image.Rect(left, top, right, bottom)
}

// ReadNumber takes only the original bytes and location. It never sees either
// proposed number, the expected length, OCR lines or the candidate text.
func ReadNumber(data []byte, box [4]int, width, height int) *NumberEvidence {
	return &NumberEvidence{Version: NumberVersion, Box: box, Digits: readNumber(data, box, width, height)}
}

func readNumber(data []byte, box [4]int, width, height int) string {
	if !validBox(box, width, height) || height < 1 || width > 12000000/height || len(data) > 5<<20 {
		return ""
	}
	cfg, _, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil || cfg.Width != width || cfg.Height != height {
		return ""
	}
	img, _, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		return ""
	}
	original := readDigits(img, box, width, height)
	return thermalNumber(img, box, original)
}

func readDigits(img image.Image, box [4]int, width, height int) string {
	band := numberBand(img, box)
	if band.Empty() {
		return ""
	}
	x, y, w, h := band.Min.X, band.Min.Y, band.Dx(), band.Dy()
	// Check the surrounding whitespace for evidence of a clipped prefix or suffix.
	pad := max(6, h/6)
	if x < pad || x+w+pad > width || y < 1 || y+h >= height {
		return ""
	}
	var out strings.Builder
	var glyph, extent image.Rectangle
	for col := x - pad; col < x+w+pad; col++ {
		dark := false
		for row := y - 1; row <= y+h; row++ {
			if (col < x || col >= x+w) && (row < y || row >= y+h) {
				continue
			}
			if !ink(img, col, row) {
				continue
			}
			if col < x || col >= x+w || row < y || row >= y+h {
				return ""
			}
			dark = true
			glyph = glyph.Union(image.Rect(col, row, col+1, row+1))
		}
		if !dark && !glyph.Empty() {
			if glyph.Dy()*2 < h || (!extent.Empty() && glyph.Min.X-extent.Max.X > h/2) {
				return ""
			}
			d := digit(img, glyph)
			if d == 0 || out.Len() >= 64 {
				return ""
			}
			out.WriteByte(d)
			extent = extent.Union(glyph)
			glyph = image.Rectangle{}
		}
	}
	roi := image.Rect(box[0], box[1], box[0]+box[2], box[1]+box[3])
	if !spansNumber(roi, extent) {
		return ""
	}
	return out.String()
}

func (s State) numberIssue(candidate string) string {
	e := s.NumberEvidence
	supported := NumberAlphabet
	if e != nil && e.Version == previousNumberVersion {
		supported = "0123456789"
	}
	if strings.Trim(candidate, supported) != "" {
		return "pixel_unsupported"
	}
	if e == nil || (e.Version != NumberVersion && e.Version != previousNumberVersion) || e.Box != s.OCR.Fields["number"].Box || e.Digits == "" {
		return "pixel_unverified"
	}
	// Same-row boxes can still refer to different numbers in adjacent columns.
	b := s.VLM.Fields["number"].Box
	overlap := min(e.Box[0]+e.Box[2], b[0]+b[2]) - max(e.Box[0], b[0])
	if overlap*2 < max(e.Box[2], b[2]) {
		return "pixel_region_conflict"
	}
	if e.Digits != candidate {
		return "pixel_mismatch"
	}
	return ""
}
