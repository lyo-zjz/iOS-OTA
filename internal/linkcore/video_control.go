package linkcore

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"sync"
	"sync/atomic"
	"time"
)

type VideoRequest struct {
	Audio       bool `json:"audio,omitempty"`
	Keyboard    bool `json:"keyboard,omitempty"`
	Clipboard   bool `json:"clipboard,omitempty"`
	Native      bool `json:"native,omitempty"`
	Control     bool `json:"control,omitempty"`
	Check       bool `json:"check,omitempty"`
	Interactive bool `json:"interactive,omitempty"`
	Seconds     int  `json:"seconds,omitempty"`
}

func validateVideo(r *VideoRequest) error {
	if r == nil || r.Audio && (!r.Control || r.Native) || (r.Keyboard || r.Clipboard || r.Native) && !r.Control || r.Control && !r.Interactive || r.Check && (r.Interactive || r.Seconds != 0) ||
		!r.Check && (r.Seconds < 1 || r.Seconds > 1800) {
		return coded("video_request_invalid", "use a service check or a duration of 1 to 1800 seconds", nil)
	}
	return nil
}

// No path, HID device identifier or arbitrary service payload crosses this boundary.
type VideoAction struct {
	BundleIdentifier string    `json:"bundle_identifier,omitempty"`
	Identifier       string    `json:"identifier,omitempty"`
	Name             string    `json:"name,omitempty"`
	Value            string    `json:"value,omitempty"`
	Action           string    `json:"action"`
	Point            []float64 `json:"point,omitempty"`
	From             []float64 `json:"from,omitempty"`
	To               []float64 `json:"to,omitempty"`
	DurationMS       int       `json:"duration_ms,omitempty"`
}

func (a VideoAction) IsTouch() bool {
	switch a.Action {
	case "touch.down", "touch.move", "touch.up":
		return true
	}
	return false
}

func (a VideoAction) Validate() error {
	if a.BundleIdentifier != "" || a.Identifier != "" || a.Name != "" || a.Value != "" {
		return errInvalidInput
	}
	if a.IsTouch() {
		if !validPoint(a.Point) || a.From != nil || a.To != nil || a.DurationMS != 0 {
			return errInvalidInput
		}
		return nil
	}
	_, err := a.gesture()
	return err
}

func (a VideoAction) validateFor(r VideoRequest) error {
	if r.Control && a.Point == nil && a.From == nil && a.To == nil && a.DurationMS == 0 {
		if (a.Action == "tree" || a.Action == "launch.tree" || (a.Action == "screenshot" && r.Native)) && a.BundleIdentifier == "" && a.Name == "" && a.Identifier == "" && a.Value == "" {
			return nil
		}
		if a.ValidInput(r.Clipboard) {
			return nil
		}
	}
	return a.Validate()
}

func (a VideoAction) gesture() (SwipeRequest, error) {
	switch a.Action {
	case "stop":
		if a.Point == nil && a.From == nil && a.To == nil && a.DurationMS == 0 {
			return SwipeRequest{}, nil
		}
	case "tap":
		if validPoint(a.Point) && a.From == nil && a.To == nil && a.DurationMS == 0 {
			return SwipeRequest{From: a.Point, To: a.Point, DurationMS: 65}, nil
		}
	case "swipe":
		if a.Point == nil {
			r := SwipeRequest{From: a.From, To: a.To, DurationMS: a.DurationMS}
			return r, validateSwipe(&r)
		}
	}
	return SwipeRequest{}, coded("video_input_invalid", "expected one normalized tap, swipe or stop", nil)
}

var errEndVideo = errors.New("client ended video")

func (d *Daemon) serveVideo(parent context.Context, c net.Conn, in io.Reader, r VideoRequest) {
	if !d.operationMu.TryLock() {
		_ = writeOneResponse(c, errorResponse(coded("session_busy", "another operation owns the device session", nil)))
		return
	}
	defer d.operationMu.Unlock()
	operation, session, release := d.bindOperation(parent)
	defer release()
	if session == nil {
		_ = writeOneResponse(c, errorResponse(coded("session_not_active", "no active RemotePairing session", nil)))
		return
	}
	generation := d.Snapshot().Generation
	ctx, end := context.WithCancelCause(operation)
	defer end(nil)
	// A slow or disconnected client cannot hold the device indefinitely.
	var lock sync.Mutex
	var ready, busy atomic.Bool
	send := func(resp Response) error {
		lock.Lock()
		defer lock.Unlock()
		resp.Generation = generation
		_ = c.SetWriteDeadline(time.Now().Add(2 * time.Second))
		if resp.Event == "video_gesture" || resp.Event == "control_reply" {
			busy.Store(false)
		}
		if !ready.Load() && (resp.Frame != nil || resp.Event == "control_ready") {
			resp.Continuity = d.Snapshot().Continuity
			ready.Store(true)
		}
		if err := writeOneResponse(c, resp); err != nil {
			return err
		}
		if resp.ImageBytes != 0 {
			_, err := c.Write(resp.ScreenshotPNG)
			return err
		}
		if resp.Frame != nil || resp.AudioBytes != 0 {
			_, err := c.Write(resp.MediaData)
			return err
		}
		return nil
	}
	input := make(chan VideoAction, 1)
	go func() {
		lines := bufio.NewScanner(in)
		lines.Buffer(make([]byte, 2048), 65536)
		for lines.Scan() {
			line := bytes.TrimSpace(lines.Bytes())
			if len(line) == 0 {
				continue
			}
			var action VideoAction
			decoder := json.NewDecoder(bytes.NewReader(line))
			decoder.DisallowUnknownFields()
			if decoder.Decode(&action) != nil || !validInputJSON(line) || decoder.Decode(new(any)) != io.EOF {
				end(coded("video_input_invalid", "malformed video input", nil))
				return
			}
			if err := action.validateFor(r); err != nil {
				end(err)
				return
			}
			if action.Action == "stop" {
				end(errEndVideo)
				return
			}
			if !r.Interactive || !ready.Load() || !busy.CompareAndSwap(false, true) {
				end(coded("video_input_invalid", "wait for interactive video and the previous gesture receipt", nil))
				return
			}
			select {
			case input <- action:
			case <-ctx.Done():
				return
			}
		}
		if err := lines.Err(); err != nil {
			end(coded("video_input_invalid", "video input ended unexpectedly", err))
			return
		}
		end(errEndVideo)
	}()
	stats, err := session.Video(ctx, r, input, send)
	cause := context.Cause(ctx)
	if cause != nil && !errors.Is(cause, errEndVideo) {
		err = cause
	}
	if d.currentSession() != session || d.Snapshot().Generation != generation {
		err = coded("session_lost", "video ended with its RemotePairing session", nil)
	}
	result := Response{OK: true, Final: true, Event: "video_finished"}
	if r.Check {
		result.Event = "video_available"
	}
	if err != nil {
		result = errorResponse(err)
	}
	if !r.Check && !r.Native {
		result.Video = &stats
	}
	_ = send(result)
}

// CallVideo reads one newline-delimited header followed, for an access unit,
// by the exact number of encoded bytes. Never put media into JSON logs.
func CallVideo(ctx context.Context, profile string, request VideoRequest, actions <-chan VideoAction, consume func(Response) error) error {
	if err := validateVideo(&request); err != nil {
		return err
	}
	path, err := SocketPath(profile)
	if err != nil {
		return err
	}
	c, err := (&net.Dialer{}).DialContext(ctx, "unix", path)
	if err != nil {
		return coded("ios_ota_not_running", "iOS OTA does not answer on the profile control socket", err)
	}
	defer c.Close()
	_ = c.SetDeadline(time.Now().Add(time.Duration(request.Seconds+35) * time.Second))
	if err := json.NewEncoder(c).Encode(Request{Command: "video", Video: &request}); err != nil {
		return coded("control_request_failed", "could not send video request", err)
	}
	done := make(chan struct{})
	defer close(done)
	go func() {
		for {
			var a VideoAction
			select {
			case <-done:
				return
			case <-ctx.Done():
				a.Action = "stop"
			case action, ok := <-actions:
				a = action
				if !ok {
					a.Action = "stop"
				}
			}
			if err := json.NewEncoder(c).Encode(a); err != nil {
				_ = c.Close()
				return
			}
			if a.Action == "stop" {
				_ = c.SetReadDeadline(time.Now().Add(6 * time.Second))
				return
			}
		}
	}()
	size := 16384
	if request.Control {
		size = 2 << 20
	}
	return readVideo(bufio.NewReaderSize(c, size), request, consume)
}

func readVideo(in *bufio.Reader, request VideoRequest, consume func(Response) error) error {
	var seq uint64
	var generation uint64
	var data []byte
	for {
		line, err := in.ReadSlice('\n')
		var response Response
		if err != nil || json.Unmarshal(line, &response) != nil {
			return coded("control_response_failed", "video ended before a complete report", err)
		}
		if generation != 0 && generation != response.Generation {
			return coded("session_lost", "video generation changed", nil)
		}
		generation = response.Generation
		size := 0
		if response.ImageBytes != 0 {
			if !request.Control || !request.Native || response.ImageBytes < 1 || response.ImageBytes > maxScreenshotBytes || response.Frame != nil || response.AudioBytes != 0 || response.Event != "control_reply" || !response.OK || response.Final {
				return coded("control_response_failed", "invalid image header", nil)
			}
			// The input consumer retains this reply independently of subsequent reads.
			response.ScreenshotPNG = make([]byte, response.ImageBytes)
			if _, err := io.ReadFull(in, response.ScreenshotPNG); err != nil {
				return coded("control_response_failed", "truncated screenshot", err)
			}
		} else if response.AudioBytes != 0 || response.Event == "audio_access_unit" {
			if !request.Audio || response.Frame != nil || response.Event != "audio_access_unit" || response.Final || !response.OK || response.AudioBytes < 1 || response.AudioBytes > maxAudioBytes {
				return coded("control_response_failed", "invalid audio header", nil)
			}
			size = response.AudioBytes
		} else if frame := response.Frame; frame != nil {
			if response.Final || !response.OK || response.Event != "video_access_unit" || frame.Bytes <= 0 || frame.Bytes > maxVideoBytes || frame.Sequence != seq+1 || frame.ReceivedAt.IsZero() || frame.Codec != "h264" && frame.Codec != "hevc" {
				return coded("control_response_failed", "invalid video header", nil)
			}
			seq = frame.Sequence
			size = frame.Bytes
		} else if response.Event == "video_access_unit" {
			return coded("control_response_failed", "missing video header", nil)
		}
		if size > 0 {
			if cap(data) < size {
				data = make([]byte, size)
			}
			response.MediaData = data[:size]
			if _, err := io.ReadFull(in, response.MediaData); err != nil {
				return coded("control_response_failed", "truncated media access unit", err)
			}
		}
		if err := consume(response); err != nil {
			return err
		}
		if response.Final {
			if !response.OK {
				return coded(response.ErrorCode, response.Error, nil)
			}
			return nil
		}
	}
}
