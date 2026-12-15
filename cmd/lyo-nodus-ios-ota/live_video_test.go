package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/zjz-connect/ios-ota/internal/linkcore"
)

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
	generator := filepath.Join(dir, "fixture")
	cmd := exec.CommandContext(t.Context(), "xcrun", "clang", "-fobjc-arc", "-O2", "-framework", "Foundation", "-framework", "CoreVideo", "-framework", "VideoToolbox", "-framework", "CoreMedia", "-framework", "CoreText", "-framework", "CoreGraphics", "../../testing/ControlFixtureVideo.m", "-o", generator)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("%v %s", err, out)
	}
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
		})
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
		clip = clip[4+n:]
	}
	if len(clip) != 0 {
		t.Fatal("extra pictures")
	}
	fmt.Fprintln(in, `{"jsonrpc":"2.0","method":"stats","id":1}`)
	fmt.Fprintln(in, `{"jsonrpc":"2.0","method":"read","id":2}`)
	saw := map[string]bool{}
	var initialCPU float64
	var streamCPU float64
	var revision uint64
	var first, scrolling, chinese, sent, stopped bool
	partial := 0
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
			}
			Result json.RawMessage
			Error  *rpcError
		}
		if err := json.Unmarshal(msg.line, &event); err != nil {
			t.Fatal(err)
		}
		if event.Method == "screen" {
			p := event.Params
			if p.Phase == "moving" && p.Shift < 0 {
				moving = true
			}
			if p.Phase == "partial" {
				partial++
				for _, item := range p.Items {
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
				if name == "Updated" || name == "Original" || name == "Notebook" || name == "实时识别" || name == "Control" || name == "Details" {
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
				CPU                             float64 `json:"stream_cpu_us"`
			}
			if json.Unmarshal(event.Result, &stats) != nil || stats.Regional < 1 || stats.Full < 2 || stats.Failed > 0 || stats.Decoded < frames-2 || stats.Full+stats.Regional > 4*travel+8 {
				t.Error("unexpected observation budget or decoder stats")
			}
			reported = true
			streamCPU = stats.CPU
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
	usage := cli.ProcessState.SysUsage().(*syscall.Rusage)
	t.Logf("stream %.1f%% of one core, peak RSS %.1f MiB, elapsed %v", streamCPU/float64(elapsed.Microseconds())*100, float64(usage.Maxrss)/(1<<20), elapsed)
	t.Logf("partial observations %d, transient labels %v/%v, sent %v, stopped %v", partial, scrolling, chinese, sent, stopped)
	if !moving || !final || !reported || len(saw) != 6 || !sent || !stopped || partial == 0 || travel == 12 && (!scrolling || !chinese) {
		t.Fatalf("scroll=%v current=%v stats=%v labels=%v", moving, final, reported, saw)
	}
}
