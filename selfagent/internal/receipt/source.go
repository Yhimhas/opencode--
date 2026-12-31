package receipt

import "strings"

func validConfidence(score *float64) bool {
	return score == nil || (*score >= 0 && *score <= 1)
}

func (line OCRLine) valid(w, h int) bool {
	if strings.TrimSpace(line.Text) == "" || !validBox(line.Box, w, h) || !validConfidence(line.Confidence) {
		return false
	}
	// Quad corners describe pixel edges: right == w and bottom == h are valid.
	x, y := line.Box[0], line.Box[1]
	for _, point := range line.Quad {
		if point[0] < x || point[0] > x+line.Box[2] || point[1] < y || point[1] > y+line.Box[3] {
			return false
		}
	}
	// A detection must be a convex quad, in either winding order.
	var clockwise bool
	for i, p := range line.Quad {
		q, r := line.Quad[(i+1)%4], line.Quad[(i+2)%4]
		cross := int64(q[0]-p[0])*int64(r[1]-p[1]) - int64(q[1]-p[1])*int64(r[0]-p[0])
		if cross == 0 || (i > 0 && (cross > 0) != clockwise) {
			return false
		}
		clockwise = cross > 0
	}
	return true
}

func compact(s string) string {
	return strings.Join(strings.Fields(s), "")
}

func containsBox(outer, inner [4]int) bool {
	if inner[0] < outer[0] || inner[1] < outer[1] || inner[2] <= 0 || inner[3] <= 0 {
		return false
	}
	return inner[0]-outer[0] <= outer[2]-inner[2] && inner[1]-outer[1] <= outer[3]-inner[3]
}

func (e Evidence) hasSource(lines []OCRLine) bool {
	for _, index := range []*int{e.LineIndex, e.LabelLineIndex} {
		if index == nil || *index < 0 || *index >= len(lines) {
			return false
		}
	}
	value, label := lines[*e.LineIndex], lines[*e.LabelLineIndex]
	if !validConfidence(e.Confidence) || !sameRow(value.Box, label.Box) {
		return false
	}
	// The field can point to a subregion when the detector combined label and value.
	if !containsBox(value.Box, e.Box) {
		return false
	}
	if e.DetectionBox != nil && (!containsBox(value.Box, *e.DetectionBox) || !containsBox(*e.DetectionBox, e.Box)) {
		return false
	}
	raw, key := compact(e.Raw), compact(e.Label)
	if raw == "" || key == "" {
		return false
	}
	if *e.LineIndex == *e.LabelLineIndex {
		tail, ok := strings.CutPrefix(compact(value.Text), key)
		return ok && strings.TrimLeft(tail, ":：") == raw
	}
	return compact(value.Text) == raw && strings.TrimRight(compact(label.Text), ":：") == key && value.Box[0] > label.Box[0]
}
