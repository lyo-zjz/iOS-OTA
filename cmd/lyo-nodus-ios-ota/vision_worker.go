package main

import (
	"context"
	"encoding/binary"
	"encoding/json"
	"io"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/zjz-connect/ios-ota/internal/linkcore"
)

// One process owns the live session's model state and scratch space.
// It never opens a profile or a display.
const visionWorkerFlag = "--vision-worker"
const liveModel = "PP-OCRv6 Small"

type recognitionStage string

func (s recognitionStage) Error() string { return string(s) }

type visionReply struct {
	Items        []element
	NeuralEngine bool
	CPU          time.Duration
	Peak         int64
	Failed       recognitionStage `json:",omitempty"`
}

func validPlane(w, h int) bool {
	return w > 0 && h > 0 && w <= 8192 && h <= 8192 && w*h <= 16<<20
}

// Pipe payloads are tightly packed luminance rows. No images are encoded
// or written to a file. End the process on any failed recognition.
func serveVision(in io.Reader, out io.Writer) error {
	enc := json.NewEncoder(out)
	var buf []byte
	for {
		var dims [2]uint32
		if err := binary.Read(in, binary.BigEndian, &dims); err != nil {
			if err == io.EOF {
				return nil
			}
			return errVision
		}
		w, h := int(dims[0]), int(dims[1])
		if !validPlane(w, h) {
			return errVision
		}
		if cap(buf) < w*h {
			buf = make([]byte, w*h)
		}
		buf = buf[:w*h]
		if _, err := io.ReadFull(in, buf); err != nil {
			return errVision
		}
		var o observation
		if err := o.scan(nil, buf, w); err != nil {
			return enc.Encode(visionReply{Failed: liveModelStage()})
		}
		cpu, peak := processUsage()
		if err := enc.Encode(visionReply{Items: o.Items, CPU: cpu, Peak: peak, NeuralEngine: liveNeuralEngine()}); err != nil {
			return err
		}
	}
}

type visionWorker struct {
	ctx          context.Context
	path         string
	mu           sync.Mutex // serialize shutdown with the single in-flight read
	cmd          *exec.Cmd
	input        io.WriteCloser
	replies      *json.Decoder
	plane        []byte
	spent        time.Duration
	cpu, peak    atomic.Int64
	restarts     atomic.Uint64
	neuralEngine atomic.Bool
}

func (v *visionWorker) computeUnits() string {
	if v.neuralEngine.Load() {
		return "cpuAndNeuralEngine"
	}
	return "cpuOnly"
}

func (v *visionWorker) command() (*exec.Cmd, error) {
	path, err := filepath.Abs(v.path)
	if err != nil {
		return nil, err
	}
	root := os.Getenv("LYO_NODUS_IOS_OTA_RUNTIME_ROOT")
	if root == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			return nil, err
		}
		root = filepath.Join(home, "Library", "Application Support", linkcore.ServiceName)
	}
	cmd := exec.CommandContext(v.ctx, path, "control", visionWorkerFlag)
	cmd.Dir = filepath.Join(root, "control", "pp-ocrv6-small")
	cmd.Env = []string{"HOME=" + os.Getenv("HOME"), "TMPDIR=" + os.TempDir()}
	return cmd, nil
}

func (v *visionWorker) start() error {
	cmd, err := v.command()
	if err != nil {
		return err
	}
	in, err := cmd.StdinPipe()
	if err != nil {
		return err
	}
	out, err := cmd.StdoutPipe()
	if err != nil {
		in.Close()
		return err
	}
	if err := cmd.Start(); err != nil {
		return err
	}
	v.cmd, v.input, v.replies = cmd, in, json.NewDecoder(out)
	if err := v.check(); err != nil {
		v.reap()
		return err
	}
	return nil
}

func (v *visionWorker) record(cpu time.Duration, peak int64) {
	v.cpu.Store(int64(v.spent + cpu))
	v.peak.Store(max(v.peak.Load(), peak))
}

func (v *visionWorker) reap() {
	if v.cmd == nil {
		return
	}
	_ = v.cmd.Process.Kill()
	_ = v.cmd.Wait()
	if state := v.cmd.ProcessState; state != nil {
		v.spent += state.UserTime() + state.SystemTime()
		v.record(0, state.SysUsage().(*syscall.Rusage).Maxrss)
	}
	v.cmd, v.input, v.replies = nil, nil, nil
}

func (v *visionWorker) close() {
	v.mu.Lock()
	defer v.mu.Unlock()
	v.reap()
}

func (v *visionWorker) restart() error {
	v.mu.Lock()
	defer v.mu.Unlock()
	if v.ctx.Err() != nil || v.cmd != nil {
		return errVision
	}
	v.restarts.Add(1)
	return v.start()
}

func (v *visionWorker) read(s *imageSample, band textBand, preview bool) error {
	v.mu.Lock()
	defer v.mu.Unlock()
	if v.ctx.Err() != nil {
		return errStale
	}
	if v.cmd == nil {
		return errVision
	}
	if err := v.exchange(s, band, preview, 2*time.Second); err != nil {
		v.reap()
		return errVision
	}
	return nil
}

func (v *visionWorker) exchange(s *imageSample, b textBand, preview bool, timeout time.Duration) error {
	w, h := s.screen.Width, s.screen.Height
	if !validPlane(w, h) || !(0 <= b.top && b.top < b.bottom && b.bottom <= 1) {
		return errVision
	}
	if preview && w > 768 {
		w, h = 768, h*768/w
	}
	y0, y1 := int(math.Floor(b.top*float64(h))), int(math.Ceil(b.bottom*float64(h)))
	if y1 <= y0 {
		return errVision
	}
	if cap(v.plane) < w*h {
		v.plane = make([]byte, w*h)
	}
	if !s.luma(v.plane[:w*h], w, h) {
		return errVision
	}
	// Killing just this child interrupts a blocked pipe or a stuck native
	// framework call. Never leave a timer pointing at a replacement worker.
	process := v.cmd.Process
	timer := time.AfterFunc(timeout, func() { _ = process.Kill() })
	defer timer.Stop()
	if binary.Write(v.input, binary.BigEndian, [2]uint32{uint32(w), uint32(y1 - y0)}) != nil {
		return errVision
	}
	if _, err := v.input.Write(v.plane[y0*w : y1*w]); err != nil {
		return errVision
	}
	var r visionReply
	err := v.replies.Decode(&r)
	if !timer.Stop() {
		return recognitionStage("worker_timeout")
	}
	if r.Failed != "" {
		return r.Failed
	}
	if err != nil || r.Items == nil {
		return recognitionStage("worker_response")
	}
	v.record(r.CPU, r.Peak)
	v.neuralEngine.Store(r.NeuralEngine)
	// Restore full portrait coordinates using the actual rounded crop.
	for i := range r.Items {
		box := &r.Items[i].Bounds
		box[1] = (float64(y0) + box[1]*float64(y1-y0)) / float64(h)
		box[3] *= float64(y1-y0) / float64(h)
	}
	s.screen.Items = r.Items
	return nil
}
