package main

import (
	"context"
	"math"
	"time"
)

const feedbackWait = 1500 * time.Millisecond

func (l *liveFeed) readingBudget() time.Duration {
	if l.pictures {
		// Instruments can spend up to six seconds delivering one PNG.
		return 6*time.Second + feedbackWait
	}
	return feedbackWait
}

// Wait for a usable current reading without publishing it or encoding
// a preview. A pending recognition can complete during this request.
func (l *liveFeed) current(ctx context.Context) (*observation, error) {
	return l.waitReading(ctx, 0, time.Time{}, nil)
}

func (l *liveFeed) waitReading(ctx context.Context, revision uint64, after time.Time, accept func(*observation) bool) (*observation, error) {
	wait, stop := context.WithTimeout(ctx, l.readingBudget())
	defer stop()
	for wait.Err() == nil {
		known := l.stable.Load()
		if known != nil && known.Revision > revision && known.Received.After(after) {
			if o, err := l.read(after); err == nil && o.Revision > revision && (accept == nil || accept(o)) {
				return o, nil
			}
		}
		select {
		case <-wait.Done():
			return nil, errTimeout
		case <-l.stopped:
			return nil, errStale
		case <-l.updates:
		}
	}
	return nil, errTimeout
}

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
	return c.settledView(ctx, before, after, 0)
}

func (c *controller) settledView(ctx context.Context, before uint64, after time.Time, hold time.Duration) *feedbackView {
	deadline := after.Add(c.live.readingBudget())
	if after.IsZero() {
		deadline = time.Now().Add(c.live.readingBudget())
	}
	for {
		s := c.live.settledSample(ctx, before, after, hold, deadline)
		if s == nil {
			return nil
		}
		view := s.feedbackView(c.feedback)
		s.release()
		known := c.live.stable.Load()
		if known != nil && known.Revision == s.screen.Revision && ctx.Err() == nil {
			if view != nil {
				c.presented = &s.screen
			}
			return view
		}
		if !time.Now().Before(deadline) {
			return nil
		}
	}
}

// Intermediate local decisions use the same release and settling checks as
// feedback, without serializing text or encoding a picture after every step.
// The caller owns the returned sample.
func (l *liveFeed) settledSample(ctx context.Context, before uint64, after time.Time, hold time.Duration, deadline time.Time) *imageSample {
	for ctx.Err() == nil {
		wake := deadline
		known := l.stable.Load()
		if known != nil && known.Revision > before && known.Received.After(after) {
			// A network pause between motion and lift can look settled. Do
			// not retain the frame while waiting for the next recognition.
			until := known.settledAt.Add(hold)
			if hold > 0 && time.Now().Before(until) {
				if until.Before(wake) {
					wake = until
				}
			} else if s, err := l.checkedSample(after); err == nil {
				if l.stable.Load() == known && ctx.Err() == nil {
					return s
				}
				s.release()
			}
		}
		if !time.Now().Before(deadline) {
			return nil
		}
		select {
		case <-ctx.Done():
			return nil
		case <-l.stopped:
			return nil
		case <-time.After(time.Until(wake)):
		case <-l.updates:
		}
	}
	return nil
}

func (s *imageSample) feedbackView(format string) *feedbackView {
	o := &s.screen
	if format == "image" {
		data, err := s.scaledJPEG(960)
		if err != nil {
			return nil
		}
		return &feedbackView{Revision: o.Revision, Frame: o.Frame, Received: o.Received, JPEG: data}
	}
	return o.textView()
}

func (o *observation) textView() *feedbackView {
	view := &feedbackView{Revision: o.Revision, Frame: o.Frame, Received: o.Received}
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
