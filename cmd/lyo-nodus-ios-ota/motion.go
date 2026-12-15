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
