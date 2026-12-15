package linkcore

import (
	"context"
	"testing"
	"time"
)

func TestContinuityFollowsAcquisitionOnly(t *testing.T) {
	ctx := context.Background()
	d := testDaemon(t)
	inner := &fakeSession{}
	d.openSession = func(context.Context, Config) (sessionHandle, error) { return inner, nil }
	if d.Snapshot().Continuity != nil || d.inspect(ctx, "services").ErrorCode != "session_not_active" {
		t.Fatal("unexpected cold session")
	}
	d.establish(ctx)
	start := d.inspect(ctx, "services")
	if !start.OK || start.Continuity == nil || start.SessionID == "" || start.ConnectedAt.IsZero() || !start.Services.Touch || start.DaemonVersion != ModuleVersion {
		t.Fatalf("services: %+v", start)
	}
	inner.services = func(context.Context) (Services, error) {
		return Services{}, coded("rsd_discovery_failed", "inner failure", nil)
	}
	if got := d.inspect(ctx, "services"); got.ErrorCode != "rsd_discovery_failed" {
		t.Fatalf("probe: %v", got)
	}
	d.operationMu.Lock()
	if got := d.inspect(ctx, "services"); got.ErrorCode != "session_busy" {
		t.Errorf("busy probe: %v", got)
	}
	d.operationMu.Unlock()
	d.establish(ctx)
	if now := d.Snapshot(); now.SessionID != start.SessionID || now.ConnectedAt != start.ConnectedAt || now.Generation != start.Generation || now.ConnectedMS < start.ConnectedMS || inner.closed.Load() != 0 {
		t.Fatal("inner service replaced warm tunnel")
	}
	d.loseSession(start.Generation, nil)
	if d.Snapshot().Continuity != nil || inner.closed.Load() != 1 {
		t.Fatal("lost session still reported")
	}
	inner = &fakeSession{}
	d.establish(ctx)
	next := d.inspect(ctx, "services")
	if next.SessionID == start.SessionID || next.Generation != start.Generation+1 || next.SessionLosses != 1 {
		t.Fatal("reacquisition reused its receipt")
	}
	d.loseSession(start.Generation, nil)
	if d.Snapshot().SessionID != next.SessionID {
		t.Fatal("stale loss closed new session")
	}
	if validateCommand(Request{Command: "services", BundleIdentifier: "dev.lyo.nodus"}) == nil {
		t.Fatal("unexpected operation target")
	}
}

func TestDoctorSeparatesEndpointAndAuthenticatedConnection(t *testing.T) {
	warm := Response{OK: true, Event: "services", Generation: 1, Continuity: &Continuity{SessionID: "a", ConnectedAt: time.Now()}, Services: &Services{Video: true}}
	r, err := finishDoctor(DoctorReport{}, warm, nil)
	if err != nil || !r.SessionVerified || r.RemoteListenerOpen || r.SessionID != "a" {
		t.Fatal("cold listener hid working session")
	}
	listener := DoctorReport{RemoteListenerOpen: true}
	r, err = finishDoctor(listener, Response{}, coded("ios_ota_not_running", "unavailable", nil))
	if err != nil || r.SessionVerified || r.SessionCheck != "ios_ota_not_running" {
		t.Fatal("standalone listener claimed a session")
	}
	for _, cause := range []error{nil, coded("rsd_identity_mismatch", "wrong phone", nil), coded("session_busy", "busy", nil)} {
		r, err = finishDoctor(listener, Response{}, cause)
		if err == nil || r.SessionVerified {
			t.Fatal("TCP accept masked probe failure")
		}
	}
}
