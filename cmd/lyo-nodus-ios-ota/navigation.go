package main

import (
	"context"
	"encoding/json"
	"errors"
	"math"
	"time"

	"github.com/zjz-connect/ios-ota/internal/linkcore"
)

const maxRoute = 8

type navigationLink struct {
	key      string
	screen   *observation
	visited  []string
	deadline time.Time
}

type navigation struct {
	goalPage
	Path     []string `json:"path"`
	More     bool     `json:"more,omitempty"`
	previous *navigationLink
	visited  []string
}

func (n *navigation) parse(r rpcRequest) error {
	if r.previous != nil {
		var part struct {
			After json.RawMessage `json:"after"`
			Path  []string        `json:"path"`
			More  bool            `json:"more,omitempty"`
		}
		if !strictObject(r.Params, &part) {
			return errParams
		}
		key, ok := requestKey(part.After)
		if !ok || key != r.previous.key {
			return errStale
		}
		n.previous, n.visited = r.previous, r.previous.visited
		n.goalPage = goalPage{Revision: n.previous.screen.Revision, Anchor: n.visited[len(n.visited)-1]}
		n.Path, n.More = part.Path, part.More
	} else {
		if !strictObject(r.Params, n) {
			return errParams
		}
		n.visited = []string{n.Anchor}
	}
	count := len(n.visited) - 1 + len(n.Path)
	if len(n.Path) == 0 || count > maxRoute || n.More && count == maxRoute {
		return errParams
	}
	for _, name := range n.Path {
		if !goalLabel(name) {
			return errParams
		}
		for _, earlier := range n.visited {
			if sameGoalText(name, earlier) {
				return errParams
			}
		}
		n.visited = append(n.visited, name)
	}
	return nil
}

// A path names pages, never coordinates. Resolve each row only after
// observing the heading of the page that contains it.
func (n navigation) run(ctx context.Context, j *localExecution) (element, error) {
	for _, name := range n.Path {
		if j.heading.Bounds.center()[1] > .25 {
			return element{}, errors.New("heading_unavailable")
		}
		row, err := goalItem(j.screen, name)
		if err != nil {
			return element{}, err
		}
		if !containsLabel(j.content(), row.Bounds) {
			return element{}, errors.New("target_outside_area")
		}
		if err := j.act(ctx, linkcore.VideoAction{Action: "tap", Point: row.Bounds.center()}); err != nil {
			return element{}, err
		}
		for {
			title, err := goalItem(j.screen, name)
			if err != nil && err != errMissing {
				return element{}, err
			}
			if err == nil && title.Bounds.center()[1] <= .25 && title.Bounds[1]+title.Bounds[3] <= row.Bounds[1] && j.headingLeft() {
				j.heading = title
				j.result.Completed++
				break
			}
			// A transient highlight may settle before navigation. Observe only.
			if err := j.advance(ctx, 0); err != nil {
				return element{}, err
			}
		}
	}
	return j.heading, nil
}

func (j *localExecution) headingLeft() bool {
	old := j.heading.Bounds.center()
	for _, item := range j.screen.Items {
		if sameGoalText(j.heading.Text, item.Text) {
			pos := item.Bounds.center()
			if math.Abs(pos[0]-old[0]) <= 1.0/cols && math.Abs(pos[1]-old[1]) <= 1.0/rows {
				return false
			}
		}
	}
	return true
}
