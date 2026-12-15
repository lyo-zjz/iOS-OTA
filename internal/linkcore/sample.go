package linkcore

import (
	"context"
	"fmt"
	"math"
	"sync/atomic"
	"time"

	"github.com/danielpaulus/go-ios/ios"
	"github.com/danielpaulus/go-ios/ios/appservice"
	dtx "github.com/danielpaulus/go-ios/ios/dtx_codec"
	"github.com/danielpaulus/go-ios/ios/nskeyedarchiver"
)

type SampleRequest struct {
	Launch           bool   `json:"launch,omitempty"`
	Metric           string `json:"metric"`
	BundleIdentifier string `json:"bundle_identifier,omitempty"`
	DurationSeconds  int    `json:"duration_seconds"`
}

type SampleObservation struct {
	At                     time.Time `json:"at"`
	Metric                 string    `json:"metric"`
	PID                    uint64    `json:"pid,omitempty"`
	CPUPercent             *float64  `json:"cpu_percent,omitempty"`
	PhysicalFootprintBytes *uint64   `json:"physical_footprint_bytes,omitempty"`
	FPS                    *float64  `json:"frames_per_second,omitempty"`
	Event                  string    `json:"event,omitempty"`
	Name                   string    `json:"name,omitempty"`
	State                  string    `json:"state,omitempty"`
	ConnectionSerial       *uint64   `json:"connection_serial,omitempty"`
	ReceivedBytes          *uint64   `json:"received_bytes,omitempty"`
	SentBytes              *uint64   `json:"sent_bytes,omitempty"`
}

type SampleSummary struct {
	SampleRequest
	PID             uint64  `json:"pid,omitempty"`
	Count           int     `json:"observations"`
	CPUReadings     int     `json:"cpu_readings,omitempty"`
	CoverageSeconds float64 `json:"first_to_last_seconds"`
	ElapsedSeconds  float64 `json:"elapsed_seconds"`
	Dropped         uint64  `json:"dropped_messages"`
}

var channelsByMetric = map[string]string{"process": "sysmontap", "fps": "graphics.opengl", "notifications": "mobilenotifications", "network": "networking"}

func validateSample(r *SampleRequest) error {
	if r == nil || channelsByMetric[r.Metric] == "" || r.DurationSeconds < 1 || r.DurationSeconds > 1800 {
		return coded("sample_request_invalid", "select a metric and duration from 1 to 1800 seconds", nil)
	}
	if (r.Metric == "process" && !validBundleIdentifier(r.BundleIdentifier)) || (r.Metric != "process" && (r.BundleIdentifier != "" || r.Launch)) {
		return coded("sample_request_invalid", "only process sampling accepts and requires an app identifier", nil)
	}
	return nil
}

type receivedSample struct {
	at      time.Time
	message dtx.Message
}
type sampleInbox struct {
	messages chan receivedSample
	dropped  atomic.Uint64
}

func (i *sampleInbox) Dispatch(m dtx.Message) {
	select {
	case i.messages <- receivedSample{time.Now(), m}:
	default:
		i.dropped.Add(1)
	}
}

type sampleServiceDispatcher struct {
	conn  *dtx.Connection
	inbox *sampleInbox
}

func (d sampleServiceDispatcher) Dispatch(m dtx.Message) {
	dtx.SendAckIfNeeded(d.conn, m)
	d.inbox.Dispatch(m)
}

// Only a bundle identifier crosses this boundary. No arguments, launch
// environment or automatic termination of the existing app.
func launchInstalled(ctx context.Context, device ios.DeviceEntry, bundle string) (uint64, error) {
	if !validBundleIdentifier(bundle) {
		return 0, errInvalidInput
	}
	apps, err := appservice.NewWithContext(ctx, device)
	if err != nil {
		return 0, coded("launch_unavailable", "could not open the paired app service", err)
	}
	defer apps.Close()
	pid, err := apps.LaunchApp(bundle, []any{}, map[string]any{}, map[string]any{}, false)
	if err != nil || pid <= 0 {
		return 0, coded("launch_unconfirmed", "the device did not confirm the app launch", err)
	}
	return uint64(pid), nil
}

func (s *Session) Sample(ctx context.Context, r SampleRequest, emit func(SampleObservation) error) (summary SampleSummary, err error) {
	summary.SampleRequest = r
	if err := validateSample(&r); err != nil {
		return summary, err
	}
	setup, cancel := context.WithTimeout(ctx, 25*time.Second)
	defer cancel()
	device, err := s.captureDevice(setup)
	if err != nil {
		return summary, err
	}
	if r.Launch {
		if _, err := launchInstalled(setup, device, r.BundleIdentifier); err != nil {
			return summary, err
		}
	}
	const service = "com.apple.instruments.dtservicehub"
	if device.Rsd.GetPort(service) == 0 {
		return summary, coded("sample_service_unavailable", "the paired device does not advertise Instruments", nil)
	}
	inbox := &sampleInbox{messages: make(chan receivedSample, 256)}
	conn, err := dtx.NewTunnelConnectionWithDispatcher(ctx, device, service, inbox)
	if err != nil {
		return summary, coded("sample_service_unavailable", "could not open Instruments on the active tunnel", err)
	}
	defer conn.Close()
	stop := context.AfterFunc(ctx, func() { _ = conn.Close() })
	defer stop()
	dispatcher := sampleServiceDispatcher{conn, inbox}
	conn.AddDefaultChannelReceiver(dispatcher)
	open := func(name string) (*dtx.Channel, error) {
		return conn.RequestChannelIdentifierContext(setup, "com.apple.instruments.server.services."+name, dispatcher)
	}
	var control *dtx.Channel
	if r.Metric == "process" {
		control, err = open("processcontrol")
		if err != nil {
			return summary, coded("sample_service_unavailable", "could not open process control", err)
		}
		summary.PID, err = resolveSamplePID(setup, control, r.BundleIdentifier)
		if err != nil {
			return summary, err
		}
	}
	channel, err := open(channelsByMetric[r.Metric])
	if err != nil {
		return summary, coded("sample_service_unavailable", "could not open "+r.Metric+" service", err)
	}
	switch r.Metric {
	case "process":
		_, err = channel.MethodCallWithContext(setup, "setConfig:", map[string]any{"ur": 1000, "bm": 0, "procAttrs": []any{"pid", "cpuUsage", "physFootprint"}, "sysAttrs": []any{"physMemSize"}, "cpuUsage": true, "physFootprint": true, "sampleInterval": 1000000000})
		if err == nil {
			err = channel.MethodCallAsync("start")
		}
	case "fps":
		_, err = channel.MethodCallWithContext(setup, "startSamplingAtTimeInterval:", 1)
	case "network":
		err = channel.MethodCallAsync("startMonitoring")
	case "notifications":
		_, err = channel.MethodCallWithContext(setup, "setApplicationStateNotificationsEnabled:", true)
	}
	if err != nil {
		return summary, coded("sample_start_failed", "could not start "+r.Metric+" sampling", err)
	}
	started := time.Now()
	timer := time.NewTimer(time.Duration(r.DurationSeconds) * time.Second)
	defer timer.Stop()
	defer func() { summary.Dropped = inbox.dropped.Load(); summary.ElapsedSeconds = time.Since(started).Seconds() }()
	var first time.Time
	warmup := r.Metric == "process"
	for {
		select {
		case <-ctx.Done():
			return summary, coded("sample_cancelled", "sampling cancelled", ctx.Err())
		case <-conn.Closed():
			return summary, coded("sample_connection_lost", "the Instruments service disconnected during sampling", conn.Err())
		case <-timer.C:
			if (r.Metric == "process" && summary.CPUReadings == 0) || (r.Metric == "fps" && summary.Count == 0) {
				return summary, coded("sample_no_observations", "the device returned no usable "+r.Metric+" observations", nil)
			}
			if control != nil {
				verify, cancel := context.WithTimeout(ctx, 4*time.Second)
				pid, err := resolveSamplePID(verify, control, r.BundleIdentifier)
				cancel()
				if err != nil || pid != summary.PID {
					return summary, coded("sample_process_changed", "the original process could not be confirmed at the end of the sample", err)
				}
			}
			return summary, nil
		case msg := <-inbox.messages:
			obs, ok := decodeSample(r.Metric, summary.PID, msg.message)
			if !ok {
				continue
			}
			if warmup {
				warmup = false
				obs.CPUPercent = nil
			}
			obs.At = msg.at.UTC()
			obs.Metric = r.Metric
			if err := emit(obs); err != nil {
				return summary, coded("sample_client_disconnected", "sampling client disconnected", err)
			}
			if first.IsZero() {
				first = msg.at
			}
			summary.Count++
			if obs.CPUPercent != nil {
				summary.CPUReadings++
			}
			summary.CoverageSeconds = msg.at.Sub(first).Seconds()
		}
	}
}

func resolveSamplePID(ctx context.Context, c *dtx.Channel, bundle string) (uint64, error) {
	msg, err := c.MethodCallWithContext(ctx, "processIdentifierForBundleIdentifier:", bundle)
	if err != nil {
		return 0, coded("sample_pid_unavailable", "could not look up the app process", err)
	}
	if len(msg.Payload) > 0 {
		if pid, ok := sampleInteger(msg.Payload[0]); ok && pid > 0 {
			return pid, nil
		}
	}
	return 0, coded("sample_app_not_running", "the selected app has no running process", nil)
}

func sampleInteger(v any) (uint64, bool) {
	switch n := v.(type) {
	case uint64:
		return n, true
	case uint32:
		return uint64(n), true
	case int:
		if n >= 0 {
			return uint64(n), true
		}
	case int64:
		if n >= 0 {
			return uint64(n), true
		}
	}
	return 0, false
}
func sampleNumber(v any) (float64, bool) {
	if i, ok := sampleInteger(v); ok {
		return float64(i), true
	}
	n, ok := v.(float64)
	return n, ok && n >= 0 && !math.IsInf(n, 0) && !math.IsNaN(n)
}

func decodeSample(metric string, pid uint64, msg dtx.Message) (SampleObservation, bool) {
	var o SampleObservation
	if len(msg.Payload) == 0 {
		return o, false
	}
	switch metric {
	case "process":
		frames, _ := msg.Payload[0].([]any)
		for _, frame := range frames {
			row, _ := frame.(map[string]any)
			processes, _ := row["Processes"].(map[string]any)
			values, _ := processes[fmt.Sprintf("uint64{%d}", pid)].([]any)
			if len(values) != 3 {
				continue
			}
			id, ok := sampleInteger(values[0])
			if !ok || id != pid {
				continue
			}
			cpu, cpuOK := sampleNumber(values[1])
			mem, memOK := sampleInteger(values[2])
			if !memOK {
				continue
			}
			o.PID = pid
			if cpuOK {
				o.CPUPercent = &cpu
			}
			o.PhysicalFootprintBytes = &mem
			return o, true
		}
	case "fps":
		row, _ := msg.Payload[0].(map[string]any)
		fps, ok := sampleNumber(row["CoreAnimationFramesPerSecond"])
		o.FPS = &fps
		return o, ok
	case "network":
		parts, _ := msg.Payload[0].([]any)
		if len(parts) != 2 {
			return o, false
		}
		kind, ok := sampleInteger(parts[0])
		data, _ := parts[1].([]any)
		if !ok {
			return o, false
		}
		switch kind {
		case 0:
			if len(data) >= 2 {
				o.Name, _ = data[1].(string)
				o.Event = "interface"
				return o, o.Name != ""
			}
		case 1:
			if len(data) >= 7 {
				id, ok := sampleInteger(data[3])
				serial, valid := sampleInteger(data[6])
				o.PID = id
				o.ConnectionSerial = &serial
				o.Event = "connection"
				return o, ok && valid
			}
		case 2:
			if len(data) >= 10 {
				rx, a := sampleInteger(data[1])
				tx, b := sampleInteger(data[3])
				serial, c := sampleInteger(data[9])
				o.ReceivedBytes = &rx
				o.SentBytes = &tx
				o.ConnectionSerial = &serial
				o.Event = "traffic"
				return o, a && b && c
			}
		}
	case "notifications":
		if msg.Payload[0] != "applicationStateNotification:" {
			return o, false
		}
		args := msg.Auxiliary.GetArguments()
		if len(args) == 0 {
			return o, false
		}
		archive, _ := args[0].([]byte)
		if len(archive) == 0 {
			return o, false
		}
		values, err := nskeyedarchiver.Unarchive(archive)
		if err != nil || len(values) == 0 {
			return o, false
		}
		row, _ := values[0].(map[string]any)
		o.Name, _ = row["appName"].(string)
		o.State, _ = row["state_description"].(string)
		o.PID, _ = sampleInteger(row["pid"])
		return o, o.Name != "" && o.State != ""
	}
	return o, false
}
