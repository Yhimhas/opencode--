package receipt

import (
	"image"
	"math"
	"slices"
)

// Fixed stroke patterns for narrow thermal fonts. Ambiguous letter pairs
// (O/0, I/1, S/5, B/8) cannot be resolved by substitution.
const NumberAlphabet = "0123456789XAHT"

var thermalMasks = [len(NumberAlphabet)][12]byte{
	{0x3c, 0x7e, 0xc3, 0xc3, 0xc3, 0xc3, 0xc3, 0xc3, 0xc3, 0xc3, 0x7e, 0x3c}, // 0
	{0x60, 0x78, 0xff, 0xf8, 0xf0, 0xf0, 0xf0, 0xf0, 0xf0, 0xf0, 0xf0, 0x70}, // 1
	{0x3e, 0xff, 0xc3, 0xc0, 0xe0, 0x70, 0x38, 0x1c, 0x0c, 0x06, 0xff, 0xff}, // 2
	{0x7e, 0xff, 0xc3, 0xc0, 0x70, 0x7c, 0xe0, 0xc0, 0xc0, 0xc3, 0xff, 0x7e}, // 3
	{0x30, 0x38, 0x38, 0x3c, 0x3e, 0x36, 0x33, 0x7f, 0xff, 0x7f, 0x30, 0x30}, // 4
	{0xff, 0xff, 0x03, 0x03, 0x7f, 0xff, 0xc3, 0xc0, 0xc0, 0xc3, 0x7e, 0x7e}, // 5
	{0x7e, 0xff, 0xc3, 0x03, 0x7f, 0xff, 0xc3, 0xc3, 0xc3, 0xc3, 0xff, 0x7e}, // 6
	{0xff, 0xff, 0x60, 0x60, 0x70, 0x30, 0x38, 0x18, 0x1c, 0x0c, 0x0c, 0x08}, // 7
	{0x3c, 0xff, 0xc3, 0xc3, 0x7e, 0x7e, 0xe7, 0xc3, 0xc3, 0xc3, 0xff, 0x7e}, // 8
	{0x7e, 0xff, 0xc3, 0xc3, 0xc3, 0xff, 0xfe, 0xc0, 0xc0, 0xc3, 0xff, 0x7e}, // 9
	{0xc3, 0xc3, 0x42, 0x66, 0x34, 0x3c, 0x3c, 0x24, 0x66, 0xc3, 0xc3, 0xc3}, // X
	{0x18, 0x3c, 0x66, 0x66, 0x66, 0xc3, 0xff, 0xff, 0xc3, 0xc3, 0xc3, 0xc3}, // A
	{0xc3, 0xc3, 0xc3, 0xc3, 0xff, 0xff, 0xc3, 0xc3, 0xc3, 0xc3, 0xc3, 0xc3}, // H
	{0xff, 0xff, 0x18, 0x18, 0x18, 0x18, 0x18, 0x18, 0x18, 0x18, 0x18, 0x18}, // T
}

// Limit work before allocating component labels. All coordinates below are
// relative to the padded crop, never to the submitted document's text.
func thermalNumber(img image.Image, box [4]int, original string) string {
	x, y, w, h := box[0], box[1], box[2], box[3]
	if h < 12 || h > 512 || w*h > 512*1024 {
		return ""
	}
	pad := max(6, h/5)
	region := image.Rect(x, y, x+w, y+h)
	crop := region.Inset(-pad).Intersect(img.Bounds())
	roi := region.Sub(crop.Min)
	gray := image.NewGray(image.Rect(0, 0, crop.Dx(), crop.Dy()))
	var hist [256]int
	for j := range crop.Dy() {
		for i := range crop.Dx() {
			r, g, b, a := img.At(i+crop.Min.X, j+crop.Min.Y).RGBA()
			if a != 65535 {
				return ""
			}
			v := byte((r + g + b) / (3 * 257))
			gray.Pix[j*gray.Stride+i] = v
			if image.Pt(i, j).In(roi) {
				hist[v]++
			}
		}
	}
	percentile := func(p int) int {
		sum := 0
		for v, n := range hist {
			sum += n
			if 100*sum >= p*w*h {
				return v
			}
		}
		return 255
	}
	lo, hi := percentile(4), percentile(75)
	if hi-lo < 40 {
		return ""
	}
	// Votes are for a complete string. Never combine characters across
	// exposures and never use the proposed value to break a tie.
	votes := 0
	var answer string
	for pct := 30; pct <= 70; pct += 5 {
		level := byte(lo + (hi-lo)*pct/100)
		s, extent := readComponents(gray, roi, level)
		if s == "" {
			continue
		}
		if !spansNumber(roi, extent) || (answer != "" && answer != s) || (original != "" && original != s) {
			return ""
		}
		answer = s
		votes++
	}
	if votes < 3 {
		return original
	}
	return answer
}

type component struct {
	box  image.Rectangle
	mark byte
}

// Even unanimous readings may omit a washed-out prefix or suffix. Require
// both ends to lie within half a row of the supplied number boundaries.
func spansNumber(roi, extent image.Rectangle) bool {
	return max(extent.Min.X-roi.Min.X, roi.Max.X-extent.Max.X) <= roi.Dy()/2
}

func readComponents(gray *image.Gray, roi image.Rectangle, level byte) (string, image.Rectangle) {
	// Eight-connected ink separates neighboring letters even when their
	// horizontal projections overlap. Reuse the flood-fill queue per glyph.
	w, h := gray.Rect.Dx(), gray.Rect.Dy()
	labels := make([]byte, len(gray.Pix))
	var queue []int
	var parts []component
	var mark byte
	for seed, v := range gray.Pix {
		if v >= level || labels[seed] != 0 {
			continue
		}
		if mark == 255 {
			return "", image.Rectangle{}
		}
		mark++
		queue = append(queue[:0], seed)
		labels[seed] = mark
		var b image.Rectangle
		for head := 0; head < len(queue); head++ {
			x, y := queue[head]%w, queue[head]/w
			b = b.Union(image.Rect(x, y, x+1, y+1))
			for j := max(0, y-1); j <= min(h-1, y+1); j++ {
				for i := max(0, x-1); i <= min(w-1, x+1); i++ {
					k := j*w + i
					if labels[k] == 0 && gray.Pix[k] < level {
						queue = append(queue, k)
						labels[k] = mark
					}
				}
			}
		}
		if len(queue) < 6 || b.Dy()*4 < roi.Dy() {
			continue
		}
		center := b.Min.Add(b.Max).Div(2)
		if !center.In(roi) {
			// Do not accept a suffix if the crop clipped an adjacent glyph.
			if center.Y >= roi.Min.Y && center.Y < roi.Max.Y && b.Max.X > roi.Min.X-4 && b.Min.X < roi.Max.X+4 {
				return "", image.Rectangle{}
			}
			continue
		}
		if !b.In(gray.Rect.Inset(1)) || b.Dy() < 11 || b.Dx() < 3 || b.Dx() > b.Dy() || b.Dx()*6 < b.Dy() {
			return "", image.Rectangle{}
		}
		parts = append(parts, component{b, mark})
	}
	if len(parts) == 0 || len(parts) > 64 {
		return "", image.Rectangle{}
	}
	slices.SortFunc(parts, func(a, b component) int { return a.box.Min.X - b.box.Min.X })
	out := make([]byte, 0, len(parts))
	height := 0
	for _, p := range parts {
		height = max(height, p.box.Dy())
	}
	if height*5 < roi.Dy()*2 || height > roi.Dy()*5/4 {
		return "", image.Rectangle{}
	}
	for i, p := range parts {
		b := p.box
		if b.Dy()*3 < height*2 {
			return "", image.Rectangle{}
		}
		if i > 0 {
			prev := parts[i-1].box
			gap := b.Min.X - prev.Max.X
			if gap > height/2 || gap < -height/6 || min(b.Max.Y, prev.Max.Y)-max(b.Min.Y, prev.Min.Y) < height/2 {
				return "", image.Rectangle{}
			}
		}
		c := p.match(labels, w)
		if c == 0 {
			return "", image.Rectangle{}
		}
		out = append(out, c)
	}
	return string(out), parts[0].box.Union(parts[len(parts)-1].box)
}

// Area coverage avoids losing faint strokes at a single sampling point.
// Each pixel contributes its overlap with every touched cell of an 8x12 grid.
func (p component) match(labels []byte, stride int) byte {
	var grid [12][8]float64
	w, h := p.box.Dx(), p.box.Dy()
	for y := range h {
		for x := range w {
			if labels[(y+p.box.Min.Y)*stride+x+p.box.Min.X] != p.mark {
				continue
			}
			for j := 12 * y / h; j <= (12*y+11)/h; j++ {
				dy := min(12*y+12, (j+1)*h) - max(12*y, j*h)
				for i := 8 * x / w; i <= (8*x+7)/w; i++ {
					dx := min(8*x+8, (i+1)*w) - max(8*x, i*w)
					grid[j][i] += float64(dx*dy) / float64(w*h)
				}
			}
		}
	}
	distance := func(ref [12]byte) float64 {
		var total float64
		for j, row := range grid {
			for i, v := range row {
				d := v - float64((ref[j]>>i)&1)
				total += d * d
			}
		}
		return total
	}
	best, second, index := math.Inf(1), math.Inf(1), 0
	for i, ref := range thermalMasks {
		d := distance(ref)
		if i < 10 {
			d = min(d, distance(digitMasks[i]), distance(boldMasks[i]))
		}
		if d < best {
			second, best, index = best, d, i
		} else if d < second {
			second = d
		}
	}
	if best > 17 || second-best < 3 {
		return 0
	}
	return NumberAlphabet[index]
}
