package linkcore

import (
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"math"
	"net"
	"testing"
	"testing/synctest"
	"time"

	"github.com/danielpaulus/go-ios/ios"
	"github.com/danielpaulus/go-ios/ios/xpc"
)

func shortDrag() SwipeRequest {
	return SwipeRequest{From: []float64{0, 0.5}, To: []float64{1, 0.25}, DurationMS: 50}
}

func TestSwipeCommandScope(t *testing.T) {
	check := SwipeRequest{Check: true}
	for _, metric := range []string{"", "fps", "process"} {
		r := shortDrag()
		r.Metric = metric
		if metric == "process" {
			r.BundleIdentifier = "dev.example.app"
		}
		if err := validateCommand(Request{Command: "swipe", Swipe: &r}); err != nil {
			t.Fatal(err)
		}
	}
	if err := validateCommand(Request{Command: "swipe", Swipe: &check}); err != nil {
		t.Fatal(err)
	}
	for _, r := range []Request{
		{Command: "swipe"},
		{Command: "status", Swipe: &check},
		{Command: "swipe", Swipe: &check, AppPath: "bad"},
		{Command: "swipe", Swipe: &check, Sample: &SampleRequest{}},
		{Command: "swipe", Swipe: &check, TestRun: &TestRunRequest{}},
		{Command: "swipe", Swipe: &check, BundleIdentifier: "bad"},
	} {
		if validateCommand(r) == nil {
			t.Fatalf("invalid scope accepted: %+v", r)
		}
	}
	for i, mutate := range []func(*SwipeRequest){
		func(r *SwipeRequest) { r.Check = true },
		func(r *SwipeRequest) { r.From = nil },
		func(r *SwipeRequest) { r.From = []float64{0, 0, 0} },
		func(r *SwipeRequest) { r.To[0] = math.NaN() },
		func(r *SwipeRequest) { r.To[1] = math.Inf(-1) },
		func(r *SwipeRequest) { r.From[0] = -0.1 },
		func(r *SwipeRequest) { r.To[0] = 1.1 },
		func(r *SwipeRequest) { r.To = []float64{0, 0.50000001} },
		func(r *SwipeRequest) { r.DurationMS = 49 },
		func(r *SwipeRequest) { r.DurationMS = 10001 },
		func(r *SwipeRequest) { r.Metric = "network" },
		func(r *SwipeRequest) { r.Metric = "process" },
		func(r *SwipeRequest) { r.Metric = "fps"; r.BundleIdentifier = "dev.example.app" },
	} {
		r := shortDrag()
		mutate(&r)
		if validateSwipe(&r) == nil {
			t.Fatalf("invalid swipe accepted: %d", i)
		}
	}
}

type touchStream struct {
	services []any
	messages []map[string]any
	flags    [][]uint32
	onWrite  func(int) error
}

func (c *touchStream) Send(m map[string]any, flags ...uint32) error {
	c.messages = append(c.messages, m["payload"].(map[string]any))
	c.flags = append(c.flags, flags)
	if c.onWrite != nil {
		return c.onWrite(len(c.messages))
	}
	return nil
}

func (c *touchStream) ReceiveOnServerClientStream() (map[string]any, error) {
	return map[string]any{"connectedServices": c.services}, nil
}

func TestSwipeDiscoversOnlyOneDigitizer(t *testing.T) {
	touch := map[string]any{"PrimaryUsagePage": int64(13), "PrimaryUsage": uint64(4), "_ServiceID": uint64(879)}
	other := map[string]any{"PrimaryUsagePage": int64(1), "PrimaryUsage": uint64(4), "_ServiceID": uint64(14)}
	for _, services := range [][]any{nil, {other}, {touch, touch}, {map[string]any{"PrimaryUsagePage": 13, "PrimaryUsage": 4, "_ServiceID": 0}}} {
		if _, err := discoverTouchscreen(&touchStream{services: services}); err == nil {
			t.Fatalf("bad screen: %v", services)
		}
	}
	c := &touchStream{services: []any{other, touch}}
	handle, err := discoverTouchscreen(c)
	if err != nil || handle != 879 || len(c.messages) != 1 || c.messages[0]["connectedServices"] == nil || len(c.flags[0]) != 1 || c.flags[0][0] != xpc.HeartbeatRequestFlag {
		t.Fatalf("check did not only resolve a digitizer: %v %v", handle, err)
	}
}

func TestSwipeSendsOneContinuousDrag(t *testing.T) {
	c := &touchStream{}
	var receipt SwipeReceipt
	err := drag(t.Context(), c, 879, shortDrag(), &receipt)
	if err != nil || receipt.Reports < 3 || len(c.messages) != receipt.Reports+1 || receipt.StartedAt == nil || receipt.ReleasedAt == nil || receipt.ReleasedAt.Sub(*receipt.StartedAt) < 50*time.Millisecond {
		t.Fatalf("invalid receipt: %+v, %v", receipt, err)
	}
	var lastX, lastY uint16
	var lastTicks uint64
	for i, m := range c.messages[:receipt.Reports] {
		payload := m["send"].(map[string]any)
		data := payload["_0"].([]byte)
		if len(c.flags[i]) != 0 || payload["_1"] != uint64(879) || len(data) != 58 || data[0] != 9 || data[1] != 1 || data[2] != 5 || data[40] != 2 {
			t.Fatalf("bad report %d", i)
		}
		x, y := binary.LittleEndian.Uint16(data[4:]), binary.LittleEndian.Uint16(data[6:])
		ticks := binary.LittleEndian.Uint64(data[45:])
		if (i == 0 && (x != 0 || y != 32768)) || (i > 0 && (x < lastX || y > lastY)) || ticks < lastTicks {
			t.Fatalf("bad trajectory at %d", i)
		}
		if i == receipt.Reports-1 {
			if data[3] != 2 || x != 65535 || y != 16384 || x != lastX || y != lastY {
				t.Fatal("did not lift at destination")
			}
		} else if data[3] != 0xc2 {
			t.Fatal("early release")
		}
		lastX, lastY, lastTicks = x, y, ticks
	}
	if c.messages[receipt.Reports]["resetGestureState"].(map[string]any)["_0"] != uint64(879) {
		t.Fatal("wrong gesture reset")
	}
}

func TestSwipeCancelsAndLiftsWithoutReplaying(t *testing.T) {
	for _, mode := range []string{"before", "cancel", "failed"} {
		ctx, cancel := context.WithCancel(t.Context())
		if mode == "before" {
			cancel()
		}
		c := &touchStream{onWrite: func(n int) error {
			if n == 1 && mode == "cancel" {
				cancel()
			}
			if n == 1 && mode == "failed" {
				return errors.New("write failed")
			}
			return nil
		}}
		var receipt SwipeReceipt
		err := drag(ctx, c, 879, shortDrag(), &receipt)
		cancel()
		if err == nil {
			t.Fatal("interruption ignored")
		}
		if mode == "before" {
			if len(c.messages) != 0 {
				t.Fatal("sent input after cancellation")
			}
			continue
		}
		if len(c.messages) != 3 || c.messages[1]["send"].(map[string]any)["_0"].([]byte)[3] != 2 || receipt.ReleasedAt == nil {
			t.Fatalf("missing release or retried input: %s", mode)
		}
	}
}

func TestSwipeWaitsForSamplingAndKeepsReceipt(t *testing.T) {
	r := shortDrag()
	r.Metric = "fps"
	for _, failed := range []bool{false, true} {
		moved := make(chan struct{})
		var receipt SwipeReceipt
		sample := func(ctx context.Context, request SampleRequest, emit func(SampleObservation) error) (SampleSummary, error) {
			if failed {
				return SampleSummary{}, errors.New("metric unavailable")
			}
			_ = emit(SampleObservation{At: time.Now(), Metric: request.Metric})
			select {
			case <-ctx.Done():
				return SampleSummary{}, ctx.Err()
			case <-moved:
			}
			_ = emit(SampleObservation{At: time.Now(), Metric: request.Metric})
			return SampleSummary{SampleRequest: request, Count: 2}, nil
		}
		err := measureDrag(t.Context(), sample, r, &receipt, func() error { receipt.Reports = 3; close(moved); return nil })
		if failed {
			if err == nil || receipt.Reports != 0 {
				t.Fatal("gesture sent without sampling")
			}
		} else if err != nil || len(receipt.Samples) != 2 || receipt.Summary.Count != 2 || receipt.Summary.Metric != "fps" || receipt.Summary.Launch || receipt.Reports != 3 {
			t.Fatalf("lost gesture or metric data: %+v %v", receipt, err)
		}
	}
}

func TestSwipeControlPreservesTunnelAndRejectsBusy(t *testing.T) {
	d := testDaemon(t)
	send := func(r SwipeRequest) Response {
		server, client := net.Pipe()
		defer client.Close()
		_ = client.SetDeadline(time.Now().Add(time.Second))
		go d.handleConnection(t.Context(), server)
		if err := json.NewEncoder(client).Encode(Request{Command: "swipe", Swipe: &r}); err != nil {
			t.Fatal(err)
		}
		var got Response
		if err := json.NewDecoder(client).Decode(&got); err != nil {
			t.Fatal(err)
		}
		for {
			if _, err := client.Read(make([]byte, 1)); err != nil {
				break
			}
		}
		return got
	}
	if got := send(shortDrag()); got.ErrorCode != "session_not_active" {
		t.Fatal(got)
	}
	calls := 0
	s := &fakeSession{swipe: func(_ context.Context, r SwipeRequest) (SwipeReceipt, error) {
		calls++
		if r.Check {
			return SwipeReceipt{}, nil
		}
		return SwipeReceipt{Reports: 7}, nil
	}}
	d.session = s
	d.generation = 6
	d.operationMu.Lock()
	busy := send(shortDrag())
	d.operationMu.Unlock()
	if busy.ErrorCode != "session_busy" || calls != 0 {
		t.Fatal("stale input queued")
	}
	if got := send(SwipeRequest{Check: true}); !got.OK || got.Event != "swipe_ready" || got.Swipe.Reports != 0 {
		t.Fatal(got)
	}
	got := send(shortDrag())
	if !got.OK || got.Event != "swipe_sent" || got.Generation != 6 || got.Swipe.Reports != 7 || calls != 2 || s.closed.Load() != 0 || d.currentSession() != s {
		t.Fatal(got)
	}
}

func TestTouchServiceLifetime(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		transport, ready, closeTransport := touchServiceContext(ctx, 6*time.Second)
		defer closeTransport()
		time.Sleep(2 * time.Second)
		if !ready() {
			t.Fatal("failed to leave setup")
		}
		time.Sleep(2*time.Second + 10*time.Second)
		if transport.Err() != nil {
			t.Fatal("discovery timeout closed a live gesture")
		}
		cancel()
		synctest.Wait()
		if transport.Err() != nil {
			t.Fatal("no opportunity to lift after cancellation")
		}
		time.Sleep(251 * time.Millisecond)
		synctest.Wait()
		if transport.Err() == nil {
			t.Fatal("gesture transport outlived cancellation grace period")
		}
	})
	synctest.Test(t, func(t *testing.T) {
		transport, ready, closeTransport := touchServiceContext(t.Context(), 6*time.Second)
		defer closeTransport()
		time.Sleep(7 * time.Second)
		synctest.Wait()
		if ready() || transport.Err() == nil {
			t.Fatal("service discovery exceeded its deadline")
		}
	})
}

func TestStreamingTouchTracksEachChangeAndLiftsOnce(t *testing.T) {
	for _, mode := range []string{"up", "stop", "timeout", "interleave", "failed"} {
		t.Run(mode, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				stream := &touchStream{}
				ctx, cancel := context.WithCancelCause(t.Context())
				defer cancel(nil)
				in := make(chan VideoAction, 1)
				type observedTouch struct {
					input *InputResult
					count int
					last  []byte
				}
				got := make(chan observedTouch, 3)
				done := make(chan error, 1)
				if mode == "failed" {
					stream.onWrite = func(count int) error {
						if count == 2 {
							return errors.New("lost write")
						}
						return nil
					}
				}
				go func() {
					done <- serveInput(ctx, ios.DeviceEntry{}, VideoRequest{}, in, func(r Response) error {
						n := len(stream.messages)
						var last []byte
						if n > 0 {
							if send, ok := stream.messages[n-1]["send"].(map[string]any); ok {
								last = send["_0"].([]byte)
							}
						}
						got <- observedTouch{r.Input, n, last}
						return nil
					}, stream, 4)
				}()
				in <- VideoAction{Action: "touch.down", Point: []float64{0.1, 0.5}}
				if r := <-got; r.input == nil || r.input.Outcome != "sent" || r.count != 1 {
					t.Fatal("no immediate down")
				}
				in <- VideoAction{Action: "touch.move", Point: []float64{0.8, 0.5}}
				if mode != "failed" {
					r := <-got
					if r.input == nil || r.count != 2 {
						t.Fatal("no move before lift")
					}
					raw := r.last
					if raw[3] != 0xc2 || binary.LittleEndian.Uint16(raw[4:]) != 52428 {
						t.Fatal("wrong intermediate position")
					}
				}
				switch mode {
				case "up":
					in <- VideoAction{Action: "touch.up", Point: []float64{0.1, 0.5}}
					<-got
					close(in)
				case "stop":
					cancel(errEndVideo)
				case "interleave":
					in <- VideoAction{Action: "button", Name: "home"}
				}
				err := <-done
				if (mode == "timeout" || mode == "interleave" || mode == "failed") != (err != nil) {
					t.Fatalf("wrong result %v", err)
				}
				reports := stream.messages
				n := len(reports)
				if n < 4 || reports[n-1]["resetGestureState"] == nil {
					t.Fatal("no final reset")
				}
				if raw := reports[n-2]["send"].(map[string]any)["_0"].([]byte); raw[3] != 2 {
					t.Fatal("missing lift")
				}
				lifts := 0
				for _, m := range reports[:n-1] {
					if m["send"].(map[string]any)["_0"].([]byte)[3] == 2 {
						lifts++
					}
				}
				if lifts != 1 {
					t.Fatal("replayed release")
				}
			})
		})
	}
}

func TestTouchBoundary(t *testing.T) {
	for _, a := range []VideoAction{
		{Action: "touch.down", Point: []float64{1, 0}, Name: "home"},
		{Action: "touch.move", Point: []float64{2, 1}},
		{Action: "touch.up", Point: []float64{0}},
		{Action: "touch.down", Point: []float64{0, 1}, Value: "x"},
		{Action: "touch.down", Point: []float64{0, 1}, To: []float64{0.5, 0.5}},
	} {
		if a.Validate() == nil {
			t.Fatalf("accepted %v", a)
		}
	}
	finger := contact{conn: &touchStream{}}
	if err := finger.update(t.Context(), VideoAction{Action: "touch.up", Point: []float64{1, 1}}); err == nil {
		t.Fatal("lift without contact")
	}
}
