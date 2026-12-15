package linkcore

import (
	"context"
	"errors"
	"io"
	"net"
	"os"
	"path/filepath"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/danielpaulus/go-ios/ios/testmanagerd"
)

type fakeSession struct {
	services     func(context.Context) (Services, error)
	video        func(context.Context, VideoRequest, <-chan VideoAction, func(Response) error) (VideoStats, error)
	swipe        func(context.Context, SwipeRequest) (SwipeReceipt, error)
	sample       func(context.Context, SampleRequest, func(SampleObservation) error) (SampleSummary, error)
	runTests     func(context.Context, TestRunRequest, io.Writer, string) ([]testmanagerd.TestSuite, error)
	screenshot   func(context.Context) ([]byte, error)
	closed       atomic.Int32
	done         chan error
	install      func(context.Context, AppBundle, func(int, string)) error
	uninstall    func(context.Context, string) error
	readApp      func(context.Context, string) (*AppIdentity, error)
	installedApp *AppIdentity
}

func (s *fakeSession) Tree(context.Context) (*ControlTree, error) { return &ControlTree{}, nil }

func (s *fakeSession) Services(ctx context.Context) (Services, error) {
	if s.services != nil {
		return s.services(ctx)
	}
	return Services{Video: true, Touch: true}, nil
}

func (s *fakeSession) OpenLocation(context.Context) (locationDriver, error) {
	return nil, errors.New("location is not configured in this fixture")
}

func (s *fakeSession) RunTests(ctx context.Context, request TestRunRequest, log io.Writer, attachments string) ([]testmanagerd.TestSuite, error) {
	if s.runTests != nil {
		return s.runTests(ctx, request, log, attachments)
	}
	return nil, nil
}

func (s *fakeSession) Video(ctx context.Context, request VideoRequest, input <-chan VideoAction, emit func(Response) error) (VideoStats, error) {
	return s.video(ctx, request, input, emit)
}

func (s *fakeSession) Swipe(ctx context.Context, request SwipeRequest) (SwipeReceipt, error) {
	return s.swipe(ctx, request)
}

func (s *fakeSession) Sample(ctx context.Context, r SampleRequest, emit func(SampleObservation) error) (SampleSummary, error) {
	if s.sample != nil {
		return s.sample(ctx, r, emit)
	}
	return SampleSummary{}, nil
}

func (s *fakeSession) Screenshot(ctx context.Context) ([]byte, error) {
	if s.screenshot != nil {
		return s.screenshot(ctx)
	}
	return nil, nil
}

func (s *fakeSession) Close() error {
	s.closed.Add(1)
	return nil
}

func (s *fakeSession) Done() <-chan error {
	return s.done
}

func (s *fakeSession) Install(ctx context.Context, app AppBundle, progress func(int, string)) (*AppIdentity, error) {
	if s.install != nil {
		if err := s.install(ctx, app, progress); err != nil {
			return nil, err
		}
	}
	if s.installedApp != nil {
		return s.installedApp, nil
	}
	return &app.AppIdentity, nil
}

func (s *fakeSession) ReadApp(ctx context.Context, bundleIdentifier string) (*AppIdentity, error) {
	if s.readApp != nil {
		return s.readApp(ctx, bundleIdentifier)
	}
	return nil, nil
}

func (s *fakeSession) Uninstall(ctx context.Context, bundleIdentifier string) error {
	if s.uninstall != nil {
		return s.uninstall(ctx, bundleIdentifier)
	}
	return nil
}

func testDaemon(t *testing.T) *Daemon {
	t.Helper()
	config, profilePath := testConfig(t)
	daemon, err := NewDaemon(config, profilePath)
	if err != nil {
		t.Fatal(err)
	}
	return daemon
}

func TestDaemonEstablishesAndDropsOnlyOuterFailedSession(t *testing.T) {
	daemon := testDaemon(t)
	session := &fakeSession{done: make(chan error, 1)}
	var opens atomic.Int32
	daemon.openSession = func(context.Context, Config) (sessionHandle, error) {
		if opens.Add(1) > 1 {
			return nil, coded("remote_pairing_cold", "listener closed", nil)
		}
		return session, nil
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan struct{})
	go func() {
		daemon.connectionLoop(ctx)
		close(done)
	}()
	deadline := time.Now().Add(time.Second)
	for daemon.Snapshot().State != StateActive {
		if time.Now().After(deadline) {
			t.Fatal("daemon did not establish session")
		}
		time.Sleep(time.Millisecond)
	}
	session.done <- errors.New("transport closed")
	for daemon.Snapshot().SessionLosses != 1 {
		if time.Now().After(deadline) {
			t.Fatal("daemon did not record outer session loss")
		}
		time.Sleep(time.Millisecond)
	}
	if got := daemon.Snapshot(); got.Generation != 1 {
		t.Fatalf("lost snapshot = %#v", got)
	}
	if got := session.closed.Load(); got != 1 {
		t.Fatalf("close count = %d, want 1", got)
	}
	cancel()
	<-done
}

func TestDaemonClassifiesColdAcquisition(t *testing.T) {
	daemon := testDaemon(t)
	daemon.openSession = func(context.Context, Config) (sessionHandle, error) {
		return nil, coded("remote_pairing_cold", "listener closed", nil)
	}
	daemon.establish(context.Background())
	if got := daemon.Snapshot(); got.State != StateWaiting || got.LastErrorCode != "remote_pairing_cold" || got.Generation != 0 {
		t.Fatalf("snapshot = %#v", got)
	}
}

func TestDaemonSerializesInstalls(t *testing.T) {
	daemon := testDaemon(t)
	daemon.validateApp = func(context.Context, string) (AppBundle, error) {
		return AppBundle{Path: "/tmp/Test.app", AppIdentity: AppIdentity{BundleIdentifier: "one.example.test", Version: "1.2", Build: "3"}}, nil
	}
	var running atomic.Int32
	var maximum atomic.Int32
	session := &fakeSession{install: func(_ context.Context, _ AppBundle, progress func(int, string)) error {
		current := running.Add(1)
		for {
			previous := maximum.Load()
			if current <= previous || maximum.CompareAndSwap(previous, current) {
				break
			}
		}
		progress(50, "Installing")
		time.Sleep(20 * time.Millisecond)
		running.Add(-1)
		return nil
	}}
	daemon.session = session
	daemon.state = StateActive

	results := make(chan error, 2)
	for range 2 {
		go func() {
			_, err := daemon.install(context.Background(), "/tmp/Test.app", func(int, string) {})
			results <- err
		}()
	}
	for range 2 {
		if err := <-results; err != nil {
			t.Fatal(err)
		}
	}
	if got := maximum.Load(); got != 1 {
		t.Fatalf("maximum concurrent installs = %d, want 1", got)
	}
	if got := daemon.Snapshot(); got.State != StateActive || got.InstallCount != 2 {
		t.Fatalf("snapshot = %#v", got)
	}
}

func TestDaemonSerializesInstallAndUninstall(t *testing.T) {
	daemon := testDaemon(t)
	daemon.validateApp = func(context.Context, string) (AppBundle, error) {
		return AppBundle{Path: "/tmp/Test.app", AppIdentity: AppIdentity{BundleIdentifier: "one.example.test", Version: "1.2", Build: "3"}}, nil
	}
	var running atomic.Int32
	var maximum atomic.Int32
	operation := func() {
		current := running.Add(1)
		for {
			previous := maximum.Load()
			if current <= previous || maximum.CompareAndSwap(previous, current) {
				break
			}
		}
		time.Sleep(20 * time.Millisecond)
		running.Add(-1)
	}
	session := &fakeSession{
		install: func(context.Context, AppBundle, func(int, string)) error {
			operation()
			return nil
		},
		uninstall: func(context.Context, string) error {
			operation()
			return nil
		},
	}
	daemon.session = session
	daemon.state = StateActive

	results := make(chan error, 2)
	go func() {
		_, err := daemon.install(context.Background(), "/tmp/Test.app", func(int, string) {})
		results <- err
	}()
	go func() {
		results <- daemon.uninstall(context.Background(), "one.example.test")
	}()
	for range 2 {
		if err := <-results; err != nil {
			t.Fatal(err)
		}
	}
	if got := maximum.Load(); got != 1 {
		t.Fatalf("maximum concurrent lifecycle operations = %d, want 1", got)
	}
	if got := daemon.Snapshot(); got.State != StateActive || got.InstallCount != 1 || got.UninstallCount != 1 {
		t.Fatalf("snapshot = %#v", got)
	}
}

func TestDaemonRetainsSessionWhenInstallServiceFails(t *testing.T) {
	daemon := testDaemon(t)
	daemon.validateApp = func(context.Context, string) (AppBundle, error) {
		return AppBundle{Path: "/tmp/Test.app", AppIdentity: AppIdentity{BundleIdentifier: "one.example.test", Version: "1.2", Build: "3"}}, nil
	}
	session := &fakeSession{
		install: func(context.Context, AppBundle, func(int, string)) error {
			return coded("install_failed", "transfer stalled", context.DeadlineExceeded)
		},
	}
	daemon.session = session
	daemon.state = StateActive
	daemon.generation = 1

	if _, err := daemon.install(context.Background(), "/tmp/Test.app", func(int, string) {}); errorCode(err) != "install_failed" {
		t.Fatalf("install error = %v, want install_failed", err)
	}
	if got := daemon.Snapshot(); got.State != StateRecovering || got.LastErrorCode != "service_unresponsive" || got.Generation != 1 {
		t.Fatalf("recovering snapshot = %#v", got)
	}
	if got := session.closed.Load(); got != 0 {
		t.Fatalf("close count after install timeout = %d, want 0", got)
	}
	if daemon.currentSession() != session {
		t.Fatal("failed install discarded the warm outer session")
	}
}

func TestDaemonRetainsSessionWhenUninstallServiceFails(t *testing.T) {
	daemon := testDaemon(t)
	session := &fakeSession{
		uninstall: func(context.Context, string) error {
			return coded("uninstall_failed", "removal stalled", context.DeadlineExceeded)
		},
	}
	daemon.session = session
	daemon.state = StateActive
	daemon.generation = 1

	if err := daemon.uninstall(context.Background(), "one.example.test"); errorCode(err) != "uninstall_failed" {
		t.Fatalf("uninstall error = %v, want uninstall_failed", err)
	}
	if got := daemon.Snapshot(); got.State != StateRecovering || got.LastErrorCode != "service_unresponsive" || got.Generation != 1 {
		t.Fatalf("recovering snapshot = %#v", got)
	}
	if got := session.closed.Load(); got != 0 {
		t.Fatalf("close count after uninstall timeout = %d, want 0", got)
	}
	if daemon.currentSession() != session {
		t.Fatal("failed uninstall discarded the warm outer session")
	}
}

func TestDaemonServeControlSocketLifecycle(t *testing.T) {
	daemon := testDaemon(t)
	session := &fakeSession{}
	daemon.openSession = func(context.Context, Config) (sessionHandle, error) {
		return session, nil
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	served := make(chan error, 1)
	go func() { served <- daemon.Serve(ctx) }()

	deadline := time.Now().Add(2 * time.Second)
	for {
		if info, err := os.Stat(daemon.socketPath); err == nil {
			if got := info.Mode().Perm(); got != 0o600 {
				t.Fatalf("socket mode = %#o, want 0600", got)
			}
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("control socket did not appear")
		}
		time.Sleep(5 * time.Millisecond)
	}
	for daemon.Snapshot().State != StateActive {
		if time.Now().After(deadline) {
			t.Fatal("daemon did not establish its test session")
		}
		time.Sleep(5 * time.Millisecond)
	}

	var responses []Response
	callCtx, callCancel := context.WithTimeout(context.Background(), time.Second)
	defer callCancel()
	if err := Call(callCtx, daemon.profilePath, Request{Command: "status"}, func(response Response) {
		responses = append(responses, response)
	}); err != nil {
		t.Fatal(err)
	}
	if len(responses) != 1 || !responses[0].Final || responses[0].Event != "status" {
		t.Fatalf("responses = %#v", responses)
	}
	responses = nil
	if err := Call(callCtx, daemon.profilePath, Request{
		Command:          "uninstall",
		BundleIdentifier: "one.example.test",
	}, func(response Response) {
		responses = append(responses, response)
	}); err != nil {
		t.Fatal(err)
	}
	if len(responses) != 2 || responses[0].Event != "accepted" ||
		!responses[1].Final || responses[1].Event != "uninstalled" ||
		responses[1].UninstallCount != 1 {
		t.Fatalf("uninstall responses = %#v", responses)
	}
	if err := Call(callCtx, daemon.profilePath, Request{Command: "stop"}, nil); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-served:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("daemon did not stop")
	}
	if _, err := os.Stat(daemon.socketPath); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("socket still exists: %v", err)
	}
	if got := session.closed.Load(); got != 1 {
		t.Fatalf("close count = %d, want 1", got)
	}
}

func TestPrepareUnixListenerRejectsLiveOwner(t *testing.T) {
	directory, err := os.MkdirTemp("/tmp", "ios-ota-listener-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(directory) })
	socketPath := filepath.Join(directory, "ios-ota.sock")
	listener, err := prepareUnixListener(socketPath)
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	if _, err := prepareUnixListener(socketPath); errorCode(err) != "ios_ota_already_running" {
		t.Fatalf("error = %v, want ios_ota_already_running", err)
	}
}

func TestReacquireDelayCapsAndClassifies(t *testing.T) {
	for _, code := range []string{"remote_pairing_cold", "route_unavailable"} {
		var interval time.Duration
		for _, expected := range []time.Duration{250, 500, 1000, 2000, 4000, 5000, 5000} {
			interval = reacquireDelay(code, interval, 5*time.Second)
			if interval != expected*time.Millisecond {
				t.Fatalf("%s scheduled at %v", code, interval)
			}
		}
	}
	if reacquireDelay("pair_verify_failed", 0, 5*time.Second) != 5*time.Second {
		t.Fatal("unwanted identity retries")
	}
	for err, code := range map[error]string{
		&net.OpError{Op: "dial", Err: syscall.ECONNREFUSED}: "remote_pairing_cold",
		context.DeadlineExceeded:                            "route_unavailable", syscall.EHOSTUNREACH: "route_unavailable",
		errors.New("pair verification failed"): "pair_verify_failed",
	} {
		if got := errorCode(classifyTunnelError(err)); got != code {
			t.Fatalf("%v: %s", err, got)
		}
	}
}

func TestDisconnectCannotReviveOrResubmitMutation(t *testing.T) {
	for _, stage := range []string{"validation", "install", "uninstall"} {
		t.Run(stage, func(t *testing.T) {
			d := testDaemon(t)
			ctx, stop := context.WithTimeout(t.Context(), 2*time.Second)
			defer stop()
			active := make(chan struct{})
			resume := make(chan struct{})
			first := &fakeSession{}
			d.session = first
			d.generation = 9
			d.validateApp = func(context.Context, string) (AppBundle, error) {
				if stage == "validation" {
					close(active)
					<-resume
				}
				return AppBundle{AppIdentity: AppIdentity{BundleIdentifier: "test.bundle", Build: "2", Version: "1.0"}}, nil
			}
			waitLost := func(ctx context.Context) error {
				close(active)
				<-ctx.Done()
				if errorCode(context.Cause(ctx)) != "session_lost" {
					t.Error("operation did not receive transport loss")
				}
				return nil // Even a late success must never replace the loss.
			}
			first.install = func(ctx context.Context, _ AppBundle, _ func(int, string)) error { return waitLost(ctx) }
			first.uninstall = func(ctx context.Context, _ string) error { return waitLost(ctx) }
			done := make(chan error, 1)
			go func() {
				if stage == "uninstall" {
					done <- d.uninstall(ctx, "test.bundle")
					return
				}
				_, err := d.install(ctx, "test.app", func(int, string) {})
				done <- err
			}()
			select {
			case <-active:
			case <-ctx.Done():
				t.Fatal("did not reach mutation")
			}
			d.loseSession(9, io.EOF)
			if stage == "validation" {
				d.openSession = func(context.Context, Config) (sessionHandle, error) {
					return &fakeSession{install: func(context.Context, AppBundle, func(int, string)) error {
						t.Error("moved to new generation")
						return nil
					}}, nil
				}
				d.establish(ctx)
				close(resume)
			}
			if err := <-done; errorCode(err) != "session_lost" {
				t.Fatal(err)
			}
			s := d.Snapshot()
			if s.InstallCount != 0 || s.UninstallCount != 0 || s.SessionLosses != 1 || (stage != "validation" && s.State != StateLost) || (stage == "validation" && s.State != StateActive) {
				t.Fatal("lost mutation changed session state")
			}
		})
	}
}
