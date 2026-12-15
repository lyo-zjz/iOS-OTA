package main

import (
	"context"
	"errors"
	"math"
	"time"

	"github.com/zjz-connect/ios-ota/internal/linkcore"
)

func (c *controller) query(ctx context.Context, q selector, after time.Time) (*observation, error) {
	if q.native() {
		return c.nativeRead(ctx, after)
	}
	if c.native {
		return nil, errParams
	}
	return c.observe(ctx, after)
}

// Only one outstanding request can own the reply slot. A timeout after
// dispatch closes this inner stream rather than lending a late result to the
// next request. The paired tunnel stays open.
func (c *controller) exchange(ctx context.Context, action linkcore.VideoAction) (linkcore.Response, error) {
	if ctx.Err() != nil {
		return linkcore.Response{}, errTimeout
	}
	select {
	case <-ctx.Done():
		return linkcore.Response{}, errTimeout
	case c.actions <- action:
	}
	select {
	case <-ctx.Done():
		c.abort()
		return linkcore.Response{}, errTimeout
	case reply := <-c.receipts:
		if reply.Generation != c.generation || reply.Event != "control_reply" {
			c.abort()
			return linkcore.Response{}, errStale
		}
		if !reply.OK {
			return reply, errors.New(reply.ErrorCode)
		}
		return reply, nil
	}
}

func (c *controller) nativeRead(ctx context.Context, after time.Time) (*observation, error) {
	var before *imageSample
	if !c.native {
		var err error
		before, err = c.display.sample(c.generation)
		if err != nil {
			return nil, err
		}
		before.release()
	}
	reply, err := c.exchange(ctx, linkcore.VideoAction{Action: "tree"})
	if err != nil {
		return nil, err
	}
	tree := reply.Tree
	if tree == nil || !tree.Received.After(after) {
		return nil, errStale
	}
	if c.native {
		if !fresh(tree.Received, time.Now()) {
			return nil, errStale
		}
		return nativeItems(tree, observation{Width: int(tree.Width), Height: int(tree.Height), Generation: c.generation}), nil
	}
	current, err := c.display.sample(c.generation)
	if err != nil {
		return nil, err
	}
	current.release()
	return readTree(tree, &before.screen, &current.screen)
}

func readTree(tree *linkcore.ControlTree, first, current *observation) (*observation, error) {
	if tree.Width <= 0 || tree.Height <= tree.Width ||
		math.Abs(tree.Width*float64(current.Height)/(tree.Height*float64(current.Width))-1) > 0.025 {
		return nil, errors.New("tree_geometry")
	}
	if !first.sameScreen(current) || tree.Received.Before(first.Received) || !fresh(tree.Received, time.Now()) {
		return nil, errStale
	}
	return nativeItems(tree, *current), nil
}

func nativeItems(tree *linkcore.ControlTree, result observation) *observation {
	result.Source = "accessibility"
	result.Received = tree.Received
	result.Confirmed = time.Time{}
	result.Items = make([]element, 0, len(tree.Nodes))
	for _, n := range tree.Nodes {
		result.Items = append(result.Items, element{Index: n.Index, Parent: n.Parent,
			Bounds: rect(n.Bounds), Role: n.Role, Identifier: n.Identifier, Text: n.Label, Disabled: n.Disabled,
			Selected: n.Selected, Focused: n.Focused, Secure: n.Secure})
	}
	return &result
}
