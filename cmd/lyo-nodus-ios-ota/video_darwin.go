package main

/*
#cgo LDFLAGS: -framework AppKit -framework AVFoundation -framework CoreVideo -framework CoreMedia -framework VideoToolbox -framework ImageIO -framework CoreImage -framework Accelerate -framework CoreGraphics -framework CoreFoundation -framework QuartzCore
#include "video.h"
*/
import "C"

import (
	"errors"
	"fmt"
	"math"
	"os"
	"runtime"
	"runtime/cgo"
	"sync"
	"time"
	"unsafe"

	"github.com/zjz-connect/ios-ota/internal/linkcore"
)

func init() {
	if len(os.Args) > 1 && os.Args[1] == "video" {
		// NSApplication's event loop must own the original process thread.
		runtime.LockOSThread()
	}
}

type videoDisplay struct {
	mu            sync.Mutex
	decoder       *C.VideoDecoder
	preview       unsafe.Pointer
	last          linkcore.VideoFrame
	confirmed     time.Time
	width, height int
}

func (v *videoDisplay) close() {
	v.mu.Lock()
	defer v.mu.Unlock()
	if v.decoder != nil {
		C.video_decoder_destroy(v.decoder)
		v.decoder = nil
	}
}

func (v *videoDisplay) decode(frame linkcore.VideoFrame, data []byte) (int, int, error) {
	v.mu.Lock()
	defer v.mu.Unlock()
	if len(data) == 0 {
		return 0, 0, errors.New("empty video frame")
	}
	if v.decoder == nil {
		v.decoder = C.video_decoder_create()
	}
	if v.decoder == nil {
		return 0, 0, errors.New("could not allocate a video decoder")
	}
	var w, h, hevc C.int
	if frame.Codec == "hevc" {
		hevc = 1
	}
	status := C.video_decode(v.decoder, (*C.uint8_t)(unsafe.Pointer(&data[0])), C.size_t(len(data)), hevc, &w, &h)
	if status != 0 {
		return 0, 0, fmt.Errorf("VideoToolbox decode failed (%d)", int(status))
	}
	v.last, v.width, v.height = frame, int(w), int(h)
	v.confirmed = time.Time{}
	if v.preview != nil {
		image := C.video_image_copy(v.decoder)
		C.video_preview_present(v.preview, image)
		C.video_image_release(image)
	}
	return v.width, v.height, nil
}

func (v *videoDisplay) confirm(stats *linkcore.VideoStats) error {
	v.mu.Lock()
	defer v.mu.Unlock()
	if stats == nil || stats.Frames == 0 || v.last.Sequence != stats.Frames || !stats.ConfirmedAt.After(v.last.ReceivedAt) || !stats.ConfirmedAt.After(v.confirmed) || stats.SenderReports == 0 || stats.Packets+stats.Lost != uint64(stats.SenderPackets) {
		return errors.New("invalid_display_confirmation")
	}
	v.confirmed = stats.ConfirmedAt
	return nil
}

func (v *videoDisplay) portrait() bool {
	v.mu.Lock()
	defer v.mu.Unlock()
	return v.decoder != nil && v.width > 0 && v.width < v.height
}

func (v *videoDisplay) snapshot(path string) (linkcore.VideoFrame, int, error) {
	v.mu.Lock()
	frame := v.last
	if v.decoder == nil || frame.Sequence == 0 {
		v.mu.Unlock()
		return frame, 0, errors.New("no decoded frame")
	}
	image := C.video_image_copy(v.decoder)
	v.mu.Unlock()
	defer C.video_image_release(image)
	var size C.size_t
	var ptr *C.uint8_t
	png := C.video_png(image, &ptr, &size)
	if png == nil {
		return frame, 0, errors.New("could not encode the selected video frame")
	}
	defer C.video_data_release(png)
	_, _, err := linkcore.SaveScreenshot(path, unsafe.Slice((*byte)(unsafe.Pointer(ptr)), int(size)))
	return frame, int(size), err
}

func (s *imageSample) jpeg() ([]byte, error) {
	var size C.size_t
	var ptr *C.uint8_t
	data := C.video_jpeg(s.pixels, &ptr, &size)
	if data == nil {
		return nil, errors.New("image_encoding_failed")
	}
	defer C.video_data_release(data)
	if size == 0 || size > 16<<20 {
		return nil, errors.New("image_size_invalid")
	}
	return C.GoBytes(unsafe.Pointer(ptr), C.int(size)), nil
}

func (v *videoClient) show(run func() error) error {
	id := cgo.NewHandle(v)
	defer id.Delete()
	window := C.video_preview_create(C.uintptr_t(id))
	if window == nil {
		return errors.New("Video requires an active Mac desktop")
	}
	v.display.preview = window
	defer C.video_preview_destroy(window)
	result := make(chan error, 1)
	go func() {
		result <- run()
		C.video_preview_finish(window)
	}()
	C.video_preview_run(window)
	v.stop()
	return <-result
}

func previewAction(x, y, u, w float64, ms int) linkcore.VideoAction {
	if ms < 0 {
		return linkcore.VideoAction{Action: "stop"}
	}
	if math.Hypot(x-u, y-w) < 0.008 {
		return linkcore.VideoAction{Action: "tap", Point: []float64{x, y}}
	}
	return linkcore.VideoAction{Action: "swipe", From: []float64{x, y}, To: []float64{u, w}, DurationMS: max(ms, 50)}
}

//export videoGesture
func videoGesture(id C.uintptr_t, x, y, u, w C.double, ms C.int) {
	v := cgo.Handle(id).Value().(*videoClient)
	v.dispatch(previewAction(float64(x), float64(y), float64(u), float64(w), int(ms)))
}
