package linkcore

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"time"

	"github.com/danielpaulus/go-ios/ios"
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
	if r.Native {
		ctx, cancel := context.WithTimeout(parent, time.Duration(r.Seconds)*time.Second)
		defer cancel()
		return stats, runInput(ctx, device, r, input, emit)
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
	var sound audioReceiver
	var track mediaTrack
	var negotiationErr error
	start, cancelStart := context.WithTimeout(parent, 13*time.Second)
	id, startErr := screen.StartVideoStream(start, display.VideoStreamRequest{
		ReceiverIP: target.IP.String(), ReceiverPort: target.Port, SenderIP: device.Address,
		StreamConfig: func(cfg map[string]any) {
			track, negotiationErr = negotiatedTrack(net.ParseIP(device.Address), cfg, false)
		},
	})
	cancelStart()
	if id != uuid.Nil {
		defer func() {
			stop, cancel := context.WithTimeout(context.WithoutCancel(parent), 3*time.Second)
			defer cancel()
			var rejected *display.DeviceError
			if track.addr == nil && errors.As(startErr, &rejected) {
				return
			}
			interrupted := startErr != nil || (r.Audio && sound.addr == nil)
			e := stopDisplay(stop, device, screen, id, interrupted, track.local, sound.local)
			if e != nil && result == nil {
				result = mediaError("video_stop_failed", "could not confirm release of owned display streams", e)
			}
		}()
	}
	if startErr != nil {
		return stats, mediaError("video_start_failed", "DisplayService did not start the requested stream", startErr)
	}
	if negotiationErr != nil {
		return stats, negotiationErr
	}
	if track.addr == nil {
		return stats, coded("video_negotiation_failed", "DisplayService omitted stream configuration", nil)
	}
	if r.Audio {
		audioSocket, err := s.tunnel.ListenMedia()
		if err != nil {
			return stats, coded("audio_socket_failed", "cannot open paired audio transport", err)
		}
		defer audioSocket.Close()
		receiver, ok := audioSocket.LocalAddr().(*net.UDPAddr)
		if !ok || receiver.Port == 0 || !receiver.IP.Equal(target.IP) {
			return stats, coded("audio_socket_failed", "invalid paired audio receiver", nil)
		}
		sound.socket = audioSocket
		startAudio, cancelAudio := context.WithTimeout(parent, 13*time.Second)
		startErr = screen.StartAudioStream(startAudio, id, display.VideoStreamRequest{
			ReceiverIP: receiver.IP.String(), ReceiverPort: receiver.Port, SenderIP: device.Address,
			StreamConfig: func(cfg map[string]any) {
				sound.mediaTrack, negotiationErr = negotiatedTrack(net.ParseIP(device.Address), cfg, true)
			},
		})
		cancelAudio()
		if startErr != nil {
			return stats, mediaError("audio_start_failed", "DisplayService could not start system audio", startErr)
		}
		if negotiationErr != nil {
			return stats, negotiationErr
		}
		if sound.addr == nil {
			return stats, coded("audio_negotiation_failed", "missing system audio parameters", nil)
		}
	}
	duration := time.Duration(r.Seconds) * time.Second
	clock, cancelClock := context.WithTimeout(parent, duration)
	defer cancelClock()
	ctx, cancel := context.WithCancelCause(clock)
	defer cancel(nil)
	if r.Audio {
		finished := make(chan struct{})
		go func() {
			defer close(finished)
			if err := sound.receive(ctx, emit); err != nil {
				cancel(err)
			}
		}()
		defer func() { cancel(nil); <-finished }()
	}
	if r.Interactive {
		done := make(chan struct{})
		go func() {
			defer close(done)
			if err := runInput(ctx, device, r, input, emit); err != nil {
				cancel(err)
			}
		}()
		defer func() { cancel(nil); <-done }()
	}
	receiver := videoReceiver{mediaTrack: track, write: socket.WriteTo}
	err = receiver.receive(ctx, socket, emit)
	if err == nil && receiver.stats.Frames == 0 && parent.Err() == nil {
		err = coded("video_no_frames", "no complete video frame was received", nil)
	}
	return receiver.stats, err
}

func mediaError(name, message string, cause error) error {
	var detail *display.DeviceError
	if errors.As(cause, &detail) {
		if detail.Code == 9022 {
			return coded("display_sensor_conflict", "iOS refused sharing while a camera or microphone is in use (CoreDevice 9022)", cause)
		}
		message += fmt.Sprintf(" (CoreDevice %d)", detail.Code)
	} else if errors.Is(cause, context.DeadlineExceeded) {
		message += " (timeout)"
	}
	return coded(name, message, cause)
}

// Use only the negotiated identifiers. An interrupted exchange has
// ambiguous ownership and cannot safely share an XPC response channel.
func stopDisplay(ctx context.Context, device ios.DeviceEntry, screen *display.Service, id uuid.UUID, interrupted bool, video, audio uint32) error {
	var tracks []uint32
	var err error
	if interrupted || video == 0 {
		screen, err = display.NewWithContext(ctx, device)
		if err != nil {
			return err
		}
		defer screen.Close()
		tracks, err = screen.StreamsForSession(ctx, id)
		if err != nil || len(tracks) == 0 {
			return err
		}
	} else {
		tracks = []uint32{video}
		if audio != 0 {
			tracks = append(tracks, audio)
		}
	}
	err = screen.StopMediaStreams(ctx, tracks)
	if err != nil && !errors.Is(err, io.EOF) && !errors.Is(err, io.ErrUnexpectedEOF) {
		return err
	}
	// The service can finish closing before the reply arrives. Confirm
	// ownership on a fresh read-only channel without replaying the stop.
	inspect, err := display.NewWithContext(ctx, device)
	if err != nil {
		return err
	}
	defer inspect.Close()
	for {
		active, err := inspect.StreamsForSession(ctx, id)
		if err != nil || len(active) == 0 {
			return err
		}
		if !waitContext(ctx, 80*time.Millisecond) {
			return ctx.Err()
		}
	}
}

func (r *videoReceiver) receive(ctx context.Context, socket net.PacketConn, emit func(Response) error) error {
	r.started = time.Now()
	defer func() { r.stats.ElapsedMS = time.Since(r.started).Milliseconds() }()
	return receiveMedia(ctx, socket, func(raw []byte, sender net.Addr, now time.Time) error {
		if r.confirm(raw, sender, now) {
			r.stats.MediaBytes += uint64(len(raw))
			stats := r.stats
			return emit(Response{OK: true, Event: "video_confirmed", Video: &stats})
		}
		frame, data, err := r.feed(raw, sender, now)
		if err != nil {
			return err
		}
		if frame != nil {
			if err := emit(Response{OK: true, Event: "video_access_unit", Frame: frame, MediaData: data}); err != nil {
				return err
			}
		}
		return nil
	}, func() error {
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
		return nil
	})
}

// Each negotiated track reports on schedule even when its source is silent.
func receiveMedia(ctx context.Context, socket net.PacketConn, packet func([]byte, net.Addr, time.Time) error, tick func() error) error {
	next := time.Now().Add(time.Second)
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
			if err := packet(buf[:n], sender, now); err != nil {
				return err
			}
			if !now.Before(next) {
				break
			}
		}
		if ctx.Err() != nil {
			break
		}
		if err := tick(); err != nil {
			return err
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
