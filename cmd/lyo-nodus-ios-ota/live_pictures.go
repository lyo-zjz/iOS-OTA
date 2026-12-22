package main

import (
	"context"
	"errors"
	"time"

	"github.com/zjz-connect/ios-ota/internal/linkcore"
)

// Native input and Instruments pictures share one request/reply stream.
// Retire each response before handing the slot to another owner. The user
// may stop the session even while waiting for a slow device.
type livePictures struct {
	slot chan struct{}
	wake chan struct{}
	done chan struct{}
	held bool // protected by slot, from touch.down through touch.up
}

func newLivePictures() *livePictures {
	return &livePictures{slot: make(chan struct{}, 1), wake: make(chan struct{}, 1), done: make(chan struct{})}
}

func (p *livePictures) reserve(ctx context.Context) bool {
	select {
	case <-ctx.Done():
		return false
	case p.slot <- struct{}{}:
		return true
	}
}

func (p *livePictures) release(wake bool) {
	<-p.slot
	if wake {
		select {
		case p.wake <- struct{}{}:
		default:
		}
	}
}

func (c *controller) refreshPicture(ctx context.Context) error {
	r, err := c.requestControl(ctx, linkcore.VideoAction{Action: "screenshot"})
	if err != nil {
		return err
	}
	if r.ImageBytes != len(r.ScreenshotPNG) || r.ImageBytes == 0 {
		return errors.New("capture_invalid_image")
	}
	if err := c.display.picture(r.ScreenshotPNG, time.Now().UTC()); err != nil {
		return err
	}
	c.notifyFrame()
	return nil
}

func (c *controller) observePictures(ctx context.Context) {
	p := c.pictures
	defer close(p.done)
	// Coalesce intermediate changes. Never queue captures behind input or
	// issue a second request during a long press or continuous drag.
	const idle = 500 * time.Millisecond
	timer := time.NewTimer(idle)
	defer timer.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-p.wake:
		case <-timer.C:
		}
		if !p.reserve(ctx) {
			return
		}
		var err error
		if !p.held {
			err = c.refreshPicture(ctx)
		}
		p.release(false)
		if err != nil {
			c.abort()
			return
		}
		timer.Reset(idle)
	}
}

// Verify coordinates against a fresh capture, including any change that
// arrived while waiting for the input slot. Keep ownership until the
// gesture's own receipt is retired, then resume reads for verification.
func (c *controller) reservePicture(ctx context.Context, action linkcore.VideoAction) error {
	p := c.pictures
	var previous *observation
	if action.Action == "tap" || action.Action == "swipe" || action.Action == "touch.down" {
		sample, err := c.display.sample(c.generation)
		if err != nil {
			return errStale
		}
		sample.release()
		previous = &sample.screen
		previous.limitTo(c.live.focus.Load())
	}
	if !p.reserve(ctx) {
		return errTimeout
	}
	if previous == nil {
		return nil
	}
	if p.held {
		p.release(false)
		return errParams
	}
	if err := c.refreshPicture(ctx); err != nil {
		c.abort()
		p.release(false)
		return err
	}
	var target rect
	if point := action.Point; len(point) == 2 {
		target = rect{point[0], point[1], 0, 0}
	}
	// Both samples must have been fresh at acquisition. A slow cellular
	// round trip does not age the confirming image before it arrives.
	current, err := c.display.sample(c.generation)
	if err != nil {
		p.release(false)
		return errStale
	}
	current.release()
	current.screen.limitTo(previous.focus)
	if current.screen.Frame <= previous.Frame || !previous.sameScreen(&current.screen) ||
		(target != rect{} && previous.grid.changed(&current.screen.grid, target)) {
		p.release(false)
		return errStale
	}
	return nil
}
