package linkcore

import (
	"context"
	"time"

	"github.com/danielpaulus/go-ios/ios/display"
	"github.com/danielpaulus/go-ios/ios/pasteboard"
)

// Continuity identifies an acquisition, never a phone or a pairing record.
type Continuity struct {
	SessionID   string    `json:"session_id"`
	ConnectedAt time.Time `json:"connected_at"`
	ConnectedMS int64     `json:"connected_ms"`
}

const accessibilityService = "com.apple.accessibility.axAuditDaemon.remoteAXService"

// Services contains only advertised capabilities, never a port map.
type Services struct {
	Video         bool `json:"video"`
	Touch         bool `json:"universal_hid"`
	Accessibility bool `json:"accessibility"`
	Pasteboard    bool `json:"pasteboard"`
}

func (s *Session) Services(ctx context.Context) (Services, error) {
	device, err := s.captureDevice(ctx)
	if err != nil {
		return Services{}, err
	}
	return Services{
		Video:         device.Rsd.GetPort(display.ServiceName) > 0,
		Touch:         device.Rsd.GetPort(touchService) > 0,
		Accessibility: device.Rsd.GetPort(accessibilityService) > 0,
		Pasteboard:    device.Rsd.GetPort(pasteboard.ServiceName) > 0,
	}, nil
}

func (d *Daemon) inspect(parent context.Context, method string) Response {
	if !d.operationMu.TryLock() {
		return errorResponse(coded("session_busy", "another operation owns the device session", nil))
	}
	defer d.operationMu.Unlock()
	parent, session, release := d.bindOperation(parent)
	defer release()
	if session == nil {
		return errorResponse(coded("session_not_active", "no active RemotePairing session", nil))
	}
	timeout := 6 * time.Second
	if method == "tree" {
		timeout = 16 * time.Second
	}
	ctx, cancel := context.WithTimeout(parent, timeout)
	defer cancel()
	r := snapshotResponse(d.Snapshot())
	r.Event = method
	var err error
	if method == "tree" {
		r.Tree, err = session.Tree(ctx)
	} else {
		var services Services
		services, err = session.Services(ctx)
		r.Services = &services
	}
	if err = operationError(parent, err); err != nil {
		return errorResponse(err)
	}
	return r
}

func finishDoctor(report DoctorReport, reply Response, err error) (DoctorReport, error) {
	if err == nil && reply.Event == "services" && reply.Services != nil && reply.Continuity != nil && reply.SessionID != "" && reply.Generation != 0 {
		report.SessionCheck = "verified"
		report.SessionVerified = true
		report.Continuity = reply.Continuity
		return report, nil
	}
	if err == nil {
		err = coded("control_response_failed", "missing authenticated service response", nil)
	}
	report.SessionCheck = errorCode(err)
	// A listener is useful before the first launch. Never let it conceal
	// a failing authenticated probe, malformed reply or mismatched device.
	if report.RemoteListenerOpen && (report.SessionCheck == "ios_ota_not_running" || report.SessionCheck == "session_not_active") {
		return report, nil
	}
	return report, err
}
