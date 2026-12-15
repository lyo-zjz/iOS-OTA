package linkcore

import (
	"bufio"
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"io"
	"net"
	"testing"
	"time"

	"github.com/danielpaulus/go-ios/ios/display"
	"github.com/pion/rtcp"
	"github.com/pion/rtp"
)

func TestVideoRequestScope(t *testing.T) {
	for _, r := range []Request{
		{Command: "video"}, {Command: "video", Video: &VideoRequest{Seconds: 1801}},
		{Command: "video", Video: &VideoRequest{Check: true, Interactive: true}},
		{Command: "video", Video: &VideoRequest{Check: true, Seconds: 1}},
		{Command: "video", Video: &VideoRequest{Seconds: 60}, Swipe: &SwipeRequest{Check: true}},
		{Command: "screenshot", Video: &VideoRequest{Check: true}},
		{Command: "video", Video: &VideoRequest{Seconds: 60}, BundleIdentifier: "app.test"},
	} {
		if validateCommand(r) == nil {
			t.Fatalf("accepted %#v", r)
		}
	}
	for _, r := range []VideoRequest{{Check: true}, {Seconds: 1}, {Interactive: true, Seconds: 1800}} {
		if err := validateCommand(Request{Command: "video", Video: &r}); err != nil {
			t.Fatal(err)
		}
	}
	tap, err := (VideoAction{Action: "tap", Point: []float64{0, 1}}).gesture()
	if err != nil || tap.DurationMS != 65 || touchPoint(tap.From) != touchPoint(tap.To) {
		t.Fatal(tap, err)
	}
}

func TestVideoRTP(t *testing.T) {
	ip := net.ParseIP("fd82::2")
	cfg := map[string]any{"SourcePort": 5555, "LocalSSRC": uint64(777), "RemoteSSRC": uint64(919), "RxPayloadType": 100}
	for _, field := range []string{"SourcePort", "LocalSSRC", "RemoteSSRC", "RxPayloadType"} {
		prev := cfg[field]
		cfg[field] = 0
		if _, err := negotiatedTrack(ip, cfg, false); err == nil {
			t.Fatal("missing", field)
		}
		cfg[field] = prev
	}
	tr, err := negotiatedTrack(ip, cfg, false)
	if err != nil {
		t.Fatal(err)
	}
	var sent [][]byte
	r := videoReceiver{mediaTrack: tr, write: func(b []byte, dst net.Addr) (int, error) {
		if dst.String() != tr.addr.String() {
			t.Fatalf("foreign feedback destination %s", dst)
		}
		sent = append(sent, bytes.Clone(b))
		return len(b), nil
	}}
	now := time.Now()
	peer := tr.addr
	send := func(seq uint16, ts uint32, last bool, payload ...byte) []byte {
		t.Helper()
		packet := rtp.Packet{Header: rtp.Header{Version: 2, PayloadType: 100, SequenceNumber: seq, Timestamp: ts, SSRC: 777, Marker: last}, Payload: payload}
		raw, err := packet.Marshal()
		if err != nil {
			t.Fatal(err)
		}
		f, b, err := r.feed(raw, peer, now)
		clear(raw)
		if err != nil || f != nil && (f.ReceivedAt != now.UTC() || f.Timestamp != ts || f.Bytes != len(b)) {
			t.Fatal(f, err)
		}
		return b
	}
	peer = &net.UDPAddr{IP: net.ParseIP("fd82::3"), Port: 5555}
	send(1, 9, true, 0x65, 1)
	if r.stats.MediaBytes != 0 || len(sent) != 0 {
		t.Fatal("accepted foreign media")
	}
	peer = tr.addr
	send(65534, 100, false, 0x67, 0x42, 0, 0x1f)
	send(65535, 100, false, 0x7c, 0x85, 0x01, 0x02)
	got := send(0, 100, true, 0x7c, 0x45, 0x03)
	if !bytes.Equal(got, []byte{0, 0, 0, 4, 0x67, 0x42, 0, 0x1f, 0, 0, 0, 4, 0x65, 1, 2, 3}) || r.highest != 65536 || len(sent) != 1 || binary.BigEndian.Uint32(sent[0][12:]) != 100 {
		t.Fatal(got, r.highest, sent)
	}
	if b := send(0, 100, true, 0x65, 1); b != nil || len(sent) != 1 {
		t.Fatal("duplicate packet")
	}
	send(1, 200, false, 0x7c, 0x81, 0x10)
	if b := send(3, 200, true, 0x7c, 0x41, 0x30); b != nil || r.stats.Lost != 1 || len(sent) != 3 || sent[2][1] != 206 {
		t.Fatal("damaged frame", b, sent)
	}
	if b := send(4, 300, true, 0x41, 1); b != nil {
		t.Fatal("delta before recovery")
	}
	if b := send(5, 400, true, 0x65, 2); b == nil || r.stats.Frames != 2 || r.stats.Skipped != 2 {
		t.Fatal("missing IDR", r.stats)
	}
	if err := r.report(); err != nil {
		t.Fatal(err)
	}
	reports, err := rtcp.Unmarshal(sent[len(sent)-1])
	if err != nil || len(reports) != 2 {
		t.Fatal(reports, err)
	}
	rr := reports[0].(*rtcp.ReceiverReport)
	if rr.SSRC != 919 || rr.Reports[0].LastSequenceNumber != 65541 || rr.Reports[0].TotalLost != 1 {
		t.Fatal(rr)
	}
	cfg["RxPayloadType"] = 123
	h, err := negotiatedTrack(ip, cfg, false)
	if err != nil || h.payload != 123 {
		t.Fatal(h, err)
	}
	// A real iPhone negotiated PT 100 for HEVC.
	r = videoReceiver{mediaTrack: tr, write: r.write}
	send(6, 500, false, 96, 1, 0, 3, 64, 1, 5, 0, 3, 66, 1, 3, 0, 3, 68, 1, 2)
	send(7, 500, false, 98, 1, 0x94, 9)
	if b := send(8, 500, true, 98, 1, 0x54, 1); !bytes.HasSuffix(b, []byte{0, 0, 0, 4, 40, 1, 9, 1}) || r.codec != "hevc" || r.stats.Frames != 1 {
		t.Fatal(b, r.codec, r.stats)
	}
	if parameterCodec([]byte{0x78, 0, 4, 0x67, 0x42, 0, 0x1f}) != "h264" || parameterCodec([]byte{96, 1, 0, 40, 64, 1, 5}) != "" {
		t.Fatal("invalid aggregation format")
	}
	au, key := packAccessUnit(r.codec, [][]byte{{38, 1, 5, 4, 240, 10, 192, 0, 0, 3, 0, 0, 4, 236, 10, 176, 3}})
	if !key || !bytes.Equal(au, []byte{0, 0, 0, 3, 38, 1, 5}) {
		t.Fatal(au, key)
	}
}

func TestVideoRefreshesAfterMotion(t *testing.T) {
	var requests int
	r := videoReceiver{mediaTrack: mediaTrack{local: 4, remote: 8}, write: func(b []byte, _ net.Addr) (int, error) {
		requests++
		var pli rtcp.PictureLossIndication
		if err := pli.Unmarshal(b); err != nil || pli.SenderSSRC != 4 || pli.MediaSSRC != 8 {
			t.Fatal(pli, err)
		}
		return len(b), nil
	}}
	start := time.Now()
	observe := func(ms, size int, key bool, want int) {
		t.Helper()
		err := r.observePicture(start.Add(time.Duration(ms)*time.Millisecond), size, key)
		if err != nil || requests != want {
			t.Fatalf("at %d ms expected %d key requests, got %d (%v)", ms, want, requests, err)
		}
	}
	observe(0, 100000, true, 0)
	for i := 1; i < 60; i++ {
		observe(i*20, 300, false, 0)
	}
	for i := 60; i < 80; i++ {
		observe(i*20, 14000, false, 0)
	}
	observe(1700, 200, false, 0)
	observe(1740, 200, false, 1)
	observe(1750, 100000, true, 1)
	observe(1900, 14000, false, 1)
	observe(2070, 200, false, 1)
	observe(2270, 200, false, 2)
	for i := 115; i < 180; i++ {
		observe(i*20, 300, false, 2)
	}
	observe(3700, 14000, false, 2)
	observe(3710, 100000, true, 2)
	observe(4000, 300, false, 2)
}

func TestInactiveFrameRequiresAnExactSenderReport(t *testing.T) {
	peer := &net.UDPAddr{IP: net.ParseIP("fd00::2"), Port: 1024}
	r := videoReceiver{mediaTrack: mediaTrack{remote: 9, addr: peer}, lastComplete: 101, stats: VideoStats{Frames: 3, Packets: 100, Lost: 1}}
	when := time.Now()
	test := func(id uint32, clock uint64, total uint32, addr net.Addr, want bool) {
		packet, err := (&rtcp.SenderReport{SSRC: id, NTPTime: clock, PacketCount: total}).Marshal()
		if err != nil || r.confirm(packet, addr, when) != want {
			t.Fatalf("report acceptance %d %d %d", id, clock, total)
		}
	}
	test(8, 1, 101, peer, false)
	test(9, 1, 101, &net.UDPAddr{IP: peer.IP, Port: 9}, false)
	test(9, 1, 100, peer, false)
	test(9, 2, 101, peer, true)
	if !r.stats.ConfirmedAt.Equal(when) {
		t.Fatal("missing observation time")
	}
	test(9, 2, 101, peer, false)
	r.partial = true
	test(9, 3, 101, peer, false)
	r.partial = false
	test(9, 4, 102, peer, false)
	r.stats.Packets++
	test(9, 5, 102, peer, false)
}

func TestVideoClientRejectsInvalidFraming(t *testing.T) {
	valid := Response{Event: "video_access_unit", OK: true, Generation: 5, Frame: &VideoFrame{Sequence: 1, ReceivedAt: time.Now(), Codec: "h264", Bytes: 4}}
	for _, n := range []int{-1, 0, 4, maxVideoBytes + 1} {
		valid.Frame.Bytes = n
		for _, tail := range []string{"", "123"} {
			var buf bytes.Buffer
			if err := json.NewEncoder(&buf).Encode(valid); err != nil {
				t.Fatal(err)
			}
			buf.WriteString(tail)
			if err := readVideo(bufio.NewReader(&buf), VideoRequest{Audio: false}, func(Response) error { t.Fatal("accepted invalid frame"); return nil }); err == nil {
				t.Fatal("no error")
			}
		}
	}
}

func TestVideoLeaseAndCancellation(t *testing.T) {
	for _, mode := range []string{"stop", "disconnect", "loss", "invalid", "busy", "view-only", "double"} {
		t.Run(mode, func(t *testing.T) {
			d := testDaemon(t)
			server, client := net.Pipe()
			defer client.Close()
			_ = client.SetDeadline(time.Now().Add(3 * time.Second))
			data := []byte{0, 10, 123, 0, 1, 255}
			received := make(chan VideoAction, 1)
			s := &fakeSession{video: func(ctx context.Context, r VideoRequest, in <-chan VideoAction, emit func(Response) error) (VideoStats, error) {
				stats := VideoStats{Frames: 1}
				if err := emit(Response{OK: true, Event: "video_access_unit", MediaData: data, Frame: &VideoFrame{Sequence: 1, Codec: "hevc", Bytes: len(data), ReceivedAt: time.Now()}}); err != nil {
					return stats, err
				}
				select {
				case <-ctx.Done():
					return stats, nil
				case req := <-in:
					received <- req
					if mode != "double" {
						if err := emit(Response{OK: true, Event: "video_gesture", Swipe: &SwipeReceipt{Reports: 2}}); err != nil {
							return stats, err
						}
					}
					<-ctx.Done()
					return stats, nil
				}
			}}
			d.session = s
			d.generation = 9
			if mode == "busy" {
				d.operationMu.Lock()
				defer d.operationMu.Unlock()
			}
			done := make(chan struct{})
			go func() { defer close(done); d.handleConnection(t.Context(), server) }()
			enc := json.NewEncoder(client)
			if err := enc.Encode(Request{Command: "video", Video: &VideoRequest{Interactive: mode != "view-only", Seconds: 1}}); err != nil {
				t.Fatal(err)
			}
			var final Response
			err := readVideo(bufio.NewReader(client), VideoRequest{Audio: false}, func(r Response) error {
				if r.Final {
					final = r
					return nil
				}
				if r.Generation != 9 {
					return errors.New("changed generation")
				}
				if r.Swipe != nil {
					if r.Swipe.Reports != 2 {
						return errors.New("missing gesture")
					}
					return enc.Encode(VideoAction{Action: "stop"})
				}
				if !bytes.Equal(r.MediaData, data) {
					return errors.New("wrong media body")
				}
				switch mode {
				case "loss":
					d.loseSession(9, io.EOF)
					return nil
				case "disconnect":
					return client.Close()
				case "invalid":
					return enc.Encode(map[string]any{"action": "frame", "output": "remote.png"})
				}
				a := VideoAction{Action: "tap", Point: []float64{0.3, 0.1}}
				if err := enc.Encode(a); err != nil {
					return err
				}
				if mode == "double" {
					return enc.Encode(a)
				}
				return nil
			})
			select {
			case <-done:
			case <-time.After(3 * time.Second):
				t.Fatal("lease stuck")
			}
			switch mode {
			case "stop":
				if err != nil || !final.OK || len(received) != 1 || final.Video == nil || final.Video.Frames != 1 {
					t.Fatal(err, final)
				}
			case "busy":
				if errorCode(err) != "session_busy" {
					t.Fatal(err)
				}
			case "disconnect":
				if err == nil {
					t.Fatal("disconnect accepted")
				}
			case "loss":
				if errorCode(err) != "session_lost" || s.closed.Load() != 1 {
					t.Fatal(err)
				}
			default:
				if errorCode(err) != "video_input_invalid" || mode != "double" && len(received) != 0 {
					t.Fatal(mode, err)
				}
			}
			if mode != "busy" {
				if !d.operationMu.TryLock() {
					t.Fatal("lease not retired")
				}
				d.operationMu.Unlock()
			}
			if mode != "loss" && (d.currentSession() != s || s.closed.Load() != 0) {
				t.Fatal("tunnel changed")
			}
		})
	}
}

func TestMediaErrorsAreScoped(t *testing.T) {
	if err := mediaError("video_start_failed", "start", &display.DeviceError{Code: 9022}); errorCode(err) != "display_sensor_conflict" {
		t.Fatal(err)
	}
	if err := mediaError("video_start_failed", "start", &display.DeviceError{Code: 9021}); publicError(err) != "video_start_failed: start (CoreDevice 9021)" {
		t.Fatal(err)
	}
}

// Exercise the actual outer loss watcher. Calling loseSession directly
// would bypass the lock ordering that matters during a long control lease.
func TestTransportLossInterruptsControlBeforeReacquire(t *testing.T) {
	d := testDaemon(t)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	first := &fakeSession{done: make(chan error, 1)}
	second := &fakeSession{done: make(chan error, 1)}
	ready := make(chan struct{})
	exited := make(chan struct{})
	first.video = func(ctx context.Context, _ VideoRequest, _ <-chan VideoAction, _ func(Response) error) (VideoStats, error) {
		close(ready)
		<-ctx.Done()
		close(exited)
		return VideoStats{}, context.Cause(ctx)
	}
	count := 0
	d.openSession = func(context.Context, Config) (sessionHandle, error) {
		count++
		if count == 1 {
			return first, nil
		}
		select {
		case <-exited:
		default:
			t.Error("new connection before previous operation ended")
		}
		return second, nil
	}
	d.establish(ctx)
	before := d.Snapshot()
	stopped := make(chan struct{})
	go func() { d.connectionLoop(ctx); close(stopped) }()
	server, client := net.Pipe()
	defer client.Close()
	go d.handleConnection(ctx, server)
	req := Request{Command: "video", Video: &VideoRequest{Seconds: 1800, Interactive: true, Control: true, Native: true}}
	if err := json.NewEncoder(client).Encode(req); err != nil {
		t.Fatal(err)
	}
	select {
	case <-ready:
	case <-time.After(time.Second):
		t.Fatal("operation not admitted")
	}
	first.done <- io.EOF
	client.SetReadDeadline(time.Now().Add(900 * time.Millisecond))
	var reply Response
	if err := json.NewDecoder(client).Decode(&reply); err != nil || reply.ErrorCode != "session_lost" {
		t.Fatalf("outer loss blocked behind live control: %v / %s", err, reply.ErrorCode)
	}
	deadline := time.Now().Add(time.Second)
	for d.Snapshot().Generation != 2 && time.Now().Before(deadline) {
		time.Sleep(time.Millisecond)
	}
	after := d.Snapshot()
	cancel()
	<-stopped
	if after.State != StateActive || after.SessionLosses != 1 || after.Generation != 2 || after.SessionID == before.SessionID || first.closed.Load() != 1 || count != 2 {
		t.Fatal("incorrect recovery boundary")
	}
}
