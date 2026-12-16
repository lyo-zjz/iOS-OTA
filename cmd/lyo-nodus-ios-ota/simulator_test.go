package main

// Test-only transport. The CLI and its recognition process use the real
// local video protocol, with a temporary Unix socket and no daemon.
import (
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/zjz-connect/ios-ota/internal/linkcore"
)

func requireSimulator(ctx context.Context, id string) error {
	u, err := uuid.Parse(id)
	if err != nil || !strings.EqualFold(u.String(), id) {
		return errors.New("invalid simulator UUID")
	}
	raw, err := exec.CommandContext(ctx, "xcrun", "simctl", "list", "devices", "booted", "--json").Output()
	if err != nil {
		return err
	}
	var list struct {
		Devices map[string][]struct {
			UDID, State, DeviceTypeIdentifier string
			IsAvailable                       bool
		}
	}
	if err := json.Unmarshal(raw, &list); err != nil {
		return err
	}
	for runtime, set := range list.Devices {
		if !strings.HasPrefix(runtime, "com.apple.CoreSimulator.SimRuntime.iOS-") {
			continue
		}
		for _, d := range set {
			if d.UDID == id && d.IsAvailable && d.State == "Booted" && strings.HasPrefix(d.DeviceTypeIdentifier, "com.apple.CoreSimulator.SimDeviceType.iPhone-") {
				return nil
			}
		}
	}
	return errors.New("an explicitly selected booted iPhone simulator is required")
}

type simulatorScreen struct {
	ID, Scale, Width, Height int
	UUID, Orientation, Role  string
}
type simulatorReply struct {
	DidError bool
	Error    struct{ Code, Message string }
	Data     struct {
		Result struct {
			Ready         bool
			UDID, Outcome string
			ActiveScreen  simulatorScreen
			OtherScreens  []simulatorScreen
		}
	}
}

// AXe's default BGRA stream is the full backing IOSurface, including
// row padding and alignment bytes after the final row.
func surfaceArgs(list string, screen simulatorScreen) ([]string, error) {
	re := regexp.MustCompile(`IOSurface port:\s+width\s*=\s*(\d+)\s+height\s*=\s*(\d+)\s+bytes per row\s*=\s*(\d+)\s+size\s*=\s*(\d+)\s+pixel format\s*=\s*'BGRA'`)
	matches := re.FindAllStringSubmatch(list, -1)
	if len(matches) != 1 || matches[0][1] != fmt.Sprint(screen.Width*screen.Scale) || matches[0][2] != fmt.Sprint(screen.Height*screen.Scale) {
		return nil, errors.New("expected a single matching simulator surface")
	}
	return matches[0][1:], nil
}

func (s simulatorScreen) gesture(a linkcore.VideoAction) (string, error) {
	if err := a.Validate(); err != nil {
		return "", err
	}
	w, h := float64(s.Width), float64(s.Height)
	var cmd string
	switch a.Action {
	case "tap":
		cmd = fmt.Sprintf("tap -x %.3f -y %.3f", w*a.Point[0], h*a.Point[1])
	case "swipe":
		cmd = fmt.Sprintf("swipe --start-x %.3f --start-y %.3f --end-x %.3f --end-y %.3f --duration %.3f", w*a.From[0], h*a.From[1], w*a.To[0], h*a.To[1], float64(a.DurationMS)/1000)
	default:
		return "", errors.New("only touch gestures are supported")
	}
	return cmd + fmt.Sprintf(" --pre-delay 0 --post-delay 0 --input-mode selected --screen-id %d --screen-uuid %s", s.ID, s.UUID), nil
}

func TestSimulatorBinding(t *testing.T) {
	if err := requireSimulator(t.Context(), "booted"); err == nil {
		t.Fatal("implicit simulator selected")
	}
	screen := simulatorScreen{ID: 1, UUID: uuid.NewString(), Width: 440, Height: 956, Scale: 3}
	const surface = "IOSurface port:\n  width = 1320\n  height = 2868\n  bytes per row = 5312\n  size = 15237120\n  pixel format = 'BGRA'"
	args, err := surfaceArgs(surface, screen)
	if err != nil || strings.Join(args, " ") != "1320 2868 5312 15237120" {
		t.Fatal(args, err)
	}
	for _, list := range []string{"", surface + "\n" + surface, strings.ReplaceAll(surface, "1320", "2000")} {
		if _, err := surfaceArgs(list, screen); err == nil {
			t.Fatal("accepted nonmatching screen")
		}
	}
	for _, a := range []linkcore.VideoAction{{Action: "launch"}, {Action: "tap", Point: []float64{.1, 1.1}}, {Action: "touch.down", Point: []float64{.1, .9}}} {
		if _, err := screen.gesture(a); err == nil {
			t.Fatal("unexpected action", a)
		}
	}
	for _, test := range []struct {
		a      linkcore.VideoAction
		prefix string
	}{
		{linkcore.VideoAction{Action: "tap", Point: []float64{.5, .25}}, "tap -x 220.000 -y 239.000"},
		{linkcore.VideoAction{Action: "swipe", From: []float64{.5, .75}, To: []float64{.5, .25}, DurationMS: 350}, "swipe --start-x 220.000 --start-y 717.000 --end-x 220.000 --end-y 239.000 --duration 0.350"},
	} {
		cmd, err := screen.gesture(test.a)
		if err != nil || !strings.HasPrefix(cmd, test.prefix) || !strings.HasSuffix(cmd, "--screen-id 1 --screen-uuid "+screen.UUID) {
			t.Fatal(cmd, err)
		}
	}
}

func TestControlFixtureSimulator(t *testing.T) {
	id := os.Getenv("LYO_NODUS_IOS_OTA_SIMULATOR")
	if id == "" {
		t.Skip("interactive simulator test")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 9*time.Minute)
	defer cancel()
	if err := requireSimulator(ctx, id); err != nil {
		t.Fatal(err)
	}
	dir, err := os.MkdirTemp("/tmp", "control-fixture-")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(dir)
	encoder := compileFixtureVideo(t, dir, "testing/ControlFixtureVideo.m")

	profile := filepath.Join(dir, "control-fixture.json")
	cfg := linkcore.DefaultConfig()
	cfg.TargetTailnetIP = "100.64.0.1"
	cfg.PairRecordPath = filepath.Join(dir, "unused")
	cfg.RemoteIdentifier = "control-fixture"
	cfg.DeviceLabel = "Control Fixture"
	if err := linkcore.WriteConfig(profile, cfg); err != nil {
		t.Fatal(err)
	}
	sock, err := linkcore.SocketPath(profile)
	if err != nil {
		t.Fatal(err)
	}
	server, err := net.ListenUnix("unix", &net.UnixAddr{Name: sock, Net: "unix"})
	if err != nil {
		t.Fatal(err)
	}
	defer server.Close()
	_ = server.SetDeadline(time.Now().Add(time.Minute))
	start := func(c *exec.Cmd) {
		c.Stderr = os.Stderr
		if err := c.Start(); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() {
			if c.ProcessState == nil {
				_ = c.Process.Kill()
				_ = c.Wait()
			}
		})
	}
	reader := func(c *exec.Cmd) io.ReadCloser {
		p, e := c.StdoutPipe()
		if e != nil {
			t.Fatal(e)
		}
		return p
	}
	axe := exec.CommandContext(ctx, "axe", "serve", "--udid", id)
	input, err := axe.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	replies := json.NewDecoder(reader(axe))
	start(axe)
	var ready, display simulatorReply
	if replies.Decode(&ready) != nil || !ready.Data.Result.Ready || ready.Data.Result.UDID != id {
		t.Fatal("simulator input unavailable")
	}
	if _, err = fmt.Fprintln(input, "displays"); err != nil || replies.Decode(&display) != nil || display.DidError || display.Data.Result.UDID != id {
		t.Fatal("display unavailable")
	}
	screen := display.Data.Result.ActiveScreen
	u, e := uuid.Parse(screen.UUID)
	if e != nil || !strings.EqualFold(u.String(), screen.UUID) || screen.ID <= 0 || screen.Width <= 0 || screen.Height <= screen.Width || screen.Scale < 1 || screen.Orientation != "portrait" || screen.Role != "main" || len(display.Data.Result.OtherScreens) != 0 {
		t.Fatal("invalid portrait simulator screen")
	}

	cli := exec.CommandContext(ctx, ".build/lyo-nodus-ios-ota", "control", "--live", "--feedback", "text", "--duration", "480s", "--profile", profile)
	cli.Stdin, cli.Stdout = os.Stdin, os.Stdout
	start(cli)
	conn, err := server.AcceptUnix()
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	deadline, _ := ctx.Deadline()
	_ = conn.SetDeadline(deadline)
	dec := json.NewDecoder(conn)
	var hello linkcore.Request
	if err = dec.Decode(&hello); err != nil || hello.Command != "video" || hello.Video == nil || !hello.Video.Control || !hello.Video.Interactive || hello.Video.Native || hello.Video.Keyboard || hello.Video.Clipboard || hello.Video.Audio {
		t.Fatal("invalid local client")
	}
	// AXe holds the exclusive input lock throughout a selected-screen
	// stream. Capture the only display and bind each touch to its UUID.
	ports, err := exec.CommandContext(ctx, "xcrun", "simctl", "io", id, "enumerate").CombinedOutput()
	if err != nil {
		t.Fatal(err)
	}
	args, err := surfaceArgs(string(ports), screen)
	if err != nil {
		t.Fatal(err)
	}
	raw := exec.CommandContext(ctx, "axe", "stream-video", "--udid", id, "--format", "bgra", "--fps", "30")
	hevc := exec.CommandContext(ctx, encoder, append([]string{"bgra"}, args...)...)
	hevc.Stdin = reader(raw)
	frames := reader(hevc)
	start(hevc)
	start(raw)
	if err = relaySimulator(ctx, conn, dec, frames, simulatorControl{id, screen, input, replies}); err != nil {
		t.Fatal(err)
	}
	if err = cli.Wait(); err != nil {
		t.Fatal(err)
	}
}

type simulatorControl struct {
	id      string
	screen  simulatorScreen
	keys    io.Writer
	replies *json.Decoder
}

func (s simulatorControl) perform(ctx context.Context, a linkcore.VideoAction) (linkcore.Response, error) {
	start := time.Now().UTC()
	if a.Action == "launch" && a.ValidInput(false) {
		response := linkcore.Response{Generation: 1, Event: "control_reply"}
		if err := exec.CommandContext(ctx, "xcrun", "simctl", "launch", s.id, a.BundleIdentifier).Run(); err != nil {
			response.ErrorCode = "launch_unverified"
			return response, nil
		}
		response.OK = true
		response.Input = &linkcore.InputResult{Outcome: "sent", At: time.Now().UTC()}
		return response, nil
	}
	command, err := s.screen.gesture(a)
	if err != nil {
		return linkcore.Response{}, err
	}
	if _, err = fmt.Fprintln(s.keys, command); err != nil {
		return linkcore.Response{}, fmt.Errorf("write gesture: %w", err)
	}
	var reply simulatorReply
	if err := s.replies.Decode(&reply); err != nil {
		return linkcore.Response{}, fmt.Errorf("read gesture: %w", err)
	}
	if reply.DidError || reply.Data.Result.Outcome != "completed" {
		return linkcore.Response{}, fmt.Errorf("%s outcome %q: %s %s", a.Action, reply.Data.Result.Outcome, reply.Error.Code, reply.Error.Message)
	}
	at := time.Now().UTC()
	fmt.Fprintf(os.Stderr, "Simulator %s %d ms\n", a.Action, at.Sub(start).Milliseconds())
	return linkcore.Response{OK: true, Event: "video_gesture", Generation: 1, Swipe: &linkcore.SwipeReceipt{StartedAt: &start, ReleasedAt: &at}}, nil
}

func relaySimulator(ctx context.Context, conn io.Writer, dec *json.Decoder, frames io.Reader, sim simulatorControl) error {
	// Only this loop writes the header and frame bytes. Never block the
	// video reader on a tap or interleave a receipt inside an access unit.
	pictures := make(chan []byte, 1)
	go func() {
		defer close(pictures)
		for {
			var n uint32
			if binary.Read(frames, binary.BigEndian, &n) != nil || n == 0 || n > 16<<20 {
				return
			}
			data := make([]byte, n)
			if _, err := io.ReadFull(frames, data); err != nil {
				return
			}
			select {
			case <-ctx.Done():
				return
			case pictures <- data:
			}
		}
	}()
	events := make(chan linkcore.Response)
	inputError := make(chan error, 1)
	go func() {
		for {
			var a linkcore.VideoAction
			if err := dec.Decode(&a); err != nil {
				inputError <- fmt.Errorf("read action: %w", err)
				return
			}
			if a.Action == "stop" && a.Validate() == nil {
				select {
				case events <- linkcore.Response{OK: true, Generation: 1, Final: true}:
				case <-ctx.Done():
				}
				return
			}
			receipt, err := sim.perform(ctx, a)
			if err != nil {
				inputError <- err
				return
			}
			select {
			case <-ctx.Done():
				return
			case events <- receipt:
			}
		}
	}()
	enc := json.NewEncoder(conn)
	var seq uint64
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case err := <-inputError:
			return err
		case event := <-events:
			if err := enc.Encode(event); err != nil || event.Final {
				return err
			}
		case data, ok := <-pictures:
			if !ok {
				return errors.New("simulator video closed")
			}
			seq++
			f := &linkcore.VideoFrame{Sequence: seq, ReceivedAt: time.Now().UTC(), Codec: "hevc", Bytes: len(data), Key: seq == 1}
			if err := enc.Encode(linkcore.Response{Event: "video_access_unit", Frame: f, Generation: 1, OK: true}); err != nil {
				return err
			}
			if _, err := conn.Write(data); err != nil {
				return err
			}
		}
	}
}
