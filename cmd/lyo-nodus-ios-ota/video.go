package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"io"
	"os"
	"os/signal"
	"path/filepath"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/zjz-connect/ios-ota/internal/linkcore"
)

func videoOptions(args []string) (string, linkcore.VideoRequest, bool, error) {
	flags := flag.NewFlagSet("video", flag.ContinueOnError)
	profile := flags.String("profile", "", "existing owner-only profile path")
	check := flags.Bool("check", false, "verify display service discovery without capture")
	duration := flags.Duration("duration", 30*time.Second, "maximum streaming time")
	preview := flags.Bool("preview", false, "interactive video on the local Mac")
	control := flags.Bool("control", false, "receive local JSON Lines input")
	var req linkcore.VideoRequest
	if err := flags.Parse(args); err != nil {
		return "", req, false, err
	}
	if err := required(*profile, "--profile"); err != nil {
		return "", req, false, err
	}
	var specified bool
	flags.Visit(func(f *flag.Flag) {
		if f.Name == "duration" {
			specified = true
		}
	})
	if flags.NArg() != 0 || *preview && *control || *check && (*preview || *control || specified) {
		return "", req, false, errors.New("choose one video mode")
	}
	if *duration < time.Second || *duration > 30*time.Minute || *duration%time.Second != 0 {
		return "", req, false, errors.New("video duration requires 1 to 1800 whole seconds")
	}
	req.Check = *check
	req.Interactive = *control || *preview
	if !req.Check {
		req.Seconds = int(*duration / time.Second)
	}
	return *profile, req, *preview, nil
}

type videoClient struct {
	display    videoDisplay
	actions    chan linkcore.VideoAction
	stop       context.CancelFunc
	contact    sync.Mutex
	busy, held bool
	queued     *linkcore.VideoAction
	ended      atomic.Bool
	start      time.Time
	decoded    uint64
	reported   bool
	output     sync.Mutex
}

func (v *videoClient) log(event any) {
	v.output.Lock()
	defer v.output.Unlock()
	if !v.ended.Load() {
		emit(event)
	}
}

func (v *videoClient) rejected(code string) {
	v.log(map[string]any{"ok": false, "event": "video_input_rejected", "error_code": code})
}

func (v *videoClient) dispatch(action linkcore.VideoAction) {
	if action.Action == "stop" {
		v.stop()
		return
	}
	v.contact.Lock()
	defer v.contact.Unlock()
	continuing := action.Action == "touch.move" || action.Action == "touch.up"
	if continuing != v.held || (!continuing && !v.display.portrait()) {
		v.rejected("video_not_ready")
		return
	}
	if v.busy {
		if !continuing {
			v.rejected("video_gesture_pending")
			return
		}
		v.queued = &action
		if action.Action == "touch.up" {
			v.held = false
		}
		return
	}
	if action.Action == "touch.down" {
		v.held = true
	}
	if action.Action == "touch.up" {
		v.held = false
	}
	v.busy = true
	v.actions <- action
}

func (v *videoClient) dispatched() {
	v.contact.Lock()
	defer v.contact.Unlock()
	if v.queued == nil {
		v.busy = false
		return
	}
	v.actions <- *v.queued
	v.queued = nil
}

type videoCommand struct {
	linkcore.VideoAction
	Output string `json:"output,omitempty"`
}

func parseVideoCommand(line []byte) (videoCommand, error) {
	var command videoCommand
	dec := json.NewDecoder(bytes.NewReader(line))
	dec.DisallowUnknownFields()
	if dec.Decode(&command) != nil || dec.Decode(new(any)) != io.EOF {
		return command, errors.New("invalid video command")
	}
	if command.Action == "frame" {
		if command.Output == "" || command.Point != nil || command.From != nil || command.To != nil || command.DurationMS != 0 {
			return command, errors.New("frame needs one new local PNG path")
		}
	} else if command.Output != "" || bytes.Contains(line, []byte("null")) || command.Validate() != nil {
		return command, errors.New("expected a normalized gesture or stop")
	}
	return command, nil
}

func (v *videoClient) controls(input io.Reader) {
	defer v.stop()
	scanner := bufio.NewScanner(input)
	scanner.Buffer(make([]byte, 4096), 4096)
	for scanner.Scan() {
		if v.ended.Load() {
			return
		}
		command, err := parseVideoCommand(scanner.Bytes())
		if err != nil {
			v.rejected("video_input_invalid")
			continue
		}
		if command.Action == "stop" {
			return
		}
		if command.Action == "frame" {
			path, err := filepath.Abs(command.Output)
			if err != nil {
				v.rejected("capture_output_failed")
				continue
			}
			frame, n, err := v.display.snapshot(path)
			if err != nil {
				v.rejected("capture_output_failed")
				continue
			}
			v.log(map[string]any{"ok": true, "event": "video_frame", "frame": frame, "image_bytes": n})
			continue
		}
		v.dispatch(command.VideoAction)
	}
	if scanner.Err() != nil {
		v.rejected("video_input_invalid")
	}
}

func (v *videoClient) consume(r linkcore.Response) error {
	if r.Event == "video_confirmed" {
		return v.display.confirm(r.Video)
	}
	if r.Frame != nil {
		width, height, err := v.display.decode(*r.Frame, r.MediaData)
		if err != nil {
			v.log(map[string]any{"ok": false, "final": true, "event": "error", "error_code": "video_decode_failed", "error": err.Error()})
			v.reported = true
			return err
		}
		v.decoded++
		if v.decoded == 1 {
			_, _, hardware, _ := v.display.decoderStats()
			v.log(map[string]any{"ok": true, "event": "video_ready", "generation": r.Generation, "frame": r.Frame,
				"width": width, "height": height, "hardware_decode": hardware, "setup_ms": time.Since(v.start).Milliseconds()})
		}
		return nil
	}
	if r.Event == "video_gesture" || r.Event == "control_reply" {
		v.dispatched()
	}
	if r.Final {
		v.reported = !r.OK
	}
	v.log(struct {
		linkcore.Response
		Decoded uint64 `json:"decoded_frames,omitempty"`
	}{r, v.decoded})
	return nil
}

func video(args []string) error {
	profile, r, preview, err := videoOptions(args)
	if err != nil {
		return err
	}
	if _, err := linkcore.LoadConfig(profile); err != nil {
		return err
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	v := &videoClient{actions: make(chan linkcore.VideoAction, 1), stop: stop}
	defer v.display.close()
	run := func() error {
		v.start = time.Now()
		if r.Interactive && !preview {
			go v.controls(os.Stdin)
		}
		err := linkcore.CallVideo(ctx, profile, r, v.actions, v.consume)
		v.ended.Store(true)
		if v.reported {
			return errors.Join(errResultReported, err)
		}
		return err
	}
	if preview {
		return v.show(run)
	}
	return run()
}
