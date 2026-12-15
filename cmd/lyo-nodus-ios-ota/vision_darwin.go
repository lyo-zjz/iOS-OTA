package main

/*
#cgo LDFLAGS: -framework Vision -framework CoreText
#include <stdlib.h>
#include "video.h"
*/
import "C"

import (
	"encoding/json"
	"strings"
	"time"
	"unsafe"
)

type imageSample struct {
	pixels unsafe.Pointer
	screen observation
}

// The retained image stays valid until release, even while other frames decode.
func (v *videoDisplay) sample(generation uint64) (*imageSample, error) {
	v.mu.Lock()
	if v.decoder == nil || v.last.Sequence == 0 || v.width <= 0 || v.width >= v.height || (!fresh(v.last.ReceivedAt, time.Now()) && !fresh(v.confirmed, time.Now())) {
		v.mu.Unlock()
		return nil, errStale
	}
	s := &imageSample{pixels: C.video_image_copy(v.decoder), screen: observation{
		Frame: v.last.Sequence, Confirmed: v.confirmed, Generation: generation, Received: v.last.ReceivedAt,
		Width: v.width, Height: v.height, Source: "vision",
	}}
	v.mu.Unlock()
	if s.pixels == nil {
		return nil, errStale
	}
	if C.control_grid(s.pixels, (*C.uint8_t)(unsafe.Pointer(&s.screen.grid[0])), cols, rows) == 0 {
		s.release()
		return nil, errStale
	}
	return s, nil
}

func (s *imageSample) release() { C.video_image_release(s.pixels) }

func (s *imageSample) recognize() error { return s.screen.recognize(s.pixels, nil) }

func (o *observation) recognize(pixels unsafe.Pointer, png []byte) error {
	var source *C.uint8_t
	if len(png) != 0 {
		source = (*C.uint8_t)(unsafe.Pointer(&png[0]))
	}
	var data *C.uint8_t
	var length C.size_t
	owner := C.control_text(pixels, source, C.size_t(len(png)), &data, &length)
	if owner == nil {
		return errVision
	}
	defer C.video_data_release(owner)
	if json.Unmarshal(unsafe.Slice((*byte)(unsafe.Pointer(data)), int(length)), &o.Items) != nil {
		return errVision
	}
	return nil
}

func recognitionLanguages() []string {
	names := C.control_languages()
	defer C.free(unsafe.Pointer(names))
	return strings.Split(C.GoString(names), ",")
}

func checkVision() error {
	image := imageSample{pixels: C.control_test_image()}
	if image.pixels == nil {
		return errVision
	}
	defer image.release()
	if err := image.recognize(); err != nil {
		return err
	}
	var text strings.Builder
	for _, el := range image.screen.Items {
		text.WriteString(strings.Join(strings.Fields(el.Text), ""))
	}
	if !strings.Contains(strings.ToLower(text.String()), "screencontrol") ||
		!strings.Contains(text.String(), "实时识别") {
		return errVision
	}
	return nil
}
