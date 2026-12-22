package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"io"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/zjz-connect/ios-ota/internal/linkcore"
)

type controlOptions struct {
	stream                                 bool
	localExecution                         bool
	feedback                               string
	keyboard, web, vnc, prepare, audio     bool
	clipboard                              bool
	profile                                string
	duration                               time.Duration
	check, read, watch, tree, native, live bool
}

func parseControl(args []string) (controlOptions, error) {
	var o controlOptions
	f := flag.NewFlagSet("control", flag.ContinueOnError)
	f.StringVar(&o.profile, "profile", "", "owner-only iOS OTA profile")
	f.DurationVar(&o.duration, "duration", 5*time.Minute, "maximum session length, 1s to 30m")
	f.BoolVar(&o.prepare, "prepare", false, "check live recognition without a phone or profile")
	f.BoolVar(&o.check, "check", false, "check authenticated service discovery without reading the screen")
	f.BoolVar(&o.keyboard, "keyboard", false, "attach a temporary keyboard at the start of the session")
	f.BoolVar(&o.clipboard, "clipboard", false, "allow explicit Unicode paste and clipboard requests")
	f.BoolVar(&o.audio, "audio", false, "play system output on this Mac during visual Control")
	f.BoolVar(&o.vnc, "vnc", false, "serve one VNC client over a private Unix socket")
	f.BoolVar(&o.web, "web", false, "view and control in a single local browser tab")
	f.BoolVar(&o.native, "native", false, "use direct controls without a display stream")
	f.BoolVar(&o.tree, "tree", false, "inspect accessibility without starting screen sharing")
	f.BoolVar(&o.read, "read", false, "read the screen once using Vision on the Mac")
	f.BoolVar(&o.watch, "watch", false, "report changes to on-screen text until the session ends")
	f.BoolVar(&o.live, "live", false, "observe screen changes while accepting interactive commands")
	f.BoolVar(&o.stream, "stream", false, "use continuous display sharing for Live (may interrupt microphone or camera)")
	f.BoolVar(&o.localExecution, "local-execution", false, "let this Mac locate, open, navigate or adjust in --live")
	f.StringVar(&o.feedback, "feedback", "", "return live feedback (text or image) or the verified native tree (tree)")
	if err := f.Parse(args); err != nil {
		return o, err
	}
	if o.prepare {
		if f.NArg() != 0 || f.NFlag() != 1 {
			return o, errors.New("use --prepare alone")
		}
		return o, nil
	}
	if err := required(o.profile, "--profile"); err != nil {
		return o, err
	}
	if o.stream && !o.live || o.live && o.audio && !o.stream {
		return o, errors.New("use --live --stream for display sharing and optional system audio")
	}
	if o.localExecution {
		if !o.live {
			return o, errors.New("use --live --local-execution for Local Execution")
		}
		if o.feedback == "" {
			o.feedback = "text"
		}
	}
	if o.feedback == "tree" {
		if !o.native {
			return o, errors.New("use --feedback tree with --native")
		}
	} else if o.feedback != "" && (!o.live || (o.feedback != "text" && o.feedback != "image")) {
		return o, errors.New("use --feedback text or --feedback image with --live")
	}
	if o.live && o.feedback != "" && (o.keyboard || o.clipboard) {
		return o, errors.New("live feedback uses the iPhone keyboard without --keyboard or --clipboard")
	}
	modes := 0
	for _, m := range []bool{o.check, o.watch, o.read, o.tree, o.native, o.web, o.vnc, o.live} {
		if m {
			modes++
		}
	}
	if f.NArg() != 0 || o.vnc && o.clipboard || o.audio && o.native || (o.keyboard || o.clipboard || o.audio) && (o.watch || o.check || o.tree || o.read) || modes > 1 || (o.check || o.tree) && f.NFlag() != 2 ||
		o.duration < time.Second || o.duration > 30*time.Minute || o.duration%time.Second != 0 {
		return o, errors.New("choose one Control mode and 1 to 1800 whole seconds")
	}
	return o, nil
}

func control(args []string) error {
	if len(args) == 1 && args[0] == visionWorkerFlag {
		return serveVision(os.Stdin, os.Stdout)
	}
	o, err := parseControl(args)
	if err != nil {
		return err
	}
	if !o.prepare {
		if _, err = linkcore.LoadConfig(o.profile); err != nil {
			return err
		}
	}
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	var worker *visionWorker
	defer func() {
		cancel()
		if worker != nil {
			worker.close()
		}
	}()
	var elapsed int64
	if o.prepare || o.check || o.live {
		// Compile and check the model before requesting any phone content.
		start := time.Now()
		path, err := os.Executable()
		if err != nil {
			return err
		}
		worker = &visionWorker{ctx: ctx, path: path}
		if err := worker.start(); err != nil {
			stage := recognitionStage("worker_start")
			errors.As(err, &stage)
			return &linkcore.CodedError{Code: "recognition_failed", Message: "Control recognition check failed at " + stage.Error()}
		}
		elapsed = time.Since(start).Milliseconds()
	}
	if o.prepare {
		emit(map[string]any{
			"ok": true, "recognition_check_ms": elapsed, "live_languages": recognitionLanguages(true),
			"live_model": liveModel, "live_compute_units": worker.computeUnits(),
		})
		return nil
	}
	if o.tree {
		ctx, stop := context.WithTimeout(ctx, 18*time.Second)
		defer stop()
		return callAndEmit(ctx, o.profile, linkcore.Request{Command: "tree"})
	}
	if o.check {
		ctx, stop := context.WithTimeout(ctx, 10*time.Second)
		defer stop()
		return linkcore.Call(ctx, o.profile, linkcore.Request{Command: "services"}, func(r linkcore.Response) {
			if r.OK {
				emit(struct {
					linkcore.Response
					Languages        []string `json:"languages"`
					LiveLanguages    []string `json:"live_languages"`
					LiveModel        string   `json:"live_model"`
					LiveComputeUnits string   `json:"live_compute_units"`
					RecognitionMS    int64    `json:"recognition_check_ms"`
				}{r, recognitionLanguages(false), recognitionLanguages(true), liveModel, worker.computeUnits(), elapsed})
			}
		})
	}
	err = runControl(ctx, o, os.Stdin, os.Stdout, worker)
	if err == nil {
		return nil
	}
	var coded *linkcore.CodedError
	if errors.As(err, &coded) {
		return err
	}
	switch err {
	case errVision, errStale, errTimeout:
		return &linkcore.CodedError{Code: err.Error(), Message: "no current screen reading was available"}
	}
	return &linkcore.CodedError{Code: "control_failed", Message: err.Error()}
}

// Exactly one consumer owns commands. The video reader never waits on
// recognition, stdin, the user's stdout or a verification timer.
type controller struct {
	pictures       *livePictures
	treeFeedback   bool
	live           *liveFeed
	localExecution bool
	continuation   *navigationLink
	feedback       string
	presented      *observation
	keyboard       bool
	audio          *systemAudio
	clipboard      bool
	native         bool
	sessionID      string
	display        videoDisplay
	generation     uint64
	actions        chan linkcore.VideoAction
	receipts       chan linkcore.Response
	frames         chan struct{}
	tapFrames      chan struct{}
	ready          chan struct{}
	abort          context.CancelFunc
}

func (c *controller) consume(r linkcore.Response) error {
	if r.Event == "video_stats" {
		// Reports can precede the first picture. They neither establish a
		// generation nor prove that the current pixels are still fresh.
		if !c.native && c.generation != 0 && r.Generation == c.generation && r.Video != nil {
			c.display.recordReceiver(*r.Video)
		}
		return nil
	}
	if r.Event == "video_confirmed" {
		if c.native || r.Generation != c.generation {
			return errors.New("invalid_display_session")
		}
		return c.display.confirm(r.Video)
	}
	if r.AudioBytes != 0 {
		if c.audio == nil || len(r.MediaData) == 0 {
			return errors.New("unexpected_audio")
		}
		c.audio.push(r.MediaData)
		return nil
	}
	if r.Event == "control_ready" {
		if (!c.native && c.pictures == nil) || c.generation != 0 || r.Generation == 0 {
			return errors.New("invalid_control_session")
		}
		c.generation = r.Generation
		if r.Continuity != nil {
			c.sessionID = r.SessionID
		}
		close(c.ready)
	}
	if r.Frame != nil {
		if c.native || c.pictures != nil {
			return errors.New("unexpected_display_frame")
		}
		w, h, err := c.display.decode(*r.Frame, r.MediaData)
		if err != nil {
			return errors.New("video_decode_failed")
		}
		if w <= 0 || h <= w || r.Generation == 0 {
			return errors.New("portrait_screen_required")
		}
		if c.generation == 0 {
			c.generation = r.Generation
			if r.Continuity != nil {
				c.sessionID = r.SessionID
			}
			close(c.ready)
		}
		c.notifyFrame()
	}
	if r.Event == "video_gesture" || r.Event == "control_reply" {
		select {
		case c.receipts <- r:
		default:
			return errors.New("unexpected_input_receipt")
		}
	}
	return nil
}

func (c *controller) notifyFrame() {
	// Local decisions and the software keyboard never compete for a wakeup.
	select {
	case c.frames <- struct{}{}:
	default:
	}
	select {
	case c.tapFrames <- struct{}{}:
	default:
	}
}

func (o controlOptions) request() linkcore.VideoRequest {
	return linkcore.VideoRequest{
		Audio: o.audio, Keyboard: o.keyboard, Clipboard: o.clipboard,
		Native: o.native || (o.live && !o.stream), Seconds: int(o.duration / time.Second),
		Interactive: !o.read && !o.watch, Control: !o.read && !o.watch,
	}
}

func runControl(parent context.Context, o controlOptions, input io.Reader, output io.Writer, worker *visionWorker) error {
	ctx, cancel := context.WithCancel(parent)
	defer cancel()
	c := &controller{
		keyboard: o.keyboard, clipboard: o.clipboard, native: o.native,
		treeFeedback: o.feedback == "tree", localExecution: o.localExecution,
		abort: cancel, ready: make(chan struct{}),
		actions: make(chan linkcore.VideoAction), receipts: make(chan linkcore.Response, 1),
	}
	defer c.display.close()
	if o.live && o.feedback != "" {
		c.feedback = o.feedback
		c.frames = make(chan struct{}, 1)
	}
	if o.localExecution {
		c.tapFrames = make(chan struct{}, 1)
	}
	if o.audio {
		c.audio = openAudio(ctx, cancel)
	}
	request := o.request()
	if o.live && request.Native {
		c.pictures = newLivePictures()
	}
	stream := make(chan error, 1)
	go func() {
		err := linkcore.CallVideo(ctx, o.profile, request, c.actions, c.consume)
		stream <- err
		cancel()
	}()
	out := json.NewEncoder(output)
	var err error
	select {
	case <-c.ready:
		if c.pictures != nil {
			if err = c.refreshPicture(ctx); err != nil {
				break
			}
			go c.observePictures(ctx)
			defer func() { <-c.pictures.done }()
		}
		if o.live || o.watch {
			c.startLive(ctx, o.watch, worker)
		}
		switch {
		case o.read:
			var screen *observation
			screen, err = c.observe(ctx, time.Time{})
			if err == nil {
				err = out.Encode(screen)
			}
		case o.vnc:
			err = c.serveVNC(ctx, out, o.keyboard)
		case o.web:
			err = c.serveBrowser(ctx, out)
		case o.watch:
			err = c.watch(ctx, out)
		default:
			err = c.serve(ctx, input, out)
		}
	case <-ctx.Done():
		if parent.Err() == nil {
			err = errors.New("no_decoded_frame")
		}
	}
	cancel()
	streamErr := <-stream
	if c.live != nil {
		<-c.live.stopped
	}
	if o.audio {
		<-c.audio.done
		if e := out.Encode(map[string]any{"jsonrpc": "2.0", "method": "audio", "params": c.audio.stats}); e != nil {
			return e
		}
		if c.audio.err != nil {
			return c.audio.err
		}
	}
	if streamErr != nil {
		return streamErr
	}
	return err
}

func (c *controller) watch(ctx context.Context, out *json.Encoder) error {
	var previous *observation
	for {
		select {
		case <-ctx.Done():
			return nil
		case event := <-c.live.updates:
			switch event.Phase {
			case "stale":
				return errStale
			case "unavailable":
				return errVision
			case "settled":
				if !sameText(previous, event.observation) {
					if err := out.Encode(event.observation); err != nil {
						return err
					}
					previous = event.observation
				}
			}
		}
	}
}

func sameText(a, b *observation) bool {
	if a == nil || len(a.Items) != len(b.Items) {
		return false
	}
	for i, x := range a.Items {
		y := b.Items[i]
		if x.Text != y.Text {
			return false
		}
		for j, v := range x.Bounds {
			if d := v - y.Bounds[j]; d > 0.012 || d < -0.012 {
				return false
			}
		}
	}
	return true
}
