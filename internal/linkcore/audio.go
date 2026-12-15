package linkcore

import (
	"context"
	"net"
	"time"

	"github.com/pion/rtp"
)

const maxAudioBytes = 8192

type audioReceiver struct {
	mediaTrack
	socket  net.PacketConn
	started bool
	highest uint32
	lost    uint64
}

// An AAC-ELD access unit fits in one RTP payload. The slice is borrowed
// only until the next datagram. Do not build a replay queue for late sound.
func (r *audioReceiver) accessUnit(raw []byte, peer net.Addr) []byte {
	src, ok := peer.(*net.UDPAddr)
	if !ok || !src.IP.Equal(r.addr.IP) || src.Port != r.addr.Port {
		return nil
	}
	var p rtp.Packet
	if p.Unmarshal(raw) != nil || p.Version != 2 || p.SSRC != r.remote || p.PayloadType != r.payload || len(p.Payload) > maxAudioBytes {
		return nil
	}
	if !r.started {
		r.highest = uint32(p.SequenceNumber)
		r.started = true
	} else {
		delta := int16(p.SequenceNumber - uint16(r.highest))
		if delta <= 0 {
			return nil
		}
		r.lost += uint64(delta - 1)
		r.highest += uint32(delta)
	}
	return p.Payload
}

func (r *audioReceiver) receive(ctx context.Context, emit func(Response) error) error {
	return receiveMedia(ctx, r.socket, func(raw []byte, peer net.Addr, _ time.Time) error {
		payload := r.accessUnit(raw, peer)
		if len(payload) == 0 {
			return nil
		}
		return emit(Response{OK: true, Event: "audio_access_unit", AudioBytes: len(payload), MediaData: payload})
	}, func() error {
		data, err := r.reportPacket("audio", r.highest, r.lost)
		if err != nil {
			return err
		}
		if n, err := r.socket.WriteTo(data, r.addr); err != nil || n != len(data) {
			return coded("audio_feedback_failed", "cannot report paired audio reception", err)
		}
		return nil
	})
}
