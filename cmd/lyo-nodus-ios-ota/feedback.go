package main

import (
	"context"
	"math"
	"time"
)

const feedbackWait = 1500 * time.Millisecond

// Only requested replies carry screen contents. Keep one representation,
// with coordinates normalized to the full live picture.
type feedbackView struct {
	Revision uint64    `json:"revision"`
	Frame    uint64    `json:"frame"`
	Received time.Time `json:"received_at"`
	Items    [][3]any  `json:"items,omitempty"`
	JPEG     []byte    `json:"jpeg,omitempty"`
}

// The observer continues to invalidate and replace the current state while
// the agent thinks. Updates only wake this wait. Never act on queued pixels.
func (c *controller) nextView(ctx context.Context, before uint64, after time.Time) *feedbackView {
	deadline := after.Add(feedbackWait)
	if after.IsZero() {
		deadline = time.Now().Add(feedbackWait)
	}
	timer := time.NewTimer(time.Until(deadline))
	defer timer.Stop()
	for ctx.Err() == nil {
		known := c.live.stable.Load()
		if known != nil && known.Revision > before && known.Received.After(after) {
			s, err := c.live.checkedSample(after)
			if err == nil {
				view := s.feedbackView(c.feedback)
				s.release()
				if c.live.stable.Load() == known && ctx.Err() == nil {
					return view
				}
			}
		}
		select {
		case <-ctx.Done():
			return nil
		case <-c.live.stopped:
			return nil
		case <-timer.C:
			return nil
		case <-c.live.updates:
		}
	}
	return nil
}

func (s *imageSample) feedbackView(format string) *feedbackView {
	o := &s.screen
	view := &feedbackView{Revision: o.Revision, Frame: o.Frame, Received: o.Received}
	if format == "image" {
		data, err := s.scaledJPEG(960)
		if err != nil {
			return nil
		}
		view.JPEG = data
		return view
	}
	view.Items = make([][3]any, 0, len(o.Items))
	for _, e := range o.Items {
		if e.Secure || e.Disabled || e.Confidence < 0.5 || normalized(e.Text) == "" {
			continue
		}
		p := e.Bounds.center()
		view.Items = append(view.Items, [3]any{e.Text, math.Round(p[0]*10000) / 10000, math.Round(p[1]*10000) / 10000})
	}
	return view
}
