package main

/*
#cgo LDFLAGS: -framework Vision -framework CoreText -framework CoreML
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
	return v.sampleAfter(generation, 0)
}

// A sender report can keep a static picture current without publishing pixels.
func (v *videoDisplay) sampleAfter(generation, last uint64) (*imageSample, error) {
	v.mu.Lock()
	if v.decoder == nil || v.last.Sequence == 0 || v.width <= 0 || v.width >= v.height || (!fresh(v.last.ReceivedAt, time.Now()) && !fresh(v.confirmed, time.Now())) {
		v.mu.Unlock()
		return nil, errStale
	}
	if v.last.Sequence == last {
		v.mu.Unlock()
		return nil, nil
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
	return o.scan(pixels, png, fullScreen, C.ControlRead)
}

func (o *observation) recognizeLive(pixels unsafe.Pointer, band textBand, moving bool) error {
	if moving {
		return o.scan(pixels, nil, band, C.ControlPreview)
	}
	return o.scan(pixels, nil, band, C.ControlLive)
}

func (o *observation) scan(pixels unsafe.Pointer, png []byte, band textBand, mode C.int) error {
	var source *C.uint8_t
	if len(png) != 0 {
		source = (*C.uint8_t)(unsafe.Pointer(&png[0]))
	}
	var data *C.uint8_t
	var length C.size_t
	owner := C.control_text(pixels, source, C.size_t(len(png)), C.double(band.top), C.double(band.bottom), mode, &data, &length)
	if owner == nil {
		return errVision
	}
	defer C.video_data_release(owner)
	if json.Unmarshal(unsafe.Slice((*byte)(unsafe.Pointer(data)), int(length)), &o.Items) != nil {
		return errVision
	}
	return nil
}

func recognitionLanguages(live bool) []string {
	mode := C.int(C.ControlRead)
	if live {
		mode = C.ControlLive
	}
	names := C.control_languages(mode)
	defer C.free(unsafe.Pointer(names))
	if names == nil || *names == 0 {
		return nil
	}
	return strings.Split(C.GoString(names), ",")
}

func checkVision() error {
	image := imageSample{pixels: C.control_test_image()}
	if image.pixels == nil {
		return errVision
	}
	defer image.release()
	for _, band := range []textBand{fullScreen, {.75, 1}} {
		var o observation
		if err := o.recognizeLive(image.pixels, band, band != fullScreen); err != nil {
			return err
		}
		var text strings.Builder
		for _, el := range o.Items {
			if !band.contains(el) {
				return errVision
			}
			text.WriteString(strings.Join(strings.Fields(el.Text), ""))
		}
		if !strings.Contains(strings.ToLower(text.String()), "screencontrol") ||
			!strings.Contains(text.String(), "实时识别") {
			return errVision
		}
	}
	return nil
}
