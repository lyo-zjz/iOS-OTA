package main

import (
	"context"
	"errors"
	"strings"
)

type inputTiming struct {
	TouchMS       int64 `json:"touch_ms"`
	ObservationMS int64 `json:"observation_ms"`
	FeedbackMS    int64 `json:"feedback_ms"`
}

// The same memory as the whole-screen grid, concentrated on the
// editor. A narrow letter and its advancing caret occupy distinct columns.
const (
	editorCols = cols * 8
	editorRows = rows / 8
)

type editorStrip [editorCols * editorRows]byte

func (k phoneLayout) readStrip(s *imageSample, into *editorStrip) bool {
	b := textBand{k.draftTop(), k.lettersTop()}
	if f := s.screen.focus; f != nil {
		b.top = max(b.top, f.Area[1])
		b.bottom = min(b.bottom, f.Area[1]+f.Area[3])
	}
	return s.lumaBand(into[:], editorCols, editorRows, b)
}

func (old *editorStrip) changed(current *editorStrip, focus *controlFocus) bool {
	left, right := 0, editorCols
	if focus != nil {
		left = int(focus.Area[0] * editorCols)
		right = min(editorCols, int((focus.Area[0]+focus.Area[2])*editorCols))
	}
	// Ignore isolated codec changes and any single caret-width stroke.
	first := editorCols
	for x := left; x < right; x++ {
		n := 0
		for i := x; i < len(current); i += editorCols {
			d := int(old[i]) - int(current[i])
			if d > 28 || d < -28 {
				n++
			}
		}
		if n >= 2 {
			first = min(first, x)
			if x-first >= 6 {
				return true
			}
		}
	}
	return false
}

func sameKeyboardSurface(a, b *observation) bool {
	return a != nil && b != nil && a.Generation == b.Generation && a.focus == b.focus &&
		a.Width == b.Width && a.Height == b.Height && a.Frame <= b.Frame
}

// A word boundary needs an actual, changed draft. Text in the candidate
// strip or an earlier line of the conversation cannot satisfy the check.
func (k phoneLayout) draftEcho(before, now *observation, suffix string) bool {
	found := false
	for _, item := range now.Items {
		y := item.Bounds.center()[1]
		if item.Secure || item.Disabled || item.Confidence < .68 || y < k.draftTop() || y >= k.draftBottom() ||
			!strings.HasSuffix(strings.Join(strings.Fields(item.Text), ""), suffix) || !before.grid.changed(&now.grid, item.Bounds) {
			continue
		}
		if found {
			return false
		}
		found = true
	}
	return found
}

// Only the editor and suggestion strip may change. The three rows are
// checked against the observed layout, including the next key. Wait out a
// key preview without treating it as a successful edit.
func (k phoneLayout) progress(layout, before, now *observation, anchor rect, next []float64) (bool, error) {
	if !sameKeyboardSurface(layout, now) || !sameKeyboardSurface(before, now) || before.Frame >= now.Frame || len(next) != 2 ||
		layout.grid.changed(&now.grid, anchor) {
		return false, errStale
	}
	if f := layout.focus; f != nil && !f.admits(layout, next) {
		return false, errors.New("control_outside_focus")
	}
	start := k.draftTop()
	if start > 0 && layout.grid.changed(&now.grid, rect{0, 0, 1, start}) {
		return false, errStale
	}
	for _, y := range k.ys {
		if layout.grid.changed(&now.grid, rect{0, y - .4*k.height, 1, .8 * k.height}) {
			return false, nil
		}
	}
	// A language or keyboard-plane switch can preserve all letter rows.
	// Keep the space and mode row bound to the observed spelling too.
	if layout.grid.changed(&now.grid, rect{0, k.ys[2] + .56*k.height, 1, k.height}) {
		return false, errStale
	}
	cell := rect{next[0] - .38*k.pitch, next[1] - .37*k.height, .76 * k.pitch, .74 * k.height}
	return !layout.grid.changed(&now.grid, cell), nil
}

// Frames are coalesced wakeups, never cached evidence. A receipt, a
// sender report or another copy of the previous image cannot advance us.
func (e *phoneEntry) nextLetter(ctx context.Context, k phoneLayout, layout, before *observation, next []float64, strip *editorStrip) (*observation, error) {
	wait, stop := context.WithTimeout(ctx, feedbackWait)
	defer stop()
	c := e.c
	var updated editorStrip
	frame := before.Frame
	for wait.Err() == nil {
		s, err := c.display.sampleAfter(c.generation, frame)
		if err != nil {
			return nil, err
		}
		if s != nil {
			o := &s.screen
			frame = o.Frame
			if o.Received.After(e.result.releasedAt) {
				o.limitTo(c.live.focus.Load())
				ok, err := k.progress(layout, before, o, e.anchor, next)
				if ok && !k.readStrip(s, &updated) {
					err = errStale
				}
				s.release()
				if err != nil {
					return nil, err
				}
				if ok && strip.changed(&updated, o.focus) {
					*strip = updated
					return o, nil
				}
			} else {
				s.release()
			}
		}
		select {
		case <-wait.Done():
			return nil, errTimeout
		case <-c.live.stopped:
			return nil, errStale
		case <-c.frames:
		}
	}
	return nil, errTimeout
}
