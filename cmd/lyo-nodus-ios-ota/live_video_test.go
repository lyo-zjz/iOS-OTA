package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"image/jpeg"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/zjz-connect/ios-ota/internal/linkcore"
)

// Exercise the built worker directly with synthetic pixels. Blank rows
// must clear both the detector padding and the previously decoded lines.
func TestLiveWorkerFrames(t *testing.T) {
	if os.Getenv("LYO_NODUS_IOS_OTA_TEST_MODEL") != "1" {
		t.Skip("run scripts/test.sh with compiled models")
	}
	image := controlTestImage()
	if image.pixels == nil {
		t.Fatal("sample creation failed")
	}
	defer image.release()
	w, h := image.screen.Width, image.screen.Height
	pixels := make([]byte, w*h)
	if !image.luma(pixels, w, h) {
		t.Fatal("sample conversion failed")
	}
	var in bytes.Buffer
	for _, plane := range [][]byte{pixels, bytes.Repeat([]byte{235}, w*h/4), pixels} {
		if err := binary.Write(&in, binary.BigEndian, [2]uint32{uint32(w), uint32(len(plane) / w)}); err != nil {
			t.Fatal(err)
		}
		in.Write(plane)
	}
	ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
	defer cancel()
	v := &visionWorker{ctx: ctx, path: "../../.build/lyo-nodus-ios-ota"}
	cmd, err := v.command()
	if err != nil {
		t.Fatal(err)
	}
	cmd.Stdin = bytes.NewReader(in.Bytes())
	var diagnostics bytes.Buffer
	cmd.Stderr = &diagnostics
	out, err := cmd.Output()
	if err != nil {
		// A Go crash dump stops at the cgo boundary. Reproduce a native
		// failure with these same synthetic pixels, without a display.
		if cmd.ProcessState != nil && ctx.Err() == nil {
			path := filepath.Join(t.TempDir(), "control-fixture")
			build := exec.CommandContext(ctx, "xcrun", "clang", "-O2", "-fno-omit-frame-pointer",
				"-framework", "Foundation", "-framework", "CoreML", "-framework", "Accelerate",
				"-framework", "CoreGraphics", "-I.", "live_text.m", "../../testing/ControlFixtureText.m", "-o", path)
			if log, e := build.CombinedOutput(); e != nil {
				t.Logf("native build: %v %s", e, log)
			} else {
				trace := exec.CommandContext(ctx, path)
				trace.Dir, trace.Env, trace.Stdin = cmd.Dir, cmd.Env, bytes.NewReader(in.Bytes())
				dump, e := trace.CombinedOutput()
				t.Logf("native trace (%v)\n%s", e, dump)
			}
		}
		t.Fatalf("%v: %s", err, diagnostics.String())
	}
	dec := json.NewDecoder(bytes.NewReader(out))
	for i, want := range []string{"screencontrol实时识别", "", "screencontrol实时识别"} {
		var r visionReply
		if err := dec.Decode(&r); err != nil {
			t.Fatalf("frame %d: %v, worker output %q", i, err, out)
		}
		var text strings.Builder
		for _, item := range r.Items {
			text.WriteString(strings.Join(strings.Fields(item.Text), ""))
		}
		if r.Failed != "" || r.Items == nil || strings.ToLower(text.String()) != want {
			t.Fatalf("frame %d: %q, stage %q", i, text.String(), r.Failed)
		}
	}
}

func compileFixtureVideo(t *testing.T, dir, source string) string {
	t.Helper()
	generator := filepath.Join(dir, "fixture")
	cmd := exec.CommandContext(t.Context(), "xcrun", "clang", "-fobjc-arc", "-O2", "-framework", "Foundation", "-framework", "CoreVideo", "-framework", "VideoToolbox", "-framework", "CoreMedia", "-framework", "CoreText", "-framework", "CoreGraphics", source, "-o", generator)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("%v %s", err, out)
	}
	return generator
}

// This exercises the shipped binary, including its stdin/stdout protocol.
// The test creates its own socket and synthetic pictures. It has no route to
// the installed daemon, user profiles, phone or clipboard.
func TestLiveVideo(t *testing.T) {
	if os.Getenv("LYO_NODUS_IOS_OTA_TEST_VIDEO") != "1" {
		t.Skip("optional local video test")
	}
	dir, err := os.MkdirTemp("/tmp", "control-fixture-")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(dir)
	generator := compileFixtureVideo(t, dir, "../../testing/ControlFixtureVideo.m")
	for _, fps := range []int{30, 60} {
		t.Run(strconv.Itoa(fps), func(t *testing.T) {
			travel := 3
			if fps == 60 {
				travel = 12
			}
			clip, err := exec.CommandContext(t.Context(), generator, strconv.Itoa(fps), strconv.Itoa(travel)).Output()
			if err != nil {
				t.Fatal(err)
			}
			replayLive(t, dir, fps, travel, clip)
			if fps == 30 {
				checkFeedbackCost(t, clip)
				checkLocalExecutionVideo(t, clip)
			}
		})
	}
	t.Run("recovery", func(t *testing.T) {
		clip, err := exec.CommandContext(t.Context(), generator, "30", "3").Output()
		if err != nil {
			t.Fatal(err)
		}
		checkWorkerRecovery(t, clip)
	})
}

// Use real HEVC decoding and OCR. Feed each new scene only in response
// to the correct gesture, through the same controller as a live session.
func checkLocalExecutionVideo(t *testing.T, clip []byte) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	v := &visionWorker{ctx: ctx, path: "../../.build/lyo-nodus-ios-ota"}
	if err := v.start(); err != nil {
		t.Fatal(err)
	}
	defer v.close()
	c := &controller{feedback: "text", localExecution: true, ready: make(chan struct{}),
		actions: make(chan linkcore.VideoAction, 1), receipts: make(chan linkcore.Response, 1)}
	defer c.display.close()
	var seq int
	feed := func(end int) {
		for seq < end {
			n := int(binary.BigEndian.Uint32(clip))
			seq++
			f := &linkcore.VideoFrame{Sequence: uint64(seq), Codec: "hevc", Key: seq == 1, Bytes: n, ReceivedAt: time.Now()}
			if err := c.consume(linkcore.Response{Frame: f, MediaData: clip[4 : 4+n], Generation: 1}); err != nil {
				t.Fatal(err)
			}
			clip = clip[4+n:]
		}
	}
	feed(180)
	c.startLive(ctx, false, v)
	defer func() { cancel(); <-c.live.stopped }()
	first := c.nextView(ctx, 0, time.Time{})
	if first == nil {
		t.Fatal("missing initial list")
	}
	done := make(chan rpcReply, 1)
	go func() {
		line := fmt.Sprintf(`{"jsonrpc":"2.0","id":1,"method":"open","params":{"revision":%d,"anchor":"Control","text":"Notebook","direction":"down","expect":{"text":"Details"}}}`, first.Revision)
		r, _ := c.dispatch(ctx, []byte(line), map[string]bool{})
		done <- r
	}()
	for _, end := range []int{282, 372} {
		select {
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		case r := <-done:
			t.Fatalf("early result %+v error %+v", r.Result, r.Error)
		case a := <-c.actions:
			if end == 282 {
				if a.Action != "swipe" || a.From[1] <= a.To[1] {
					t.Fatal(a)
				}
			} else if a.Action != "tap" || a.Point[0] < .16 || a.Point[0] > .5 || a.Point[1] < .36 || a.Point[1] > .46 {
				t.Fatal(a)
			}
			at := time.Now()
			c.receipts <- linkcore.Response{Generation: 1, Swipe: &linkcore.SwipeReceipt{ReleasedAt: &at}}
			feed(end)
		}
	}
	r := <-done
	result, ok := r.Result.(goalResult)
	if !ok || !result.Verified || result.Taps != 1 || result.Swipes != 1 || result.View == nil || result.Match.Text != "Details" || len(c.actions) != 0 {
		t.Fatalf("bad local result %+v error %+v", result, r.Error)
	}
	t.Logf("Local Execution verified one swipe, one tap and the destination in %d ms with synthetic media", result.ResponseMS)
}

// Compare views of exactly the same synthetic, full-size HEVC frame.
// Timing is diagnostic. Image dimensions and exact attribution are required.
func checkFeedbackCost(t *testing.T, clip []byte) {
	t.Helper()
	c := &controller{ready: make(chan struct{}), feedback: "image"}
	defer c.display.close()
	size := int(binary.BigEndian.Uint32(clip))
	f := &linkcore.VideoFrame{Sequence: 1, Key: true, Codec: "hevc", Bytes: size, ReceivedAt: time.Now()}
	if err := c.consume(linkcore.Response{Generation: 1, Frame: f, MediaData: clip[4 : 4+size]}); err != nil {
		t.Fatal(err)
	}
	s, err := c.display.sample(1)
	if err != nil {
		t.Fatal(err)
	}
	s.release()
	s.screen.Revision = 1
	c.live = &liveFeed{generation: 1, display: &c.display, updates: make(chan screenUpdate, 1)}
	c.live.stable.Store(&s.screen)
	dir := t.TempDir()
	var previewTime, exportTime time.Duration
	var previewBytes, exportBytes int
	const rounds = 8
	for i := range rounds {
		// The static picture remains confirmed during a slow local export.
		if err := c.display.confirm(&linkcore.VideoStats{Frames: 1, SenderReports: 1, Packets: 1, SenderPackets: 1, ConfirmedAt: time.Now()}); err != nil {
			t.Fatal(err)
		}
		start := time.Now()
		view := c.nextView(t.Context(), 0, time.Time{})
		previewTime += time.Since(start)
		if view == nil || view.Revision != 1 || view.Frame != 1 || !view.Received.Equal(f.ReceivedAt) {
			t.Fatal("missing or mismatched view")
		}
		config, err := jpeg.DecodeConfig(bytes.NewReader(view.JPEG))
		if err != nil || config.Height != 960 || config.Width != 440 {
			t.Fatal("invalid preview", config, err)
		}
		previewBytes += len(view.JPEG)
		start = time.Now()
		_, n, err := c.display.snapshot(filepath.Join(dir, strconv.Itoa(i)+".png"))
		exportTime += time.Since(start)
		if err != nil {
			t.Fatal(err)
		}
		exportBytes += n
	}
	t.Logf("%d identical-frame checks, mean JPEG feedback %v (%d bytes), full PNG export %v (%d bytes)",
		rounds, previewTime/rounds, previewBytes/rounds, exportTime/rounds, exportBytes/rounds)
}

// Control the exact child started by this test. No PID lookup or service
// discovery is involved. A stopped child exercises the real pipe deadline.
func checkWorkerRecovery(t *testing.T, clip []byte) {
	t.Helper()
	v := &visionWorker{ctx: t.Context(), path: "../../.build/lyo-nodus-ios-ota"}
	if err := v.start(); err != nil {
		t.Fatal(err)
	}
	defer v.close()
	c := &controller{ready: make(chan struct{}), actions: make(chan linkcore.VideoAction, 4)}
	defer c.display.close()
	c.live = &liveFeed{generation: 1, display: &c.display, worker: v, updates: make(chan screenUpdate, 1)}
	p := liveLoop{liveFeed: c.live, done: make(chan livePass, 1)}
	ticks := time.NewTicker(liveInterval)
	defer ticks.Stop()
	var seq uint64
	picture := func(until uint64) *imageSample {
		t.Helper()
		for seq < until {
			n := int(binary.BigEndian.Uint32(clip))
			seq++
			frame := &linkcore.VideoFrame{Sequence: seq, Key: seq == 1, Codec: "hevc", Bytes: n, ReceivedAt: time.Now()}
			if err := c.consume(linkcore.Response{Generation: 1, Frame: frame, MediaData: clip[4 : 4+n]}); err != nil {
				t.Fatal(err)
			}
			clip = clip[4+n:]
		}
		s, err := c.display.sample(1)
		if err != nil {
			t.Fatal(err)
		}
		p.track(time.Now().Add(-quietPeriod), &s.screen)
		return s
	}
	read := func(s *imageSample) error {
		defer s.release()
		return v.read(s, fullScreen, false)
	}
	confirm := func(until uint64, text string) {
		t.Helper()
		current := p.stable.Load()
		if current == nil || current.Frame != until || current.Generation != 1 || len(current.find(selector{Text: text})) != 1 {
			t.Fatalf("missing %s after recovery at %d", text, until)
		}
	}
	initial := picture(1)
	p.complete(livePass{screen: &initial.screen, band: fullScreen, err: read(initial)})
	confirm(1, "Original")
	for i, tc := range []struct {
		signal syscall.Signal
		frame  uint64
		want   string
	}{{syscall.SIGSTOP, 92, "Updated"}, {syscall.SIGKILL, 362, "Details"}} {
		previous := p.stable.Load().Revision
		s := picture(tc.frame)
		if err := v.cmd.Process.Signal(tc.signal); err != nil {
			t.Fatal(err)
		}
		start := time.Now()
		result := make(chan error, 1)
		go func() { result <- read(s) }()
		picture(tc.frame + 4).release()
		if err := c.checkRevision(&previous); err != errStale {
			t.Fatal("stale input allowed", err)
		}
		err := <-result
		if err != errVision || time.Since(start) > 4*time.Second {
			t.Fatal("unbounded worker failure", err)
		}
		p.complete(livePass{screen: &s.screen, band: fullScreen, err: err})
		if event := <-p.updates; event.Phase != "unavailable" || event.Revision != 0 || v.cmd != nil {
			t.Fatal("failed worker still active")
		}
		picture(tc.frame + 5).release()
		limit := time.After(22 * time.Second)
		for p.stable.Load() == nil {
			select {
			case <-ticks.C:
				p.sample(time.Now())
			case pass := <-p.done:
				if pass.err != nil {
					t.Fatal(pass.err)
				}
				p.complete(pass)
				if pass.screen == nil {
					picture(tc.frame + 6).release()
				}
			case <-limit:
				t.Fatal("automatic worker replacement stalled")
			}
		}
		confirm(tc.frame+6, tc.want)
		t.Logf("worker %v to new verified picture in %v", tc.signal, time.Since(start))
		if v.restarts.Load() != uint64(i+1) || p.failed.Load() != uint64(i+1) || len(c.actions) > 0 || c.generation != 1 {
			t.Fatal("unexpected restart, action or reconnection")
		}
	}
}

func replayLive(t *testing.T, dir string, fps, travel int, clip []byte) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Minute)
	defer cancel()
	profile := filepath.Join(dir, "fixture.json")
	cfg := linkcore.DefaultConfig()
	cfg.TargetTailnetIP = "100.64.0.1"
	cfg.PairRecordPath = filepath.Join(dir, "unused")
	cfg.RemoteIdentifier = "control-fixture"
	cfg.DeviceLabel = "Control Fixture"
	b, _ := json.Marshal(cfg)
	if err := os.WriteFile(profile, b, 0600); err != nil {
		t.Fatal(err)
	}
	path, err := linkcore.SocketPath(profile)
	if err != nil {
		t.Fatal(err)
	}
	server, err := net.ListenUnix("unix", &net.UnixAddr{Name: path, Net: "unix"})
	if err != nil {
		t.Fatal(err)
	}
	defer server.Close()
	deadline, _ := ctx.Deadline()
	server.SetDeadline(time.Now().Add(2 * time.Minute))

	cli := exec.CommandContext(ctx, "../../.build/lyo-nodus-ios-ota", "control", "--live", "--profile", profile, "--duration", "35s")
	var diagnostics bytes.Buffer
	cli.Stderr = &diagnostics
	in, err := cli.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	out, err := cli.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	startup := time.Now()
	if err = cli.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() {
		if cli.ProcessState == nil {
			cancel()
			cli.Wait()
		}
	}()
	conn, err := server.AcceptUnix()
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	t.Logf("local setup before stream %v", time.Since(startup))
	conn.SetDeadline(deadline)
	owner := json.NewDecoder(conn)
	write := json.NewEncoder(conn)
	var hello linkcore.Request
	if err := owner.Decode(&hello); err != nil || hello.Video == nil || !hello.Video.Control ||
		hello.Video.Native || hello.Video.Keyboard || hello.Video.Clipboard {
		t.Fatal("unexpected media request", err)
	}
	type delivery struct {
		at   time.Time
		line []byte
	}
	messages := make(chan delivery, 256)
	go func() {
		defer close(messages)
		s := bufio.NewScanner(out)
		s.Buffer(nil, 2<<20)
		for s.Scan() {
			select {
			case messages <- delivery{time.Now(), bytes.Clone(s.Bytes())}:
			case <-ctx.Done():
				return
			}
		}
	}()

	start := time.Now()
	target, row := "Updated", 4
	if travel >= 12 {
		target, row = "Harbor", 28
	}
	frames := (12 + travel) * fps
	for i := range frames {
		if len(clip) < 4 {
			t.Fatal("too few pictures")
		}
		n := int(binary.BigEndian.Uint32(clip))
		if n <= 0 || n > len(clip)-4 {
			t.Fatal("bad picture")
		}
		time.Sleep(time.Until(start.Add(time.Second * time.Duration(i) / time.Duration(fps))))
		if i == 2*fps {
			fmt.Fprintf(in, `{"jsonrpc":"2.0","method":"track","params":{"text":%q},"id":6}`+"\n", target)
		}
		if i == 6*fps || i == (6+travel)*fps {
			fmt.Fprintf(in, `{"jsonrpc":"2.0","method":"stats","id":%d}`+"\n", i)
		}
		frame := linkcore.VideoFrame{Sequence: uint64(i + 1), Codec: "hevc", Bytes: n, ReceivedAt: time.Now().UTC(), Key: i == 0}
		if err := write.Encode(linkcore.Response{OK: true, Event: "video_access_unit", Generation: 1, Frame: &frame}); err != nil {
			t.Fatal(err)
		}
		if _, err := conn.Write(clip[4 : 4+n]); err != nil {
			t.Fatal(err)
		}
		if (i+1)%fps == 0 {
			stats := linkcore.VideoStats{ElapsedMS: int64((i+1)/fps) * 1000, Frames: frame.Sequence, Packets: frame.Sequence}
			if err := write.Encode(linkcore.Response{OK: true, Event: "video_stats", Generation: 1, Video: &stats}); err != nil {
				t.Fatal(err)
			}
		}
		clip = clip[4+n:]
	}
	if len(clip) != 0 {
		t.Fatal("extra pictures")
	}
	fmt.Fprintln(in, `{"jsonrpc":"2.0","method":"stats","id":1}`)
	fmt.Fprintln(in, `{"jsonrpc":"2.0","method":"read","id":2}`)
	expectedLabels := []string{"Updated", "Original", "Notebook", "实时识别", "Control", "Details", "Résumé", "アカウント"}
	saw := map[string]bool{}
	var initialCPU float64
	var streamCPU float64
	var peak int64
	var revision uint64
	var first, scrolling, chinese, sent, stopped bool
	partial := 0
	delays := make(map[int]float64)
	predictions := 0
	var worst float64
	moving, final, reported := false, false, false
	for msg := range messages {
		var event struct {
			ID     int
			Method string
			Params struct {
				Phase           string
				Frame, Revision uint64
				Shift           float64 `json:"shift_y"`
				Items           []element
				Tracked         *trackedLabel
			}
			Result json.RawMessage
			Error  *rpcError
		}
		if err := json.Unmarshal(msg.line, &event); err != nil {
			t.Fatal(err)
		}
		if event.Method == "screen" {
			p := event.Params
			if label := p.Tracked; label != nil {
				if p.Phase != "moving" || label.Text != target || label.Source >= p.Frame {
					t.Fatalf("invalid prediction: %+v", label)
				}
				predictions++
				seconds := float64(p.Frame-1) / float64(fps)
				expected := (397 + float64(row)*213 - 22 - 852*max(0, min(float64(travel), seconds-6))) / 2896
				center := label.Bounds[1] + label.Bounds[3]/2
				worst = max(worst, center-expected, expected-center)
			}
			if p.Phase == "moving" && p.Shift < 0 {
				moving = true
			}
			if p.Phase == "partial" {
				partial++
				for _, item := range p.Items {
					if travel >= 12 {
						measureRow(delays, item, msg.at.Sub(start), float64(p.Frame-1)/float64(fps))
					}
					if strings.EqualFold(item.Text, "Harbor") {
						scrolling = true
					}
					if strings.ReplaceAll(item.Text, " ", "") == "日历" {
						chinese = true
					}
				}
			}
			if p.Phase != "settled" {
				if p.Revision != 0 {
					t.Error("actionable transition")
				}
				continue
			}
			var names []string
			if p.Revision <= revision {
				t.Error("revision did not advance")
			}
			revision = p.Revision
			for _, item := range p.Items {
				name := strings.ReplaceAll(item.Text, " ", "")
				if name == "Harbor" || name == "日历" {
					t.Error("transient row accepted at rest")
				}
				if slices.Contains(expectedLabels, name) {
					saw[name] = true
					names = append(names, name)
					if name == "Updated" && (item.Bounds[1] < .36 || item.Bounds[1] > .46) {
						t.Errorf("wrong band geometry %v", item.Bounds)
					}
				}
			}
			if !first {
				first = true
				t.Logf("initial observation after %d ms", msg.at.Sub(start).Milliseconds())
			}
			t.Logf("frame %d revision %d %v", p.Frame, p.Revision, names)
		}
		if event.ID == 1 {
			t.Logf("stats %s", event.Result)
			var stats struct {
				Full, Regional, Failed, Decoded int
				Video                           linkcore.VideoStats
				CPU                             float64 `json:"stream_cpu_us"`
				Peak                            int64   `json:"peak_rss_bytes"`
				ClientPeak                      int64   `json:"client_peak_rss_bytes"`
				WorkerPeak                      int64   `json:"worker_peak_rss_bytes"`
				Model                           string  `json:"live_model"`
				Units                           string  `json:"live_compute_units"`
				Restarts                        uint64  `json:"worker_restarts"`
			}
			if json.Unmarshal(event.Result, &stats) != nil || stats.Regional < 1 || stats.Full < 2 || stats.Failed > 0 || stats.Restarts != 0 || stats.Decoded < frames-2 || stats.Full+stats.Regional > 4*travel+8 {
				t.Error("unexpected observation budget or decoder stats")
			}
			if stats.Model != liveModel || (stats.Units != "cpuAndNeuralEngine" && stats.Units != "cpuOnly") {
				t.Errorf("unexpected live model %q with compute units %q", stats.Model, stats.Units)
			}
			if stats.Video.Frames == 0 || stats.Video.ElapsedMS*int64(fps) != int64(stats.Video.Frames)*1000 ||
				stats.Decoded < int(stats.Video.Frames) || stats.Decoded-int(stats.Video.Frames) > fps {
				t.Fatalf("wrong periodic receiver measurements: %+v decoded=%d", stats.Video, stats.Decoded)
			}
			if stats.ClientPeak <= 0 || stats.WorkerPeak <= 0 || stats.Peak != stats.ClientPeak+stats.WorkerPeak {
				t.Error("incorrect client and worker peak memory accounting")
			}
			reported = true
			streamCPU = stats.CPU
			peak = stats.Peak
		}
		if event.ID == 2 {
			final = bytes.Contains(event.Result, []byte("Details"))
			if !final || revision < 2 {
				t.Fatal("missing final screen")
			}
			fmt.Fprintln(in, `{"jsonrpc":"2.0","method":"tap","params":{"revision":1,"point":[0.1,0.1]},"id":3}`)
		}
		if event.ID == 3 {
			if event.Error == nil || event.Error.Message != "stale_screen" {
				t.Fatal("obsolete selection allowed")
			}
			fmt.Fprintf(in, `{"jsonrpc":"2.0","method":"tap","params":{"revision":%d,"text":"Details"},"id":4}`+"\n", revision)
			var action linkcore.VideoAction
			conn.SetReadDeadline(time.Now().Add(2 * time.Second))
			if err := owner.Decode(&action); err != nil || action.Action != "tap" || len(action.Point) != 2 || action.Point[0] < .3 || action.Point[1] < .4 || action.Point[1] > .55 {
				t.Fatal("invalid selection", action, err)
			}
			released := time.Now()
			if err := write.Encode(linkcore.Response{OK: true, Generation: 1, Event: "video_gesture", Swipe: &linkcore.SwipeReceipt{ReleasedAt: &released, Reports: 1}}); err != nil {
				t.Fatal(err)
			}
		}
		if event.ID == 4 {
			sent = bytes.Contains(event.Result, []byte(`"sent":true`))
			fmt.Fprintln(in, `{"jsonrpc":"2.0","method":"stop","id":5}`)
			var action linkcore.VideoAction
			if err := owner.Decode(&action); err != nil || action.Action != "stop" {
				t.Fatal("unexpected input", action.Action, err)
			}
			if err := write.Encode(linkcore.Response{Generation: 1, OK: true, Final: true, Event: "video_finished"}); err != nil {
				t.Fatal(err)
			}
		}
		if event.ID == 5 {
			stopped = string(event.Result) == "true"
		}
		if event.ID >= 6*fps {
			var stats struct {
				CPU float64 `json:"cpu_us"`
			}
			if err := json.Unmarshal(event.Result, &stats); err != nil || stats.CPU <= 0 {
				t.Fatal("missing process metrics", err)
			}
			if event.ID == 6*fps {
				initialCPU = stats.CPU
			} else {
				t.Logf("%ds continuous scroll %.1f%% of one core", travel, (stats.CPU-initialCPU)/float64(travel)/10000)
			}
		}
	}
	if err := cli.Wait(); err != nil {
		t.Fatal(err, diagnostics.String())
	}
	elapsed := time.Since(start)
	t.Logf("stream %.1f%% of one core, combined peak RSS %.1f MiB, elapsed %v", streamCPU/float64(elapsed.Microseconds())*100, float64(peak)/(1<<20), elapsed)
	t.Logf("partial observations %d, transient labels %v/%v, sent %v, stopped %v", partial, scrolling, chinese, sent, stopped)
	t.Logf("motion estimates %d, worst error %.2f%% of height", predictions, worst*100)
	if travel >= 12 {
		values := make([]float64, 0, len(delays))
		for _, d := range delays {
			values = append(values, d)
		}
		slices.Sort(values)
		if len(values) > 0 {
			t.Logf("rows %d/35, first observation median %.0f ms, p95 %.0f ms", len(values), values[len(values)/2], values[(95*len(values)-1)/100])
		}
		if len(values) != 35 {
			t.Error("missed a passing row")
		}
	}
	if predictions < 2 || worst > .02 {
		t.Error("lost or inaccurate track")
	}
	if !moving || !final || !reported || len(saw) != len(expectedLabels) || !sent || !stopped || partial == 0 || travel >= 12 && (!scrolling || !chinese) {
		t.Fatalf("scroll=%v current=%v stats=%v labels=%v", moving, final, reported, saw)
	}
}

// Control Fixture moves four 213-pixel rows per second after six seconds.
// Time each complete label from its baseline clearing the bottom clip by
// 11 pixels to delivery on stdout. Require both its name and its position.
func measureRow(delays map[int]float64, item element, received time.Duration, frameSeconds float64) {
	name := strings.ReplaceAll(item.Text, " ", "")
	var row int
	switch name {
	case "Harbor":
		row = 28
	case "日历":
		row = 34
	default:
		if !strings.HasPrefix(name, "Project") {
			return
		}
		index, err := strconv.Atoi(strings.TrimPrefix(name, "Project"))
		if err != nil {
			return
		}
		row = index - 100
		if row == 28 || row == 34 {
			return
		}
	}
	if _, seen := delays[row]; seen || row < 15 || row > 49 {
		return
	}
	baseline := float64(397 + row*213)
	expected := (baseline - 22 - 852*(frameSeconds-6)) / 2896
	center := item.Bounds[1] + item.Bounds[3]/2
	if center < expected-.02 || center > expected+.02 {
		return
	}
	arrival := 6 + (baseline-(2896-126-11))/852
	delays[row] = 1000 * max(0, received.Seconds()-arrival)
}
