package main

import (
	"context"
	"errors"
	"math"
	"slices"
	"strings"
	"time"

	"github.com/zjz-connect/ios-ota/internal/linkcore"
)

type listGoal struct {
	goalPage
	Text      string    `json:"text"`
	Direction string    `json:"direction,omitempty"`
	MaxSwipes *int      `json:"max_swipes,omitempty"`
	Area      []float64 `json:"area,omitempty"`
	Expect    *selector `json:"expect,omitempty"`
}

func (p listGoal) valid(method string) bool {
	if !goalLabel(p.Text) || sameGoalText(p.Anchor, p.Text) || p.Area != nil && !validRegion(p.Area) {
		return false
	}
	switch p.Direction {
	case "":
		if p.MaxSwipes != nil {
			return false
		}
	case "up", "down":
		if goalBound(p.MaxSwipes) == 0 {
			return false
		}
	default:
		return false
	}
	if method == "locate" {
		return p.Expect == nil
	}
	return p.Expect != nil && p.Expect.valid() && !p.Expect.native() && !sameGoalText(p.Expect.Text, p.Text) && !sameGoalText(p.Expect.Text, p.Anchor)
}

func (p listGoal) run(ctx context.Context, j *localExecution) (element, error) {
	box := j.content()
	if p.Area != nil {
		if p.Area[1] < box[1] {
			return element{}, errors.New("area_overlaps_heading")
		}
		box = rect(p.Area)
	}
	var seen [][]string
	for {
		if err := j.onPage(); err != nil {
			return element{}, err
		}
		target, err := goalItem(j.screen, p.Text)
		if err == nil {
			if !containsLabel(box, target.Bounds) {
				return element{}, errors.New("target_outside_area")
			}
			if p.Expect == nil {
				return target, nil
			}
			return j.openRow(ctx, target, *p.Expect)
		}
		if err != errMissing || p.Direction == "" {
			return element{}, err
		}
		if j.result.Swipes >= goalBound(p.MaxSwipes) {
			return element{}, errors.New("swipe_limit")
		}
		action, names, err := listSwipe(j.screen, box, p.Direction)
		if err != nil {
			return element{}, err
		}
		for _, old := range seen {
			if slices.EqualFunc(old, names, strings.EqualFold) {
				return element{}, errors.New("no_list_progress")
			}
		}
		seen = append(seen, names)
		if err = j.act(ctx, action); err != nil {
			return element{}, err
		}
	}
}

func (j *localExecution) openRow(ctx context.Context, target element, expect selector) (element, error) {
	if len(j.screen.find(expect)) > 0 {
		return element{}, errors.New("already_visible")
	}
	if err := j.act(ctx, linkcore.VideoAction{Action: "tap", Point: target.Bounds.center()}); err != nil {
		return element{}, err
	}
	// A highlight can settle before navigation finishes. Only read again.
	for {
		match, err := goalItem(j.screen, expect.Text)
		if err != errMissing {
			return match, err
		}
		s := j.c.live.settledSample(ctx, j.screen.Revision, j.release, 0, j.release.Add(5*time.Second))
		if s == nil {
			return element{}, errTimeout
		}
		s.release()
		if !j.screen.sameSurface(&s.screen) {
			return element{}, errStale
		}
		j.screen = &s.screen
	}
}

func containsLabel(box, b rect) bool {
	return b[0] >= box[0] && b[1] >= box[1] &&
		b[0]+b[2] <= box[0]+box[2] && b[1]+b[3] <= box[1]+box[3]
}

// Estimate the row spacing on this picture. Two labels on one line count
// as one row for geometry. Retain both names to distinguish list states.
func listSwipe(o *observation, box rect, direction string) (linkcore.VideoAction, []string, error) {
	type row struct {
		text      string
		y, height float64
	}
	items := make([]row, 0, len(o.Items))
	for _, el := range o.Items {
		if usableLabel(el) && containsLabel(box, el.Bounds) {
			items = append(items, row{normalized(el.Text), el.Bounds[1] + el.Bounds[3]/2, el.Bounds[3]})
		}
	}
	if len(items) < 4 {
		return linkcore.VideoAction{}, nil, errors.New("list_unclear")
	}
	slices.SortFunc(items, func(a, b row) int {
		if a.y < b.y {
			return -1
		}
		if a.y > b.y {
			return 1
		}
		return strings.Compare(a.text, b.text)
	})
	first, last := items[0].y, items[0].y
	gaps := make([]float64, 0, len(items)-1)
	names := make([]string, len(items))
	for i, el := range items {
		names[i] = el.text
		if gap := el.y - last; gap >= max(2.0/rows, el.height/2) {
			gaps = append(gaps, gap)
			last = el.y
		}
	}
	if len(gaps) < 3 {
		return linkcore.VideoAction{}, nil, errors.New("list_unclear")
	}
	// Keep both ends inside observed content and leave overlap between
	// successive pages. The action is measured again after each release.
	span := last - first
	distance := math.Min(5.6*medianY(gaps), span*.46)
	middle := (first + last) / 2
	from, to := middle+distance/2, middle-distance/2
	if direction == "up" {
		from, to = to, from
	}
	x := box[0] + box[2]/2
	return linkcore.VideoAction{Action: "swipe", From: []float64{x, from}, To: []float64{x, to}, DurationMS: 390}, names, nil
}
