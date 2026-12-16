package main

import (
	"bytes"
	"context"
	"encoding/json"
	"image/jpeg"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/zjz-connect/ios-ota/internal/linkcore"
)

func TestFeedbackOptions(t *testing.T) {
	for _, format := range []string{"text", "image"} {
		opts, err := parseControl([]string{"--live", "--feedback", format, "--profile", "test"})
		if err != nil || !opts.live || opts.feedback != format || opts.keyboard || opts.clipboard {
			t.Fatal(opts, err)
		}
	}
	for _, flags := range [][]string{{"--feedback", "text"}, {"--native", "--feedback", "image"}, {"--live", "--feedback", "loop"},
		{"--live", "--feedback", "image", "--keyboard"}, {"--live", "--feedback", "text", "--clipboard"}} {
		if _, err := parseControl(append(flags, "--profile", "test")); err == nil {
			t.Fatal(flags)
		}
	}
}

func TestFeedbackInvalidatesMotionWithoutPreview(t *testing.T) {
	c, known := fixtureLive(t)
	c.live.settledOnly = true
	loop := liveLoop{liveFeed: c.live, last: known, base: known}
	next := *known
	next.Frame++
	for i := range next.grid {
		next.grid[i] ^= 128
	}
	now := time.Now()
	loop.track(now, &next)
	if c.live.stable.Load() != nil || loop.changed != now || loop.shift != 0 || len(loop.updates) != 0 {
		t.Fatal("motion left an actionable target or started a scroll preview")
	}
}

func TestFeedbackPrivateOneReplyPerRequest(t *testing.T) {
	c, initial := fixtureLive(t)
	c.feedback = "text"
	c.live.settled.Store(initial.Revision)
	for _, bad := range []element{
		{Text: "hidden", Secure: true, Confidence: 1},
		{Text: "disabled", Disabled: true, Confidence: 1},
		{Text: "uncertain", Confidence: .4},
	} {
		initial.Items = append(initial.Items, bad)
	}
	c.live.notify(screenUpdate{Phase: "settled", observation: initial})
	in := strings.NewReader(`{"jsonrpc":"2.0","method":"read","id":1}
{"jsonrpc":"2.0","method":"tap","params":{"revision":1,"text":"Play"},"id":2}
{"jsonrpc":"2.0","method":"tap","params":{"revision":3,"text":"Play"},"id":2}
{"jsonrpc":"2.0","method":"stop","id":3}
`)
	var buf bytes.Buffer
	if err := c.serve(t.Context(), in, json.NewEncoder(&buf)); err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSpace(buf.String()), "\n")
	if len(lines) != 5 || len(c.actions) != 0 || strings.Contains(buf.String(), "hidden") ||
		strings.Contains(buf.String(), "disabled") || strings.Contains(buf.String(), "uncertain") ||
		strings.Contains(buf.String(), "jpeg") || strings.Contains(buf.String(), `"method":"screen"`) {
		t.Fatal(buf.String())
	}
	for i, want := range []string{`"method":"ready"`, `"items":[["Play",0.25,0.375]]`, `"message":"stale_screen"`, `"message":"duplicate_id"`, `"result":true`} {
		if !strings.Contains(lines[i], want) {
			t.Fatalf("line %d missing %s in %s", i, want, lines[i])
		}
	}
	if !strings.Contains(lines[0], `"view":{"revision":3`) || !strings.Contains(lines[2], `"data":{"revision":3`) || !strings.Contains(lines[2], `"outcome":"not_sent"`) {
		t.Fatal("missing initial or replacement view", buf.String())
	}
}

func TestFeedbackImageIsCurrentAndOriented(t *testing.T) {
	c, initial := fixtureLive(t)
	c.feedback = "image"
	v := c.nextView(t.Context(), 0, time.Time{})
	if v == nil || v.Frame != initial.Frame || v.Revision != initial.Revision || len(v.Items) != 0 {
		t.Fatal("wrong frame or mixed output")
	}
	img, err := jpeg.Decode(bytes.NewReader(v.JPEG))
	if err != nil || img.Bounds().Dx() != 64 || img.Bounds().Dy() != 128 {
		t.Fatal("invalid JPEG", err)
	}
	r1, _, b1, _ := img.At(32, 32).RGBA()
	r2, _, b2, _ := img.At(32, 96).RGBA()
	if r1 <= b1 || b2 <= r2 {
		t.Fatal("wrong orientation")
	}
}

func TestFeedbackWaitsForFreshPixels(t *testing.T) {
	for _, method := range []struct{ name, params string }{
		{"tap", `{"revision":3,"text":"Play"}`},
		{"swipe", `{"revision":3,"from":[0.5,0.8],"to":[0.5,0.2],"duration_ms":240}`},
		{"button", `{"name":"home"}`},
		{"launch", `{"bundle_identifier":"dev.lyo.control-fixture"}`},
	} {
		t.Run(method.name, func(t *testing.T) {
			c, initial := fixtureLive(t)
			c.feedback = "text"
			c.live.settled.Store(initial.Revision)
			ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
			defer cancel()
			done := make(chan rpcReply, 1)
			go func() {
				r, _ := c.dispatch(ctx, []byte(`{"jsonrpc":"2.0","id":1,"method":"`+method.name+`","params":`+method.params+`}`), map[string]bool{})
				done <- r
			}()
			select {
			case a := <-c.actions:
				if a.Action != method.name {
					t.Fatalf("unexpected %s", a.Action)
				}
			case r := <-done:
				t.Fatalf("rejected: %+v", r.Error)
			case <-ctx.Done():
				t.Fatal("action never arrived")
			}
			at := time.Now()
			if method.name == "swipe" || method.name == "tap" {
				c.receipts <- linkcore.Response{Generation: 8, Swipe: &linkcore.SwipeReceipt{ReleasedAt: &at}}
			} else {
				c.receipts <- linkcore.Response{OK: true, Generation: 8, Event: "control_reply", Input: &linkcore.InputResult{Outcome: "sent", At: at}}
			}
			c.live.notify(screenUpdate{Phase: "moving", observation: initial})
			next := *initial
			next.Revision++
			next.Frame++
			next.Received = time.Now()
			next.settledAt = next.Received
			next.Items = []element{{Text: "Next", Confidence: 1, Bounds: rect{.2, .4, .1, .1}}}
			c.display.mu.Lock()
			c.display.last.Sequence, c.display.last.ReceivedAt = next.Frame, next.Received
			c.display.mu.Unlock()
			c.live.settled.Store(next.Revision)
			c.live.stable.Store(&next)
			c.live.notify(screenUpdate{Phase: "settled", observation: &next})
			reply := <-done
			result, ok := reply.Result.(actionResult)
			if !ok || result.Outcome != "sent" || result.Sent == nil || !*result.Sent || result.Verified || result.View == nil ||
				result.ResponseMS == nil || method.name == "swipe" && *result.ResponseMS < visionInterval.Milliseconds() ||
				result.View.Revision != next.Revision || result.View.Frame != next.Frame || !result.View.Received.After(at) ||
				len(result.View.Items) != 1 || result.View.Items[0][0] != "Next" || len(c.actions) != 0 {
				t.Fatalf("bad result %+v error %+v", reply.Result, reply.Error)
			}
		})
	}
}

func TestFeedbackSwipeReplacesTransientView(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		c, initial := fixtureLive(t)
		c.feedback = "text"
		initial.settledAt = time.Now()
		after := initial.Received.Add(-time.Millisecond)
		go func() {
			time.Sleep(visionInterval / 2)
			next := *initial
			next.Revision++
			next.settledAt = time.Now()
			next.Items = []element{{Text: "Released", Confidence: 1, Bounds: rect{.2, .4, .1, .1}}}
			c.live.stable.Store(&next)
			c.live.notify(screenUpdate{Phase: "settled", observation: &next})
		}()
		view := c.settledView(t.Context(), 0, after, visionInterval)
		if view == nil || view.Revision != initial.Revision+1 || len(view.Items) != 1 || view.Items[0][0] != "Released" ||
			time.Since(initial.settledAt) != visionInterval+visionInterval/2 {
			t.Fatalf("expected the replacement to settle for a full interval, got %+v", view)
		}
	})
}

func TestFeedbackOnlyWaitsInsideReleaseBudget(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		c, first := fixtureLive(t)
		c.feedback = "text"
		first.settledAt = time.Now()
		after := first.Received.Add(-feedbackWait + 10*time.Millisecond)
		if v := c.settledView(t.Context(), 0, after, visionInterval); v != nil || time.Since(after) != feedbackWait {
			t.Fatalf("returned a transient screen or extended the budget, got %+v", v)
		}
	})
}

func TestFeedbackOnlyWakesVisualWait(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		c, initial := fixtureLive(t)
		c.feedback = "text"
		c.live.notify(screenUpdate{Phase: "settled", observation: initial})
		start := time.Now()
		if !c.waitForObservation(t.Context(), selector{Identifier: "play"}, visionInterval) || time.Since(start) != visionInterval {
			t.Fatal("native wait consumed a visual update")
		}
		if !c.waitForObservation(t.Context(), selector{Text: "Play"}, visionInterval) || time.Since(start) != visionInterval ||
			len(c.live.updates) != 0 {
			t.Fatal("visual wait missed the pending update")
		}
	})
}

func TestFeedbackCannotInventAResult(t *testing.T) {
	c, initial := fixtureLive(t)
	c.feedback = "text"
	c.live.settled.Store(initial.Revision)
	at := time.Now().Add(-2 * time.Second)
	c.receipts <- linkcore.Response{Generation: 8, Swipe: &linkcore.SwipeReceipt{ReleasedAt: &at}}
	r, _ := c.dispatch(t.Context(), []byte(`{"jsonrpc":"2.0","method":"tap","params":{"revision":3,"text":"Play"},"id":1}`), map[string]bool{})
	a, ok := r.Result.(actionResult)
	if !ok || a.Outcome != "sent" || a.Sent == nil || !*a.Sent || a.Verified || a.View != nil || len(c.actions) != 1 {
		t.Fatal("timeout replayed or reclassified an action", r)
	}
	c.receipts <- linkcore.Response{Generation: 7, Swipe: &linkcore.SwipeReceipt{ReleasedAt: &at}}
	r, _ = c.dispatch(t.Context(), []byte(`{"jsonrpc":"2.0","method":"tap","params":{"revision":3,"text":"Play"},"id":2}`), map[string]bool{})
	a, ok = r.Result.(actionResult)
	if !ok || a.Outcome != "unknown" || a.Sent != nil || a.View != nil || len(c.actions) != 2 {
		t.Fatal(r)
	}
	c.display.last.ReceivedAt = at.Add(-time.Minute)
	c.display.confirmed = time.Now()
	if v := c.nextView(t.Context(), 0, at); v != nil {
		t.Fatal("sender report substituted for a later picture")
	}
	expired := *initial
	expired.Generation++
	c.live.stable.Store(&expired)
	if _, e := c.live.read(time.Time{}); e != errStale {
		t.Fatal("accepted a different generation")
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if c.nextView(ctx, 0, time.Time{}) != nil {
		t.Fatal("returned evidence after cancellation")
	}
}
