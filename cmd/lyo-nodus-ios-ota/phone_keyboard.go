package main

import (
	"context"
	"errors"
	"math"
	"slices"
	"strings"
	"time"
	"unicode"

	"github.com/zjz-connect/ios-ota/internal/linkcore"
)

// A layout is measured on the current iPhone display. Several individually
// recognized labels in each staggered row are required even when one glyph
// is missed by OCR. No screen coordinates persist across sessions.
var letterRows = [...]string{"qwertyuiop", "asdfghjkl", "zxcvbnm"}

type phoneLayout struct {
	ys                  [3]float64
	pitch, left, height float64
	numbers             bool
}

func (k phoneLayout) point(letter byte) []float64 {
	if k.numbers {
		return nil
	}
	for row, letters := range letterRows {
		if i := strings.IndexByte(letters, letter); i >= 0 {
			return []float64{k.left + (float64(i)+float64(10-len(letters))/2)*k.pitch, k.ys[row]}
		}
	}
	return nil
}
func (k phoneLayout) top() float64 { return k.ys[0] - k.height*1.42 }
func (k phoneLayout) same(other phoneLayout) bool {
	return k.numbers == other.numbers && math.Abs(k.left-other.left) < .013 && math.Abs(k.pitch-other.pitch) < .003 &&
		math.Abs(k.ys[0]-other.ys[0]) < .009 && math.Abs(k.ys[2]-other.ys[2]) < .009
}

func medianY(v []float64) float64 {
	slices.Sort(v)
	return v[len(v)/2]
}

func phoneKeys(o *observation) (phoneLayout, bool) {
	var y [3][]float64
	var refs []struct{ column, x float64 }
	var digitY []float64
	var seen [128]bool
	for _, el := range o.Items {
		t := strings.ToLower(normalized(el.Text))
		if len(t) != 1 || t[0] >= 128 || seen[t[0]] || el.Secure || el.Disabled || el.Confidence < .45 {
			continue
		}
		p := el.Bounds.center()
		if p[1] < .55 || p[1] > .91 || el.Bounds[2] > .09 {
			continue
		}
		if i := strings.IndexByte("1234567890", t[0]); i >= 0 && math.Abs(p[0]-(float64(i)+.5)/10) < .028 {
			seen[t[0]] = true
			digitY = append(digitY, p[1])
		}
		for row, line := range letterRows {
			i := strings.IndexByte(line, t[0])
			if i < 0 {
				continue
			}
			col := float64(i) + float64(10-len(line))/2
			if math.Abs(p[0]-(col+.5)/10) > .029 {
				continue
			}
			seen[t[0]] = true
			y[row] = append(y[row], p[1])
			refs = append(refs, struct{ column, x float64 }{col, p[0]})
		}
	}
	var k phoneLayout
	if len(digitY) >= 6 {
		top := medianY(digitY)
		if top < .60 || top > .78 || digitY[len(digitY)-1]-digitY[0] > .023 {
			return k, false
		}
		// The numbers plane is only used to validate an explicit visible point.
		k.numbers = true
		k.ys[0], k.height = top, .06
		return k, true
	}
	if len(refs) < 11 || len(y[0]) < 3 || len(y[1]) < 3 || len(y[2]) < 2 {
		return k, false
	}
	for i, group := range y {
		k.ys[i] = medianY(group)
		if group[len(group)-1]-group[0] > .025 {
			return k, false
		}
	}
	k.height = (k.ys[2] - k.ys[0]) / 2
	if k.height < .042 || k.height > .088 || math.Abs(k.ys[1]-k.ys[0]-k.height) > .009 {
		return k, false
	}
	var sumX, sumY, sumXX, sumXY float64
	for _, r := range refs {
		sumX += r.column
		sumY += r.x
		sumXX += r.column * r.column
		sumXY += r.column * r.x
	}
	n := float64(len(refs))
	k.pitch = (n*sumXY - sumX*sumY) / (n*sumXX - sumX*sumX)
	k.left = (sumY - k.pitch*sumX) / n
	if k.pitch < .090 || k.pitch > .105 || k.left < .036 || k.left > .087 {
		return k, false
	}
	for _, r := range refs {
		if math.Abs(k.left+k.pitch*r.column-r.x) > .018 {
			return k, false
		}
	}
	return k, true
}

// A keyboard decision may span a blinking insertion point. Ordinary
// gestures stay revision-strict. Never mask a change to the keys, header,
// field contents elsewhere on screen, or a different generation.
func keyboardContext(previous, current *observation, k phoneLayout) bool {
	if previous == nil || previous.Generation != current.Generation || previous.Width != current.Width || previous.Height != current.Height || previous.Frame > current.Frame {
		return false
	}
	left, right, top, bottom := cols, -1, rows, -1
	for i, p := range previous.grid {
		d := int(p) - int(current.grid[i])
		if d >= -12 && d <= 12 {
			continue
		}
		x, y := i%cols, i/cols
		left, right = min(left, x), max(right, x)
		top, bottom = min(top, y), max(bottom, y)
	}
	if right < 0 {
		return true
	}
	return right-left <= 1 && bottom-top >= 1 && bottom-top <= 7 && top > rows/10 && float64(bottom)/rows < k.top()
}

type phoneRequest struct {
	Revision  uint64    `json:"revision"`
	Anchor    string    `json:"anchor"`
	Value     string    `json:"value,omitempty"`
	Candidate string    `json:"candidate,omitempty"`
	Point     []float64 `json:"point,omitempty"`
}

func (p phoneRequest) valid(method string) bool {
	if p.Revision == 0 || len(p.Anchor) > 256 || normalized(p.Anchor) == "" {
		return false
	}
	if method == "key" {
		return len(p.Point) == 2 && p.Point[0] > 0 && p.Point[0] < 1 && p.Point[1] > .5 && p.Point[1] < 1 && p.Candidate == "" && p.Value == ""
	}
	if method != "type" || p.Point != nil || len(p.Value) < 1 || len(p.Value) > 48 || len(p.Candidate) > 96 {
		return false
	}
	for _, ch := range p.Value {
		if ch < 'a' || ch > 'z' {
			return false
		}
	}
	for _, ch := range p.Candidate {
		if !unicode.IsLetter(ch) {
			return false
		}
	}
	return true
}
func (p phoneRequest) anchor(o *observation, k phoneLayout) (element, bool) {
	a, err := o.unique(selector{Text: p.Anchor})
	return a, err == nil && a.Confidence >= .65 && !a.Secure && !a.Disabled && a.Bounds[1]+a.Bounds[3] < k.top()
}
func (k phoneLayout) candidatePoint(o *observation, word string) []float64 {
	var point []float64
	for _, el := range o.Items {
		p := el.Bounds.center()
		if p[1] < k.top() || p[1] > k.ys[0]-.47*k.height || el.Secure || el.Disabled ||
			el.Confidence < .68 || strings.ReplaceAll(el.Text, " ", "") != word {
			continue
		}
		if point != nil {
			return nil
		}
		point = p
	}
	return point
}

// Wait for evidence from the common decoder. Polling never replays a key.
// A new key must have a visible effect above the letter rows. Changes
// confined to the caret, status bar or a key-down highlight do not count.
func (k phoneLayout) edited(before, now *observation) bool {
	start := max(0, int((k.top()-.22)*rows))
	end := min(rows, int((k.ys[0]-.48*k.height)*rows))
	left, right, count := cols, -1, 0
	for i := start * cols; i < end*cols; i++ {
		d := int(before.grid[i]) - int(now.grid[i])
		if d > 12 || d < -12 {
			left, right = min(left, i%cols), max(right, i%cols)
			count++
		}
	}
	return count >= 3 && right-left >= 2
}
func (c *controller) phoneRead(ctx context.Context, before *observation, after time.Time, k phoneLayout) (*observation, error) {
	wait, stop := context.WithTimeout(ctx, feedbackWait)
	defer stop()
	for wait.Err() == nil {
		known := c.live.stable.Load()
		if known != nil && (before == nil || known.Revision > before.Revision && known.Received.After(after)) {
			if o, err := c.live.read(after); err == nil && (before == nil || k.edited(before, o)) {
				return o, nil
			}
		}
		select {
		case <-wait.Done():
			return nil, errTimeout
		case <-c.live.stopped:
			return nil, errStale
		case <-c.live.updates:
		}
	}
	return nil, errTimeout
}

func (c *controller) phoneInput(ctx context.Context, req rpcRequest) (any, error) {
	var p phoneRequest
	if !strictObject(req.Params, &p) || !p.valid(req.Method) {
		return nil, errParams
	}
	initial := c.presented
	if initial == nil || initial.Revision != p.Revision {
		return nil, errStale
	}
	layout, ok := phoneKeys(initial)
	if !ok {
		return nil, errors.New("keyboard_not_visible")
	}
	anchor, ok := p.anchor(initial, layout)
	if !ok {
		return nil, errors.New("anchor_not_visible")
	}
	if p.Point != nil && p.Point[1] < layout.top() || p.Value != "" && layout.numbers {
		return nil, errParams
	}
	o, e := c.phoneRead(ctx, nil, time.Time{}, layout)
	if e != nil || !keyboardContext(initial, o, layout) {
		return nil, errStale
	}
	result := actionResult{Outcome: "unknown"}
	fail := func(err error) (any, error) {
		if result.Taps == 0 {
			return nil, err
		}
		result.Reason = err.Error()
		return result, nil
	}
	for i := 0; ; i++ {
		current, ok := phoneKeys(o)
		a, matched := p.anchor(o, current)
		if !ok || !layout.same(current) || !matched || initial.grid.changed(&o.grid, anchor.Bounds) ||
			math.Abs(a.Bounds[1]-anchor.Bounds[1]) > .01 {
			return fail(errStale)
		}
		key := p.Point
		switch {
		case i < len(p.Value):
			key = current.point(p.Value[i])
		case p.Candidate != "":
			key = current.candidatePoint(o, p.Candidate)
		}
		if key == nil {
			return fail(errors.New("candidate_not_visible"))
		}
		if err := c.checkRevision(&o.Revision, key); err != nil {
			return fail(err)
		}
		sent, e := c.send(ctx, linkcore.VideoAction{Action: "tap", Point: key}, nil, 0)
		if e != nil {
			return fail(e)
		}
		stroke := sent.(actionResult)
		if stroke.Sent == nil || !*stroke.Sent {
			stroke.Taps = result.Taps
			return stroke, nil
		}
		result.Sent = stroke.Sent
		result.Taps++
		result.releasedAt = stroke.releasedAt
		if p.Point != nil || i == len(p.Value) || i == len(p.Value)-1 && p.Candidate == "" {
			result.Outcome = "sent"
			return result, nil
		}
		o, e = c.phoneRead(ctx, o, stroke.releasedAt, layout)
		if e != nil {
			return fail(e)
		}
	}
}
