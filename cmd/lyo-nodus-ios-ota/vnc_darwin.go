package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"image/jpeg"
	"io"
	"net"
	"os"
	"path/filepath"
	"slices"
	"time"

	"github.com/anchorbrowser/govnc/rfb"
	"golang.org/x/sys/unix"
)

func ownerViewer(conn *net.UnixConn) bool {
	raw, err := conn.SyscallConn()
	if err != nil {
		return false
	}
	allowed := false
	err = raw.Control(func(fd uintptr) {
		peer, err := unix.GetsockoptXucred(int(fd), unix.SOL_LOCAL, unix.LOCAL_PEERCRED)
		allowed = err == nil && peer.Uid == uint32(os.Geteuid())
	})
	return err == nil && allowed
}

// The only listener is inside a new owner-only directory. A short base path
// keeps the address within the Darwin Unix socket length bound.
func (c *controller) serveVNC(ctx context.Context, out *json.Encoder, keyboard bool) error {
	dir, err := os.MkdirTemp("/private/tmp", "ios-ota-")
	if err != nil {
		return err
	}
	defer os.Remove(dir)
	path := filepath.Join(dir, "control.sock")
	listener, err := net.ListenUnix("unix", &net.UnixAddr{Net: "unix", Name: path})
	if err != nil {
		return err
	}
	defer listener.Close()
	defer context.AfterFunc(ctx, func() { listener.Close() })()
	if err = os.Chmod(path, 0600); err != nil {
		return err
	}
	if err = out.Encode(map[string]string{"socket": path}); err != nil {
		return err
	}
	conn, err := listener.AcceptUnix()
	if err != nil {
		if ctx.Err() != nil {
			return nil
		}
		return err
	}
	listener.Close()
	defer conn.Close()
	if !ownerViewer(conn) {
		return errors.New("viewer_not_owner")
	}
	return c.remoteFramebuffer(ctx, conn, out, keyboard)
}

type pointerDrag struct {
	pressed, skip bool
	last          []float64
	moved         time.Time
}

// The transition into button one starts contact immediately. Coalesce
// high-rate motion. Leaving the image ends contact at the last known point.
func (d *pointerDrag) pointer(p rfb.PointerEvent, w, h uint16, now time.Time) (string, any) {
	enabled := p.Mask == 1 && p.X < w && p.Y < h
	if d.skip {
		d.skip = p.Mask != 0
		return "", nil
	}
	if !enabled && !d.pressed {
		return "", nil
	}
	if p.X < w && p.Y < h {
		d.last = []float64{(float64(p.X) + 0.5) / float64(w), (float64(p.Y) + 0.5) / float64(h)}
	}
	method := "touch.down"
	if !enabled {
		d.skip = p.Mask != 0
		method = "touch.up"
	} else if d.pressed {
		if now.Sub(d.moved) < time.Second/120 {
			return "", nil
		}
		method = "touch.move"
	}
	d.pressed = enabled
	d.moved = now
	return method, map[string]any{"point": d.last}
}

func viewerKey(sym uint32) string {
	if sym >= 32 && sym <= 126 {
		return string(rune(sym))
	}
	return map[uint32]string{
		0xff08: "backspace", 0xff09: "tab", 0xff0d: "return", 0xff1b: "escape",
		0xff51: "left", 0xff52: "up", 0xff53: "right", 0xff54: "down",
	}[sym]
}

func (s *imageSample) screenJPEG() ([]byte, uint16, uint16, error) {
	data, err := s.jpeg()
	if err != nil {
		return nil, 0, 0, err
	}
	config, err := jpeg.DecodeConfig(bytes.NewReader(data))
	if err != nil || config.Width <= 0 || config.Height <= config.Width || config.Height > 1600 {
		return nil, 0, 0, errors.New("invalid_preview_geometry")
	}
	return data, uint16(config.Width), uint16(config.Height), nil
}

func writeDisplay(conn net.Conn, data []byte, init rfb.ServerInit, tight bool) error {
	var region rfb.Rect
	var err error
	if tight && init.Format.BitsPerPixel >= 16 {
		region, err = rfb.TightJPEGRect(init.Width, init.Height, data)
	} else {
		img, e := jpeg.Decode(bytes.NewReader(data))
		if e != nil {
			return e
		}
		region, err = rfb.RawRect(img, init.Width, init.Height, init.Format)
	}
	if err != nil {
		return err
	}
	if err = conn.SetWriteDeadline(time.Now().Add(2 * time.Second)); err != nil {
		return err
	}
	return rfb.WriteFramebufferUpdate(conn, region)
}

func (c *controller) remoteFramebuffer(parent context.Context, conn net.Conn, out *json.Encoder, keyboard bool) error {
	ctx, cancel := context.WithCancel(parent)
	defer context.AfterFunc(ctx, func() { conn.Close() })()
	defer cancel()
	first, err := c.display.sample(c.generation)
	if err != nil {
		return err
	}
	_, width, height, err := first.screenJPEG()
	first.release()
	if err != nil {
		return err
	}
	init := rfb.ServerInit{Width: width, Height: height, Name: "iOS OTA", Format: rfb.DefaultPixelFormat()}
	if err = conn.SetDeadline(time.Now().Add(5 * time.Second)); err != nil {
		return err
	}
	if _, err = rfb.ServerHandshake(conn, init, rfb.NoSecurity{}); err != nil {
		return errors.New("vnc_handshake_failed")
	}
	if err = conn.SetDeadline(time.Time{}); err != nil {
		return err
	}
	messages := make(chan rfb.ClientMessage)
	readError := make(chan error, 1)
	go func() {
		defer close(messages)
		for {
			msg, err := rfb.ReadClientMessage(conn)
			if err != nil {
				readError <- err
				return
			}
			select {
			case messages <- msg:
			case <-ctx.Done():
				return
			}
		}
	}()
	var drag pointerDrag
	var shown *observation
	var tight, want, full bool
	var id uint64
	var result chan rpcReply
	defer func() {
		cancel()
		if result != nil {
			<-result
		}
	}()
	tick := time.NewTicker(time.Second / 30)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return nil
		case reply := <-result:
			result = nil
			if err = out.Encode(reply); err != nil {
				return err
			}
		case msg, ok := <-messages:
			if !ok {
				if ctx.Err() != nil {
					return nil
				}
				if err := <-readError; err != nil && !errors.Is(err, io.EOF) {
					return errors.New("vnc_read_failed")
				}
				return nil
			}
			var method string
			var params any
			switch m := msg.(type) {
			case rfb.SetPixelFormat:
				if err = m.Format.Validate(); err != nil {
					return err
				}
				init.Format = m.Format
				full = true
			case rfb.SetEncodings:
				tight = slices.Contains(m.Encodings, rfb.EncodingTight)
				full = true
			case rfb.FramebufferUpdateRequest:
				want = true
				full = full || !m.Incremental
			case rfb.PointerEvent:
				method, params = drag.pointer(m, width, height, time.Now())
			case rfb.KeyEvent:
				if keyboard && m.Down && !drag.pressed {
					if name := viewerKey(m.Keysym); name != "" {
						method, params = "key", map[string]string{"name": name}
					}
				}
			}
			if method == "" {
				continue
			}
			id++
			if id > 1<<20 {
				return errors.New("request_limit")
			}
			if shown == nil || result != nil {
				if drag.pressed {
					drag = pointerDrag{skip: true}
				}
				if err = out.Encode(map[string]any{"id": id, "outcome": "not_sent", "reason": "viewer_not_ready"}); err != nil {
					return err
				}
				continue
			}
			raw, err := json.Marshal(params)
			if err != nil {
				return err
			}
			action := viewerAction{ID: id, Frame: shown.Frame, Method: method, Params: raw}
			if method != "key" {
				reply := c.viewerAction(ctx, action, shown)
				if reply.Error != nil && drag.pressed {
					drag = pointerDrag{skip: true}
				}
				if method != "touch.move" || reply.Error != nil {
					if err = out.Encode(reply); err != nil {
						return err
					}
				}
				continue
			}
			result = make(chan rpcReply, 1)
			go func(screen *observation, reply chan<- rpcReply) { reply <- c.viewerAction(ctx, action, screen) }(shown, result)
		case <-tick.C:
			if !want {
				continue
			}
			s, err := c.display.sample(c.generation)
			if err == errStale {
				continue
			}
			if err != nil {
				return err
			}
			if !full && shown != nil && shown.Frame == s.screen.Frame {
				shown = &s.screen
				s.release()
				continue
			}
			data, w, h, err := s.screenJPEG()
			s.release()
			if err != nil {
				return err
			}
			if w != width || h != height {
				return errors.New("display_size_changed")
			}
			if err = writeDisplay(conn, data, init, tight); err != nil {
				if ctx.Err() != nil {
					return nil
				}
				return errors.New("vnc_write_failed")
			}
			shown = &s.screen
			want, full = false, false
		}
	}
}
