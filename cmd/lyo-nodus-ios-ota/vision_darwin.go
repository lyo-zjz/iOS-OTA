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
	if !s.luma(s.screen.grid[:], cols, rows) {
		s.release()
		return nil, errStale
	}
	return s, nil
}

func (s *imageSample) release() { C.video_image_release(s.pixels) }

func (s *imageSample) recognize() error { return s.screen.recognize(s.pixels, nil) }

func (o *observation) recognize(pixels unsafe.Pointer, png []byte) error {
	return o.scan(pixels, png, 0)
}

func (s *imageSample) luma(buf []byte, width, height int) bool {
	return s.lumaBand(buf, width, height, fullScreen)
}

func (s *imageSample) lumaBand(buf []byte, width, height int, band textBand) bool {
	return width > 0 && height > 0 && width <= len(buf)/height && C.control_grid(s.pixels, (*C.uint8_t)(unsafe.Pointer(unsafe.SliceData(buf))), C.int(width), C.int(height), C.double(band.top), C.double(band.bottom)) != 0
}

func (o *observation) scan(pixels unsafe.Pointer, input []byte, lumaWidth int) error {
	source := (*C.uint8_t)(unsafe.Pointer(unsafe.SliceData(input)))
	var data *C.uint8_t
	var length C.size_t
	owner := C.control_text(pixels, source, C.size_t(len(input)), C.int(lumaWidth), &data, &length)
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
	if live {
		// Upstream PP-OCRv6 repertoire, expressed as BCP 47 tags.
		return []string{
			"zh-Hans", "zh-Hant", "en-US", "ja-JP", "af", "az-Latn", "bs-Latn", "ca", "cs", "cy",
			"da", "de", "es", "et", "eu", "fi", "fr", "ga", "gl", "hr",
			"hu", "id", "is", "it", "ku-Latn", "la", "lb", "lt", "lv", "mi",
			"ms", "mt", "nl", "no", "oc", "pl", "pt", "qu", "rm", "ro",
			"sr-Latn", "sk", "sl", "sq", "sv", "sw", "tl", "tr", "uz-Latn", "vi",
		}
	}
	names := C.control_languages()
	defer C.free(unsafe.Pointer(names))
	if names == nil || *names == 0 {
		return nil
	}
	return strings.Split(C.GoString(names), ",")
}

func liveModelStage() recognitionStage {
	return recognitionStage(C.GoString(C.control_model_stage()))
}

func liveNeuralEngine() bool { return C.control_live_neural_engine() != 0 }

func controlTestImage() imageSample {
	return imageSample{pixels: C.control_test_image(), screen: observation{Width: C.ControlTestWidth, Height: C.ControlTestHeight}}
}

func (v *visionWorker) check() error {
	image := controlTestImage()
	if image.pixels == nil {
		return recognitionStage("sample_creation")
	}
	defer image.release()
	for _, band := range []textBand{fullScreen, {.75, 1}} {
		mode := "full"
		if band != fullScreen {
			mode = "preview"
		}
		// Cold Core ML compilation is outside the live display lease.
		if err := v.exchange(&image, band, band != fullScreen, 45*time.Second); err != nil {
			return recognitionStage(mode + "_" + err.Error())
		}
		var text strings.Builder
		for _, el := range image.screen.Items {
			if !band.contains(el) {
				return recognitionStage(mode + "_bounds")
			}
			text.WriteString(strings.Join(strings.Fields(el.Text), ""))
		}
		if text.Len() == 0 {
			return recognitionStage(mode + "_no_text")
		}
		if !strings.Contains(strings.ToLower(text.String()), "screencontrol") {
			return recognitionStage(mode + "_english")
		}
		if !strings.Contains(text.String(), "实时识别") {
			return recognitionStage(mode + "_chinese")
		}
	}
	return nil
}
