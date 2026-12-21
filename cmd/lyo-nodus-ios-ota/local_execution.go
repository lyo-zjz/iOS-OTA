package main

import (
	"context"
	"errors"
	"math"
	"strings"
	"time"

	"github.com/zjz-connect/ios-ota/internal/linkcore"
)

// A goal names a visible page and a desired result. Only this short-lived
// client has the pixels, the decision and the exclusive input lease.
type goalPage struct {
	Revision  uint64 `json:"revision"`
	Anchor    string `json:"anchor"`
	TimeoutMS *int   `json:"timeout_ms,omitempty"`
}

func (p goalPage) budget() (time.Duration, error) {
	if p.Revision == 0 || !goalLabel(p.Anchor) {
		return 0, errParams
	}
	if p.TimeoutMS == nil {
		return 20 * time.Second, nil
	}
	if *p.TimeoutMS < 100 || *p.TimeoutMS > 60000 {
		return 0, errParams
	}
	return time.Duration(*p.TimeoutMS) * time.Millisecond, nil
}

func goalLabel(s string) bool { return len(s) <= 256 && normalized(s) != "" }

func goalBound(n *int) int {
	if n == nil {
		return 6
	}
	if *n < 1 || *n > 12 {
		return 0
	}
	return *n
}

func sameGoalText(a, b string) bool { return strings.EqualFold(normalized(a), normalized(b)) }

func goalItem(o *observation, text string) (element, error) {
	item, err := o.unique(selector{Text: text})
	if err != nil {
		return element{}, err
	}
	if !usableLabel(item) {
		return element{}, errors.New("target_unavailable")
	}
	return item, nil
}

func usableLabel(el element) bool {
	b := el.Bounds
	return !el.Disabled && !el.Secure && el.Confidence >= .65 && normalized(el.Text) != "" &&
		b[0] >= 0 && b[1] >= 0 && b[2] > 0 && b[3] > 0 && b[0]+b[2] <= 1 && b[1]+b[3] <= 1
}

type goalResult struct {
	Completed  int           `json:"completed,omitempty"`
	Outcome    string        `json:"outcome"`
	Sent       *bool         `json:"sent"`
	Verified   bool          `json:"verified"`
	Reason     string        `json:"reason,omitempty"`
	Swipes     int           `json:"swipes"`
	Taps       int           `json:"taps"`
	Match      *element      `json:"match,omitempty"`
	View       *feedbackView `json:"view,omitempty"`
	ResponseMS int64         `json:"response_ms"`
	Timing     inputTiming   `json:"timing"`
}

type localExecution struct {
	c       *controller
	page    goalPage
	heading element
	screen  *observation
	release time.Time
	touch   time.Duration
	result  goalResult
}

func (c *controller) runGoal(ctx context.Context, r rpcRequest) (any, error) {
	started := time.Now()
	var job localExecution
	job.c = c
	old := c.presented
	var route navigation
	var run func(context.Context, *localExecution) (element, error)
	switch r.Method {
	case "locate", "open":
		var p listGoal
		if !strictObject(r.Params, &p) || !p.valid(r.Method) {
			return nil, errParams
		}
		job.page, run = p.goalPage, p.run
	case "navigate":
		if err := route.parse(r); err != nil {
			return nil, err
		}
		if route.previous != nil {
			old = route.previous.screen
		}
		job.page, run = route.goalPage, route.run
	case "adjust":
		var p adjustGoal
		if !strictObject(r.Params, &p) || !p.valid() {
			return nil, errParams
		}
		job.page, run = p.goalPage, p.run
	default:
		return nil, errMethod
	}
	budget, err := job.page.budget()
	if err != nil {
		return nil, err
	}
	if c.live.focus.Load() != nil {
		return nil, errors.New("full_view_required")
	}
	if old == nil || old.Revision != job.page.Revision {
		return nil, errStale
	}

	deadline := started.Add(budget)
	if route.previous != nil {
		deadline = route.previous.deadline
		if !time.Now().Before(deadline) {
			return nil, errTimeout
		}
	}
	ctx, cancel := context.WithDeadline(ctx, deadline)
	defer cancel()
	job.screen, err = c.live.current(ctx)
	if err != nil {
		return nil, err
	}
	if !old.sameSurface(job.screen) || job.screen.Revision < old.Revision {
		return nil, errStale
	}
	// A new minute in the status bar need not invalidate the list below
	// the heading. A changed list, shifted title or different page does.
	title, ok := sameLabel(old, job.screen, selector{Text: job.page.Anchor})
	if !ok || !usableLabel(title) {
		return nil, errors.New("heading_unavailable")
	}
	job.heading = title
	if old.Revision != job.screen.Revision {
		if route.previous != nil {
			return nil, errStale
		}
		region, different := changes(old, job.screen)
		if different && region.bottom > title.Bounds[1] {
			return nil, errStale
		}
	}

	result := &job.result
	result.Outcome = "not_sent"
	result.Sent = new(false)
	match, err := run(ctx, &job)
	finished := time.Now()
	if err == nil && ctx.Err() == nil {
		result.Outcome = "done"
		result.Verified = true
		result.Match = &match
	} else if ctx.Err() != nil {
		result.Reason = "cancelled"
		if errors.Is(ctx.Err(), context.DeadlineExceeded) {
			result.Reason = "goal_timeout"
		}
	} else {
		result.Reason = err.Error()
	}
	// Never encode intermediate frames. A failed final lookup does not
	// invalidate a dispatch receipt or authorize another touch.
	if result.Verified && route.More {
		key, _ := requestKey(r.ID)
		c.continuation = &navigationLink{key: key, screen: job.screen, visited: route.visited, deadline: deadline}
	} else if ctx.Err() == nil && result.Outcome != "unknown" {
		if c.feedback == "text" && c.live.sameFrame(job.screen) {
			result.View = job.screen.textView()
			c.presented = job.screen
		} else if s, e := c.live.checkedSample(job.release); e == nil {
			if s.screen.Revision == job.screen.Revision {
				result.View = s.feedbackView(c.feedback)
				if result.View != nil {
					c.presented = &s.screen
				}
			}
			s.release()
		}
	}
	result.Timing.TouchMS = job.touch.Milliseconds()
	result.Timing.ObservationMS = max(0, finished.Sub(started).Milliseconds()-result.Timing.TouchMS)
	result.Timing.FeedbackMS = time.Since(finished).Milliseconds()
	result.ResponseMS = time.Since(started).Milliseconds()
	return *result, nil
}

func (j *localExecution) content() rect {
	top := j.heading.Bounds[1] + j.heading.Bounds[3]
	return rect{0, top, 1, 1 - top}
}

func (j *localExecution) onPage() error {
	title, err := goalItem(j.screen, j.page.Anchor)
	if err != nil {
		return errors.New("heading_unavailable")
	}
	first, last := j.heading.Bounds.center(), title.Bounds.center()
	if math.Abs(first[0]-last[0]) > 1.0/cols || math.Abs(first[1]-last[1]) > 1.0/rows {
		return errors.New("heading_moved")
	}
	return nil
}

// Send at most one touch. The next decision is impossible until both a
// release and newer, settled pixels have arrived on the original session.
func (j *localExecution) act(ctx context.Context, action linkcore.VideoAction) error {
	if action.Validate() != nil {
		return errParams
	}
	prev := j.screen
	if !j.c.live.sameFrame(prev) {
		if err := j.c.checkRevision(&prev.Revision, action.Point); err != nil {
			return err
		}
	}
	start := time.Now()
	r, err := j.c.send(ctx, action, nil, 0)
	j.touch += time.Since(start)
	if err != nil {
		return err
	}
	j.result.Sent = r.Sent
	if r.Sent == nil || !*r.Sent || r.releasedAt.IsZero() {
		j.result.Outcome = "unknown"
		return errors.New("receipt_unavailable")
	}
	j.release = r.releasedAt
	var hold time.Duration
	if action.Action == "swipe" {
		j.result.Swipes++
		hold = visionInterval
	} else {
		j.result.Taps++
		released := j.release
		j.c.live.tapRelease.Store(&released)
		defer j.c.live.tapRelease.Store(nil)
		// The decoder may have received the first eligible picture just
		// before the command loop picked up the release receipt.
		select {
		case j.c.tapFrames <- struct{}{}:
		default:
		}
	}
	j.result.Outcome = "unknown"
	return j.advance(ctx, hold)
}

// Reuse only a previously checked, full-screen observation from this goal.
// Newer frames still take the full pixel comparison path.
func (l *liveFeed) sameFrame(o *observation) bool {
	v := l.display
	v.mu.Lock()
	defer v.mu.Unlock()
	current := l.stable.Load()
	return current != nil && o.Revision != 0 && current.Revision == o.Revision &&
		o.Generation == l.generation && current.Generation == l.generation &&
		o.focus == nil && current.focus == nil && l.focus.Load() == nil &&
		v.decoder != nil && v.width == o.Width && v.height == o.Height &&
		o.Frame == v.last.Sequence && o.Received.Equal(v.last.ReceivedAt) && o.fresh()
}

func (j *localExecution) advance(ctx context.Context, hold time.Duration) error {
	prev := j.screen
	s := j.c.live.settledSample(ctx, prev.Revision, j.release, hold, j.release.Add(5*time.Second))
	if s == nil {
		return errTimeout
	}
	s.release()
	if !prev.sameSurface(&s.screen) || prev.Frame >= s.screen.Frame {
		return errStale
	}
	j.screen = &s.screen
	j.result.Outcome = "sent"
	return nil
}
