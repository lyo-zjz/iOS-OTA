package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/zjz-connect/ios-ota/internal/linkcore"
)

func TestLocalExecutionMode(t *testing.T) {
	opts, err := parseControl([]string{"--profile", "test", "--live", "--local-execution"})
	if err != nil || !opts.localExecution || opts.feedback != "text" || !opts.live || opts.native {
		t.Fatal(opts, err)
	}
	for _, flags := range []string{"--native", "--live --native", "--live --keyboard", "--live --clipboard", "--live --web", "--live --watch", "--read", "--check", "--live --feedback script"} {
		if _, err := parseControl(append([]string{"--profile", "test", "--local-execution"}, strings.Fields(flags)...)); err == nil {
			t.Fatal(flags)
		}
	}
	for _, name := range []string{"live", "native", "local-execution"} {
		c, _ := fixtureLive(t)
		c.localExecution = name == "local-execution"
		if name == "native" {
			c.live = nil
			c.native = true
		} else {
			c.feedback = "text"
		}
		var buf bytes.Buffer
		if err := c.serve(t.Context(), strings.NewReader(""), json.NewEncoder(&buf)); err != nil {
			t.Fatal(err)
		}
		var ready struct {
			Params struct {
				Mode  string
				Goals []string
			}
		}
		if err := json.Unmarshal(buf.Bytes(), &ready); err != nil || ready.Params.Mode != name || (len(ready.Params.Goals) == 4) != c.localExecution {
			t.Fatal(buf.String(), err)
		}
		if !c.localExecution {
			if _, err := c.execute(t.Context(), rpcRequest{Method: "locate"}); err != errMethod {
				t.Fatal(name, err)
			}
		}
	}
}

func BenchmarkLocalListDecision(b *testing.B) {
	for _, n := range []int{12, 48} {
		b.Run(fmt.Sprintf("%d-labels", n), func(b *testing.B) {
			o := &observation{}
			for i := range n {
				o.Items = append(o.Items, phoneLabel(fmt.Sprintf("Project %d", i), .35, .2+.64*float64(i%12)/12))
			}
			b.ReportAllocs()
			for b.Loop() {
				if _, err := goalItem(o, "Invisible"); err != errMissing {
					b.Fatal(err)
				}
				a, names, err := listSwipe(o, rect{0, .15, 1, .75}, "down")
				if err != nil || a.From[1] <= a.To[1] || len(names) != n {
					b.Fatal(err)
				}
			}
		})
	}
}

func listItems(names ...string) []element {
	out := []element{phoneLabel("List", .5, .08)}
	for i, s := range names {
		out = append(out, phoneLabel(s, .38, .22+float64(i)*.08))
	}
	return out
}
func localFixture(t *testing.T, items []element) *controller {
	t.Helper()
	c, first := fixtureLive(t)
	c.localExecution = true
	c.feedback = "text"
	first.Items = items
	first.settledAt = first.Received
	c.live.settled.Store(first.Revision)
	c.presented = first
	return c
}

func goalRPC(ctx context.Context, c *controller, method, fields string) rpcReply {
	req := fmt.Sprintf(`{"jsonrpc":"2.0","id":1,"method":%q,"params":{"revision":3,"anchor":"List",%s}}`, method, fields)
	reply, _ := c.dispatch(ctx, []byte(req), map[string]bool{})
	return reply
}

func TestLocalExecutionAdmission(t *testing.T) {
	for _, tt := range []struct{ method, params string }{
		{"open", `"text":"A"`}, {"open", `"text":"A","expect":{"text":"A"}`},
		{"open", `"text":"A","expect":{"identifier":"hidden"}`},
		{"locate", `"text":"A","expect":{"text":"B"}`},
		{"locate", `"text":"A","direction":"sideways"`},
		{"locate", `"text":"A","direction":"down","max_swipes":13`},
		{"locate", `"text":"A","direction":"up","max_swipes":0`},
		{"locate", `"text":"A","max_swipes":2`},
		{"locate", `"text":"A","timeout_ms":-1`},
		{"locate", `"text":"A","timeout_ms":60001`},
		{"locate", `"text":"List"`}, {"locate", `"text":"A","area":[0,0,2,3]`},
		{"locate", `"text":"A","actions":["tap"]`},
		{"adjust", `"label":"Size","increase":"Up","decrease":"Down"`},
		{"adjust", `"label":"Size","increase":"Up","decrease":"up","value":1`},
		{"adjust", `"label":"Size","increase":"Up","decrease":"Down","value":1,"max_steps":99`},
	} {
		c := localFixture(t, listItems("A", "B", "C", "D"))
		r := goalRPC(t.Context(), c, tt.method, tt.params)
		if r.Error == nil || r.Error.Code != -32602 || len(c.actions) > 0 {
			t.Fatal(tt, r)
		}
	}
	c := localFixture(t, listItems("A"))
	c.presented = nil
	if r := goalRPC(t.Context(), c, "locate", `"text":"A"`); r.Error == nil || r.Error.Message != "stale_screen" {
		t.Fatal(r)
	}
}

const scanRows = `"text":"Target","direction":"down"`
const openRow = scanRows + `,"expect":{"text":"Details"}`

func TestLocalExecutionNoInput(t *testing.T) {
	for _, tt := range []struct {
		items                  []element
		method, params, reason string
	}{
		{listItems("Target"), "locate", scanRows, ""},
		{listItems("Target", "Target"), "locate", scanRows, "ambiguous_target"},
		{listItems("Target", "Details"), "open", openRow, "already_visible"},
		{listItems("Target"), "open", openRow + `,"area":[0,0.36,1,0.5]`, "target_outside_area"},
		{listItems("a", "b"), "locate", scanRows, "list_unclear"},
		{listItems("a", "b", "c", "d"), "locate", `"text":"Target"`, "target_missing"},
		{listItems("Size 0", "Up", "Down"), "adjust", adjustSize + `,"value":0`, ""},
		{listItems("Size 0", "Up", "Down"), "adjust", adjustSize + `,"value":7`, "step_limit"},
		{listItems("Size 0.7", "Up", "Down"), "adjust", adjustSize + `,"value":2`, "value_unclear"},
		{listItems("Size 1", "Size 2", "Up"), "adjust", adjustSize + `,"value":2`, "ambiguous_target"},
	} {
		c := localFixture(t, tt.items)
		r := goalRPC(t.Context(), c, tt.method, tt.params)
		got, ok := r.Result.(goalResult)
		if !ok || got.Verified != (tt.reason == "") || got.Reason != tt.reason || got.Sent == nil || *got.Sent || got.View == nil || len(c.actions) > 0 {
			t.Fatalf("%s: %+v %+v", tt.params, got, r.Error)
		}
	}
	for _, field := range []string{"secure", "disabled", "confidence"} {
		items := listItems("Target")
		switch field {
		case "secure":
			items[1].Secure = true
		case "disabled":
			items[1].Disabled = true
		case "confidence":
			items[1].Confidence = .3
		}
		c := localFixture(t, items)
		r := goalRPC(t.Context(), c, "open", openRow)
		if r.Result.(goalResult).Reason != "target_unavailable" || len(c.actions) != 0 {
			t.Fatal(field, r)
		}
	}
}

func publishGoalFrame(c *controller, items []element) {
	next := *c.live.stable.Load()
	next.Frame++
	next.Revision++
	next.Received = time.Now()
	next.settledAt = next.Received
	next.Items = items
	c.display.mu.Lock()
	c.display.last.Sequence, c.display.last.ReceivedAt = next.Frame, next.Received
	c.display.mu.Unlock()
	c.live.settled.Store(next.Revision)
	c.live.stable.Store(&next)
	c.live.notify(screenUpdate{Phase: "settled", observation: &next})
}

func gestureResult(t *testing.T, c *controller, method, params string, frames ...[]element) (goalResult, []linkcore.VideoAction) {
	t.Helper()
	done := make(chan rpcReply, 1)
	ctx, cancel := context.WithTimeout(t.Context(), 25*time.Second)
	defer cancel()
	go func() { done <- goalRPC(ctx, c, method, params) }()
	var gestures []linkcore.VideoAction
	for {
		select {
		case a := <-c.actions:
			if len(gestures) >= len(frames) {
				t.Fatalf("unexpected gesture %s", a.Action)
			}
			at := time.Now()
			c.receipts <- linkcore.Response{Generation: c.generation, Swipe: &linkcore.SwipeReceipt{ReleasedAt: &at}}
			time.Sleep(time.Millisecond)
			publishGoalFrame(c, frames[len(gestures)])
			gestures = append(gestures, a)
		case reply := <-done:
			if reply.Error != nil || len(c.actions) > 0 || len(gestures) != len(frames) {
				t.Fatalf("unexpected result %+v after %v, error %+v", reply.Result, gestures, reply.Error)
			}
			return reply.Result.(goalResult), gestures
		case <-ctx.Done():
			t.Fatal("goal hung")
		}
	}
}

func TestLocalExecutionOpen(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		c := localFixture(t, listItems("A", "B", "C", "D", "E", "F"))
		got, actions := gestureResult(t, c, "open", openRow, listItems("E", "F", "G", "H", "I"), listItems("H", "I", "J", "Target", "K"), []element{phoneLabel("Details", .5, .1)})
		if !got.Verified || got.Outcome != "done" || got.Match.Text != "Details" || got.View.Revision != 6 || got.Taps != 1 || got.Swipes != 2 || c.presented.Revision != 6 {
			t.Fatal(got)
		}
		if actions[0].Action != "swipe" || actions[0].From[1] <= actions[0].To[1] || actions[1].Action != "swipe" || actions[2].Action != "tap" || actions[2].Point[1] != .46 {
			t.Fatal(actions)
		}
		if got.ResponseMS < 2*visionInterval.Milliseconds() {
			t.Fatal("unsettled list")
		}
	})
}

const adjustSize = `"label":"Size","increase":"Up","decrease":"Down"`

func TestLocalExecutionAdjust(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		size := func(v int) []element { return listItems(fmt.Sprintf("Size %d", v), "Up", "Down") }
		for _, i := range []int{1, -1} {
			c := localFixture(t, size(0))
			got, actions := gestureResult(t, c, "adjust", adjustSize+fmt.Sprintf(`,"value":%d`, 5*i), size(i), size(2*i), size(3*i), size(4*i), size(5*i))
			if !got.Verified || got.Taps != 5 || got.Swipes != 0 || got.View.Revision != 8 {
				t.Fatal(got)
			}
			for _, a := range actions {
				if a.Action != "tap" || (a.Point[1] < .34) != (i > 0) {
					t.Fatal(a)
				}
			}
		}
		for _, v := range []int{-1, 0, 2} {
			c := localFixture(t, size(0))
			got, _ := gestureResult(t, c, "adjust", adjustSize+`,"value":3`, size(v))
			if got.Verified || got.Reason != "unexpected_value" || got.Taps != 1 {
				t.Fatal(got)
			}
		}
	})
}

func TestLocalExecutionStops(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		a := listItems("A", "B", "C", "D", "E", "F")
		b := listItems("D", "E", "F", "G", "H", "I")
		for _, tt := range []struct {
			reason string
			extra  string
			pages  [][]element
		}{
			{"no_list_progress", "", [][]element{a}},
			{"no_list_progress", "", [][]element{b, a}},
			{"heading_unavailable", "", [][]element{b[1:]}},
			{"ambiguous_target", "", [][]element{listItems("Target", "Target")}},
			{"swipe_limit", `,"max_swipes":1`, [][]element{b}},
		} {
			c := localFixture(t, a)
			got, _ := gestureResult(t, c, "open", openRow+tt.extra, tt.pages...)
			if got.Verified || got.Taps != 0 || got.Reason != tt.reason || got.Swipes != len(tt.pages) {
				t.Fatal(tt.reason, got)
			}
		}
		c := localFixture(t, a)
		got, actions := gestureResult(t, c, "locate", `"text":"Target","direction":"up"`, listItems("Target", "A", "B", "C"))
		if !got.Verified || got.Swipes != 1 || got.Taps != 0 || actions[0].From[1] >= actions[0].To[1] {
			t.Fatal(got)
		}
	})
}

func TestLocalExecutionInterruptedReceipt(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		c := localFixture(t, listItems("Target"))
		aborted := false
		c.abort = func() { aborted = true }
		r := goalRPC(t.Context(), c, "open", openRow+`,"timeout_ms":100`)
		got := r.Result.(goalResult)
		if !aborted || got.Verified || got.Sent != nil || got.Outcome != "unknown" || got.Reason != "goal_timeout" || got.View != nil || len(c.actions) != 1 {
			t.Fatal(got)
		}
	})
}

func TestLocalExecutionLateAndForeignReceipts(t *testing.T) {
	for _, tc := range []struct {
		generation uint64
		offset     time.Duration
	}{{8, -time.Second}, {8, time.Minute}, {7, 0}} {
		c := localFixture(t, listItems("Target"))
		aborted := false
		c.abort = func() { aborted = true }
		at := time.Now().Add(tc.offset)
		c.receipts <- linkcore.Response{Generation: tc.generation, Swipe: &linkcore.SwipeReceipt{ReleasedAt: &at}}
		reply := goalRPC(t.Context(), c, "open", openRow)
		got := reply.Result.(goalResult)
		if !aborted || got.Outcome != "unknown" || got.Sent != nil || got.Taps != 0 || got.Verified || len(c.actions) != 1 {
			t.Fatal(tc, got)
		}
	}
}

func TestLocalExecutionPageBinding(t *testing.T) {
	for _, tc := range []string{"clock", "list", "heading", "generation", "focus"} {
		t.Run(tc, func(t *testing.T) {
			c := localFixture(t, listItems("Target"))
			presented := *c.presented
			presented.Revision--
			presented.Items = append([]element(nil), presented.Items...)
			switch tc {
			case "clock":
				presented.grid[cols] ^= 128
				presented.grid[cols+1] ^= 128
			case "list":
				presented.grid[100*cols] ^= 128
				presented.grid[100*cols+1] ^= 128
			case "heading":
				presented.Items[0].Text = "Mail"
			case "generation":
				presented.Generation--
			case "focus":
				c.live.focus.Store(sampleFocus())
			}
			c.presented = &presented
			r, _ := c.dispatch(t.Context(), []byte(`{"jsonrpc":"2.0","method":"locate","id":1,"params":{"revision":2,"anchor":"List","text":"Target"}}`), map[string]bool{})
			if tc == "clock" {
				if r.Error != nil || !r.Result.(goalResult).Verified {
					t.Fatal(r)
				}
			} else if r.Error == nil || r.Error.Outcome != "not_sent" {
				t.Fatal(r)
			}
			if len(c.actions) != 0 {
				t.Fatal("page check emitted a gesture")
			}
		})
	}
}

func TestLocalExecutionWrongDestination(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		c := localFixture(t, listItems("Target"))
		got, _ := gestureResult(t, c, "open", openRow, listItems("Other"))
		if got.Verified || got.Reason != "observation_timeout" || got.Taps != 1 || got.Sent == nil || !*got.Sent {
			t.Fatal(got)
		}
	})
}

func TestLabelWhitespace(t *testing.T) {
	for _, s := range []string{"", "\t 候选  字 \n", "Open App", "\u3000测试\u00a0文本\t", "école\u2003Åland", "\x00", " \xff\t\r\u0085 x "} {
		if got, want := normalized(s), strings.Join(strings.Fields(s), " "); got != want {
			t.Fatalf("%q: %q, want %q", s, got, want)
		}
	}
}

func TestLocalExecutionInterrupt(t *testing.T) {
	for _, stop := range []bool{true, false} {
		t.Run(fmt.Sprint(stop), func(t *testing.T) {
			c := localFixture(t, listItems("Target"))
			in, writer := io.Pipe()
			defer in.Close()
			defer writer.Close()
			ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
			defer cancel()
			done := make(chan error, 1)
			var buf bytes.Buffer
			go func() { done <- c.serve(ctx, in, json.NewEncoder(&buf)) }()
			fmt.Fprintln(writer, `{"jsonrpc":"2.0","method":"open","id":1,"params":{"revision":3,"anchor":"List",`+openRow+`}}`)
			select {
			case <-c.actions:
			case <-ctx.Done():
				t.Fatal("missing gesture")
			}
			if stop {
				fmt.Fprintln(writer, `{"jsonrpc":"2.0","method":"stop","id":2}`)
			} else {
				writer.Close()
			}
			if err := <-done; err != nil || ctx.Err() != nil || len(c.actions) != 0 || !strings.Contains(buf.String(), `"outcome":"unknown"`) {
				t.Fatal(err, buf.String())
			}
		})
	}
}
