package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/zjz-connect/ios-ota/internal/linkcore"
)

func TestControlOptions(t *testing.T) {
	for _, args := range []string{"--read --watch", "--check --read", "--duration 1ms", "--duration 1801s", "--duration 0s", "--check --duration 1s", "extra"} {
		if _, err := parseControl(strings.Fields("--profile private " + args)); err == nil {
			t.Errorf("accepted %q", args)
		}
	}
	for _, args := range []string{"--check", "--watch --duration 1s", "--read", "--duration 30m", ""} {
		if _, err := parseControl(strings.Fields("--profile private " + args)); err != nil {
			t.Errorf("%s: %v", args, err)
		}
	}
}

func TestControlDisallowsMalformedAndRepeatedRequests(t *testing.T) {
	c := controller{}
	for _, raw := range []string{
		`{}`, `[]`, `{"method":"stop","id":1}`, `{"jsonrpc":"2.0","method":"tap","id":1.5}`,
		`{"jsonrpc":"2.0","method":"tap","id":null}`, `{"jsonrpc":"2.0","method":"tap","id":true}`,
		`{"jsonrpc":"2.0","method":"stop","id":1,"id":2}`,
		`{"jsonrpc":"2.0","method":"stop","id":1,"params":null}`,
		`{"jsonrpc":"2.0","method":"stop","id":1,"extra":1}`,
		`{"jsonrpc":"2.0","method":"tap","id":1,"params":{"point":[null,1]}}`,
		`{"jsonrpc":"2.0","method":"tap","id":1,"params":{"text":"one","point":[0,1]}}`,
		`{"jsonrpc":"2.0","method":"tap","id":1,"params":{"p\u006fint":[0,1],"point":[0,1]}}`,
		`{"jsonrpc":"2.0","method":"wait","id":1,"params":{"text":"A","timeout_ms":20000}}`,
		`{"jsonrpc":"2.0","method":"tap","id":1,"params":{"text":"A","expect":{}}}`,
		`{"jsonrpc":"2.0","method":"swipe","id":1,"params":{"from":[0,1],"to":[0,1],"duration_ms":50}}`,
		`{"jsonrpc":"2.0","method":"frame","id":1,"params":{"output":"relative.png"}}`,
		`{"jsonrpc":"2.0","method":"shell","id":1}`,
		`{"jsonrpc":"2.0","method":"read","id":1,"params":{"hidden":true}}`,
	} {
		reply, end := c.dispatch(t.Context(), []byte(raw), map[string]bool{})
		if reply.Error == nil || reply.Error.Outcome != "not_sent" || reply.Error.Code == -32000 || end {
			t.Errorf("accepted %s: %+v", raw, reply)
		}
	}
	var out bytes.Buffer
	in := strings.NewReader(`{"jsonrpc":"2.0","id":"n","method":"find","params":{"text":"Voice"}}
{"jsonrpc":"2.0","id":"n","method":"stop"}
{"jsonrpc":"2.0","id":4,"method":"stop"}
`)
	if err := c.serve(t.Context(), in, json.NewEncoder(&out)); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "duplicate_id") || !strings.Contains(out.String(), "stale_screen") || bytes.Count(out.Bytes(), []byte{'\n'}) != 4 {
		t.Fatal(out.String())
	}
}

func TestVisualTargetsAreUniqueAndCurrent(t *testing.T) {
	item := element{Text: " Voice\nTranscription ", Bounds: rect{0.5, 0.5, 0.2, 0.1}, Confidence: 0.9}
	o := observation{Items: []element{item}, Generation: 1, Frame: 22, Width: 320, Height: 680}
	q := selector{Text: "voice  transcription"}
	if got, err := o.unique(q); err != nil || got != item || got.Bounds.center()[0] != 0.6 {
		t.Fatal(got, err)
	}
	if _, err := o.unique(selector{Text: "Voice"}); err != errMissing {
		t.Fatal("partial text match")
	}
	old := o
	old.Frame--
	if o.sameScreen(&old) || !old.sameScreen(&o) {
		t.Fatal("invalid frame order")
	}
	old.Generation = 2
	if old.sameScreen(&o) {
		t.Fatal("accepted cross-generation observation")
	}
	old = o
	for j := 0; j < 90; j++ {
		old.grid[(rows/2+j/10)*cols+cols/2+j%10] = 200
	}
	if !o.sameScreen(&old) || !o.grid.changed(&old.grid, item.Bounds) {
		t.Fatal("missed moved row")
	}
	o.Items = append(o.Items, item)
	if _, err := o.unique(q); err != errAmbiguous {
		t.Fatal("ambiguous action")
	}
	now := time.Now()
	if !fresh(now, now) || fresh(now.Add(-3*time.Second), now) || fresh(now.Add(time.Second), now) {
		t.Fatal("clock bounds")
	}
}

func TestScreenRPCDispatchAndCancellation(t *testing.T) {
	raw, err := base64.StdEncoding.DecodeString(redBlueFrames["h264"])
	if err != nil {
		t.Fatal(err)
	}
	c := controller{ready: make(chan struct{}), actions: make(chan linkcore.VideoAction, 2), receipts: make(chan linkcore.Response, 1)}
	defer c.display.close()
	frame := linkcore.VideoFrame{Sequence: 1, ReceivedAt: time.Now(), Codec: "h264"}
	if err = c.consume(linkcore.Response{Generation: 2, Frame: &frame, FrameData: raw}); err != nil {
		t.Fatal(err)
	}
	sample, err := c.display.sample(2)
	if err != nil {
		t.Fatal(err)
	}
	sample.release()
	if sample.screen.grid[cols*20+10] <= sample.screen.grid[cols*150+10] {
		t.Fatal("top and bottom reversed")
	}
	now := time.Now()
	c.receipts <- linkcore.Response{Generation: 2, Swipe: &linkcore.SwipeReceipt{ReleasedAt: &now, Reports: 3}}
	var buf bytes.Buffer
	in := strings.NewReader(`{"jsonrpc":"2.0","id":"a","method":"tap","params":{"point":[0.25,0.7]}}
{"jsonrpc":"2.0","id":"a","method":"tap","params":{"point":[0.25,0.7]}}
`)
	if err = c.serve(t.Context(), in, json.NewEncoder(&buf)); err != nil {
		t.Fatal(err)
	}
	scan := bufio.NewScanner(&buf)
	for _, key := range []string{`"method":"ready"`, `"outcome":"sent"`, `"message":"duplicate_id"`} {
		if !scan.Scan() || !strings.Contains(scan.Text(), key) {
			t.Fatalf("missing %q in %v", key, scan.Text())
		}
	}
	if len(c.actions) != 1 {
		t.Fatal("replayed input")
	}
	ctx, cancel := context.WithCancel(t.Context())
	c.actions = make(chan linkcore.VideoAction)
	go func() { <-c.actions; cancel() }()
	result, err := c.send(ctx, linkcore.VideoAction{Action: "tap", Point: []float64{0, 0}}, nil, 0)
	if err != nil || result.(actionResult).Outcome != "unknown" || result.(actionResult).Sent != nil {
		t.Fatal(result, err)
	}
}

func TestControlNativeSelectorAndFreshness(t *testing.T) {
	now := time.Now()
	tree := linkcore.ControlTree{Width: 440, Height: 956, Received: now, Nodes: []linkcore.ControlNode{
		{Role: "button", Label: "语音", Identifier: "voice"},
		{Role: "text", Label: "语音"},
	}}
	before := observation{Generation: 11, Width: 1328, Height: 2896, Received: now.Add(-time.Second)}
	current := before
	current.Frame = 25
	screen, err := readTree(&tree, &before, &current)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := screen.unique(selector{Label: "语音"}); err != errAmbiguous {
		t.Fatal("duplicate label")
	}
	for _, q := range []selector{{Label: "语音", Role: "button"}, {Identifier: "voice"}} {
		if !q.valid() || !q.native() {
			t.Fatal(q)
		}
		if v, err := screen.unique(q); err != nil || v.Identifier != "voice" {
			t.Fatal(v, err)
		}
	}
	if _, err := screen.unique(selector{Identifier: "Voice"}); err != errMissing {
		t.Fatal("identifier must be exact")
	}
	current.Generation++
	if _, err := readTree(&tree, &before, &current); err != errStale {
		t.Fatal(err)
	}
	tree.Width = 756
	if _, err := readTree(&tree, &before, &before); err == nil {
		t.Fatal("mismatched coordinates")
	}
}
