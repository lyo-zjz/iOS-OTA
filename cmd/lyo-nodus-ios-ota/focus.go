package main

import "math"

// A focus lasts only for the current feedback client. The image itself
// stays intact so the operator can see overlays and changes elsewhere.
type controlFocus struct {
	Anchor  string    `json:"anchor"`
	Heading []float64 `json:"heading"`
	Area    []float64 `json:"area"`
}

func (c *controller) setFocus(f *controlFocus) {
	c.presented = nil
	c.live.focus.Store(f)
	c.live.stable.Store(nil)
}

// A heading and a distinct target must both survive the interval
// between the operator's decision and the current decoder image.
func sameLabel(a, b *observation, q selector) (element, bool) {
	old, err := a.unique(q)
	if err != nil || old.Secure || old.Disabled || old.Confidence < .65 {
		return element{}, false
	}
	cur, err := b.unique(q)
	if err != nil || cur.Secure || cur.Disabled || cur.Confidence < .65 || normalized(cur.Text) != normalized(old.Text) {
		return element{}, false
	}
	u, v := old.Bounds.center(), cur.Bounds.center()
	if math.Abs(u[0]-v[0]) > 1.0/cols || math.Abs(u[1]-v[1]) > 1.0/rows ||
		a.grid.changed(&b.grid, old.Bounds) || a.grid.changed(&b.grid, cur.Bounds) {
		return element{}, false
	}
	return cur, true
}

func (c *controller) anchoredTap(revision uint64, anchor string, target selector, current *observation) bool {
	old := c.presented
	if !old.sameSurface(current) || old.Revision != revision || revision == 0 || current.Revision < revision {
		return false
	}
	title, ok := sameLabel(old, current, selector{Text: anchor})
	if !ok {
		return false
	}
	label, ok := sameLabel(old, current, target)
	return ok && title.Bounds[1]+title.Bounds[3] < label.Bounds[1]
}

func validRegion(b []float64) bool {
	return len(b) == 4 && b[0] >= 0 && b[1] >= 0 && b[2] >= 2.0/cols && b[3] >= 2.0/rows && b[0]+b[2] <= 1 && b[1]+b[3] <= 1
}
func (f *controlFocus) valid() bool {
	h, a := f.Heading, f.Area
	if normalized(f.Anchor) == "" || len(f.Anchor) > 256 || !validRegion(h) || !validRegion(a) {
		return false
	}
	return h[0]+h[2] <= a[0] || a[0]+a[2] <= h[0] ||
		h[1]+h[3] <= a[1] || a[1]+a[3] <= h[1]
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
