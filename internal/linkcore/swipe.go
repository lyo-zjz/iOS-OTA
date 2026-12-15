package linkcore

import (
	"context"
	"encoding/binary"
	"math"
	"time"

	"github.com/danielpaulus/go-ios/ios"
	"github.com/danielpaulus/go-ios/ios/xpc"
	"golang.org/x/sys/unix"
)

const touchService = "com.apple.coredevice.hid.universalhidservice"

type SwipeRequest struct {
	Check            bool      `json:"check,omitempty"`
	From             []float64 `json:"from,omitempty"`
	To               []float64 `json:"to,omitempty"`
	DurationMS       int       `json:"duration_ms,omitempty"`
	Metric           string    `json:"metric,omitempty"`
	BundleIdentifier string    `json:"bundle_identifier,omitempty"`
}

type SwipeReceipt struct {
	StartedAt  *time.Time          `json:"started_at,omitempty"`
	ReleasedAt *time.Time          `json:"released_at,omitempty"`
	Reports    int                 `json:"reports"`
	Samples    []SampleObservation `json:"samples,omitempty"`
	Summary    *SampleSummary      `json:"summary,omitempty"`
}

func validPoint(p []float64) bool {
	return len(p) == 2 && p[0] >= 0 && p[0] <= 1 && p[1] >= 0 && p[1] <= 1
}

func validateSwipe(r *SwipeRequest) error {
	if r == nil {
		return coded("swipe_request_invalid", "missing swipe request", nil)
	}
	if r.Check {
		if r.From != nil || r.To != nil || r.DurationMS != 0 || r.Metric != "" || r.BundleIdentifier != "" {
			return coded("swipe_request_invalid", "a touchscreen check cannot send input or collect metrics", nil)
		}
		return nil
	}
	if !validPoint(r.From) || !validPoint(r.To) || touchPoint(r.From) == touchPoint(r.To) || r.DurationMS < 50 || r.DurationMS > 10000 {
		return coded("swipe_request_invalid", "use distinct normalized points and a duration of 50 to 10000 milliseconds", nil)
	}
	if r.Metric == "process" {
		if !validBundleIdentifier(r.BundleIdentifier) {
			return coded("swipe_request_invalid", "process sampling requires an app identifier", nil)
		}
	} else if (r.Metric != "" && r.Metric != "fps") || r.BundleIdentifier != "" {
		return coded("swipe_request_invalid", "use fps or process with an app identifier", nil)
	}
	return nil
}

type touchChannel interface {
	Send(map[string]any, ...uint32) error
	ReceiveOnServerClientStream() (map[string]any, error)
}

func touchRequest(operation string, arguments map[string]any) map[string]any {
	return map[string]any{
		"messageType":       "Request",
		"featureIdentifier": "com.apple.coredevice.feature.remote.universalhidservice",
		"payload":           map[string]any{operation: arguments},
	}
}

func discoverTouchscreen(c touchChannel) (uint64, error) {
	if err := c.Send(touchRequest("connectedServices", map[string]any{}), xpc.HeartbeatRequestFlag); err != nil {
		return 0, coded("swipe_discovery_failed", "could not request touchscreen discovery", err)
	}
	reply, err := c.ReceiveOnServerClientStream()
	if err != nil {
		return 0, coded("swipe_discovery_failed", "could not read touchscreen discovery", err)
	}
	services, _ := reply["connectedServices"].([]any)
	var handle uint64
	for _, item := range services {
		service, _ := item.(map[string]any)
		page, _ := sampleInteger(service["PrimaryUsagePage"])
		usage, _ := sampleInteger(service["PrimaryUsage"])
		if page != 13 || usage != 4 {
			continue
		}
		id, ok := sampleInteger(service["_ServiceID"])
		if !ok || id == 0 || handle != 0 {
			return 0, coded("swipe_touchscreen_invalid", "the device did not identify a unique touchscreen", nil)
		}
		handle = id
	}
	if handle == 0 {
		return 0, coded("swipe_touchscreen_unavailable", "no touchscreen was advertised by the paired device", nil)
	}
	return handle, nil
}

func touchPoint(point []float64) [2]uint16 {
	return [2]uint16{uint16(math.Round(point[0] * 65535)), uint16(math.Round(point[1] * 65535))}
}

// The CoreDevice digitizer uses absolute 16-bit positions and 24 MHz Mach ticks.
// Layout from OpenDevice, see THIRD_PARTY_NOTICES.md.
func touchReport(point [2]uint16, pressed bool, ticks uint64) []byte {
	data := make([]byte, 58)
	data[0], data[1], data[2], data[3] = 9, 1, 5, 2
	if pressed {
		data[3] = 0xc2
	}
	binary.LittleEndian.PutUint16(data[4:], point[0])
	binary.LittleEndian.PutUint16(data[6:], point[1])
	data[40] = 2
	binary.LittleEndian.PutUint64(data[45:], ticks)
	return data
}

type contact struct {
	conn     touchChannel
	handle   uint64
	base     uint64
	start    time.Time
	position [2]uint16
	receipt  *SwipeReceipt
}

func (t *contact) send(pressed bool) error {
	data := touchReport(t.position, pressed, t.base+uint64(time.Since(t.start))*24/1000)
	if err := t.conn.Send(touchRequest("send", map[string]any{"_0": data, "_1": t.handle})); err != nil {
		return coded("swipe_send_failed", "the touch stream failed, check the display before sending any more input", err)
	}
	t.receipt.Reports++
	return nil
}

func (t *contact) down(ctx context.Context, point []float64, receipt *SwipeReceipt) error {
	if t.receipt != nil || !validPoint(point) {
		return errInvalidInput
	}
	var uptime unix.Timespec
	if err := unix.ClockGettime(unix.CLOCK_UPTIME_RAW, &uptime); err != nil {
		return coded("swipe_clock_failed", "could not read monotonic uptime", err)
	}
	if ctx.Err() != nil {
		return coded("swipe_cancelled", "swipe cancelled before contact", ctx.Err())
	}
	t.base = uint64(uptime.Sec)*24_000_000 + uint64(uptime.Nsec)*24/1000
	t.position = touchPoint(point)
	t.receipt = receipt
	t.start = time.Now()
	began := t.start.UTC()
	t.receipt.StartedAt = &began
	return t.send(true)
}

func (t *contact) release() error {
	if t.receipt == nil {
		return nil
	}
	defer func() { t.receipt = nil }()
	if err := t.send(false); err != nil {
		return err
	}
	released := time.Now().UTC()
	t.receipt.ReleasedAt = &released
	if err := t.conn.Send(touchRequest("resetGestureState", map[string]any{"_0": t.handle})); err != nil {
		return coded("swipe_reset_failed", "sent the release but could not reset the touchscreen gesture", err)
	}
	return nil
}

func (t *contact) update(ctx context.Context, action VideoAction) error {
	if !action.IsTouch() || action.Validate() != nil {
		return errInvalidInput
	}
	if action.Action == "touch.down" {
		return t.down(ctx, action.Point, &SwipeReceipt{})
	}
	if t.receipt == nil {
		return errInvalidInput
	}
	target := touchPoint(action.Point)
	if target != t.position {
		t.position = target
		if err := t.send(true); err != nil {
			return err
		}
	}
	if action.Action == "touch.up" {
		// Two refresh intervals protect a synthetic click arriving in a single tick.
		if remaining := time.Second/30 - time.Since(t.start); remaining > 0 {
			select {
			case <-ctx.Done():
			case <-time.After(remaining):
			}
		}
		return t.release()
	}
	return nil
}

// A delayed write must never turn into a burst of obsolete positions.
func drag(ctx context.Context, c touchChannel, handle uint64, r SwipeRequest, receipt *SwipeReceipt) (err error) {
	finger := contact{conn: c, handle: handle}
	defer func() {
		if e := finger.release(); e != nil {
			err = e
		}
	}()
	if err = finger.down(ctx, r.From, receipt); err != nil {
		return err
	}
	start := finger.start
	duration := time.Duration(r.DurationMS) * time.Millisecond
	const interval = time.Second / 120
	for {
		elapsed := time.Since(start)
		next := min((elapsed/interval+1)*interval, duration)
		select {
		case <-ctx.Done():
			return coded("swipe_cancelled", "swipe interrupted", ctx.Err())
		case <-time.After(next - elapsed):
		}
		ratio := min(1, float64(time.Since(start))/float64(duration))
		for i := range finger.position {
			finger.position[i] = uint16(math.Round((r.From[i] + (r.To[i]-r.From[i])*ratio) * 65535))
		}
		if err := finger.send(true); err != nil || ratio >= 1 {
			return err
		}
	}
}

// Link Core closes the service socket when its dial context ends. Disarm
// only the discovery deadline on success, keeping the socket alive for the
// whole gesture. Cancellation still has a small bounded window for lift.
func touchServiceContext(parent context.Context, timeout time.Duration) (context.Context, func() bool, context.CancelFunc) {
	service, closeService := context.WithCancel(context.WithoutCancel(parent))
	setup := time.AfterFunc(timeout, closeService)
	stop := context.AfterFunc(parent, func() { time.AfterFunc(250*time.Millisecond, closeService) })
	return service, setup.Stop, func() {
		stop()
		setup.Stop()
		closeService()
	}
}

func openTouchscreen(ctx context.Context, device ios.DeviceEntry) (*xpc.Connection, uint64, error) {
	if device.Rsd.GetPort(touchService) == 0 {
		return nil, 0, coded("swipe_service_unavailable", "Universal HID is not advertised by this device", nil)
	}
	conn, err := ios.ConnectToXpcServiceTunnelIfaceContext(ctx, device, touchService)
	if err != nil {
		return nil, 0, coded("swipe_service_unavailable", "could not open Universal HID on the paired tunnel", err)
	}
	handle, err := discoverTouchscreen(conn)
	if err != nil {
		_ = conn.Close()
		return nil, 0, err
	}
	return conn, handle, nil
}

func (s *Session) Swipe(ctx context.Context, r SwipeRequest) (receipt SwipeReceipt, err error) {
	if err := validateSwipe(&r); err != nil {
		return receipt, err
	}
	ctx, cancel := context.WithTimeout(ctx, 25*time.Second)
	defer cancel()
	service, stopDiscovery, closeService := touchServiceContext(ctx, 6*time.Second)
	defer closeService()
	device, err := s.captureDevice(service)
	if err != nil {
		return receipt, err
	}
	conn, handle, err := openTouchscreen(service, device)
	if err != nil {
		return receipt, err
	}
	defer conn.Close()
	if !stopDiscovery() || ctx.Err() != nil {
		return receipt, coded("swipe_discovery_failed", "touchscreen discovery interrupted", service.Err())
	}
	if r.Check {
		return receipt, err
	}
	move := func() error { return drag(ctx, conn, handle, r, &receipt) }
	if r.Metric == "" {
		err = move()
	} else {
		err = measureDrag(ctx, s.Sample, r, &receipt, move)
	}
	return receipt, err
}

// Start moving only after the first real observation. Publish observations
// after the sampler exits, including a partial receipt if either service fails.
func measureDrag(ctx context.Context, sample func(context.Context, SampleRequest, func(SampleObservation) error) (SampleSummary, error), r SwipeRequest, receipt *SwipeReceipt, move func() error) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	request := SampleRequest{Metric: r.Metric, BundleIdentifier: r.BundleIdentifier, DurationSeconds: (r.DurationMS+999)/1000 + 4}
	ready := make(chan struct{})
	done := make(chan error, 1)
	go func() {
		var observations []SampleObservation
		summary, err := sample(ctx, request, func(o SampleObservation) error {
			observations = append(observations, o)
			if len(observations) == 1 {
				close(ready)
			}
			return nil
		})
		receipt.Samples = observations
		receipt.Summary = &summary
		done <- err
	}()
	select {
	case err := <-done:
		if err != nil {
			return err
		}
		return coded("swipe_sample_unavailable", "sampling ended before the gesture", nil)
	case <-time.After(5 * time.Second):
		cancel()
		<-done
		return coded("swipe_sample_unavailable", "no timely observation, no contact sent", nil)
	case <-ctx.Done():
		<-done
		return coded("swipe_cancelled", "swipe cancelled before sampling", ctx.Err())
	case <-ready:
	}
	if err := move(); err != nil {
		cancel()
		<-done
		return err
	}
	return <-done
}
