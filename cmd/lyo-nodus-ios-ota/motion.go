package main

import (
	"math"
	"sort"
)

// A band spans the width of the picture. Keep whole lines together when a
// character changes so that the identifier for the line remains unambiguous.
type textBand struct{ top, bottom float64 }

var fullScreen = textBand{0, 1}

func (b textBand) contains(item element) bool {
	return item.Bounds[1]+item.Bounds[3] > b.top && item.Bounds[1] < b.bottom
}

func (b textBand) region() rect { return rect{0, b.top, 1, b.bottom - b.top} }

func enteringBand(travel int) textBand {
	// Full-width context for one row and the fixed bars at either edge.
	depth := min(1, (math.Abs(float64(travel))+28)/rows)
	if travel < 0 {
		return textBand{1 - depth, 1}
	}
	return textBand{0, depth}
}

// Compare against the last accepted picture too, so many tiny steps cannot
// silently move a target. Allow isolated codec noise, but keep short labels.
func changes(a, b *observation) (textBand, bool) {
	if a == nil || a.Width != b.Width || a.Height != b.Height || a.Generation != b.Generation {
		return fullScreen, true
	}
	first, last, count := rows, -1, 0
	for i, v := range a.grid {
		d := int(v) - int(b.grid[i])
		if d < -12 || d > 12 {
			y := i / cols
			first = min(first, y)
			last = y
			count++
		}
	}
	if count < 2 {
		return textBand{}, false
	}
	// Leave context on each side for anti-aliasing and new ascenders.
	band := textBand{max(0, float64(first-5)/rows), min(1, float64(last+6)/rows)}
	return band, true
}

func (b textBand) includeLines(items []element) textBand {
	for b.bottom-b.top < .70 {
		prev := b
		for _, item := range items {
			if !b.contains(item) {
				continue
			}
			top, bottom := item.Bounds[1], item.Bounds[1]+item.Bounds[3]
			if top < b.top {
				b.top = max(0, top-1.0/rows)
			}
			if bottom > b.bottom {
				b.bottom = min(1, bottom+1.0/rows)
			}
		}
		if b == prev {
			return b
		}
	}
	return fullScreen
}

// Only merge completed observations. The previous slice may already have
// been handed to a reader. Never let repeated small updates grow it unboundedly.
func (b textBand) update(previous, current []element) ([]element, error) {
	if b == fullScreen {
		return current, nil
	}
	out := make([]element, 0, len(previous)+len(current))
	for _, x := range previous {
		if !b.contains(x) {
			out = append(out, x)
		}
	}
	for _, x := range current {
		if !b.contains(x) {
			return nil, errVision
		}
		out = append(out, x)
	}
	if len(out) > 512 {
		return nil, errVision
	}
	sort.SliceStable(out, func(i, j int) bool {
		return out[i].Bounds[1] < out[j].Bounds[1] || out[i].Bounds[1] == out[j].Bounds[1] && out[i].Bounds[0] < out[j].Bounds[0]
	})
	return out, nil
}

// Estimate the vertical movement of the content, excluding fixed top and
// bottom bars. Require a clear improvement over no movement and a unique
// displacement. Transitions and repeated patterns can have no reliable match.
func verticalShift(a, b *grid) int {
	const radius = rows / 4
	score := func(dy int) int {
		sad := 0
		for y := radius; y < rows-radius; y += 2 {
			pa, pb := y*cols, (y+dy)*cols
			for x := cols / 12; x < cols-cols/12; x += 4 {
				v := int(a[pa+x]) - int(b[pb+x])
				sad += max(v, -v)
			}
		}
		return sad
	}
	still := score(0)
	if still < 1000 {
		return 0
	}
	var costs [radius*2 + 1]int
	best, shift := still, 0
	for dy := -radius; dy <= radius; dy++ {
		v := score(dy)
		costs[dy+radius] = v
		if v < best {
			best, shift = v, dy
		}
	}
	if shift == 0 || best*10 >= still*7 {
		return 0
	}
	for i, v := range costs {
		if math.Abs(float64(i-radius-shift)) > 1 && v*10 <= best*11 {
			return 0
		}
	}
	return shift
}

type trackedLabel struct {
	Text   string `json:"text"`
	Source uint64 `json:"source_frame"`
	Bounds rect   `json:"bounds"`
	target *selector
}

type labelTrack struct {
	target   *selector
	original *observation
	box      rect
	offset   int
}

// A low-confidence string can request a closer look but can never
// directly produce an estimate. Move the band to the new frame first.
type labelCheck struct {
	target *selector
	box    rect
}

func (c *labelCheck) region(q *selector, travel int) (textBand, bool) {
	if c == nil || c.target != q {
		return textBand{}, false
	}
	y := c.box[1] + c.box[3]/2 + float64(travel)/rows
	if y <= 0 || y >= 1 {
		return textBand{}, false
	}
	margin := max(12.0/rows, c.box[3]*2)
	return textBand{max(0, y-margin), min(1, y+margin)}, true
}

func newTrack(q *selector, o *observation, offset int) *labelTrack {
	if q == nil || o == nil {
		return nil
	}
	item, err := o.unique(*q)
	if err != nil || item.Confidence < .5 || item.Bounds[2] <= 0 || item.Bounds[3] <= 0 {
		return nil
	}
	return &labelTrack{q, o, item.Bounds, offset}
}

// Correlate only a small vertical neighborhood on the existing grid. A
// moving label is advisory and never substitutes for a fresh text selector.
func (l *labelTrack) advance(q *selector, cur *observation, dy int) *trackedLabel {
	ref := l.original
	if l.target != q || dy == 0 || cur.Generation != ref.Generation || cur.Frame <= ref.Frame ||
		cur.Width != ref.Width || cur.Height != ref.Height {
		return nil
	}
	x0 := max(0, int(l.box[0]*cols)-1)
	x1 := min(cols, int(math.Ceil((l.box[0]+l.box[2])*cols))+1)
	y0 := max(0, int(l.box[1]*rows)-1)
	y1 := min(rows, int(math.Ceil((l.box[1]+l.box[3])*rows))+1)
	expected := l.offset + dy
	const radius = 3
	var scores [2*radius + 1]float64
	peak := 0
	for i := range scores {
		offset := expected + i - radius
		if y0+offset < 0 || y1+offset > rows {
			continue
		}
		// Normalized cross-correlation rejects a flat or occluded patch.
		var u, v, uu, vv, uv float64
		for y := y0; y < y1; y++ {
			for x := x0; x < x1; x++ {
				a := float64(ref.grid[y*cols+x])
				b := float64(cur.grid[(y+offset)*cols+x])
				u += a
				v += b
				uu += a * a
				vv += b * b
				uv += a * b
			}
		}
		n := float64((x1 - x0) * (y1 - y0))
		a, b := n*uu-u*u, n*vv-v*v
		if n < 9 || min(a, b) < 64*n*n {
			continue
		}
		scores[i] = (n*uv - u*v) / math.Sqrt(a*b)
		if scores[i] > scores[peak] {
			peak = i
		}
	}
	best := scores[peak]
	shift := expected + peak - radius
	if best < .70 || (shift-l.offset)*dy < 0 {
		return nil
	}
	// The same line can straddle two grid rows. Only a separate peak
	// indicates an ambiguous match. Fit the local peak to a parabola.
	for i, score := range scores {
		if (i < peak-1 || i > peak+1) && best-score < .025 {
			return nil
		}
	}
	position := float64(shift)
	if best < 1 && peak > 0 && peak+1 < len(scores) && y0+shift > 0 && y1+shift < rows {
		left, right := scores[peak-1], scores[peak+1]
		if curvature := 2*best - left - right; curvature > .001 {
			position += .5 * (right - left) / curvature
		}
	}
	l.offset = shift
	box := l.box
	box[1] += position / rows
	return &trackedLabel{Text: q.Text, Source: ref.Frame, Bounds: box, target: q}
}
