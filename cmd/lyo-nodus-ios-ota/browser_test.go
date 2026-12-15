package main

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/binary"
	"image/jpeg"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/zjz-connect/ios-ota/internal/linkcore"
	"golang.org/x/net/websocket"
)

func TestViewerBoundaries(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	s := httptest.NewUnstartedServer(nil)
	v := localViewer{s.Listener.Addr().String(), "single-use", make(chan *websocket.Conn, 1)}
	handler := v.handler(ctx)
	s.Config.Handler = handler
	s.Start()
	defer s.Close()
	for _, test := range []struct {
		path, host, origin string
		status             int
	}{
		{"/", v.host, "", 200}, {"/control.css", v.host, "", 200}, {"/control.js", v.host, "", 200},
		{"/", "elsewhere", "", 404}, {"/?key=bad", v.host, "", 404}, {"/control", v.host, "", 404},
		{"/stream", v.host, "", 403}, {"/stream", v.host, "https://example.org", 403},
	} {
		w := httptest.NewRecorder()
		r := httptest.NewRequest("GET", test.path, nil)
		r.Host = test.host
		r.Header.Set("Origin", test.origin)
		handler.ServeHTTP(w, r)
		if w.Code != test.status || strings.Contains(w.Body.String(), v.key) || w.Code == 200 && (w.Header().Get("Cache-Control") != "no-store" || w.Header().Get("Content-Security-Policy") == "") {
			t.Fatalf("unexpected response on %s (%d)", test.path, w.Code)
		}
	}
	dial := func(key string) *websocket.Conn {
		ws, err := websocket.Dial("ws://"+v.host+"/stream", "", s.URL)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { ws.Close() })
		ws.SetDeadline(time.Now().Add(3 * time.Second))
		if err = websocket.Message.Send(ws, key); err != nil {
			t.Fatal(err)
		}
		return ws
	}
	rejected := func(key string) {
		client := dial(key)
		var line string
		if err := websocket.Message.Receive(client, &line); err == nil || len(v.accepted) != 0 {
			t.Fatal("invalid admission")
		}
	}
	rejected("wrong")
	client := dial(v.key)
	var peer *websocket.Conn
	select {
	case peer = <-v.accepted:
	case <-time.After(2 * time.Second):
		t.Fatal("viewer admission")
	}
	rejected(v.key)
	c := controller{ready: make(chan struct{}), actions: make(chan linkcore.VideoAction, 1), receipts: make(chan linkcore.Response, 1)}
	defer c.display.close()
	raw, err := base64.StdEncoding.DecodeString(redBlueFrames["h264"])
	if err != nil {
		t.Fatal(err)
	}
	f := linkcore.VideoFrame{Sequence: 7, ReceivedAt: time.Now(), Codec: "h264"}
	if err = c.consume(linkcore.Response{Frame: &f, MediaData: raw, Generation: 1}); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { done <- c.liveView(ctx, peer) }()
	var hello map[string]bool
	if err = websocket.JSON.Receive(client, &hello); err != nil || !hello["ready"] || hello["clipboard"] {
		t.Fatalf("hello: %v", err)
	}
	var packet []byte
	if err = websocket.Message.Receive(client, &packet); err != nil || len(packet) < 9 || binary.BigEndian.Uint64(packet) != 7 {
		t.Fatalf("missing initial frame: %v", err)
	}
	if _, err = jpeg.DecodeConfig(bytes.NewReader(packet[8:])); err != nil {
		t.Fatal(err)
	}
	if err = websocket.Message.Send(client, "painted"); err != nil {
		t.Fatal(err)
	}
	if err = websocket.Message.Send(client, `{"method":"touch.down","frame":6,"params":{"point":[0.5,0.5]},"id":1}`); err != nil {
		t.Fatal(err)
	}
	var r rpcReply
	if err = websocket.JSON.Receive(client, &r); err != nil || r.Error == nil || r.Error.Message != "stale_screen" || len(c.actions) > 0 {
		t.Fatalf("accepted stale tap %v %v", r, err)
	}
	client.Close()
	select {
	case err = <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(time.Second):
		t.Fatal("client disconnect did not stop viewing")
	}
}

func TestBrowserScope(t *testing.T) {
	for _, s := range []string{
		`{"id":1,"method":"frame","frame":1,"params":{"output":"/tmp/control.png"}}`,
		`{"id":1,"method":"clipboard.read","frame":1}`,
		`{"id":1,"method":"clipboard.write","frame":1}`,
		`{"id":1,"method":"key","frame":0}`, `{"id":2,"method":"read","frame":1}`,
		`{"id":1,"method":"tap","method":"button","frame":1}`,
		`{"id":1,"method":"tap","frame":1,"params":{"point":[null,0]}}`,
	} {
		if _, err := parseBrowserAction([]byte(s), 1); err == nil {
			t.Fatalf("allowed %s", s)
		}
	}
}
