package main

import (
	"context"
	"errors"
	"math"
	"strings"
	"time"
	"unicode"
)

const (
	cols = 96
	rows = 192
)

var (
	errStale     = errors.New("stale_screen")
	errVision    = errors.New("recognition_failed")
	errAmbiguous = errors.New("ambiguous_target")
	errMissing   = errors.New("target_missing")
	errParams    = errors.New("invalid_params")
	errTimeout   = errors.New("observation_timeout")
)

type grid [cols * rows]byte
type rect [4]float64

type element struct {
	Index      int     `json:"index,omitempty"`
	Parent     int     `json:"parent,omitempty"`
	Identifier string  `json:"identifier,omitempty"`
	Role       string  `json:"role,omitempty"`
	Disabled   bool    `json:"disabled,omitempty"`
	Secure     bool    `json:"secure,omitempty"`
	Focused    bool    `json:"focused,omitempty"`
	Selected   bool    `json:"selected,omitempty"`
	Text       string  `json:"text"`
	Bounds     rect    `json:"bounds"`
	Confidence float64 `json:"confidence,omitempty"`
}

type observation struct {
	Revision   uint64    `json:"revision,omitempty"`
	Confirmed  time.Time `json:"confirmed_at,omitzero"`
	Source     string    `json:"source"`
	Generation uint64    `json:"generation"`
	Frame      uint64    `json:"frame,omitempty"`
	Received   time.Time `json:"received_at"`
	Width      int       `json:"width"`
	Height     int       `json:"height"`
	Items      []element `json:"items"`
	grid       grid
	settledAt  time.Time
	focus      *controlFocus
}

type selector struct {
	Identifier string `json:"identifier,omitempty"`
	Label      string `json:"label,omitempty"`
	Role       string `json:"role,omitempty"`
	Text       string `json:"text,omitempty"`
}

// The common case is already normalized. Keep those labels in place
// instead of allocating a slice and joining the same words on every read.
func normalized(s string) string {
	s = strings.TrimSpace(s)
	for i, r := range s {
		if r == ' ' {
			if i == 0 || s[i-1] != ' ' {
				continue
			}
		} else if !unicode.IsSpace(r) {
			continue
		}
		return strings.Join(strings.Fields(s), " ")
	}
	return s
}

func (q selector) valid() bool {
	if q.native() {
		return q.Text == "" && len(q.Role) <= 40 && len(q.Label)+len(q.Identifier) <= 1024 &&
			((q.Identifier != "" && q.Label == "" && normalized(q.Identifier) != "") || (q.Label != "" && q.Identifier == "" && normalized(q.Label) != ""))
	}
	return q.Role == "" && len(q.Text) <= 1024 && normalized(q.Text) != ""
}

func (q selector) native() bool { return q.Identifier != "" || q.Label != "" }

func (o *observation) find(q selector) []element {
	name := normalized(q.Text + q.Label)
	found := make([]element, 0)
	for _, item := range o.Items {
		if q.Role != "" && item.Role != q.Role {
			continue
		}
		if q.Identifier != "" && item.Identifier == q.Identifier || q.Identifier == "" && strings.EqualFold(normalized(item.Text), name) {
			found = append(found, item)
		}
	}
	return found
}

func (o *observation) unique(q selector) (element, error) {
	found := o.find(q)
	if len(found) == 0 {
		return element{}, errMissing
	}
	if len(found) != 1 {
		return element{}, errAmbiguous
	}
	return found[0], nil
}

func (b rect) center() []float64 { return []float64{b[0] + b[2]/2, b[1] + b[3]/2} }

func (o *observation) fresh() bool {
	now := time.Now()
	return fresh(o.Received, now) || fresh(o.Confirmed, now)
}

func fresh(at, now time.Time) bool {
	age := now.Sub(at)
	return age >= 0 && age <= 2*time.Second
}

// A changed screen or a changed target invalidates the coordinates. Compare
// the full screen and the target separately so even a single reordered row
// can prevent dispatch. Ignore small compression differences.
func (g *grid) changed(h *grid, box rect) bool {
	x0 := max(0, int(math.Floor(box[0]*cols))-1)
	y0 := max(0, int(math.Floor(box[1]*rows))-1)
	x1 := min(cols, int(math.Ceil((box[0]+box[2])*cols))+1)
	y1 := min(rows, int(math.Ceil((box[1]+box[3])*rows))+1)
	if x0 >= x1 || y0 >= y1 {
		return true
	}
	limit := max(2, (x1-x0)*(y1-y0)/80)
	for y := y0; y < y1; y++ {
		for x := x0; x < x1; x++ {
			i := y*cols + x
			d := int(g[i]) - int(h[i])
			if d > 16 || d < -16 {
				limit--
				if limit == 0 {
					return true
				}
			}
		}
	}
	return false
}

func (o *observation) sameSurface(next *observation) bool {
	return o != nil && next != nil && o.Generation == next.Generation && o.focus == next.focus &&
		o.Width == next.Width && o.Height == next.Height && o.Frame <= next.Frame
}

func (o *observation) sameScreen(next *observation) bool {
	return o.sameSurface(next) && !o.grid.changed(&next.grid, rect{0, 0, 1, 1})
}

func (c *controller) unchanged(o *observation, target rect) bool {
	if c.native {
		return o.Generation == c.generation && o.Source == "accessibility" && fresh(o.Received, time.Now())
	}
	s, err := c.display.sample(c.generation)
	if err != nil {
		return false
	}
	defer s.release()
	s.screen.limitTo(o.focus)
	return o.fresh() && o.sameScreen(&s.screen) &&
		(target == rect{} || !o.grid.changed(&s.screen.grid, target))
}

// In live mode all visual requests share the worker's current recognition.
func (c *controller) observe(ctx context.Context, after time.Time) (*observation, error) {
	if c.live != nil {
		return c.live.read(after)
	}
	for {
		if ctx.Err() != nil {
			return nil, errTimeout
		}
		s, err := c.display.sample(c.generation)
		if err != nil {
			return nil, err
		}
		if !s.screen.Received.After(after) {
			s.release()
			if !delay(ctx, 35*time.Millisecond) {
				return nil, errTimeout
			}
			continue
		}
		err = s.recognize()
		s.release()
		if err != nil {
			return nil, err
		}
		if ctx.Err() != nil {
			return nil, errTimeout
		}
		if !s.screen.fresh() {
			after = s.screen.Received
			continue
		}
		return &s.screen, nil
	}
}

func delay(ctx context.Context, duration time.Duration) bool {
	select {
	case <-ctx.Done():
		return false
	case <-time.After(duration):
		return true
	}
}

// In feedback mode the command loop is the only reader of live updates.
// Wake an expectation as soon as new evidence arrives, including when a
// recognition pass finished just after the previous lookup.
func (c *controller) waitForObservation(ctx context.Context, q selector, limit time.Duration) bool {
	if c.feedback == "" || q.native() {
		return delay(ctx, limit)
	}
	select {
	case <-ctx.Done():
		return false
	case <-c.live.updates:
	case <-time.After(limit):
	}
	return ctx.Err() == nil
}

func (c *controller) wait(ctx context.Context, q selector, after time.Time, timeout time.Duration) (*observation, element, error) {
	ctx, stop := context.WithTimeout(ctx, timeout)
	defer stop()
	for {
		o, err := c.query(ctx, q, after)
		if err == errStale {
			if c.waitForObservation(ctx, q, 80*time.Millisecond) {
				continue
			}
			return nil, element{}, errTimeout
		}
		if err != nil {
			return nil, element{}, err
		}
		el, err := o.unique(q)
		if err == nil && c.unchanged(o, el.Bounds) {
			return o, el, nil
		}
		if err == errAmbiguous {
			return nil, element{}, err
		}
		after = o.Received
		if !c.waitForObservation(ctx, q, 120*time.Millisecond) {
			return nil, element{}, errTimeout
		}
	}
}
