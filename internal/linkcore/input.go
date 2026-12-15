package linkcore

import (
	"context"
	"errors"
	"time"

	"github.com/danielpaulus/go-ios/ios"
)

// The native loop and the video loop own the same serialized input lease.
// There is no display negotiation in the native path.
func runInput(ctx context.Context, device ios.DeviceEntry, native bool, input <-chan VideoAction, emit func(Response) error) error {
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
	if native {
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
		case action, open := <-input:
			if !open || ctx.Err() != nil {
				return nil
			}
			if action.Action == "tree" {
				tree, err := readControls(ctx, device)
				if e := emit(Response{OK: err == nil, Event: "control_reply", Tree: tree, ErrorCode: errorCode(err)}); e != nil {
					return e
				}
				continue
			}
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
