package main

import (
	"bytes"
	"encoding/base64"
	"image/png"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/zjz-connect/ios-ota/internal/linkcore"
)

func TestVideoCommandScope(t *testing.T) {
	for _, args := range [][]string{
		{"--duration", "0s"}, {"--duration", "31m"}, {"--duration", "1.1s"},
		{"--preview", "--control"}, {"--preview", "--check"}, {"--duration", "10s", "--check"}, {"extra"},
	} {
		if _, _, _, err := videoOptions(append([]string{"--profile", "private"}, args...)); err == nil {
			t.Fatalf("accepted %v", args)
		}
	}
	_, r, p, err := videoOptions([]string{"--profile", "private", "--control"})
	if err != nil || r.Check || !r.Interactive || r.Seconds != 30 || p {
		t.Fatal(r, err)
	}
	for _, line := range []string{
		`{"action":"tap","point":[0,0.75]}`,
		`{"action":"swipe","from":[0,0],"to":[1,1],"duration_ms":430}`,
		`{"action":"frame","output":"/tmp/example.png"}`,
		`{"action":"stop"}`,
	} {
		if _, err := parseVideoCommand([]byte(line)); err != nil {
			t.Fatal(err)
		}
	}
	for _, bad := range []string{
		`{"action":"tap","point":[0.5,null]}`, `{"action":"tap","point":[0,1,0]}`,
		`{"action":"stop","output":"other"}`, `{"action":"frame","point":[0,1]}`,
		`{"action":"tap","point":[0,1],"device":5}`, `{"action":"tap","point":[0,1]}{}`,
		`{"action":"swipe","from":[1,0],"to":[0,8],"duration_ms":1}`,
	} {
		if _, err := parseVideoCommand([]byte(bad)); err == nil {
			t.Fatalf("accepted %q", bad)
		}
	}
	if _, err := parseVideoCommand([]byte(`{"action":"touch.down","point":[0.5,0.9]}`)); err != nil {
		t.Fatal(err)
	}
}

// Original 64x128 red-over-blue test bars encoded by VideoToolbox.
var redBlueFrames = map[string]string{
	"h264": "AAAACydkAAusVlDBHgQdAAAABCjuPLAAAABeJbggH94I48b+/t+SxgUUOj6fJtTgAAU7c3Vvm00tdLar5SCppsO19BGE2E3IwIPvTAMvI0ABrNpoPdDiexxejASP9ZqYGOZea6rvWg9AMsHeVmIfes1AwnrbLlV/0A==",
	"hevc": "AAAAGEABDAH//wFgAAADALAAAAMAAAMAPBXAkAAAAB5CAQEBYAAAAwCwAAADAAADADygFCAgcGPiBXuRZUQAAAAHRAHALLwUyQAAAEgoAa8xC7RO6msTf/0w6/v++HovLJlwTdu0Labv36AUd2pHaJEJFX+CMb5s2Abjt3/vgQvf7r/VIGt/wY/cpaCAAtdB5zsE6YA=",
}

func TestDecoderRejectsMissingOrDroppedPictures(t *testing.T) {
	binary := filepath.Join(t.TempDir(), "callback")
	compile := exec.CommandContext(t.Context(), "xcrun", "clang",
		"-framework", "Foundation", "-framework", "CoreMedia", "-framework", "CoreVideo",
		"-framework", "VideoToolbox", "-framework", "CoreImage", "-framework", "ImageIO",
		"-framework", "CoreGraphics", "testdata/decoder.m", "-o", binary)
	if out, err := compile.CombinedOutput(); err != nil {
		t.Fatalf("compile: %v %s", err, out)
	}
	if out, err := exec.CommandContext(t.Context(), binary).CombinedOutput(); err != nil {
		t.Fatalf("callback: %v %s", err, out)
	}
}

func TestVideoDecodeAndLocalFrame(t *testing.T) {
	for codec, encoded := range redBlueFrames {
		t.Run(codec, func(t *testing.T) {
			var display videoDisplay
			defer display.close()
			b, err := base64.StdEncoding.DecodeString(encoded)
			if err != nil {
				t.Fatal(err)
			}
			frame := linkcore.VideoFrame{Codec: codec, Sequence: 1, ReceivedAt: time.Now(), Bytes: len(b), Key: true}
			if _, _, err := display.decode(frame, b[:len(b)-1]); err == nil {
				t.Fatal("short frame")
			}
			for i := 1; i <= 3; i++ {
				frame.Sequence = uint64(i)
				w, h, err := display.decode(frame, b)
				if err != nil || w != 64 || h != 128 || !display.portrait() {
					t.Fatalf("decode %d x %d %v", w, h, err)
				}
			}
			file := filepath.Join(t.TempDir(), "preview.png")
			got, n, err := display.snapshot(file)
			if err != nil || got != frame || n <= 0 {
				t.Fatal(got, n, err)
			}
			info, err := os.Stat(file)
			if err != nil || info.Mode().Perm() != 0600 {
				t.Fatal(info, err)
			}
			if _, _, err = display.snapshot(file); err == nil {
				t.Fatal("replaced file")
			}
			data, err := os.ReadFile(file)
			if err != nil {
				t.Fatal(err)
			}
			img, err := png.Decode(bytes.NewReader(data))
			if err != nil {
				t.Fatal(err)
			}
			r1, _, b1, _ := img.At(32, 32).RGBA()
			r2, _, b2, _ := img.At(32, 96).RGBA()
			if r1 <= b1 || b2 <= r2 {
				t.Fatal("wrong image orientation")
			}
		})
	}
}

func TestPreviewPreservesLiftWhileBusy(t *testing.T) {
	v := videoClient{actions: make(chan linkcore.VideoAction, 1)}
	defer v.display.close()
	data, err := base64.StdEncoding.DecodeString(redBlueFrames["h264"])
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err = v.display.decode(linkcore.VideoFrame{Sequence: 1, Codec: "h264", ReceivedAt: time.Now()}, data); err != nil {
		t.Fatal(err)
	}
	v.dispatch(linkcore.VideoAction{Action: "touch.down", Point: []float64{0.2, 0.7}})
	v.dispatch(linkcore.VideoAction{Action: "touch.move", Point: []float64{0.4, 0.7}})
	v.dispatch(linkcore.VideoAction{Action: "touch.move", Point: []float64{0.6, 0.7}})
	if (<-v.actions).Action != "touch.down" {
		t.Fatal("no initial contact")
	}
	v.dispatched()
	v.dispatch(linkcore.VideoAction{Action: "touch.up", Point: []float64{0.8, 0.7}})
	a := <-v.actions
	if a.Action != "touch.move" || a.Point[0] != 0.6 {
		t.Fatal("retained stale motion")
	}
	v.dispatched()
	if (<-v.actions).Action != "touch.up" {
		t.Fatal("lost release")
	}
	v.dispatched()
	if v.busy || v.held || len(v.actions) > 0 {
		t.Fatal("still pressed")
	}
}
