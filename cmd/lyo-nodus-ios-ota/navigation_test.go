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

func menu(title string, rows ...string) []element {
	items := listItems(rows...)
	items[0].Text = title
	return items
}

func TestNavigateAdmission(t *testing.T) {
	for _, params := range []string{
		`"path":[]`, `"path":[" A ","a"]`, `"path":["list"]`, `"path":[" "]`, `"path":[null]`,
		`"path":["A"],"actions":["tap"]`, `"path":[{"point":[0.2,0.3]}]`,
		`"path":["A","B","C","D","E","F","G","H","I"]`,
		`"path":["A","B","C","D","E","F","G","H"],"more":true`,
		`"path":["A"],"after":1`, `"path":["A"],"path":["A"]`,
	} {
		c := localFixture(t, listItems("A"))
		r := goalRPC(t.Context(), c, "navigate", params)
		if r.Error == nil || len(c.actions) != 0 || c.continuation != nil {
			t.Fatal(params, r)
		}
	}
	for _, state := range []string{"missing", "duplicate", "disabled", "secure", "uncertain", "outside", "heading"} {
		c := localFixture(t, listItems("A"))
		switch state {
		case "missing":
			c.presented.Items[1].Text = "B"
		case "duplicate":
			c.presented.Items = append(c.presented.Items, c.presented.Items[1])
		case "disabled":
			c.presented.Items[1].Disabled = true
		case "secure":
			c.presented.Items[1].Secure = true
		case "uncertain":
			c.presented.Items[1].Confidence = .4
		case "outside":
			c.presented.Items[1].Bounds[1] = .02
		case "heading":
			c.presented.Items[0].Bounds[1] = .4
		}
		r := goalRPC(t.Context(), c, "navigate", `"path":["A"],"more":true`)
		if r.Error != nil || r.Result.(goalResult).Verified || len(c.actions) > 0 || c.continuation != nil {
			t.Fatal(state, r)
		}
	}
}

func TestNavigateVerifiedPrefix(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		c := localFixture(t, listItems("A"))
		got, actions := gestureResult(t, c, "navigate", `"path":["A","B","C"]`, menu("A", "Other", "B"), menu("B", "C"), menu("C"))
		if !got.Verified || got.Completed != 3 || got.Taps != 3 || got.Match.Text != "C" || got.View == nil || got.View.Revision != 6 || actions[1].Point[1] <= actions[0].Point[1] {
			t.Fatal(got, actions)
		}
		c = localFixture(t, listItems("A"))
		got, _ = gestureResult(t, c, "navigate", `"path":["A","B","C"],"more":true`, menu("A", "B"), menu("B", "C", "C"))
		if got.Verified || got.Completed != 2 || got.Taps != 2 || got.Reason != errAmbiguous.Error() || got.View == nil || c.continuation != nil {
			t.Fatal(got)
		}
		for _, items := range [][]element{listItems("A", "B"), menu("Other", "B"), {phoneLabel("List", .5, .08), phoneLabel("A", .22, .09)}} {
			c = localFixture(t, listItems("A"))
			got, _ = gestureResult(t, c, "navigate", `"path":["A","B"]`, items)
			if got.Verified || got.Completed != 0 || got.Taps != 1 || got.Reason != "observation_timeout" {
				t.Fatal(got)
			}
		}
	})
}

const routeFirst = `{"jsonrpc":"2.0","id":"start","method":"navigate","params":{"revision":3,"anchor":"List","path":["A"],"more":true}}`
const routeNext = `{"jsonrpc":"2.0","id":2,"method":"navigate","params":{"after":"start","path":["B"]}}`

func TestNavigateLinkedInput(t *testing.T) {
	for _, mode := range []string{"complete", "changed", "wrong_id", "duplicate_id", "intervening", "timeout", "retry", "cycle", "budget", "restart", "malformed", "wrong_generation"} {
		t.Run(mode, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				c := localFixture(t, listItems("A"))
				seen := map[string]bool{}
				run := func(line string) rpcReply {
					r, _ := c.dispatch(t.Context(), []byte(line), seen)
					return r
				}
				respond := func(title, next string) {
					a := <-c.actions
					if a.Action != "tap" {
						t.Errorf("unexpected %s", a.Action)
					}
					at := time.Now()
					c.receipts <- linkcore.Response{Generation: c.generation, Swipe: &linkcore.SwipeReceipt{ReleasedAt: &at}}
					time.Sleep(time.Millisecond)
					publishGoalFrame(c, menu(title, next))
				}
				go respond("A", "B")
				got := run(routeFirst).Result.(goalResult)
				if !got.Verified || got.Completed != 1 || got.View != nil || c.presented != nil || c.continuation == nil {
					t.Fatal(got)
				}
				line := routeNext
				switch mode {
				case "complete":
					go respond("B", "Finish")
				case "changed":
					publishGoalFrame(c, menu("A", "B"))
				case "wrong_id":
					line = strings.Replace(line, "start", "other", 1)
				case "duplicate_id":
					line = strings.Replace(line, `"id":2`, `"id":"start"`, 1)
				case "intervening":
					run(`{"jsonrpc":"2.0","id":4,"method":"read"}`)
				case "timeout":
					time.Sleep(21 * time.Second)
				case "retry":
					run(`{bad`)
				case "cycle":
					line = strings.Replace(line, `["B"]`, `["List"]`, 1)
				case "budget":
					line = strings.Replace(line, `["B"]`, `["B","C","D","E","F","G","H","I"]`, 1)
				case "restart":
					line = strings.Replace(line, `"after"`, `"timeout_ms":60000,"after"`, 1)
				case "malformed":
					line = strings.Replace(line, `"after"`, `"after":9,"after"`, 1)
				case "wrong_generation":
					c.live.generation++
				}
				r := run(line)
				if mode == "complete" {
					if r.Error != nil || !r.Result.(goalResult).Verified || r.Result.(goalResult).View == nil {
						t.Fatal(r)
					}
				} else if r.Error == nil {
					t.Fatal("unverified continuation", r)
				}
				if c.continuation != nil || len(c.actions) > 0 {
					t.Fatal("retained a link or sent an extra tap")
				}
			})
		})
	}
}

func TestNavigateStreamAndStop(t *testing.T) {
	for _, stop := range []bool{false, true} {
		t.Run(fmt.Sprint(stop), func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
			defer cancel()
			c := localFixture(t, listItems("A"))
			in, w := io.Pipe()
			defer w.Close()
			defer in.Close()
			out, wr := io.Pipe()
			defer out.Close()
			defer wr.Close()
			done := make(chan error, 1)
			go func() { done <- c.serve(ctx, in, json.NewEncoder(wr)); wr.Close() }()
			reader := json.NewDecoder(out)
			var ready map[string]any
			if reader.Decode(&ready) != nil || ready["method"] != "ready" {
				t.Fatal("no ready")
			}
			request := func(s string) {
				if _, err := fmt.Fprintln(w, s); err != nil {
					t.Fatal(err)
				}
			}
			recv := func() {
				select {
				case a := <-c.actions:
					if a.Action != "tap" {
						t.Fatal(a)
					}
				case <-ctx.Done():
					t.Fatal("missing tap")
				}
			}
			reply := func() goalResult {
				var r struct{ Result goalResult }
				if err := reader.Decode(&r); err != nil {
					t.Fatal(err)
				}
				return r.Result
			}
			sendFrame := func(items []element) {
				at := time.Now()
				c.receipts <- linkcore.Response{Generation: c.generation, Swipe: &linkcore.SwipeReceipt{ReleasedAt: &at}}
				time.Sleep(time.Millisecond)
				publishGoalFrame(c, items)
			}
			request(routeFirst)
			recv() // The second part has not arrived yet.
			request(routeNext)
			last := `{"jsonrpc":"2.0","id":3,"method":"stop"}`
			if stop {
				request(last)
				if r := reply(); r.Outcome != "unknown" || r.Verified {
					t.Fatal(r)
				}
				var rejected rpcReply
				if reader.Decode(&rejected) != nil || rejected.Error == nil {
					t.Fatal(rejected)
				}
			} else {
				sendFrame(menu("A", "B"))
				if r := reply(); !r.Verified || r.View != nil || r.Completed != 1 {
					t.Fatal(r)
				}
				recv()
				sendFrame(menu("B"))
				if r := reply(); !r.Verified || r.View == nil || r.Completed != 1 {
					t.Fatal(r)
				}
				request(last)
			}
			var end bytes.Buffer
			if _, err := io.Copy(&end, out); err != nil {
				t.Fatal(err)
			}
			if err := <-done; err != nil || !strings.Contains(end.String(), `"result":true`) || len(c.actions) != 0 {
				t.Fatal(err, end.String())
			}
		})
	}
}

func TestNavigationFrameIdentity(t *testing.T) {
	c := localFixture(t, listItems("A"))
	s := c.presented
	if !c.live.sameFrame(s) {
		t.Fatal("fresh frame rejected")
	}
	for _, mutate := range []func(*observation){
		func(o *observation) { o.Frame++ }, func(o *observation) { o.Generation++ },
		func(o *observation) { o.Revision++ }, func(o *observation) { o.Received = o.Received.Add(time.Microsecond) },
		func(o *observation) { o.Width++ }, func(o *observation) { o.focus = sampleFocus() },
	} {
		copy := *s
		mutate(&copy)
		if c.live.sameFrame(&copy) {
			t.Fatal("reused an unrelated frame")
		}
	}
}

func TestLocalTapEarlyReadIsOneShot(t *testing.T) {
	now := time.Now()
	at := now.Add(-time.Millisecond)
	p := liveLoop{liveFeed: &liveFeed{settledOnly: true}, changed: now}
	if p.earlyRead(now, now) {
		t.Fatal("no receipt")
	}
	p.tapRelease.Store(&at)
	if p.earlyRead(now, at) || p.earlyRead(now.Add(time.Millisecond), now) {
		t.Fatal("old or unchanged frame claimed the tap")
	}
	if !p.earlyRead(now, now) || p.earlyRead(now, now) {
		t.Fatal("expected exactly one early read")
	}
}
