package linkcore

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"time"
	"unicode/utf8"

	"github.com/danielpaulus/go-ios/ios"
	"github.com/danielpaulus/go-ios/ios/hid"
)

// The native loop and the video loop own the same serialized input lease.
// There is no display negotiation in the native path.
func runInput(ctx context.Context, device ios.DeviceEntry, request VideoRequest, input <-chan VideoAction, emit func(Response) error) error {
	service, disarm, closeTouch := touchServiceContext(ctx, 6*time.Second)
	defer closeTouch()
	conn, handle, err := openTouchscreen(service, device)
	if err != nil {
		return err
	}
	defer conn.Close()
	if !disarm() || ctx.Err() != nil {
		return coded("swipe_discovery_failed", "touchscreen discovery interrupted", ctx.Err())
	}
	return serveInput(ctx, device, request, input, emit, conn, handle)
}

func serveInput(ctx context.Context, device ios.DeviceEntry, request VideoRequest, input <-chan VideoAction, emit func(Response) error, conn touchChannel, handle uint64) error {
	var still func(context.Context) ([]byte, error)
	var finishStill func()
	defer func() {
		if finishStill != nil {
			finishStill()
		}
	}()
	finger := contact{conn: conn, handle: handle}
	defer finger.release()
	var limit *time.Timer
	var expiry <-chan time.Time
	defer func() {
		if limit != nil {
			limit.Stop()
		}
	}()
	owner := inputOwner{device: device}
	defer owner.inspector.close()
	defer owner.keyboard.close()
	if request.Keyboard {
		if err := owner.keyboard.attach(ctx, device); err != nil {
			return err
		}
	}
	if request.Native {
		if err := emit(Response{OK: true, Event: "control_ready"}); err != nil {
			return err
		}
	}
	for {
		select {
		case <-ctx.Done():
			err := context.Cause(ctx)
			if errors.Is(err, context.DeadlineExceeded) || errors.Is(err, errEndVideo) {
				return nil
			}
			return err
		case <-expiry:
			return coded("touch_timeout", "continuous touch exceeded ten seconds", nil)
		case action, open := <-input:
			if !open || ctx.Err() != nil {
				return nil
			}
			if action.IsTouch() {
				owner.inspector.editor = axToken{}
				if err := finger.update(ctx, action); err != nil {
					return err
				}
				if action.Action == "touch.down" {
					limit = time.NewTimer(10 * time.Second)
					expiry = limit.C
				} else if action.Action == "touch.up" {
					limit.Stop()
					expiry = nil
				}
				receipt := InputResult{Outcome: "sent", At: time.Now().UTC()}
				if err := emit(Response{Event: "control_reply", OK: true, Input: &receipt}); err != nil {
					return err
				}
				continue
			}
			if finger.receipt != nil {
				return coded("touch_interrupted", "finish the active touch before another action", nil)
			}
			if request.Native && action.Action == "screenshot" {
				var err error
				if still == nil {
					still, finishStill, err = openScreenshotReader(ctx, device)
				}
				var data []byte
				if err == nil {
					read, stop := context.WithTimeout(ctx, 6*time.Second)
					data, err = still(read)
					stop()
					if err == nil && (len(data) == 0 || len(data) > maxScreenshotBytes) {
						err = coded("capture_invalid_image", "invalid PNG size", nil)
					}
					if err != nil {
						finishStill()
						still, finishStill, data = nil, nil, nil
					}
				}
				if e := emit(Response{Event: "control_reply", OK: err == nil, ErrorCode: errorCode(err), ImageBytes: len(data), ScreenshotPNG: data}); e != nil {
					return e
				}
				continue
			}
			if action.Action == "tree" || action.Action == "launch.tree" {
				tree, err := owner.inspector.read(ctx, device)
				if action.Action == "launch.tree" && err == nil && (owner.launched == 0 || owner.inspector.root.pid != owner.launched) {
					tree = nil
					err = coded("launch_transition", "the launched app does not own the foreground yet", nil)
				}
				if e := emit(Response{OK: err == nil, Event: "control_reply", Tree: tree, ErrorCode: errorCode(err)}); e != nil {
					return e
				}
				continue
			}
			if action.Action != "tap" && action.Action != "swipe" {
				if e := emit(owner.input(ctx, action)); e != nil {
					return e
				}
				continue
			}
			owner.inspector.editor = axToken{}
			gesture, err := action.gesture()
			if err != nil {
				return err
			}
			var receipt SwipeReceipt
			if err := drag(ctx, conn, handle, gesture, &receipt); err != nil {
				return err
			}
			if err := emit(Response{OK: true, Event: "video_gesture", Swipe: &receipt}); err != nil {
				return err
			}
		}
	}
}

var errInvalidInput = coded("invalid_input", "unsupported device input", nil)

type InputResult struct {
	Outcome  string    `json:"outcome"`
	At       time.Time `json:"at,omitzero"`
	Restored *bool     `json:"clipboard_restored,omitempty"`
	Text     *string   `json:"text,omitempty"`
}

var buttons = map[string]hid.Button{
	"home": hid.ButtonHome, "lock": hid.ButtonLock, "camera": hid.ButtonCameraControl,
	"volume-up": hid.ButtonVolumeUp, "volume-down": hid.ButtonVolumeDown, "action": hid.ButtonAction,
}

func validInputJSON(line []byte) bool {
	if !utf8.Valid(line) {
		return false
	}
	if !bytes.Contains(line, []byte("null")) {
		return true
	}
	// A string can contain "null", a coordinate or field cannot be null.
	d := json.NewDecoder(bytes.NewReader(line))
	for {
		token, err := d.Token()
		if err != nil {
			return errors.Is(err, io.EOF)
		}
		if token == nil {
			return false
		}
	}
}

func (a VideoAction) ValidInput(clipboard bool) bool {
	if a.Point != nil || a.From != nil || a.To != nil || a.DurationMS != 0 || len(a.Identifier) > 1024 {
		return false
	}
	if a.Action == "launch" {
		return a.Name == "" && a.Identifier == "" && a.Value == "" && validBundleIdentifier(a.BundleIdentifier)
	}
	if a.BundleIdentifier != "" {
		return false
	}
	textOK := len(a.Value) > 0 && len(a.Value) <= maxInputBytes && utf8.ValidString(a.Value)
	switch a.Action {
	case "button":
		_, ok := buttons[a.Name]
		return ok && a.Value == "" && a.Identifier == ""
	case "key":
		_, ok := keyboardKey(a.Name)
		return ok && a.Value == ""
	case "type":
		return clipboard && a.Name == "" && textOK
	case "clipboard.read":
		return clipboard && a.Name == "" && a.Value == "" && a.Identifier == ""
	case "clipboard.write":
		return clipboard && a.Name == "" && a.Identifier == "" && textOK
	}
	return false
}

type inputOwner struct {
	launched  uint64
	device    ios.DeviceEntry
	inspector inspector
	keyboard  attachedKeyboard
}

func (owner *inputOwner) input(ctx context.Context, action VideoAction) Response {
	device := owner.device
	result := &InputResult{Outcome: "not_sent"}
	var err error
	switch action.Action {
	case "launch":
		owner.inspector.close()
		opening, stop := context.WithTimeout(ctx, 7*time.Second)
		defer stop()
		owner.launched, err = launchInstalled(opening, device, action.BundleIdentifier)
		if err == nil {
			result.Outcome = "sent"
			result.At = time.Now().UTC()
		} else if errorCode(err) == "launch_unconfirmed" {
			result.Outcome = "unknown"
		}
	case "button":
		owner.inspector.editor = axToken{}
		buttonCtx, stop := context.WithTimeout(ctx, 5*time.Second)
		defer stop()
		result.Outcome = "unknown"
		if e := hid.PressButtonContext(buttonCtx, device, buttons[action.Name]); e != nil {
			err = coded("button_failed", "check the screen before requesting another button press", e)
		} else {
			result.Outcome = "sent"
			result.At = time.Now().UTC()
		}
	case "type", "key":
		err = owner.sendKeyboard(ctx, action, result)
	case "clipboard.read", "clipboard.write":
		err = withClipboard(ctx, device, action, result, nil)
	default:
		err = errInvalidInput
	}
	return Response{Event: "control_reply", OK: err == nil, ErrorCode: errorCode(err), Input: result}
}
