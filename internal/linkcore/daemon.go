package linkcore

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net"
	"os"
	"sync"
	"time"

	"github.com/danielpaulus/go-ios/ios/testmanagerd"
	"github.com/google/uuid"
)

const (
	StateWaiting      = "waiting_for_listener"
	StateConnecting   = "connecting"
	StateActive       = "active"
	StateRecovering   = "recovering"
	StateInstalling   = "installing"
	StateUninstalling = "uninstalling"
	StateLost         = "session_lost"
	StateStopping     = "stopping"
)

type Daemon struct {
	location    *locationSession
	config      Config
	profilePath string
	socketPath  string
	openSession func(context.Context, Config) (sessionHandle, error)
	validateApp func(context.Context, string) (AppBundle, error)

	mu             sync.RWMutex
	operationMu    sync.Mutex
	state          string
	generation     uint64
	sessionID      string
	connectedAt    time.Time
	sessionLosses  uint64
	installCount   uint64
	uninstallCount uint64
	lastErrorCode  string
	session        sessionHandle
	endOperation   context.CancelCauseFunc
	cancel         context.CancelFunc
}

type sessionHandle interface {
	Services(context.Context) (Services, error)
	Tree(context.Context) (*ControlTree, error)
	Video(context.Context, VideoRequest, <-chan VideoAction, func(Response) error) (VideoStats, error)
	Swipe(context.Context, SwipeRequest) (SwipeReceipt, error)
	OpenLocation(context.Context) (locationDriver, error)
	Sample(context.Context, SampleRequest, func(SampleObservation) error) (SampleSummary, error)
	Screenshot(context.Context) ([]byte, error)
	RunTests(context.Context, TestRunRequest, io.Writer, string) ([]testmanagerd.TestSuite, error)
	Close() error
	Done() <-chan error
	Install(context.Context, AppBundle, func(int, string)) (*AppIdentity, error)
	ReadApp(context.Context, string) (*AppIdentity, error)
	Uninstall(context.Context, string) error
}

func NewDaemon(config Config, profilePath string) (*Daemon, error) {
	socketPath, err := SocketPath(profilePath)
	if err != nil {
		return nil, err
	}
	daemon := &Daemon{
		config:      config,
		profilePath: profilePath,
		socketPath:  socketPath,
		state:       StateWaiting,
		openSession: func(ctx context.Context, config Config) (sessionHandle, error) {
			return OpenSession(ctx, config)
		},
		validateApp: ValidateApp,
	}
	daemon.location = newLocationSession(func(ctx context.Context) (locationDriver, error) {
		session := daemon.currentSession()
		if session == nil {
			return nil, errors.New("phone tunnel is not active")
		}
		return session.OpenLocation(ctx)
	})
	return daemon, nil
}

func (d *Daemon) Snapshot() Snapshot {
	d.mu.RLock()
	defer d.mu.RUnlock()
	var status *Continuity
	if d.session != nil && d.sessionID != "" {
		status = &Continuity{SessionID: d.sessionID, ConnectedAt: d.connectedAt.UTC(), ConnectedMS: time.Since(d.connectedAt).Milliseconds()}
	}
	return Snapshot{
		Continuity:     status,
		State:          d.state,
		Generation:     d.generation,
		SessionLosses:  d.sessionLosses,
		InstallCount:   d.installCount,
		UninstallCount: d.uninstallCount,
		LastErrorCode:  d.lastErrorCode,
	}
}

func (d *Daemon) setState(state string, lastErrorCode string) {
	d.mu.Lock()
	d.state = state
	d.lastErrorCode = lastErrorCode
	d.mu.Unlock()
}

func (d *Daemon) currentSession() sessionHandle {
	d.mu.RLock()
	defer d.mu.RUnlock()
	return d.session
}

// The caller holds operationMu. Register cancellation under the lock
// that detaches the transport. Signalling loss cannot wait on the client
// that owns operationMu for the duration of its control session.
func (d *Daemon) bindOperation(parent context.Context) (context.Context, sessionHandle, func()) {
	ctx, cancel := context.WithCancelCause(parent)
	d.mu.Lock()
	session := d.session
	d.endOperation = cancel
	d.mu.Unlock()
	return ctx, session, func() {
		d.mu.Lock()
		d.endOperation = nil
		d.mu.Unlock()
		cancel(nil)
	}
}

func operationError(ctx context.Context, err error) error {
	if cause := context.Cause(ctx); errorCode(cause) == "session_lost" {
		return cause
	}
	return err
}

func (d *Daemon) establish(ctx context.Context) {
	d.operationMu.Lock()
	defer d.operationMu.Unlock()
	if d.currentSession() != nil || ctx.Err() != nil {
		return
	}
	d.setState(StateConnecting, "")
	connectCtx, cancel := context.WithTimeout(ctx, d.config.ConnectTimeout())
	session, err := d.openSession(connectCtx, d.config)
	cancel()
	if err != nil {
		code := errorCode(err)
		d.setState(StateWaiting, code)
		if code != "remote_pairing_cold" && code != "route_unavailable" {
			slog.Warn(ServiceName+" acquisition failed", "errorCode", code)
		}
		return
	}
	d.mu.Lock()
	d.session = session
	d.sessionID = uuid.NewString()
	d.connectedAt = time.Now()
	d.generation++
	d.state = StateActive
	d.lastErrorCode = ""
	generation := d.generation
	d.mu.Unlock()
	slog.Info(ServiceName+" session active", "generation", generation)
}

func (d *Daemon) loseSession(generation uint64, err error) {
	d.mu.Lock()
	if d.session == nil || d.generation != generation {
		d.mu.Unlock()
		return
	}
	session := d.session
	d.session = nil
	if d.endOperation != nil {
		d.endOperation(coded("session_lost", "operation lost its RemotePairing session", nil))
	}
	d.state = StateLost
	d.lastErrorCode = "session_lost"
	d.sessionLosses++
	d.mu.Unlock()
	d.location.lost()
	if session != nil {
		_ = session.Close()
	}
	slog.Warn(ServiceName+" outer tunnel stopped", "generation", generation, "error", err)
}

func waitContext(ctx context.Context, duration time.Duration) bool {
	timer := time.NewTimer(duration)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-timer.C:
		return true
	}
}

func reacquireDelay(code string, previous, limit time.Duration) time.Duration {
	switch code {
	case "remote_pairing_cold", "route_unavailable":
		if previous == 0 {
			return min(limit, 250*time.Millisecond)
		}
		return min(limit, previous*2)
	default:
		return limit
	}
}

func (d *Daemon) connectionLoop(ctx context.Context) {
	var retry time.Duration
	for ctx.Err() == nil {
		if d.currentSession() == nil {
			d.setState(StateWaiting, d.Snapshot().LastErrorCode)
			d.establish(ctx)
			if d.currentSession() == nil {
				retry = reacquireDelay(d.Snapshot().LastErrorCode, retry, d.config.RetryInterval())
				if !waitContext(ctx, retry) {
					return
				}
			} else {
				retry = 0
			}
			continue
		}
		session := d.currentSession()
		generation := d.Snapshot().Generation
		select {
		case <-ctx.Done():
			return
		case err, ok := <-session.Done():
			if ctx.Err() != nil {
				return
			}
			if !ok && err == nil {
				err = errors.New("outer userspace tunnel stopped")
			}
			d.loseSession(generation, err)
		}
	}
}

func (d *Daemon) beginMutation(generation uint64, state string) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.generation != generation {
		return coded("session_lost", "request belongs to a previous connection", nil)
	}
	if d.session == nil {
		return coded("session_not_active", "daemon is waiting for a usable RemotePairing listener", nil)
	}
	d.state, d.lastErrorCode = state, ""
	return nil
}

func (d *Daemon) finishMutation(generation uint64, state string, err error) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.session == nil || d.generation != generation {
		return coded("session_lost", "check the installed app before another request", err)
	}
	if err != nil {
		d.state, d.lastErrorCode = StateRecovering, "service_unresponsive"
		slog.Warn(ServiceName+" app operation failed", "generation", generation, "operation", state, "errorCode", errorCode(err))
		return err
	}
	if state == StateInstalling {
		d.installCount++
	} else {
		d.uninstallCount++
	}
	d.state, d.lastErrorCode = StateActive, ""
	return nil
}

func (d *Daemon) install(ctx context.Context, appPath string, progress func(int, string)) (*AppIdentity, error) {
	generation := d.Snapshot().Generation
	validationCtx, validationCancel := context.WithTimeout(ctx, 30*time.Second)
	app, err := d.validateApp(validationCtx, appPath)
	validationCancel()
	if err != nil {
		return nil, err
	}
	d.operationMu.Lock()
	defer d.operationMu.Unlock()
	ctx, session, release := d.bindOperation(ctx)
	defer release()
	if err := d.beginMutation(generation, StateInstalling); err != nil {
		return nil, err
	}
	installCtx, cancel := context.WithTimeout(ctx, d.config.InstallTimeout())
	defer cancel()
	installed, err := session.Install(installCtx, app, progress)
	if err == nil {
		err = verifyInstalledApp(app.AppIdentity, installed)
	}
	if err = d.finishMutation(generation, StateInstalling, err); err != nil {
		return nil, err
	}
	return installed, nil
}

func (d *Daemon) readApp(ctx context.Context, bundleIdentifier string) (*AppIdentity, error) {
	if !d.operationMu.TryLock() {
		return nil, coded("operation_busy", "another phone operation is in progress", nil)
	}
	defer d.operationMu.Unlock()
	ctx, session, release := d.bindOperation(ctx)
	defer release()
	if session == nil {
		return nil, coded("session_not_active", "daemon is waiting for a usable RemotePairing listener", nil)
	}
	readCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	app, err := session.ReadApp(readCtx, bundleIdentifier)
	if err = operationError(ctx, err); err != nil {
		return nil, err
	}
	return app, nil
}

func (d *Daemon) uninstall(ctx context.Context, bundleIdentifier string) error {
	generation := d.Snapshot().Generation
	d.operationMu.Lock()
	defer d.operationMu.Unlock()
	ctx, session, release := d.bindOperation(ctx)
	defer release()
	if err := d.beginMutation(generation, StateUninstalling); err != nil {
		return err
	}
	uninstallCtx, cancel := context.WithTimeout(ctx, d.config.InstallTimeout())
	defer cancel()
	err := session.Uninstall(uninstallCtx, bundleIdentifier)
	return d.finishMutation(generation, StateUninstalling, err)
}

func (d *Daemon) handleConnection(ctx context.Context, connection net.Conn) {
	defer connection.Close()
	request, input, err := readRequest(connection)
	if err != nil {
		_ = writeOneResponse(connection, errorResponse(err))
		return
	}
	if err := validateCommand(request); err != nil {
		_ = writeOneResponse(connection, errorResponse(err))
		return
	}
	encoder := &safeEncoder{encoder: jsonEncoder(connection)}
	switch request.Command {
	case "video":
		d.serveVideo(ctx, connection, input, *request.Video)
	case "sample", "swipe":
		operationCtx, cancel := context.WithCancel(ctx)
		defer cancel()
		go func() { _, _ = io.Copy(io.Discard, connection); cancel() }()
		send := func(response Response) error {
			_ = connection.SetWriteDeadline(time.Now().Add(10 * time.Second))
			return encoder.Encode(response)
		}
		if !d.operationMu.TryLock() {
			_ = send(errorResponse(coded("session_busy", "another operation owns the device session", nil)))
			return
		}
		defer d.operationMu.Unlock()
		operationCtx, session, release := d.bindOperation(operationCtx)
		defer release()
		if session == nil {
			_ = send(errorResponse(coded("session_not_active", "no active RemotePairing session", nil)))
			return
		}
		generation := d.Snapshot().Generation
		if request.Command == "swipe" {
			receipt, err := session.Swipe(operationCtx, *request.Swipe)
			err = operationError(operationCtx, err)
			result := Response{OK: true, Final: true, Event: "swipe_sent"}
			if request.Swipe.Check {
				result.Event = "swipe_ready"
			}
			if err != nil {
				result = errorResponse(err)
			}
			result.Swipe = &receipt
			result.Generation = generation
			_ = send(result)
			return
		}
		summary, err := session.Sample(operationCtx, *request.Sample, func(obs SampleObservation) error {
			return send(Response{OK: true, Event: "sample", Observation: &obs, Generation: generation})
		})
		err = operationError(operationCtx, err)
		result := Response{OK: true, Final: true, Event: "sampling_finished"}
		if err != nil {
			result = errorResponse(err)
		}
		result.Summary = &summary
		result.Generation = generation
		_ = send(result)
	case "run-tests":
		testCtx, cancel := context.WithCancel(ctx)
		defer cancel()
		// The client sends exactly one request. EOF means its owner cancelled or
		// disconnected; cancel this test without tearing down the pairing tunnel.
		go func() { _, _ = io.Copy(io.Discard, connection); cancel() }()
		_ = connection.SetWriteDeadline(time.Now().Add(10 * time.Second))
		if err := encoder.Encode(Response{OK: true, Event: "tests_started", State: d.Snapshot().State}); err != nil {
			return
		}
		result, err := d.runTests(testCtx, *request.TestRun)
		if err != nil {
			result = errorResponse(err)
		}
		_ = connection.SetWriteDeadline(time.Now().Add(10 * time.Second))
		_ = encoder.Encode(result)
	case "screenshot":
		result, err := d.screenshot(ctx)
		if err != nil {
			_ = encoder.Encode(errorResponse(err))
			return
		}
		_ = connection.SetWriteDeadline(time.Now().Add(10 * time.Second))
		if err := encoder.Encode(result); err == nil {
			_, _ = connection.Write(result.ScreenshotPNG)
		}
	case "services", "tree":
		operation, cancel := context.WithCancel(ctx)
		defer cancel()
		go func() { _, _ = io.Copy(io.Discard, input); cancel() }()
		_ = connection.SetWriteDeadline(time.Now().Add(20 * time.Second))
		_ = encoder.Encode(d.inspect(operation, request.Command))
	case "location":
		_ = encoder.Encode(d.locationCommand(*request.Location))
	case "status":
		_ = encoder.Encode(snapshotResponse(d.Snapshot()))
	case "app-read":
		app, err := d.readApp(ctx, request.BundleIdentifier)
		if err != nil {
			_ = encoder.Encode(errorResponse(err))
			return
		}
		_ = encoder.Encode(Response{OK: true, Final: true, Event: "app_read", AppReadback: &AppReadback{App: app}, ObservedAt: time.Now().UTC().Format(time.RFC3339Nano)})
	case "stop":
		_ = encoder.Encode(Response{OK: true, Final: true, Event: "stopping", State: StateStopping})
		if d.cancel != nil {
			d.cancel()
		}
	case "install":
		_ = encoder.Encode(Response{OK: true, Final: false, Event: "accepted", State: d.Snapshot().State})
		app, err := d.install(ctx, request.AppPath, func(percent int, status string) {
			_ = encoder.Encode(Response{OK: true, Final: false, Event: "progress", Percent: percent, Status: status})
		})
		if err != nil {
			_ = encoder.Encode(errorResponse(err))
			return
		}
		snapshot := d.Snapshot()
		_ = encoder.Encode(Response{
			OK:           true,
			Final:        true,
			Event:        "installed",
			State:        snapshot.State,
			Generation:   snapshot.Generation,
			InstallCount: snapshot.InstallCount,
			AppReadback:  &AppReadback{App: app},
			ObservedAt:   time.Now().UTC().Format(time.RFC3339Nano),
		})
	case "uninstall":
		_ = encoder.Encode(Response{OK: true, Final: false, Event: "accepted", State: d.Snapshot().State})
		if err := d.uninstall(ctx, request.BundleIdentifier); err != nil {
			_ = encoder.Encode(errorResponse(err))
			return
		}
		snapshot := d.Snapshot()
		_ = encoder.Encode(Response{
			OK:             true,
			Final:          true,
			Event:          "uninstalled",
			State:          snapshot.State,
			Generation:     snapshot.Generation,
			UninstallCount: snapshot.UninstallCount,
		})
	}
}

func jsonEncoder(connection net.Conn) *json.Encoder {
	return json.NewEncoder(connection)
}

func (d *Daemon) Serve(parent context.Context) error {
	ctx, cancel := context.WithCancel(parent)
	d.cancel = cancel
	defer cancel()
	if d.config.Location != nil {
		server, err := startLocationHTTPS(ctx, *d.config.Location, d.location, func() bool { return d.currentSession() != nil })
		if err != nil {
			return err
		}
		defer server.Close()
	}
	listener, err := prepareUnixListener(d.socketPath)
	if err != nil {
		return err
	}
	defer func() {
		_ = listener.Close()
		_ = os.Remove(d.socketPath)
	}()
	go d.location.pulse(ctx)
	go d.connectionLoop(ctx)
	go func() {
		<-ctx.Done()
		_ = listener.Close()
	}()
	slog.Info(ServiceName + " daemon listening")
	for {
		connection, err := listener.Accept()
		if err != nil {
			if ctx.Err() != nil || errors.Is(err, net.ErrClosed) {
				break
			}
			return coded("control_socket_failed", "control socket accept failed", err)
		}
		go d.handleConnection(ctx, connection)
	}
	d.setState(StateStopping, "")
	<-d.location.done

	d.operationMu.Lock()
	if session := d.currentSession(); session != nil {
		_ = session.Close()
		d.mu.Lock()
		d.session = nil
		d.mu.Unlock()
	}
	d.operationMu.Unlock()
	return nil
}
