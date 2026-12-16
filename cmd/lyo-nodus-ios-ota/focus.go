package main

import "math"

// A focus lasts only for the current feedback client. The image itself
// stays intact so the operator can see overlays and changes elsewhere.
type controlFocus struct {
	Anchor  string    `json:"anchor"`
	Heading []float64 `json:"heading"`
	Area    []float64 `json:"area"`
}

func validRegion(b []float64) bool {
	return len(b) == 4 && b[0] >= 0 && b[1] >= 0 && b[2] >= 2.0/cols && b[3] >= 2.0/rows && b[0]+b[2] <= 1 && b[1]+b[3] <= 1
}
func (f *controlFocus) valid() bool {
	return normalized(f.Anchor) != "" && len(f.Anchor) <= 256 && validRegion(f.Heading) && validRegion(f.Area) && f.Heading[1]+f.Heading[3] <= f.Area[1]
}
func insideRegion(box, point []float64) bool {
	return len(point) == 2 && point[0] > box[0] && point[0] < box[0]+box[2] && point[1] > box[1] && point[1] < box[1]+box[3]
}
func (f *controlFocus) admits(o *observation, point []float64) bool {
	if !insideRegion(f.Area, point) {
		return false
	}
	match, err := o.unique(selector{Text: f.Anchor})
	return err == nil && match.Confidence >= .65 && !match.Disabled && !match.Secure && insideRegion(f.Heading, match.Bounds.center())
}
func (f *controlFocus) elements(items []element) []element {
	if f == nil {
		return items
	}
	out := make([]element, 0, len(items))
	for _, e := range items {
		center := e.Bounds.center()
		if insideRegion(f.Heading, center) || insideRegion(f.Area, center) {
			out = append(out, e)
		}
	}
	return out
}
func (o *observation) limitTo(f *controlFocus) {
	if f == nil {
		return
	}
	o.focus = f
	var selected grid
	for _, b := range [][]float64{f.Heading, f.Area} {
		left, right := int(b[0]*cols), min(cols, int(math.Ceil((b[0]+b[2])*cols)))
		bottom := min(rows, int(math.Ceil((b[1]+b[3])*rows)))
		for y := int(b[1] * rows); y < bottom; y++ {
			i := y * cols
			copy(selected[i+left:i+right], o.grid[i+left:i+right])
		}
	}
	o.grid = selected
}
