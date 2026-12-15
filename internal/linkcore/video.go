package linkcore

import (
	"context"
	"errors"
	"io"
	"net"
	"time"

	"github.com/danielpaulus/go-ios/ios/display"
	"github.com/google/uuid"
)

func (s *Session) Video(parent context.Context, r VideoRequest, input <-chan VideoAction, emit func(Response) error) (stats VideoStats, result error) {
	if err := validateVideo(&r); err != nil {
		return stats, err
	}
	discovery, finish := context.WithTimeout(parent, 6*time.Second)
	device, err := s.captureDevice(discovery)
	finish()
	if err != nil {
		return stats, err
	}
	if device.Rsd.GetPort(display.ServiceName) == 0 {
		return stats, coded("video_unavailable", "DisplayService is not advertised on the paired device", nil)
	}
	if r.Check {
		return stats, nil
	}
	socket, err := s.tunnel.ListenMedia()
	if err != nil {
		return stats, coded("video_socket_failed", "could not bind the paired media interface", err)
	}
	defer socket.Close()
	target, ok := socket.LocalAddr().(*net.UDPAddr)
	if !ok || target.Port == 0 || target.IP.To4() != nil || target.IP.IsUnspecified() {
		return stats, coded("video_socket_failed", "invalid tunnel receiver", nil)
	}

	// Keep the display channel available briefly after cancellation for
	// stopMediaStream. The stream, HID and decoder share no other lifetime.
	service, stopService := context.WithCancel(context.WithoutCancel(parent))
	defer stopService()
	setup := time.AfterFunc(6*time.Second, stopService)
	abort := context.AfterFunc(parent, stopService)
	screen, err := display.NewWithContext(service, device)
	setup.Stop()
	abort()
	if err != nil {
		return stats, coded("video_unavailable", "could not open DisplayService on the tunnel", err)
	}
	defer screen.Close()
	var track videoTrack
	var negotiationErr error
	start, cancelStart := context.WithTimeout(parent, 13*time.Second)
	id, startErr := screen.StartVideoStream(start, display.VideoStreamRequest{
		ReceiverIP: target.IP.String(), ReceiverPort: target.Port, SenderIP: device.Address,
		StreamConfig: func(cfg map[string]any) { track, negotiationErr = negotiatedTrack(net.ParseIP(device.Address), cfg) },
	})
	cancelStart()
	if id != uuid.Nil {
		defer func() {
			stop, cancel := context.WithTimeout(context.WithoutCancel(parent), 3*time.Second)
			defer cancel()
			channel := screen
			if startErr != nil {
				// An interrupted start invalidates its XPC framing.
				fresh, e := display.NewWithContext(stop, device)
				if e != nil {
					return
				}
				defer fresh.Close()
				channel = fresh
			}
			e := channel.StopMediaStream(stop, id)
			if e != nil && !errors.Is(e, io.EOF) && !errors.Is(e, io.ErrUnexpectedEOF) && result == nil {
				result = coded("video_stop_failed", "could not confirm DisplayService shutdown", e)
			}
		}()
	}
	if startErr != nil {
		return stats, coded("video_start_failed", "DisplayService did not start the requested stream", startErr)
	}
	if negotiationErr != nil {
		return stats, negotiationErr
	}
	if track.addr == nil {
		return stats, coded("video_negotiation_failed", "DisplayService omitted stream configuration", nil)
	}
	duration := time.Duration(r.Seconds) * time.Second
	clock, cancelClock := context.WithTimeout(parent, duration)
	defer cancelClock()
	ctx, cancel := context.WithCancelCause(clock)
	defer cancel(nil)
	if r.Interactive {
		service, disarm, closeTouch := touchServiceContext(ctx, 6*time.Second)
		defer closeTouch()
		conn, handle, err := openTouchscreen(service, device)
		if err != nil {
			return stats, err
		}
		defer conn.Close()
		if !disarm() || ctx.Err() != nil {
			return stats, coded("swipe_discovery_failed", "touchscreen discovery interrupted", ctx.Err())
		}
		done := make(chan struct{})
		go func() {
			defer close(done)
			for {
				select {
				case <-ctx.Done():
					return
				case action := <-input:
					if action.Action == "tree" {
						tree, e := readControls(ctx, device)
						resp := Response{OK: e == nil, Event: "control_reply", Tree: tree}
						if e != nil {
							resp.ErrorCode = errorCode(e)
						}
						if sendErr := emit(resp); sendErr != nil {
							cancel(sendErr)
							return
						}
						continue
					}
					req, err := action.gesture()
					if err != nil {
						cancel(err)
						return
					}
					var receipt SwipeReceipt
					if err := drag(ctx, conn, handle, req, &receipt); err != nil {
						cancel(err)
						return
					}
					if err := emit(Response{OK: true, Event: "video_gesture", Swipe: &receipt}); err != nil {
						cancel(err)
						return
					}
				}
			}
		}()
		defer func() { cancel(nil); <-done }()
	}
	receiver := videoReceiver{videoTrack: track, write: socket.WriteTo}
	err = receiver.receive(ctx, socket, emit)
	if err == nil && receiver.stats.Frames == 0 && parent.Err() == nil {
		err = coded("video_no_frames", "no complete video frame was received", nil)
	}
	return receiver.stats, err
}

func (r *videoReceiver) receive(ctx context.Context, socket net.PacketConn, emit func(Response) error) error {
	r.started = time.Now()
	next := r.started.Add(time.Second)
	defer func() { r.stats.ElapsedMS = time.Since(r.started).Milliseconds() }()
	// Wake blocked reads on input EOF, operation cancellation or link loss.
	stop := context.AfterFunc(ctx, func() { _ = socket.SetReadDeadline(time.Now()) })
	defer stop()
	buf := make([]byte, 65536)
	for ctx.Err() == nil {
		_ = socket.SetReadDeadline(next)
		for ctx.Err() == nil {
			n, sender, err := socket.ReadFrom(buf)
			now := time.Now()
			if ctx.Err() != nil {
				break
			}
			if err != nil {
				var e net.Error
				if errors.As(err, &e) && e.Timeout() {
					break
				}
				return coded("video_receive_failed", "the paired media receiver closed", err)
			}
			frame, data, err := r.feed(buf[:n], sender, now)
			if err != nil {
				return err
			}
			if frame != nil {
				if err := emit(Response{OK: true, Event: "video_access_unit", Frame: frame, FrameData: data}); err != nil {
					return err
				}
			}
			if !now.Before(next) {
				break
			}
		}
		if ctx.Err() != nil {
			break
		}
		if err := r.report(); err != nil {
			return err
		}
		r.stats.ElapsedMS = time.Since(r.started).Milliseconds()
		stats := r.stats
		if err := emit(Response{OK: true, Event: "video_stats", Video: &stats}); err != nil {
			return err
		}
		if stats.Frames == 0 && stats.ElapsedMS >= 8000 {
			return coded("video_no_frames", "no complete video frame was received in eight seconds", nil)
		}
		next = next.Add(time.Second)
	}
	switch err := context.Cause(ctx); err {
	case context.DeadlineExceeded, errEndVideo:
		return nil
	default:
		return err
	}
}
