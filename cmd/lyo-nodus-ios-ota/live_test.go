package main

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"strings"
	"testing"
	"time"

	"github.com/zjz-connect/ios-ota/internal/linkcore"
)

func TestLiveModel(t *testing.T) {
	langs := recognitionLanguages(true)
	seen := make(map[string]bool)
	for _, lang := range langs {
		if lang == "" || seen[lang] {
			t.Fatalf("invalid live language %q", lang)
		}
		seen[lang] = true
	}
	if len(seen) != 50 || !seen["zh-Hans"] || !seen["zh-Hant"] || !seen["ja-JP"] || !seen["en-US"] || !seen["de"] || !seen["fr"] {
		t.Fatalf("unexpected language coverage: %v", langs)
	}
	v := &visionWorker{}
	if v.computeUnits() != "cpuOnly" {
		t.Fatal("unexpected compute policy without a Neural Engine")
	}
	v.neuralEngine.Store(true)
	if v.computeUnits() != "cpuAndNeuralEngine" {
		t.Fatal("Neural Engine not enabled")
	}
}

func TestLiveOptions(t *testing.T) {
	opts, e := parseControl([]string{"--profile", "fixture", "--live"})
	if e != nil || !opts.live || opts.native || opts.audio || opts.keyboard || opts.clipboard {
		t.Fatal(opts, e)
	}
	for _, other := range []string{"--check", "--web", "--read", "--watch", "--tree", "--native", "--vnc", "--prepare"} {
		if _, e := parseControl([]string{"--profile", "fixture", "--live", other}); e == nil {
			t.Error(other)
		}
	}
}

func TestVerticalMotion(t *testing.T) {
	var a, b grid
	for y := range rows {
		for x := range cols {
			a[y*cols+x] = byte((x*11 + y*y*3 + 7*x*y) % 251)
		}
	}
	if verticalShift(&a, &a) != 0 {
		t.Fatal("still")
	}
	for _, d := range []int{-31, -7, -1, 2, 13, 44} {
		b = a
		for y := rows / 4; y < rows-rows/4; y++ {
			copy(b[(y+d)*cols:], a[y*cols:(y+1)*cols])
		}
		if got := verticalShift(&a, &b); got != d {
			t.Errorf("shift %d, want %d", got, d)
		}
	}
	for i := range a {
		a[i] = byte((i / cols) % 4 * 40)
		b[i] = byte((i/cols + 1) % 4 * 40)
	}
	if verticalShift(&a, &b) != 0 {
		t.Fatal("ambiguous rows")
	}
}

func TestMotionReadBudget(t *testing.T) {
	now := time.Now()
	b := previewBudget{last: now, cpu: time.Second}
	if b.available(now.Add(300*time.Millisecond), time.Second+80*time.Millisecond) ||
		!b.available(now.Add(600*time.Millisecond), time.Second+80*time.Millisecond) ||
		b.available(now.Add(499*time.Millisecond), 2*time.Second) ||
		!b.available(now.Add(500*time.Millisecond), 2*time.Second) {
		t.Fatal("incorrect CPU pacing")
	}
	top, bottom := enteringBand(15), enteringBand(-16)
	if top.top != 0 || top.bottom < .2 || top.bottom > .3 || bottom.bottom != 1 || bottom.top < .7 || bottom.top > .8 || enteringBand(rows) != fullScreen {
		t.Fatal(top, bottom)
	}
}

func TestChangedBand(t *testing.T) {
	old := &observation{Width: 480, Height: 900, Generation: 1}
	cur := *old
	if _, diff := changes(old, &cur); diff {
		t.Fatal("idle")
	}
	for x := 10; x < 20; x++ {
		cur.grid[rows/2*cols+x] = 80
	}
	band, diff := changes(old, &cur)
	if !diff || band.top < .4 || band.bottom > .6 {
		t.Fatal(band, diff)
	}
	items := []element{
		{Text: "Title", Bounds: rect{.2, .03, .2, .05}},
		{Text: "Old", Bounds: rect{.2, .44, .4, .135}},
		{Text: "Footer", Bounds: rect{.2, .9, .4, .04}},
	}
	band = band.includeLines(items)
	if band.top >= .44 || band.bottom <= .575 {
		t.Fatal(band)
	}
	next, err := band.update(items, []element{{Text: "New", Bounds: rect{.23, .49, .4, .027}}})
	if err != nil || len(next) != 3 || next[0] != items[0] || next[1].Text != "New" || next[2] != items[2] || items[1].Text != "Old" {
		t.Fatal(next, err)
	}
	if got, err := band.update(items, nil); err != nil || len(got) != 2 || got[1] != items[2] {
		t.Fatal(got, err)
	}
	if _, err := band.update(items, items[:1]); err != errVision {
		t.Fatal("out-of-band element accepted")
	}
	cur.Width++
	if full, changed := changes(old, &cur); !changed || full != fullScreen {
		t.Fatal("size change")
	}
}

func fixtureLive(t *testing.T) (*controller, *observation) {
	t.Helper()
	c := &controller{actions: make(chan linkcore.VideoAction, 4), receipts: make(chan linkcore.Response, 4), ready: make(chan struct{})}
	t.Cleanup(c.display.close)
	b, e := base64.StdEncoding.DecodeString(redBlueFrames["hevc"])
	if e != nil {
		t.Fatal(e)
	}
	f := linkcore.VideoFrame{Sequence: 1, ReceivedAt: time.Now(), Codec: "hevc"}
	if err := c.consume(linkcore.Response{Generation: 8, Frame: &f, MediaData: b}); err != nil {
		t.Fatal(err)
	}
	s, e := c.display.sample(8)
	if e != nil {
		t.Fatal(e)
	}
	s.release()
	s.screen.Revision = 3
	s.screen.Items = []element{{Text: "Play", Confidence: .91, Bounds: rect{.15, .25, .2, .25}}}
	c.live = &liveFeed{generation: 8, display: &c.display, updates: make(chan screenUpdate, 1)}
	c.live.stable.Store(&s.screen)
	return c, &s.screen
}

func TestLiveTransportCountersDoNotRefreshTheScreen(t *testing.T) {
	c, known := fixtureLive(t)
	before := c.display.confirmed
	report := linkcore.VideoStats{
		ElapsedMS: 1000, Frames: 1, Packets: 29, Lost: 2, Skipped: 1, MediaBytes: 4096,
		SenderReports: 1, SenderPackets: 31, ConfirmedAt: time.Now(),
	}
	send := func(generation uint64, r *linkcore.VideoStats) {
		t.Helper()
		if err := c.consume(linkcore.Response{Event: "video_stats", Generation: generation, Video: r}); err != nil {
			t.Fatal(err)
		}
	}
	send(7, &report)
	send(8, nil)
	if _, ok := c.live.stats()["video"]; ok {
		t.Fatal("accepted missing or foreign receiver statistics")
	}
	send(8, &report)
	saved := report
	report.Lost++
	send(8, &linkcore.VideoStats{ElapsedMS: 900, Frames: 1})
	send(8, &linkcore.VideoStats{ElapsedMS: 2000, Frames: 2})
	c.live.discarded.Store(4)
	c.live.failed.Store(3)
	stats := c.live.stats()
	if stats["video"] != saved || stats["decoded"] != uint64(1) ||
		stats["discarded"] != uint64(4) || stats["failed"] != uint64(3) {
		t.Fatalf("unrelated or mutable counts: %v", stats)
	}
	report.ElapsedMS = 2000
	send(8, &report)
	if c.live.stats()["video"] != report || c.display.confirmed != before || c.live.stable.Load() != known {
		t.Fatal("a report must update only the measurement interval")
	}
}

func TestLiveAdmissionAndReceipts(t *testing.T) {
	c, known := fixtureLive(t)
	ctx := t.Context()
	for _, q := range []struct{ method, params, reason string }{
		{"tap", `{"point":[0.23,0.31]}`, "revision_required"},
		{"tap", `{"point":[0.23,0.31],"revision":2}`, "stale_screen"},
		{"swipe", `{"from":[0.5,0.8],"to":[0.5,0.3],"duration_ms":300,"revision":4}`, "stale_screen"},
		{"touch.down", `{"point":[0.23,0.31],"revision":1}`, "stale_screen"},
		{"type", `{"value":"no"}`, "keyboard_disabled"},
		{"key", `{"name":"return"}`, "keyboard_disabled"},
		{"stats", `{"value":"unexpected"}`, "invalid_params"},
	} {
		if _, err := c.execute(ctx, rpcRequest{Method: q.method, Params: []byte(q.params)}); err == nil || err.Error() != q.reason {
			t.Fatalf("%s: %v", q.params, err)
		}
	}
	if len(c.actions) > 0 {
		t.Fatal("unexpected dispatch")
	}
	at := time.Now()
	c.receipts <- linkcore.Response{Generation: 8, Swipe: &linkcore.SwipeReceipt{ReleasedAt: &at}}
	out, e := c.execute(ctx, rpcRequest{Method: "tap", Params: []byte(`{"text":"Play","revision":3}`)})
	if e != nil || out.(actionResult).Outcome != "sent" || len(c.actions) != 1 {
		t.Fatal(e, out)
	}
	if a := <-c.actions; a.Action != "tap" || a.Point[0] != .25 || a.Point[1] != .375 {
		t.Fatal(a)
	}
	if _, err := c.live.read(known.Received); err != errStale {
		t.Fatal("old screen supplied as postcondition")
	}
	// Frame changed after the notification but before the next sampling tick.
	wrong := *known
	wrong.grid[0] ^= 128
	wrong.grid[1] ^= 128
	c.live.stable.Store(&wrong)
	if _, err := c.execute(ctx, rpcRequest{Method: "tap", Params: []byte(`{"point":[0.25,0.375],"revision":3}`)}); err != errStale || len(c.actions) > 0 {
		t.Fatal("changed screen", err)
	}
	c.live.stable.Store(nil)
	c.receipts <- linkcore.Response{OK: true, Generation: 8, Event: "control_reply", Input: &linkcore.InputResult{Outcome: "sent"}}
	if _, err := c.execute(ctx, rpcRequest{Method: "touch.up", Params: []byte(`{"point":[0.25,0.375]}`)}); err != nil || len(c.actions) != 1 || (<-c.actions).Action != "touch.up" {
		t.Fatal("missing lift", err)
	}
}

func TestLiveTransitionsAndExpiry(t *testing.T) {
	c, known := fixtureLive(t)
	p := liveLoop{liveFeed: c.live, last: known, base: known}
	other := *known
	other.Frame++
	other.Revision = 0
	other.Items = nil
	other.grid[51] ^= 180
	other.grid[52] ^= 180
	p.track(time.Now(), &other)
	if event := <-p.updates; event.Phase != "moving" || event.Revision != 0 || p.stable.Load() != nil {
		t.Fatal("missed invalidation")
	}
	p.complete(livePass{screen: known, band: fullScreen})
	if p.stable.Load() != nil || p.discarded.Load() != 1 {
		t.Fatal("late result accepted")
	}
	p.complete(livePass{screen: &other, band: fullScreen, err: errVision})
	if p.stable.Load() != nil || p.failed.Load() != 1 || (<-p.updates).Phase != "unavailable" {
		t.Fatal("false recovery")
	}
	p.busy = true
	for i := range 500 {
		p.notify(screenUpdate{Phase: "moving", observation: &observation{Frame: uint64(i + 1)}})
	}
	if len(p.updates) != 1 || (<-p.updates).Frame != 500 {
		t.Fatal("slow reader saw old state")
	}
	c.display.last.ReceivedAt = time.Now().Add(-3 * time.Second)
	p.sample(time.Now())
	if p.last != nil || p.base != nil || (<-p.updates).Phase != "stale" {
		t.Fatal("retained expired state")
	}
}

func TestLiveIdleConfirmationDoesNotReprocessOrVerify(t *testing.T) {
	c, known := fixtureLive(t)
	// An exact sender report keeps an unchanged picture eligible to inspect.
	// It cannot prove a transition that occurred after those pixels arrived.
	at := time.Now()
	old := at.Add(-time.Minute)
	c.display.last.ReceivedAt = old
	known.Received = old
	p := liveLoop{liveFeed: c.live, last: known, base: known}
	if err := c.display.confirm(&linkcore.VideoStats{Frames: 1, SenderReports: 2, Packets: 33, SenderPackets: 33, ConfirmedAt: at}); err != nil {
		t.Fatal(err)
	}
	for i := range 20 {
		p.sample(at.Add(time.Duration(i) * liveInterval))
	}
	current, err := p.read(time.Time{})
	if err != nil || current.Received != old || current.Confirmed != at || current.Revision != known.Revision {
		t.Fatal("changed sample time", err)
	}
	if _, err = p.read(old.Add(time.Second)); err != errStale {
		t.Fatal("confirmed an unseen result")
	}
	if p.sampled.Load() != 0 || p.full.Load() != 0 || p.regional.Load() != 0 || len(p.updates) != 0 {
		t.Fatal("inspected an unchanged picture again")
	}
}

func TestLiveStopDoesNotWaitForRecognition(t *testing.T) {
	c, _ := fixtureLive(t)
	ctx, cancel := context.WithTimeout(t.Context(), time.Second)
	defer cancel()
	in, out := io.Pipe()
	defer in.Close()
	defer out.Close()
	c.startLive(ctx, false, &visionWorker{ctx: ctx})
	done := make(chan error, 1)
	go func() { done <- c.serve(ctx, in, json.NewEncoder(io.Discard)) }()
	if _, e := io.Copy(out, strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"stop"}`+"\n")); e != nil {
		t.Fatal(e)
	}
	select {
	case err := <-done:
		if err != nil || ctx.Err() != nil {
			t.Fatal(errors.Join(err, ctx.Err()))
		}
	case <-ctx.Done():
		t.Fatal("stop stalled")
	}
	cancel()
	select {
	case <-c.live.stopped:
		if c.live.stable.Load() != nil {
			t.Fatal("retained screen after stop")
		}
	case <-time.After(time.Second):
		t.Fatal("observer did not stop")
	}
}

func TestLiveLabelIdentityAndOcclusion(t *testing.T) {
	c, _ := fixtureLive(t)
	ctx := t.Context()
	ask := func(data string) error {
		_, err := c.execute(ctx, rpcRequest{Method: "track", Params: []byte(data)})
		return err
	}
	for _, q := range []string{`{"text":""}`, `{"text":" "}`, `{"text":"Play","tap":true}`, `{"point":[0.1,0.1]}`} {
		if ask(q) != errParams {
			t.Fatalf("accepted %s", q)
		}
	}
	if ask(`{"text":"Play"}`) != nil {
		t.Fatal("tracking failed")
	}
	q := c.live.target.Load()
	item := element{Text: "Play", Confidence: 1, Bounds: rect{.25, .375, .25, .0625}}
	ref := &observation{Frame: 10, Generation: 1, Items: []element{item, item}}
	if newTrack(q, ref, 0) != nil {
		t.Fatal("ambiguous text")
	}
	ref.Items = ref.Items[:1]
	ref.Items[0].Confidence = .25
	if newTrack(q, ref, 0) != nil {
		t.Fatal("low-confidence text")
	}
	ref.Items[0] = item
	for i := range ref.grid {
		ref.grid[i] = byte(i*97 + i/cols*41 + (i/cols)*(i%cols))
	}
	track := newTrack(q, ref, 0)
	if track == nil {
		t.Fatal("missing initial target")
	}
	moved := &observation{Frame: 11, Generation: 1}
	copy(moved.grid[:], ref.grid[6*cols:])
	got := track.advance(q, moved, -5)
	if got == nil || got.Source != 10 || got.Bounds[1] != .375-6.0/rows {
		t.Fatal("wrong position", got)
	}
	if track.advance(q, &observation{Frame: 12, Generation: 1}, -1) != nil {
		t.Fatal("tracking occluded text")
	}
	if ask(`{"text":"Open"}`) != nil || track.advance(c.live.target.Load(), moved, -1) != nil {
		t.Fatal("old tracking intent")
	}
	if ask(`{}`) != nil || c.live.target.Load() != nil || len(c.actions) != 0 {
		t.Fatal("unexpected action")
	}
}

func TestTrackBetweenRowsAndRepeatedPeaks(t *testing.T) {
	q := &selector{Text: "Play"}
	item := element{Text: q.Text, Confidence: 1, Bounds: rect{.25, .375, .25, .0625}}
	ref := &observation{Frame: 1, Items: []element{item}}
	next := &observation{Frame: 2}
	for y := 0; y < rows; y++ {
		for x := range cols {
			j := y*cols + x
			if y >= 75 && y < 81 {
				ref.grid[j] = 180
			}
			if y >= 72 && y < 79 {
				next.grid[j] = 180
				if y == 72 || y == 78 {
					next.grid[j] = 90
				}
			}
		}
	}
	match := newTrack(q, ref, 0).advance(q, next, -3)
	if match == nil || match.Bounds[1] != .375-2.5/rows {
		t.Fatalf("missed half-row motion: %+v", match)
	}
	for i := range ref.grid {
		ref.grid[i] = byte((i / cols) % 3 * 80)
		next.grid[i] = ref.grid[i]
	}
	if newTrack(q, ref, 0).advance(q, next, -3) != nil {
		t.Fatal("tracked one of several identical peaks")
	}
}

func TestLiveLabelRecheck(t *testing.T) {
	p := liveLoop{liveFeed: &liveFeed{}}
	q := &selector{Text: "Library"}
	p.target.Store(q)
	o := &observation{Frame: 84, Items: []element{{Text: q.Text, Confidence: .3, Bounds: rect{.23, .78, .16, .04}}}}
	pass := livePass{target: q, screen: o, moving: true}
	p.observeLabel(pass)
	band, ok := p.check.region(q, -48)
	if !ok || p.label != nil || band.top >= .53 || band.bottom <= .57 || band.bottom >= .78 {
		t.Fatal("expected one shifted close read", band)
	}
	if _, ok := p.check.region(q, -180); ok {
		t.Fatal("target outside screen")
	}
	if _, ok := p.check.region(&selector{Text: q.Text}, -1); ok {
		t.Fatal("reused stale target")
	}
	pass.recheck = true
	p.observeLabel(pass)
	if p.label != nil || p.check != nil {
		t.Fatal("retried a weak confirmation")
	}
	o.Items[0].Confidence = .95
	p.observeLabel(pass)
	if p.label == nil || p.check != nil {
		t.Fatal("missed a strong confirmation")
	}
	o.Items = append(o.Items, o.Items[0])
	p.observeLabel(pass)
	if p.label != nil || p.check != nil {
		t.Fatal("ambiguous confirmation")
	}
	p.target.Store(&selector{Text: "Other"})
	o.Items = o.Items[:1]
	p.observeLabel(pass)
	if p.label != nil || p.check != nil {
		t.Fatal("accepted a superseded confirmation")
	}
}

func TestVisionWorkerRejectsMalformedInput(t *testing.T) {
	for _, data := range [][]byte{
		{0, 0}, // truncated header
		{0, 0, 0, 0, 0, 0, 0, 1},
		{0, 0, 0x20, 0, 0, 0, 0x20, 0}, // exceeds plane limit
		{0, 0, 0, 2, 0, 0, 0, 2, 1, 2}, // truncated plane
	} {
		if err := serveVision(bytes.NewReader(data), io.Discard); err != errVision {
			t.Fatal("accepted malformed input", err)
		}
	}
	if err := serveVision(bytes.NewReader(nil), io.Discard); err != nil {
		t.Fatal(err)
	}
}
