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
	if c.pictures != nil {
		if err := c.reservePicture(ctx, action); err != nil {
			return linkcore.Response{}, err
		}
		defer c.pictures.release(action.Action != "tree" && action.Action != "launch.tree")
	}
	reply, err := c.requestControl(ctx, action)
	if err == nil && c.pictures != nil {
		switch action.Action {
		case "touch.down":
			c.pictures.held = true
		case "touch.up":
			c.pictures.held = false
		}
	}
	return reply, err
}

func (c *controller) requestControl(ctx context.Context, action linkcore.VideoAction) (linkcore.Response, error) {
	if ctx.Err() != nil {
		return linkcore.Response{}, errTimeout
	}
	select {
	case <-ctx.Done():
		return linkcore.Response{}, errTimeout
	case c.actions <- action:
		if action.Action != "tree" && action.Action != "screenshot" && action.Action != "launch.tree" {
			c.presented = nil
		}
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

// The path stays in this process. Native stills never start DisplayService.
func (c *controller) still(ctx context.Context, output string) (any, error) {
	reply, err := c.exchange(ctx, linkcore.VideoAction{Action: "screenshot"})
	if err != nil {
		return nil, err
	}
	received := time.Now().UTC()
	if reply.ImageBytes != len(reply.ScreenshotPNG) || reply.ImageBytes <= 0 {
		return nil, errors.New("capture_invalid_image")
	}
	image := reply.ScreenshotPNG
	if output != "" {
		w, h, err := linkcore.SaveScreenshot(output, image)
		if err != nil {
			return nil, errors.New("frame_export_failed")
		}
		return map[string]any{"generation": c.generation, "received_at": received, "image_bytes": len(image), "width": w, "height": h}, nil
	}
	w, h, err := linkcore.ScreenshotSize(image)
	if err != nil {
		return nil, errors.New("capture_invalid_image")
	}
	o := &observation{Source: "screenshot", Generation: c.generation, Received: received, Width: w, Height: h}
	if err = o.recognize(nil, image); err != nil {
		return nil, err
	}
	if ctx.Err() != nil {
		return nil, errTimeout
	}
	return o, nil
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

// A launch is idempotent with respect to the visible page. Its readiness
// proof is the foreground process plus a unique native control on that page.
func (c *controller) launch(ctx context.Context, raw []byte) (any, error) {
	var p struct {
		Bundle string `json:"bundle_identifier"`
		actionCheck
	}
	if !strictObject(raw, &p) {
		return nil, errParams
	}
	action := linkcore.VideoAction{Action: "launch", BundleIdentifier: p.Bundle}
	timeout, err := p.duration()
	visual := p.Expect != nil && !p.Expect.native()
	if err != nil || !action.ValidInput(false) || p.Expect == nil && p.Timeout != 0 ||
		p.Expect != nil && (!p.Expect.valid() || visual && c.feedback == "") {
		return nil, errParams
	}
	if c.feedback != "" && c.live.focus.Load() != nil {
		c.setFocus(nil)
	}
	if visual {
		before, err := c.live.current(ctx)
		if err != nil {
			return nil, err
		}
		if len(before.find(*p.Expect)) != 0 {
			return nil, errors.New("already_visible")
		}
	}
	reply, err := c.exchange(ctx, action)
	result := actionResult{Outcome: "unknown", Reason: "receipt_unavailable"}
	if err != nil && reply.Input != nil && reply.Input.Outcome == "not_sent" {
		return nil, err
	}
	if err != nil || reply.Input == nil || reply.Input.Outcome != "sent" || reply.Input.At.IsZero() {
		if reply.ErrorCode != "" {
			result.Reason = reply.ErrorCode
		}
		return result, nil
	}
	result.Sent = new(true)
	if visual {
		return c.verify(ctx, result, p.Expect, timeout, reply.Input.At), nil
	}
	result.releasedAt = reply.Input.At
	if p.Expect == nil {
		result.Outcome = "sent"
		result.Reason = ""
		return result, nil
	}
	until, stop := context.WithTimeout(ctx, timeout)
	defer stop()
	result.Reason = "launch_unverified"
	for until.Err() == nil {
		current, e := c.exchange(until, linkcore.VideoAction{Action: "launch.tree"})
		if e == nil && current.Tree != nil && current.Tree.Received.After(reply.Input.At) && fresh(current.Tree.Received, time.Now()) {
			o := nativeItems(current.Tree, observation{Generation: c.generation, Width: int(current.Tree.Width), Height: int(current.Tree.Height)})
			target, err := o.unique(*p.Expect)
			if err == nil && !target.Secure {
				return c.verified(result, o, target), nil
			}
			if err == errAmbiguous {
				result.Reason = err.Error()
				break
			}
		}
		if e != nil {
			switch current.ErrorCode {
			case "launch_transition", "tree_changed", "tree_refused", "tree_root_changed", "tree_incomplete":
			default:
				if current.ErrorCode != "" {
					result.Reason = current.ErrorCode
				}
				return result, nil
			}
		}
		if !delay(until, 75*time.Millisecond) {
			break
		}
	}
	return result, nil
}
