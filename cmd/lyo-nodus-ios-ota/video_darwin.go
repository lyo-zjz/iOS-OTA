package main

/*
#cgo LDFLAGS: -framework AppKit -framework AVFoundation -framework CoreVideo -framework CoreMedia -framework VideoToolbox -framework ImageIO -framework CoreImage -framework Accelerate -framework CoreGraphics -framework CoreFoundation -framework QuartzCore
#include "video.h"
*/
import "C"

import (
	"errors"
	"fmt"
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
	receiver      linkcore.VideoStats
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

func (v *videoDisplay) picture(data []byte, requested time.Time) error {
	w, h, err := linkcore.ScreenshotSize(data)
	if err != nil || h <= w {
		return errors.New("portrait_screenshot_required")
	}
	// Decode outside the lock. Readers retain the previous surface while
	// they work. Date a still from request time so a slow read cannot
	// refresh an expired image or cross a gesture release boundary.
	picture := C.video_picture_create((*C.uint8_t)(unsafe.Pointer(&data[0])), C.size_t(len(data)), C.int(w), C.int(h))
	if picture == nil {
		return errors.New("capture_invalid_image")
	}
	v.mu.Lock()
	prior := v.decoder
	v.decoder, v.width, v.height = picture, w, h
	v.last = linkcore.VideoFrame{Codec: "png", Sequence: v.last.Sequence + 1, ReceivedAt: requested}
	v.mu.Unlock()
	if prior != nil {
		C.video_decoder_destroy(prior)
	}
	return nil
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
	return v.decoder != nil && v.width > 0 && v.width < v.height && (fresh(v.last.ReceivedAt, time.Now()) || fresh(v.confirmed, time.Now()))
}

func (v *videoDisplay) recordReceiver(report linkcore.VideoStats) {
	v.mu.Lock()
	defer v.mu.Unlock()
	if report.ElapsedMS > v.receiver.ElapsedMS && report.Frames == v.last.Sequence {
		v.receiver = report
	}
}

func (v *videoDisplay) decoderStats() (string, uint64, *bool, linkcore.VideoStats) {
	v.mu.Lock()
	defer v.mu.Unlock()
	var hardware *bool
	if state := C.video_hardware_decoder(v.decoder); state >= 0 {
		hardware = new(state == 1)
	}
	return v.last.Codec, v.last.Sequence, hardware, v.receiver
}

func (v *videoDisplay) snapshot(path string) (linkcore.VideoFrame, int, error) {
	v.mu.Lock()
	frame, width, height := v.last, v.width, v.height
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
	err := linkcore.SaveEncodedFrame(path, unsafe.Slice((*byte)(unsafe.Pointer(ptr)), int(size)), width, height)
	return frame, int(size), err
}

func (s *imageSample) jpeg() ([]byte, error) {
	return s.scaledJPEG(1600)
}

func (s *imageSample) scaledJPEG(maxDimension int) ([]byte, error) {
	var size C.size_t
	var ptr *C.uint8_t
	data := C.video_jpeg(s.pixels, C.int(maxDimension), &ptr, &size)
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

//export videoContact
func videoContact(id C.uintptr_t, x, y C.double, phase C.int) {
	v := cgo.Handle(id).Value().(*videoClient)
	if phase < 1 || phase > 3 {
		v.stop()
		return
	}
	action := [...]string{"touch.down", "touch.move", "touch.up"}[phase-1]
	v.dispatch(linkcore.VideoAction{Action: action, Point: []float64{float64(x), float64(y)}})
}
