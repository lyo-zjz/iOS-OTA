package main

/*
#cgo LDFLAGS: -framework AudioToolbox
#include "audio.h"
*/
import "C"

import (
	"bytes"
	"context"
	"errors"
	"unsafe"
)

type audioStats struct {
	Packets uint64 `json:"packets"`
	Signal  uint64 `json:"signal"`
	Decoded uint64 `json:"decoded"`
	Played  uint64 `json:"played"`
}

type systemAudio struct {
	packets chan []byte
	done    chan struct{}
	stats   audioStats
	err     error
}

// The socket reader never waits for speaker setup or the audio device.
func openAudio(ctx context.Context, cancel context.CancelFunc) *systemAudio {
	a := &systemAudio{packets: make(chan []byte, 8), done: make(chan struct{})}
	go func() {
		defer close(a.done)
		player := C.audio_output_create()
		if player == nil {
			a.err = errors.New("audio_output_unavailable")
			cancel()
			return
		}
		defer func() { a.stats.Played = uint64(C.audio_output_close(player)) }()
		for {
			select {
			case <-ctx.Done():
				return
			case packet := <-a.packets:
				switch C.audio_output_play(player, (*C.uint8_t)(unsafe.Pointer(&packet[0])), C.uint32_t(len(packet))) {
				case 2:
					a.stats.Signal++
					fallthrough
				case 1:
					a.stats.Decoded++
				case -1:
					a.err = errors.New("audio_output_failed")
				case -2:
					a.err = errors.New("audio_decode_failed")
				}
				if a.err != nil {
					cancel()
					return
				}
			}
		}
	}()
	return a
}

func (a *systemAudio) push(data []byte) {
	a.stats.Packets++
	packet := bytes.Clone(data)
	select {
	case a.packets <- packet:
	default:
		select {
		case <-a.packets:
		default:
		}
		a.packets <- packet
	}
}
