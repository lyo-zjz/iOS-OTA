package main

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"image/jpeg"
	"io"
	"net"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/anchorbrowser/govnc/rfb"
	"github.com/zjz-connect/ios-ota/internal/linkcore"
)

func TestVNCGesture(t *testing.T) {
	var d pointerDrag
	point := func(x, y uint16, mask uint8) rfb.PointerEvent { return rfb.PointerEvent{X: x, Y: y, Mask: mask} }
	now := time.Now()
	press := point(2, 3, 1)
	for _, v := range []struct {
		up     rfb.PointerEvent
		age    time.Duration
		method string
	}{
		{point(3, 5, 0), time.Millisecond, "tap"},
		{point(25, 12, 0), 300 * time.Millisecond, "swipe"},
		{point(60, 82, 0), 2 * time.Second, ""},
		{point(2, 3, 0), 3 * time.Second, ""},
		{point(6, 8, 4), 10 * time.Millisecond, ""},
	} {
		d.pointer(press, 60, 82, now)
		method, _ := d.pointer(v.up, 60, 82, now.Add(v.age))
		if method != v.method {
			t.Fatalf("unexpected %q", method)
		}
	}
	if viewerKey(0xFFE1) != "" || viewerKey(0xFF08) != "backspace" || viewerKey('K') != "K" {
		t.Fatal("unexpected key mapping")
	}
}

func TestPrivateRFB(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 6*time.Second)
	defer cancel()
	out, in := io.Pipe()
	defer out.Close()
	defer in.Close()
	c := controller{ready: make(chan struct{}), actions: make(chan linkcore.VideoAction, 1), receipts: make(chan linkcore.Response, 1)}
	defer c.display.close()
	data, err := base64.StdEncoding.DecodeString(redBlueFrames["h264"])
	if err != nil {
		t.Fatal(err)
	}
	video := linkcore.VideoFrame{Sequence: 1, Codec: "h264", ReceivedAt: time.Now()}
	if err = c.consume(linkcore.Response{Generation: 1, Frame: &video, MediaData: data}); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { done <- c.serveVNC(ctx, json.NewEncoder(in), false) }()
	decoder := json.NewDecoder(out)
	var start map[string]string
	if err = decoder.Decode(&start); err != nil {
		t.Fatal(err)
	}
	path := start["socket"]
	for name, perm := range map[string]os.FileMode{filepath.Dir(path): 0700, path: 0600} {
		info, err := os.Stat(name)
		if err != nil || info.Mode().Perm() != perm {
			t.Fatalf("bad permissions on %s", name)
		}
	}
	conn, err := net.Dial("unix", path)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	conn.SetDeadline(time.Now().Add(4 * time.Second))
	take := func(n int) []byte {
		b := make([]byte, n)
		if _, err := io.ReadFull(conn, b); err != nil {
			t.Fatal(err)
		}
		return b
	}
	send := func(b ...byte) {
		if _, err := conn.Write(b); err != nil {
			t.Fatal(err)
		}
	}
	if string(take(12)) != rfb.Version38 {
		t.Fatal("unexpected handshake")
	}
	send([]byte(rfb.Version38)...)
	if !bytes.Equal(take(2), []byte{1, 1}) {
		t.Fatal("local-only handshake")
	}
	send(1)
	if binary.BigEndian.Uint32(take(4)) != 0 {
		t.Fatal("viewer rejected")
	}
	send(1)
	init := take(24)
	w, h := int(binary.BigEndian.Uint16(init)), int(binary.BigEndian.Uint16(init[2:]))
	if w != 64 || h < w || string(take(int(binary.BigEndian.Uint32(init[20:])))) != "iOS OTA" {
		t.Fatal("bad desktop")
	}
	update := []byte{3, 0, 0, 0, 0, 0, 0, byte(w), 0, byte(h)}
	send(update...)
	if binary.BigEndian.Uint32(take(16)[12:]) != 0 {
		t.Fatal("expected raw")
	}
	take(w * h * 4)
	send(2, 0, 0, 1, 0, 0, 0, 7)
	send(update...)
	if binary.BigEndian.Uint32(take(16)[12:]) != 7 || take(1)[0] != 0x90 {
		t.Fatal("expected tight jpeg")
	}
	b := take(1)[0]
	size := int(b & 127)
	if b > 127 {
		b = take(1)[0]
		size |= int(b&127) << 7
		if b > 127 {
			size |= int(take(1)[0]) << 14
		}
	}
	if _, err := jpeg.Decode(bytes.NewReader(take(size))); err != nil {
		t.Fatal(err)
	}
	send(6, 0, 0, 0, 0, 0, 0, 1, 'x')
	send(4, 1, 0, 0, 0, 0, 0, 65)
	send(5, 1, 0, 12, 0, 20)
	send(5, 0, 0, 12, 0, 20)
	select {
	case a := <-c.actions:
		if a.Action != "tap" {
			t.Fatalf("unexpected action %s", a.Action)
		}
		now := time.Now()
		c.receipts <- linkcore.Response{Generation: 1, Swipe: &linkcore.SwipeReceipt{ReleasedAt: &now}}
	case <-ctx.Done():
		t.Fatal("no tap")
	}
	var received struct{ Result actionResult }
	if err = decoder.Decode(&received); err != nil || received.Result.Outcome != "sent" {
		t.Fatal("missing dispatch receipt")
	}
	conn.Close()
	select {
	case err = <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-ctx.Done():
		t.Fatal("listener failed to close")
	}
	if _, err = os.Stat(filepath.Dir(path)); !os.IsNotExist(err) {
		t.Fatal("socket directory retained")
	}
}
