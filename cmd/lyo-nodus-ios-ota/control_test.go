package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/zjz-connect/ios-ota/internal/linkcore"
)

func TestControlOptions(t *testing.T) {
	if o, err := parseControl([]string{"--prepare"}); err != nil || !o.prepare {
		t.Fatal("offline preparation unavailable")
	}
	for _, args := range []string{"--vnc --clipboard", "--vnc --native", "--vnc --web", "--vnc --watch", "--audio --native", "--audio --read", "--audio --watch", "--prepare", "--web --read", "--web --native", "--check --web", "--read --watch", "--check --read", "--duration 1ms", "--duration 1801s", "--duration 0s", "--check --duration 1s", "extra"} {
		if _, err := parseControl(strings.Fields("--profile private " + args)); err == nil {
			t.Errorf("accepted %q", args)
		}
	}
	for _, args := range []string{"--vnc", "--vnc --keyboard --audio", "--audio", "--web --audio", "--web", "--web --keyboard --clipboard", "--check", "--watch --duration 1s", "--read", "--duration 30m", ""} {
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

func TestConfirmationPreservesActualFrameTime(t *testing.T) {
	now := time.Now()
	frame := linkcore.VideoFrame{Sequence: 3, ReceivedAt: now.Add(-time.Minute)}
	ctl := controller{generation: 6, display: videoDisplay{last: frame}}
	resp := linkcore.Response{Generation: 6, Event: "video_confirmed", Video: &linkcore.VideoStats{Frames: 3, Packets: 20, SenderReports: 1, SenderPackets: 19, ConfirmedAt: now}}
	if ctl.consume(resp) == nil {
		t.Fatal("accepted a lower packet count")
	}
	resp.Video.SenderPackets = 20
	if err := ctl.consume(resp); err != nil {
		t.Fatal(err)
	}
	if !ctl.display.last.ReceivedAt.Equal(frame.ReceivedAt) || !ctl.display.confirmed.Equal(now) {
		t.Fatal("frame or confirmation time lost")
	}
	if ctl.consume(resp) == nil {
		t.Fatal("accepted duplicate confirmation")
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
	if err = c.consume(linkcore.Response{Generation: 2, Frame: &frame, MediaData: raw}); err != nil {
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

func TestControlNativeNoVideo(t *testing.T) {
	ctx := t.Context()
	c := controller{native: true, ready: make(chan struct{}), actions: make(chan linkcore.VideoAction, 10), receipts: make(chan linkcore.Response, 10)}
	if err := c.consume(linkcore.Response{OK: true, Event: "control_ready", Generation: 42, Continuity: &linkcore.Continuity{SessionID: "A"}}); err != nil {
		t.Fatal(err)
	}
	if c.sessionID != "A" || c.generation != 42 {
		t.Fatal("missing continuity")
	}
	select {
	case <-c.ready:
	default:
		t.Fatal("no control ready")
	}
	now := time.Now()
	seen := map[string]bool{}
	reject := []string{
		`{"jsonrpc":"2.0","id":1,"method":"frame","params":{"output":"relative.png"}}`,
		`{"jsonrpc":"2.0","id":2,"method":"tap","params":{"text":"Hello"}}`,
	}
	for _, req := range reject {
		reply, _ := c.dispatch(ctx, []byte(req), seen)
		if reply.Error == nil || reply.Error.Code != -32602 {
			t.Fatal(reply)
		}
	}
	if len(c.actions) != 0 {
		t.Fatal("sent before admission")
	}
	c.receipts <- linkcore.Response{OK: true, Event: "control_reply", Generation: 42, Tree: &linkcore.ControlTree{Received: now, Width: 400, Height: 900, Nodes: []linkcore.ControlNode{{Index: 1, Role: "button", Identifier: "ok", Bounds: [4]float64{.3, .4, .2, .1}}}}}
	c.receipts <- linkcore.Response{OK: true, Event: "video_gesture", Generation: 42, Swipe: &linkcore.SwipeReceipt{ReleasedAt: &now}}
	c.receipts <- linkcore.Response{OK: true, Event: "control_reply", Generation: 42, Tree: &linkcore.ControlTree{Received: now.Add(time.Microsecond), Width: 400, Height: 900, Nodes: []linkcore.ControlNode{{Index: 1, Role: "text", Label: "成功"}}}}
	reply, _ := c.dispatch(ctx, []byte(`{"jsonrpc":"2.0","id":3,"method":"tap","params":{"identifier":"ok","expect":{"label":"成功"}}}`), seen)
	if reply.Error != nil || reply.Result.(actionResult).Outcome != "done" || len(c.actions) != 3 {
		t.Fatalf("result %+v err %+v", reply.Result, reply.Error)
	}
	if (<-c.actions).Action != "tree" {
		t.Fatal("missing read")
	}
	if a := <-c.actions; a.Action != "tap" || a.Point[0] != .4 || a.Point[1] != .45 {
		t.Fatal(a)
	}
	if (<-c.actions).Action != "tree" || c.display.decoder != nil {
		t.Fatal("unexpected video decode")
	}
}

func TestNativeSessionProtocol(t *testing.T) {
	var c controller
	if c.consume(linkcore.Response{OK: true, Event: "control_ready", Generation: 10}) == nil {
		t.Fatal("unexpected readiness")
	}
	c.native = true
	if c.consume(linkcore.Response{OK: true, Event: "video_access_unit", Generation: 10, Frame: &linkcore.VideoFrame{}}) == nil {
		t.Fatal("unexpected video")
	}
	for _, arguments := range []string{"--native --read", "--native --tree", "--native --watch", "--native --check"} {
		if _, err := parseControl(strings.Fields("--profile private " + arguments)); err == nil {
			t.Fatal(arguments)
		}
	}
}

func TestNativeExplicitStillOnly(t *testing.T) {
	c := controller{generation: 1, native: true, actions: make(chan linkcore.VideoAction, 1), receipts: make(chan linkcore.Response, 1)}
	raw, err := base64.StdEncoding.DecodeString(redBlueFrames["h264"])
	if err != nil {
		t.Fatal(err)
	}
	var display videoDisplay
	defer display.close()
	if _, _, err = display.decode(linkcore.VideoFrame{Sequence: 1, Codec: "h264", ReceivedAt: time.Now()}, raw); err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	src := filepath.Join(dir, "src.png")
	if _, _, err = display.snapshot(src); err != nil {
		t.Fatal(err)
	}
	png, err := os.ReadFile(src)
	if err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(dir, "still.png")
	for i := 0; i < 2; i++ {
		c.receipts <- linkcore.Response{OK: true, Event: "control_reply", Generation: 1, ImageBytes: len(png), ScreenshotPNG: png}
		params, _ := json.Marshal(map[string]string{"output": file})
		_, err = c.execute(t.Context(), rpcRequest{Method: "frame", Params: params})
		if (i == 0) != (err == nil) {
			t.Fatalf("overwrite boundary %v", err)
		}
		if a := <-c.actions; a.Action != "screenshot" || a.Value != "" {
			t.Fatal("wrong still request or leaked output")
		}
	}
	saved, err := os.ReadFile(file)
	if err != nil || !bytes.Equal(saved, png) {
		t.Fatal("changed PNG")
	}
	if c.display.decoder != nil {
		t.Fatal("decoder created in native session")
	}
}

func TestLaunchVerificationIsOneDispatch(t *testing.T) {
	c := controller{native: true, generation: 2, actions: make(chan linkcore.VideoAction, 5), receipts: make(chan linkcore.Response, 5)}
	for _, params := range []string{
		`{"bundle_identifier":"bad id"}`,
		`{"bundle_identifier":"dev.lyo.fixture","terminate":true}`,
		`{"bundle_identifier":"dev.lyo.fixture","arguments":[]}`,
		`{"bundle_identifier":"dev.lyo.fixture","timeout_ms":100}`,
		`{"bundle_identifier":"dev.lyo.fixture","expect":{"text":"anything"}}`,
	} {
		if _, err := c.launch(t.Context(), []byte(params)); err != errParams {
			t.Fatal("invalid launch", err)
		}
	}
	if len(c.actions) != 0 {
		t.Fatal("dispatch before admission")
	}
	at := time.Now().Add(-time.Second)
	c.receipts <- linkcore.Response{Event: "control_reply", OK: true, Generation: 2, Input: &linkcore.InputResult{At: at, Outcome: "sent"}}
	c.receipts <- linkcore.Response{Event: "control_reply", Generation: 2, ErrorCode: "launch_transition"}
	c.receipts <- linkcore.Response{Event: "control_reply", OK: true, Generation: 2, Tree: &linkcore.ControlTree{
		Received: time.Now(), Width: 390, Height: 844, Nodes: []linkcore.ControlNode{{Identifier: "position", Role: "adjustable", Label: "Position"}},
	}}
	r, err := c.launch(t.Context(), []byte(`{"bundle_identifier":"dev.lyo.control-fixture","expect":{"identifier":"position"}}`))
	if err != nil || !r.(actionResult).Verified {
		t.Fatalf("expected confirmed launch %v %v", r, err)
	}
	for _, want := range []string{"launch", "launch.tree", "launch.tree"} {
		if len(c.actions) == 0 || (<-c.actions).Action != want {
			t.Fatalf("missing %s", want)
		}
	}
	if len(c.actions) != 0 {
		t.Fatal("extra requests")
	}
	c.receipts <- linkcore.Response{Event: "control_reply", Generation: 2, Input: &linkcore.InputResult{Outcome: "unknown"}, ErrorCode: "launch_unconfirmed"}
	r, err = c.launch(t.Context(), []byte(`{"bundle_identifier":"dev.lyo.control-fixture"}`))
	if err != nil || r.(actionResult).Outcome != "unknown" || len(c.actions) != 1 {
		t.Fatal("unconfirmed launch misreported or replayed")
	}
}
