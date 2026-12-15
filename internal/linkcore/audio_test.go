package linkcore

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"net"
	"testing"
	"time"

	"github.com/pion/rtcp"
	"github.com/pion/rtp"
)

func TestAudioRequiresExplicitVisualControl(t *testing.T) {
	for _, r := range []VideoRequest{
		{Audio: true, Check: true}, {Audio: true, Seconds: 10}, {Audio: true, Interactive: true, Seconds: 2},
		{Audio: true, Native: true, Seconds: 3, Control: true, Interactive: true},
	} {
		if validateVideo(&r) == nil {
			t.Fatalf("unexpected audio: %+v", r)
		}
	}
	if err := validateVideo(&VideoRequest{Audio: true, Seconds: 1, Control: true, Interactive: true}); err != nil {
		t.Fatal(err)
	}
}

func TestSystemOutputNegotiationAndPackets(t *testing.T) {
	ip := net.ParseIP("fd00::2")
	cfg := map[string]any{"SourcePort": 5003, "RemoteSSRC": uint64(11), "LocalSSRC": uint64(23), "RxPayloadType": 101, "AudioStreamMode": 8}
	track, err := negotiatedTrack(ip, cfg, true)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = negotiatedTrack(ip, cfg, false); err == nil {
		t.Fatal("audio on video channel")
	}
	cfg["AudioStreamMode"] = 2
	if _, err = negotiatedTrack(ip, cfg, true); err == nil {
		t.Fatal("wrong stream mode")
	}
	receiver := audioReceiver{mediaTrack: track}
	packet := func(ssrc uint32, pt uint8, seq uint16) []byte {
		p := rtp.Packet{Header: rtp.Header{Version: 2, SSRC: ssrc, PayloadType: pt, SequenceNumber: seq}, Payload: []byte("abc")}
		b, err := p.Marshal()
		if err != nil {
			t.Fatal(err)
		}
		return b
	}
	initial := packet(23, 101, 65535)
	for _, addr := range []net.Addr{&net.UDPAddr{IP: ip, Port: 5004}, &net.UDPAddr{IP: net.ParseIP("fd00::9"), Port: 5003}} {
		if receiver.accessUnit(initial, addr) != nil {
			t.Fatal("wrong source")
		}
	}
	for _, bad := range [][]byte{packet(11, 101, 1), packet(23, 100, 1), initial[:9], append(bytes.Clone(initial), make([]byte, maxAudioBytes)...)} {
		if receiver.accessUnit(bad, track.addr) != nil {
			t.Fatal("invalid packet")
		}
	}
	if receiver.started || string(receiver.accessUnit(initial, track.addr)) != "abc" || receiver.accessUnit(initial, track.addr) != nil ||
		len(receiver.accessUnit(packet(23, 101, 1), track.addr)) != 3 || receiver.highest != 65537 || receiver.lost != 1 {
		t.Fatal("wrong sequence, loss or wrap handling")
	}
}

func TestSilentAudioStillReports(t *testing.T) {
	a, err := net.ListenPacket("udp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()
	b, err := net.ListenPacket("udp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close()
	r := audioReceiver{socket: a, mediaTrack: mediaTrack{addr: b.LocalAddr().(*net.UDPAddr), local: 17, remote: 20}}
	ctx, stop := context.WithTimeout(t.Context(), 3500*time.Millisecond)
	defer stop()
	done := make(chan error, 1)
	go func() { done <- r.receive(ctx, nil) }()
	b.SetReadDeadline(time.Now().Add(3 * time.Second))
	data := make([]byte, 1024)
	n, _, err := b.ReadFrom(data)
	if err != nil {
		t.Fatal(err)
	}
	messages, err := rtcp.Unmarshal(data[:n])
	if err != nil || len(messages) != 2 {
		t.Fatal("missing compound RTCP")
	}
	report, ok := messages[0].(*rtcp.ReceiverReport)
	if !ok || report.SSRC != 17 || len(report.Reports) != 1 || report.Reports[0].SSRC != 20 {
		t.Fatal("misdirected report")
	}
	stop()
	if err := <-done; err != context.Canceled {
		t.Fatalf("shutdown %v", err)
	}
}

func TestFramedAudio(t *testing.T) {
	for _, valid := range []bool{true, false} {
		var b bytes.Buffer
		enc := json.NewEncoder(&b)
		enc.Encode(Response{OK: true, Generation: 1, Event: "audio_access_unit", AudioBytes: 4})
		b.Write([]byte{0, 10, 32, 255})
		enc.Encode(Response{OK: true, Generation: 1, Event: "video_finished", Final: true})
		received := false
		err := readVideo(bufio.NewReader(&b), VideoRequest{Audio: valid}, func(r Response) error {
			if !r.Final {
				received = bytes.Equal(r.MediaData, []byte{0, 10, 32, 255})
			}
			return nil
		})
		if (err == nil) != valid || received != valid {
			t.Fatal("audio framing or consent")
		}
	}
	for _, r := range []Response{
		{OK: true, Event: "audio_access_unit", AudioBytes: maxAudioBytes + 1},
		{OK: true, Event: "audio_access_unit", AudioBytes: -1},
		{OK: true, Event: "audio_access_unit", AudioBytes: 3, Frame: &VideoFrame{}},
		{OK: true, Event: "audio_access_unit", AudioBytes: 2},
		{OK: true, Event: "video_stats", AudioBytes: 1},
	} {
		var b bytes.Buffer
		json.NewEncoder(&b).Encode(r)
		b.WriteString("x")
		if err := readVideo(bufio.NewReader(&b), VideoRequest{Audio: true}, func(Response) error { t.Fatal("accepted invalid audio"); return nil }); err == nil {
			t.Fatal("malformed audio framing")
		}
	}
}
