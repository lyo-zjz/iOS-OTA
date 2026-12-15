package linkcore

import (
	"bytes"
	"encoding/binary"
	"errors"
	"net"
	"time"

	"github.com/bluenviron/gortsplib/v5/pkg/format/rtph264"
	"github.com/bluenviron/gortsplib/v5/pkg/format/rtph265"
	"github.com/pion/rtcp"
	"github.com/pion/rtp"
)

const maxVideoBytes = 16 << 20

type VideoFrame struct {
	Sequence   uint64    `json:"sequence"`
	ReceivedAt time.Time `json:"received_at"`
	Timestamp  uint32    `json:"rtp_timestamp"`
	Codec      string    `json:"codec"`
	Bytes      int       `json:"bytes"`
	Key        bool      `json:"key,omitempty"`
}

type VideoStats struct {
	SenderReports uint64    `json:"sender_reports,omitempty"`
	SenderPackets uint32    `json:"sender_packets,omitempty"`
	ConfirmedAt   time.Time `json:"confirmed_at,omitzero"`
	ElapsedMS     int64     `json:"elapsed_ms"`
	MediaBytes    uint64    `json:"media_bytes"`
	FeedbackBytes uint64    `json:"feedback_bytes"`
	Packets       uint64    `json:"packets"`
	Frames        uint64    `json:"frames"`
	Lost          uint64    `json:"lost_packets"`
	Skipped       uint64    `json:"skipped_frames"`
}

type mediaTrack struct {
	addr          *net.UDPAddr
	local, remote uint32
	payload       uint8
}

func negotiatedTrack(ip net.IP, cfg map[string]any, audio bool) (mediaTrack, error) {
	port, _ := sampleInteger(cfg["SourcePort"])
	remote, _ := sampleInteger(cfg["LocalSSRC"])
	local, _ := sampleInteger(cfg["RemoteSSRC"])
	pt, _ := sampleInteger(cfg["RxPayloadType"])
	if audio {
		mode, _ := sampleInteger(cfg["AudioStreamMode"])
		if pt != 101 || mode != 8 {
			return mediaTrack{}, coded("audio_codec_unavailable", "DisplayService did not select system output in AAC-ELD", nil)
		}
	} else if pt != 100 && pt != 123 {
		return mediaTrack{}, coded("video_codec_unavailable", "DisplayService did not select an offered payload type", nil)
	}
	if ip.To16() == nil || ip.To4() != nil || port == 0 || port > 65535 || local == 0 || local > 0xffffffff || remote == 0 || remote > 0xffffffff {
		return mediaTrack{}, coded("video_negotiation_failed", "incomplete media transport parameters", nil)
	}
	return mediaTrack{&net.UDPAddr{IP: ip, Port: int(port)}, uint32(local), uint32(remote), uint8(pt)}, nil
}

// DisplayService uses dynamic RTP types. Read the actual VPS or SPS,
// including in an HEVC aggregation packet or an AVC STAP-A.
func parameterCodec(payload []byte) string {
	if len(payload) < 2 || payload[0]&0x80 != 0 {
		return ""
	}
	offset := 0
	switch {
	case payload[0]>>1 == 48:
		offset = 2
	case payload[0]&31 == 24:
		offset = 1
	}
	if offset == 0 {
		return parameterNAL(payload)
	}
	for p := payload[offset:]; len(p) >= 2; {
		n := int(binary.BigEndian.Uint16(p))
		if n == 0 || n > len(p)-2 {
			return ""
		}
		if codec := parameterNAL(p[2 : 2+n]); codec != "" {
			return codec
		}
		p = p[2+n:]
	}
	return ""
}

func parameterNAL(b []byte) string {
	if len(b) >= 3 && b[0] == 0x40 && b[1] == 1 {
		return "hevc"
	}
	if len(b) >= 4 && b[0]&0x9f == 7 {
		return "h264"
	}
	return ""
}

type depacketizer interface {
	Decode(*rtp.Packet) ([][]byte, error)
}

type videoReceiver struct {
	mediaTrack
	codec                     string
	stats                     VideoStats
	decoder                   depacketizer
	started, lastPLI          time.Time
	lastMotion                time.Time
	senderClock               uint64
	lastComplete              uint64
	highest                   uint32
	timestamp                 uint32
	partial, discard, needKey bool
	write                     func([]byte, net.Addr) (int, error)
}

func (r *videoReceiver) reset() {
	if r.codec == "" {
		return
	}
	if r.codec == "hevc" {
		d := &rtph265.Decoder{}
		_ = d.Init()
		r.decoder = d
	} else {
		d := &rtph264.Decoder{PacketizationMode: 1}
		_ = d.Init()
		r.decoder = d
	}
	r.needKey = true
}

func (r *videoReceiver) feedback(b []byte) error {
	n, err := r.write(b, r.addr)
	r.stats.FeedbackBytes += uint64(n)
	if err != nil || n != len(b) {
		return coded("video_feedback_failed", "could not send video feedback on the tunnel", err)
	}
	return nil
}

func (track mediaTrack) reportPacket(name string, highest uint32, lost uint64) ([]byte, error) {
	return rtcp.Marshal([]rtcp.Packet{
		&rtcp.ReceiverReport{SSRC: track.local, Reports: []rtcp.ReceptionReport{{
			SSRC: track.remote, LastSequenceNumber: highest, TotalLost: uint32(min(lost, 0x7fffff)),
		}}}, rtcp.NewCNAMESourceDescription(track.local, name),
	})
}

func (r *videoReceiver) report() error {
	b, err := r.reportPacket("video", r.highest, r.stats.Lost)
	if err != nil {
		return err
	}
	return r.feedback(b)
}

func (r *videoReceiver) requestKey(now time.Time) error {
	if now.Sub(r.lastPLI) < 500*time.Millisecond {
		return nil
	}
	r.lastPLI = now
	b, err := (&rtcp.PictureLossIndication{SenderSSRC: r.local, MediaSSRC: r.remote}).Marshal()
	if err != nil {
		return err
	}
	return r.feedback(b)
}

// Sender reports keep arriving when an unchanged screen has stopped
// encoding. Require an advancing source clock and exactly the packet count
// of our most recent complete picture. An ACK from this Mac is not proof.
func (r *videoReceiver) confirm(raw []byte, sender net.Addr, now time.Time) bool {
	addr, ok := sender.(*net.UDPAddr)
	if !ok || addr.Port != r.addr.Port || !addr.IP.Equal(r.addr.IP) || len(raw) < 28 || raw[1] != 200 {
		return false
	}
	packets, err := rtcp.Unmarshal(raw)
	if err != nil || len(packets) == 0 {
		return false
	}
	report, ok := packets[0].(*rtcp.SenderReport)
	if !ok || report.SSRC != r.remote || report.NTPTime <= r.senderClock {
		return false
	}
	r.senderClock = report.NTPTime
	r.stats.SenderReports++
	r.stats.SenderPackets = report.PacketCount
	count := r.stats.Packets + r.stats.Lost
	if r.stats.Frames == 0 || r.lastComplete != count || r.partial || r.discard || r.needKey || uint64(report.PacketCount) != count {
		return false
	}
	r.stats.ConfirmedAt = now.UTC()
	return true
}

// DisplayService paces frames with an RTCP APP receipt for each marker.
// Acknowledge before decoding or writing to the local client.
func (r *videoReceiver) acknowledge(ts uint32) error {
	b := [16]byte{0x80, 204, 0, 3, 0, 0, 0, 0, 0, 0, 0, 5}
	binary.BigEndian.PutUint32(b[4:], r.local)
	binary.BigEndian.PutUint32(b[12:], ts)
	return r.feedback(b[:])
}

// The encoder may stop refining text when a large transition finishes.
// One clean reference replaces the low-fidelity prediction chain. Small
// idle updates and the new reference itself must not rearm the request.
func (r *videoReceiver) observePicture(now time.Time, size int, key bool) error {
	const motionBytes = 8 << 10
	const settle = 140 * time.Millisecond
	switch {
	case key:
		r.lastMotion = time.Time{}
	case size >= motionBytes:
		r.lastMotion = now
	case !r.lastMotion.IsZero() && now.Sub(r.lastMotion) >= settle && now.Sub(r.lastPLI) >= 500*time.Millisecond:
		r.lastMotion = time.Time{}
		return r.requestKey(now)
	}
	return nil
}

// feed accepts media only from the RSD peer. The RTP decoders can retain
// fragments until the marker so they must own their payload across reads.
func (r *videoReceiver) feed(raw []byte, peer net.Addr, now time.Time) (*VideoFrame, []byte, error) {
	src, ok := peer.(*net.UDPAddr)
	if !ok || !src.IP.Equal(r.addr.IP) {
		return nil, nil, nil
	}
	r.stats.MediaBytes += uint64(len(raw))
	var p rtp.Packet
	if p.Unmarshal(raw) != nil || p.Version != 2 || p.SSRC != r.remote || p.PayloadType != r.payload || len(p.Payload) == 0 {
		return nil, nil, nil
	}
	if r.stats.Packets == 0 {
		r.highest = uint32(p.SequenceNumber)
	} else {
		delta := int16(p.SequenceNumber - uint16(r.highest))
		if delta <= 0 {
			return nil, nil, nil
		}
		r.highest += uint32(delta)
		if delta > 1 || r.partial && r.timestamp != p.Timestamp {
			r.stats.Lost += uint64(delta - 1)
			// Missing data in this picture must never be joined to the next one.
			r.discard = delta > 1 && (!r.partial || r.timestamp == p.Timestamp)
			if !r.discard {
				r.stats.Skipped++
			}
			r.reset()
		}
	}
	r.stats.Packets++
	r.partial = !p.Marker
	r.timestamp = p.Timestamp
	if p.Marker {
		if err := r.acknowledge(p.Timestamp); err != nil {
			return nil, nil, err
		}
	}
	var units [][]byte
	var err error
	if r.decoder == nil {
		r.codec = parameterCodec(p.Payload)
		if r.codec == "" {
			if !p.Marker {
				return nil, nil, nil
			}
			r.stats.Skipped++
			return nil, nil, r.requestKey(now)
		}
		r.reset()
	}
	if !r.discard {
		p.Payload = bytes.Clone(p.Payload)
		units, err = r.decoder.Decode(&p)
		if !p.Marker && (errors.Is(err, rtph264.ErrMorePacketsNeeded) || errors.Is(err, rtph265.ErrMorePacketsNeeded)) {
			return nil, nil, nil
		}
		if err != nil {
			r.discard = true
			r.reset()
		}
	}
	if !p.Marker {
		return nil, nil, nil
	}
	if r.discard {
		r.discard = false
		r.stats.Skipped++
		return nil, nil, r.requestKey(now)
	}
	data, key := packAccessUnit(r.codec, units)
	if len(data) == 0 || r.needKey && !key {
		r.stats.Skipped++
		r.needKey = true
		return nil, nil, r.requestKey(now)
	}
	if err := r.observePicture(now, len(data), key); err != nil {
		return nil, nil, err
	}
	r.needKey = false
	r.stats.Frames++
	r.lastComplete = r.stats.Packets + r.stats.Lost
	r.stats.ConfirmedAt = time.Time{}
	frame := &VideoFrame{r.stats.Frames, now.UTC(), p.Timestamp, r.codec, len(data), key}
	return frame, data, nil
}

// VideoToolbox consumes network-order lengths, not Annex B start codes.
func packAccessUnit(codec string, units [][]byte) ([]byte, bool) {
	total, key := 0, false
	for i, nal := range units {
		if codec == "hevc" {
			// DisplayService can append this metadata to the encoded NAL.
			nal = bytes.TrimSuffix(nal, []byte{4, 240, 10, 192, 0, 0, 3, 0, 0, 4, 236, 10, 176, 3})
			if len(nal) < 2 {
				return nil, false
			}
			t := (nal[0] >> 1) & 63
			key = key || t >= 16 && t <= 21
		} else {
			if len(nal) == 0 {
				return nil, false
			}
			key = key || nal[0]&31 == 5
		}
		units[i] = nal
		total += 4 + len(nal)
		if total > maxVideoBytes {
			return nil, false
		}
	}
	out := make([]byte, 0, total)
	for _, nal := range units {
		out = binary.BigEndian.AppendUint32(out, uint32(len(nal)))
		out = append(out, nal...)
	}
	return out, key
}
