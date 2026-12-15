package main

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/subtle"
	"embed"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"io"
	"log"
	"net"
	"net/http"
	"strconv"
	"sync/atomic"
	"time"
	"unicode/utf8"

	"golang.org/x/net/websocket"
)

//go:embed web/index.html web/control.js web/control.css
var browserFiles embed.FS

type localViewer struct {
	host, key string
	accepted  chan *websocket.Conn
}

func (v localViewer) handler(ctx context.Context) http.Handler {
	var claimed atomic.Bool
	socket := websocket.Handler(func(ws *websocket.Conn) {
		ws.MaxPayloadBytes = 65536
		if ws.SetReadDeadline(time.Now().Add(3*time.Second)) != nil {
			return
		}
		var token string
		if websocket.Message.Receive(ws, &token) != nil || subtle.ConstantTimeCompare([]byte(token), []byte(v.key)) != 1 {
			return
		}
		if ws.SetReadDeadline(time.Time{}) != nil || !claimed.CompareAndSwap(false, true) {
			return
		}
		// Only the first authenticated tab can consume the one admission.
		v.accepted <- ws
		<-ctx.Done()
	})
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || r.Host != v.host || r.URL.RawQuery != "" || r.URL.IsAbs() {
			http.NotFound(w, r)
			return
		}
		h := w.Header()
		h.Set("Cache-Control", "no-store")
		h.Set("Referrer-Policy", "no-referrer")
		h.Set("Cross-Origin-Resource-Policy", "same-origin")
		h.Set("Cross-Origin-Opener-Policy", "same-origin")
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Content-Security-Policy", "default-src 'none'; script-src 'self'; style-src 'self'; connect-src ws://"+v.host+"; frame-ancestors 'none'; base-uri 'none'; form-action 'none'")
		name := r.URL.Path
		switch name {
		case "/":
			name = "/index.html"
			h.Set("Content-Type", "text/html; charset=utf-8")
		case "/control.js":
			h.Set("Content-Type", "text/javascript; charset=utf-8")
		case "/control.css":
			h.Set("Content-Type", "text/css; charset=utf-8")
		case "/stream":
			origins := r.Header.Values("Origin")
			if len(origins) != 1 || origins[0] != "http://"+v.host {
				http.Error(w, "Forbidden", 403)
				return
			}
			socket.ServeHTTP(w, r)
			return
		default:
			http.NotFound(w, r)
			return
		}
		data, err := browserFiles.ReadFile("web" + name)
		if err != nil {
			http.NotFound(w, r)
			return
		}
		w.Write(data)
	})
}

func (c *controller) serveBrowser(parent context.Context, out *json.Encoder) error {
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		return errors.New("browser_unavailable")
	}
	defer listener.Close()
	var key [32]byte
	rand.Read(key[:])
	v := localViewer{listener.Addr().String(), base64.RawURLEncoding.EncodeToString(key[:]), make(chan *websocket.Conn, 1)}
	ctx, stop := context.WithCancel(parent)
	defer stop()
	srv := &http.Server{Handler: v.handler(ctx), ReadHeaderTimeout: 3 * time.Second, IdleTimeout: 10 * time.Second, WriteTimeout: 4 * time.Second, MaxHeaderBytes: 8192, ErrorLog: log.New(io.Discard, "", 0)}
	defer srv.Close()
	failed := make(chan error, 1)
	go func() { failed <- srv.Serve(listener) }()
	if err = out.Encode(map[string]string{"url": "http://" + v.host + "/#" + v.key}); err != nil {
		return err
	}
	select {
	case <-ctx.Done():
		return nil
	case <-failed:
		return errors.New("browser_unavailable")
	case ws := <-v.accepted:
		return c.liveView(ctx, ws)
	}
}

type viewerAction struct {
	ID     uint64          `json:"id"`
	Frame  uint64          `json:"frame"`
	Method string          `json:"method"`
	Params json.RawMessage `json:"params"`
}

func parseBrowserAction(data []byte, next uint64) (viewerAction, error) {
	var a viewerAction
	if !utf8.Valid(data) || jsonValue(json.NewDecoder(bytes.NewReader(data)), 0) != nil || !strictObject(data, &a) ||
		a.ID != next || a.Frame == 0 || next > 1<<20 {
		return a, errParams
	}
	switch a.Method {
	case "read", "tree", "touch.down", "touch.move", "touch.up", "button", "key", "type":
		return a, nil
	}
	return a, errMethod
}

func (c *controller) viewerAction(ctx context.Context, a viewerAction, shown *observation) rpcReply {
	r := rpcReply{Version: "2.0", ID: json.RawMessage(strconv.FormatUint(a.ID, 10))}
	var err error
	switch {
	case a.Method == "touch.move" || a.Method == "touch.up":
		r.Result, err = c.execute(ctx, rpcRequest{Method: a.Method, Params: a.Params})
	case shown == nil || a.Frame != shown.Frame:
		err = errStale
	case a.Method == "tree" || a.Method == "read":
		deadline := time.Now().Add(1500 * time.Millisecond)
		for {
			r.Result, err = c.execute(ctx, rpcRequest{Method: a.Method, Params: a.Params})
			if err != errStale || time.Now().After(deadline) || !delay(ctx, 45*time.Millisecond) {
				break
			}
		}
	case !c.unchanged(shown, viewerTarget(a)):
		err = errStale
	default:
		r.Result, err = c.execute(ctx, rpcRequest{Method: a.Method, Params: a.Params})
	}
	if err != nil {
		r.Error = &rpcError{-32000, err.Error(), "not_sent"}
	}
	return r
}

func viewerTarget(a viewerAction) rect {
	var p struct{ Point []float64 }
	if a.Method != "touch.down" || json.Unmarshal(a.Params, &p) != nil {
		return rect{}
	}
	point := p.Point
	if len(point) != 2 || point[0] < 0 || point[0] > 1 || point[1] < 0 || point[1] > 1 {
		return rect{}
	}
	return rect{point[0] - 0.03, point[1] - 0.015, 0.06, 0.03}
}

// A tab must paint a frame before we send the next one. Keep consuming the
// phone stream while a slow tab or a long inspection is in progress.
func (c *controller) liveView(parent context.Context, ws *websocket.Conn) error {
	ctx, cancel := context.WithCancel(parent)
	defer cancel()
	interrupt := context.AfterFunc(ctx, func() { ws.SetReadDeadline(time.Now()) })
	defer func() {
		interrupt()
		ws.SetWriteDeadline(time.Now().Add(300 * time.Millisecond))
		ws.Close()
	}()
	send := func(codec websocket.Codec, value any) error {
		if err := ws.SetWriteDeadline(time.Now().Add(2 * time.Second)); err != nil {
			return err
		}
		return codec.Send(ws, value)
	}
	if send(websocket.JSON, map[string]bool{"ready": true, "clipboard": c.clipboard, "audio": c.audio != nil}) != nil {
		return nil
	}
	lines := make(chan string)
	go func() {
		defer close(lines)
		for {
			var line string
			if websocket.Message.Receive(ws, &line) != nil {
				return
			}
			select {
			case lines <- line:
			case <-ctx.Done():
				return
			}
		}
	}()
	frames := time.NewTicker(time.Second / 30)
	defer frames.Stop()
	var shown, offered *observation
	var result, reading chan rpcReply
	defer func() {
		cancel()
		if result != nil {
			<-result
		}
	}()
	var id uint64
	for {
		select {
		case <-ctx.Done():
			return nil
		case line, ok := <-lines:
			if !ok || line == "stop" {
				return nil
			}
			if line == "painted" {
				if offered == nil {
					return errors.New("unexpected_frame_receipt")
				}
				shown, offered = offered, nil
				continue
			}
			id++
			a, err := parseBrowserAction([]byte(line), id)
			if err != nil {
				return err
			}
			slot := &result
			if a.Method == "read" {
				slot = &reading
			}
			if *slot != nil {
				return errors.New("request_in_progress")
			}
			*slot = make(chan rpcReply, 1)
			go func(screen *observation, replies chan<- rpcReply) { replies <- c.viewerAction(ctx, a, screen) }(shown, *slot)
		case reply := <-reading:
			reading = nil
			if send(websocket.JSON, reply) != nil {
				return nil
			}
		case reply := <-result:
			result = nil
			if send(websocket.JSON, reply) != nil {
				return nil
			}
		case <-frames.C:
			if offered != nil {
				continue
			}
			sample, err := c.display.sample(c.generation)
			if err == errStale {
				continue
			}
			if err != nil {
				return err
			}
			if shown != nil && shown.Frame == sample.screen.Frame {
				sample.release()
				if sample.screen.Confirmed.After(shown.Confirmed) {
					shown = &sample.screen
					if send(websocket.JSON, map[string]uint64{"confirmed": shown.Frame}) != nil {
						return nil
					}
				}
				continue
			}
			data, err := sample.jpeg()
			sample.release()
			if err != nil {
				return err
			}
			offered = &sample.screen
			msg := make([]byte, 8, len(data)+8)
			binary.BigEndian.PutUint64(msg, offered.Frame)
			if send(websocket.Message, append(msg, data...)) != nil {
				return nil
			}
		}
	}
}
