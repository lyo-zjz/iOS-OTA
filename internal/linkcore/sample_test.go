package linkcore

import (
	"context"
	"encoding/json"
	dtx "github.com/danielpaulus/go-ios/ios/dtx_codec"
	"net"
	"testing"
	"time"
)

func TestSamplingScopesAndCommands(t *testing.T) {
	req := SampleRequest{Metric: "process", BundleIdentifier: "dev.lyo.nodus", DurationSeconds: 60}
	if err := validateCommand(Request{Command: "sample", Sample: &req}); err != nil {
		t.Fatal(err)
	}
	for _, command := range []Request{{Command: "sample"}, {Command: "stop", Sample: &req}, {Command: "sample", Sample: &req, AppPath: "app"}} {
		if err := validateCommand(command); err == nil {
			t.Fatalf("accepted %+v", command)
		}
	}
	req.Metric = "fps"
	if validateSample(&req) == nil {
		t.Fatal("device-wide metric accepted an app")
	}
	req.BundleIdentifier = ""
	req.Launch = true
	if validateSample(&req) == nil {
		t.Fatal("accepted foreground launch for device metrics")
	}
	req.Launch = false
	if err := validateSample(&req); err != nil {
		t.Fatal(err)
	}
}

func TestTargetProcessAndMeasuredZero(t *testing.T) {
	process := map[string]any{"uint64{42}": []any{uint64(42), float64(0), uint64(8192)}}
	msg := dtx.Message{Payload: []any{[]any{map[string]any{"Type": 1}, map[string]any{"Processes": process}}}}
	o, ok := decodeSample("process", 42, msg)
	if !ok || *o.CPUPercent != 0 || *o.PhysicalFootprintBytes != 8192 || o.PID != 42 {
		t.Fatal(o, ok)
	}
	if _, ok := decodeSample("process", 43, msg); ok {
		t.Fatal("other process attributed to target")
	}
	process["uint64{42}"] = []any{uint64(42), nil, uint64(8192)}
	if obs, ok := decodeSample("process", 42, msg); !ok || obs.CPUPercent != nil || obs.PhysicalFootprintBytes == nil {
		t.Fatal("missing CPU reported as zero")
	}
}

func TestDeviceSamples(t *testing.T) {
	fps, ok := decodeSample("fps", 0, dtx.Message{Payload: []any{map[string]any{"CoreAnimationFramesPerSecond": float64(0)}}})
	if !ok || *fps.FPS != 0 {
		t.Fatal(fps)
	}
	data := []any{0, uint64(100), 0, uint64(201), 0, 0, 0, 0, 0, uint64(7), 0}
	o, ok := decodeSample("network", 0, dtx.Message{Payload: []any{[]any{uint64(2), data}}})
	if !ok || *o.ReceivedBytes != 100 || *o.SentBytes != 201 || *o.ConnectionSerial != 7 {
		t.Fatal(o)
	}
	if _, ok := decodeSample("notifications", 0, dtx.Message{Payload: []any{"other:"}}); ok {
		t.Fatal("unrelated event returned")
	}
}

func TestSampleDisconnectReleasesDeviceOperation(t *testing.T) {
	daemon := testDaemon(t)
	started := make(chan struct{})
	session := &fakeSession{sample: func(ctx context.Context, r SampleRequest, _ func(SampleObservation) error) (SampleSummary, error) {
		close(started)
		<-ctx.Done()
		return SampleSummary{SampleRequest: r}, ctx.Err()
	}}
	daemon.session = session
	server, client := net.Pipe()
	done := make(chan struct{})
	go func() { daemon.handleConnection(context.Background(), server); close(done) }()
	if err := json.NewEncoder(client).Encode(Request{Command: "sample", Sample: &SampleRequest{Metric: "fps", DurationSeconds: 10}}); err != nil {
		t.Fatal(err)
	}
	select {
	case <-started:
	case <-time.After(time.Second):
		t.Fatal("sampler did not start")
	}
	client.Close()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("client disconnect did not cancel sampling")
	}
	if session.closed.Load() != 0 || !daemon.operationMu.TryLock() {
		t.Fatal("sampling lost or locked the tunnel")
	}
	daemon.operationMu.Unlock()
}
