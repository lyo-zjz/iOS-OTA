package main

import (
	"bytes"
	"context"
	"image"
	"image/color"
	"image/draw"
	"image/png"
	"strings"
	"testing"
	"time"

	"github.com/zjz-connect/ios-ota/internal/linkcore"
)

func TestLiveCaptureChoice(t *testing.T) {
	for _, flags := range []string{"", " --local-execution", " --feedback text", " --feedback image", " --keyboard"} {
		o, err := parseControl(strings.Fields("--profile test --live" + flags))
		if err != nil || !o.request().Native || !o.request().Interactive || !o.request().Control || o.request().Audio {
			t.Fatalf("default Live requested display or audio for %q: %v", flags, err)
		}
	}
	for _, flags := range []string{"--stream", "--watch --stream", "--live --audio", "--native --stream"} {
		if _, err := parseControl(strings.Fields("--profile test " + flags)); err == nil {
			t.Fatal("accepted", flags)
		}
	}
	o, err := parseControl(strings.Fields("--profile test --live --stream --audio"))
	if err != nil || o.request().Native || !o.request().Audio {
		t.Fatal("explicit display transport unavailable")
	}
}

func pictureReply(t *testing.T, shade color.Color) linkcore.Response {
	t.Helper()
	frame := image.NewRGBA(image.Rect(0, 0, 320, 640))
	draw.Draw(frame, frame.Bounds(), image.NewUniform(shade), image.Point{}, draw.Src)
	var data bytes.Buffer
	if err := png.Encode(&data, frame); err != nil {
		t.Fatal(err)
	}
	return linkcore.Response{Event: "control_reply", OK: true, Generation: 87, ImageBytes: data.Len(), ScreenshotPNG: data.Bytes()}
}

func pictureController(t *testing.T) (*controller, context.Context) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	c := &controller{pictures: newLivePictures(), ready: make(chan struct{}), actions: make(chan linkcore.VideoAction, 10),
		receipts: make(chan linkcore.Response, 10), abort: cancel, live: &liveFeed{}}
	t.Cleanup(c.display.close)
	t.Cleanup(cancel)
	if err := c.consume(linkcore.Response{Event: "control_ready", OK: true, Generation: 87}); err != nil {
		t.Fatal(err)
	}
	return c, ctx
}

func TestLivePicturesVerifyImmediatelyBeforeInput(t *testing.T) {
	c, ctx := pictureController(t)
	black := pictureReply(t, color.Black)
	white := pictureReply(t, color.White)
	c.receipts <- black
	if err := c.refreshPicture(ctx); err != nil {
		t.Fatal(err)
	}
	before, err := c.display.sample(c.generation)
	if err != nil {
		t.Fatal(err)
	}
	defer before.release()
	c.receipts <- white
	action := linkcore.VideoAction{Action: "tap", Point: []float64{.5, .5}}
	if _, err := c.send(ctx, action, nil, 0); err != errStale {
		t.Fatalf("changed screen authorized a tap: %v", err)
	}
	if len(c.actions) != 2 || (<-c.actions).Action != "screenshot" || (<-c.actions).Action != "screenshot" {
		t.Fatal("unexpected input")
	}
	c.receipts <- white
	now := time.Now()
	c.receipts <- linkcore.Response{Event: "video_gesture", Generation: 87, OK: true, Swipe: &linkcore.SwipeReceipt{ReleasedAt: &now}}
	result, err := c.send(ctx, action, nil, 0)
	if err != nil || result.Outcome != "sent" || len(c.actions) != 2 ||
		(<-c.actions).Action != "screenshot" || (<-c.actions).Action != "tap" {
		t.Fatalf("tap receipt: %v %q", err, result.Outcome)
	}
	codec, count, _, _ := c.display.decoderStats()
	if codec != "png" || count != 3 || before.screen.Frame != 1 {
		t.Fatalf("bad frame lifetime %s %d", codec, count)
	}
}

func TestLivePicturesFailClosed(t *testing.T) {
	c, ctx := pictureController(t)
	first := pictureReply(t, color.White)
	c.receipts <- first
	if err := c.refreshPicture(ctx); err != nil {
		t.Fatal(err)
	}
	first.ScreenshotPNG = first.ScreenshotPNG[:40]
	first.ImageBytes = 40
	c.receipts <- first
	if _, err := c.send(ctx, linkcore.VideoAction{Action: "tap", Point: []float64{.4, .3}}, nil, 0); err == nil || ctx.Err() == nil {
		t.Fatal("bad capture left input enabled")
	}
	if len(c.actions) != 2 || (<-c.actions).Action != "screenshot" || (<-c.actions).Action != "screenshot" {
		t.Fatal("bad capture dispatched input")
	}
}

func TestLivePictureAgeStartsAtReceipt(t *testing.T) {
	c, ctx := pictureController(t)
	r := pictureReply(t, color.White)
	go func() {
		<-c.actions
		// Simulate a valid Instruments reply delivered past the frame TTL.
		time.Sleep(2100 * time.Millisecond)
		c.receipts <- r
	}()
	if err := c.refreshPicture(ctx); err != nil {
		t.Fatal(err)
	}
	current, err := c.display.sample(c.generation)
	if err != nil {
		t.Fatal("newly delivered picture expired", err)
	}
	current.release()
	if err := c.display.picture(r.ScreenshotPNG, time.Now().Add(-3*time.Second)); err != nil {
		t.Fatal(err)
	}
	if _, err := c.display.sample(c.generation); err != errStale {
		t.Fatal("a stale picture remained actionable")
	}
}

func TestLivePicturesHoldAndStop(t *testing.T) {
	c, ctx := pictureController(t)
	reply := pictureReply(t, color.White)
	c.receipts <- reply
	if err := c.refreshPicture(ctx); err != nil {
		t.Fatal(err)
	}
	c.receipts <- reply
	c.receipts <- linkcore.Response{Event: "control_reply", OK: true, Generation: 87}
	if _, err := c.exchange(ctx, linkcore.VideoAction{Action: "touch.down", Point: []float64{.3, .3}}); err != nil {
		t.Fatal(err)
	}
	go c.observePictures(ctx)
	c.receipts <- linkcore.Response{Event: "control_reply", OK: true, Generation: 87}
	if _, err := c.exchange(ctx, linkcore.VideoAction{Action: "touch.up", Point: []float64{.3, .3}}); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"screenshot", "screenshot", "touch.down", "touch.up", "screenshot"} {
		select {
		case a := <-c.actions:
			if a.Action != want {
				t.Fatalf("got %q before %q", a.Action, want)
			}
		case <-ctx.Done():
			t.Fatal("capture stalled")
		}
	}
	c.abort()
	select {
	case <-c.pictures.done:
	case <-time.After(time.Second):
		t.Fatal("sampler held the input session")
	}
}
