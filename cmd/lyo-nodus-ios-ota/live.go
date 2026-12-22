package main

import (
	"context"
	"sync/atomic"
	"time"

	"golang.org/x/sys/unix"
)

// The only pixels shared across goroutines belong to an explicitly retained
// imageSample. State and notifications hold text and a small luma grid.
type screenUpdate struct {
	Phase   string        `json:"phase"`
	ShiftY  float64       `json:"shift_y,omitempty"`
	Region  *rect         `json:"region,omitempty"`
	Tracked *trackedLabel `json:"tracked,omitempty"`
	*observation
}

type liveFeed struct {
	display     *videoDisplay
	worker      *visionWorker
	generation  uint64
	initialCPU  time.Duration
	readOnly    bool
	settledOnly bool
	pictures    bool
	updates     chan screenUpdate
	stopped     chan struct{}
	stable      atomic.Pointer[observation]
	focus       atomic.Pointer[controlFocus]
	spelling    atomic.Bool
	tapRelease  atomic.Pointer[time.Time]
	tapFrames   <-chan struct{}
	target      atomic.Pointer[selector]

	sampled, full, regional           atomic.Uint64
	discarded, failed, moves, settled atomic.Uint64
}

func (c *controller) startLive(ctx context.Context, readOnly bool, worker *visionWorker) {
	c.live = &liveFeed{
		display: &c.display, generation: c.generation, worker: worker, readOnly: readOnly, settledOnly: c.feedback != "",
		pictures: c.pictures != nil,
		updates:  make(chan screenUpdate, 1), stopped: make(chan struct{}), tapFrames: c.tapFrames,
	}
	c.live.initialCPU, _, _ = c.live.usage()
	go c.live.run(ctx)
}

// One producer. Replace an unread update rather than queueing out-of-date
// states behind a slow client. Input receipts never go through this channel.
func (l *liveFeed) notify(event screenUpdate) {
	select {
	case <-l.updates:
	default:
	}
	l.updates <- event
}

func (l *liveFeed) stats() map[string]any {
	codec, decoded, hardware, receiver := l.display.decoderStats()
	stats := map[string]any{
		"codec": codec, "decoded": decoded, "hardware_decode": hardware,
		"sampled": l.sampled.Load(), "full": l.full.Load(), "regional": l.regional.Load(),
		"discarded": l.discarded.Load(), "failed": l.failed.Load(),
		"moves": l.moves.Load(), "settled": l.settled.Load(),
	}
	if receiver.ElapsedMS > 0 {
		stats["video"] = receiver
	}
	if l.worker != nil {
		stats["worker_restarts"] = l.worker.restarts.Load()
		stats["live_model"] = liveModel
		stats["live_compute_units"] = l.worker.computeUnits()
	}
	if cpu, client, worker := l.usage(); client > 0 {
		stats["cpu_us"] = cpu.Microseconds()
		stats["stream_cpu_us"] = (cpu - l.initialCPU).Microseconds()
		stats["client_peak_rss_bytes"] = client
		stats["worker_peak_rss_bytes"] = worker
		stats["peak_rss_bytes"] = client + worker
	}
	return stats
}

func (l *liveFeed) usage() (time.Duration, int64, int64) {
	cpu, client := processUsage()
	var worker int64
	if l.worker != nil {
		cpu += time.Duration(l.worker.cpu.Load())
		worker = l.worker.peak.Load()
	}
	return cpu, client, worker
}

func processUsage() (time.Duration, int64) {
	var usage unix.Rusage
	if unix.Getrusage(unix.RUSAGE_SELF, &usage) != nil {
		return 0, 0
	}
	return time.Duration(usage.Utime.Nano() + usage.Stime.Nano()), usage.Maxrss
}

// Refresh the evidence on the latest picture even if no frame arrived while
// the client was thinking. Sender confirmations cannot satisfy an after gate.
func (l *liveFeed) read(after time.Time) (*observation, error) {
	s, err := l.checkedSample(after)
	if err != nil {
		return nil, err
	}
	s.release()
	return &s.screen, nil
}

// Keep the validated pixels and their revision together. The caller owns
// one buffer until it finishes reading text or encoding a preview.
func (l *liveFeed) checkedSample(after time.Time) (*imageSample, error) {
	known := l.stable.Load()
	if known == nil || known.Generation != l.generation || known.focus != l.focus.Load() {
		return nil, errStale
	}
	s, err := l.display.sample(l.generation)
	if err != nil {
		return nil, err
	}
	if !s.screen.Received.After(after) || s.screen.Frame < known.Frame || l.stable.Load() != known {
		s.release()
		return nil, errStale
	}
	s.screen.limitTo(known.focus)
	if _, changed := changes(known, &s.screen); changed {
		s.release()
		return nil, errStale
	}
	s.screen.Revision = known.Revision
	s.screen.Items = known.Items
	return s, nil
}

const (
	liveInterval   = 50 * time.Millisecond
	quietPeriod    = 100 * time.Millisecond
	visionInterval = 250 * time.Millisecond
)

type livePass struct {
	screen  *observation // nil for worker preparation, which owns no frame
	band    textBand
	moving  bool
	recheck bool
	target  *selector
	err     error
}

// Spread the cost of previews across the stream. Leave headroom for a
// settled read and input. A busy decoder cannot starve the incoming rows.
type previewBudget struct {
	last time.Time
	cpu  time.Duration
}

func (b previewBudget) available(now time.Time, cpu time.Duration) bool {
	elapsed := now.Sub(b.last)
	return elapsed >= 500*time.Millisecond || (cpu-b.cpu)*7 <= elapsed
}

// Only the observation loop mutates this state. Recognition cannot block
// ingestion, screen invalidation, or the owner's stop request.
type liveLoop struct {
	*liveFeed
	last, base                        *observation
	started, changed, announced, next time.Time
	shift                             int
	travel                            int
	budget                            previewBudget
	label                             *labelTrack
	check                             *labelCheck
	busy, needsWorker                 bool
	done                              chan livePass
}

func (l *liveFeed) run(ctx context.Context) {
	ticker := time.NewTicker(liveInterval)
	defer close(l.stopped)
	defer l.stable.Store(nil)
	defer ticker.Stop()
	loop := liveLoop{liveFeed: l, done: make(chan livePass, 1)}
	if l.settledOnly && ctx.Err() == nil {
		loop.sample(time.Now())
	}
	for ctx.Err() == nil {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			loop.sample(time.Now())
		case <-l.tapFrames:
			if l.tapRelease.Load() != nil {
				loop.sample(time.Now())
			}
		case pass := <-loop.done:
			loop.complete(pass)
		}
	}
}

// For feedback, use the first unchanged sample to start OCR. The remaining
// quiet time can run concurrently with recognition, never with publication.
func (p *liveLoop) recognitionDue(now time.Time) bool {
	if p.settledOnly {
		return now.Sub(p.changed) >= liveInterval
	}
	return now.Sub(p.changed) >= quietPeriod
}

// Consume at most one early read per acknowledged local tap. A sender
// report, pre-release frame or unchanged screen cannot claim this slot.
func (p *liveLoop) earlyRead(now, received time.Time) bool {
	if !p.settledOnly || !p.changed.Equal(now) {
		return false
	}
	at := p.tapRelease.Load()
	return at != nil && received.After(*at) && p.tapRelease.CompareAndSwap(at, nil)
}

func (p *liveLoop) sample(now time.Time) {
	focus := p.focus.Load()
	if p.last != nil && p.last.focus != focus {
		p.stable.Store(nil)
		p.last, p.base = nil, nil
		p.next = time.Time{}
	}
	var seq uint64
	if p.last != nil {
		seq = p.last.Frame
		// A quiet screen can stop producing pictures. Resample it when the
		// settled read becomes due, even if only a sender report arrived.
		if !p.busy && !p.needsWorker && p.stable.Load() == nil && !now.Before(p.next) && p.recognitionDue(now) {
			seq = 0
		}
	}
	s, err := p.display.sampleAfter(p.generation, seq)
	if err != nil {
		if p.last != nil {
			p.stable.Store(nil)
			p.notify(screenUpdate{Phase: "stale", observation: &observation{Generation: p.generation}})
			p.last, p.base = nil, nil
			p.label, p.check = nil, nil
			p.shift = 0
		}
		return
	}
	if s != nil {
		s.screen.limitTo(focus)
		defer func() {
			if s != nil {
				s.release()
			}
		}()
		if p.last == nil || p.last.Frame != s.screen.Frame {
			p.sampled.Add(1)
			p.track(now, &s.screen)
		}
	}
	if p.last == nil || p.busy || p.stable.Load() != nil || now.Before(p.next) || p.spelling.Load() {
		return
	}
	if p.needsWorker {
		// Warm the next worker independently from the observation budget.
		// Acquire a fresh image only after its bilingual check succeeds.
		p.busy = true
		done, worker := p.done, p.worker
		go func() { done <- livePass{err: worker.restart()} }()
		return
	}
	if s == nil {
		return
	}
	early := p.earlyRead(now, s.screen.Received)
	moving := !early && !p.recognitionDue(now)
	quietAt := p.changed.Add(quietPeriod)
	target := p.target.Load()
	band := fullScreen
	recheck := false
	var cpu time.Duration
	if moving {
		if p.readOnly || p.shift == 0 || now.Sub(p.started) < visionInterval {
			return
		}
		cpu, _, _ = p.usage()
		band, recheck = p.check.region(target, p.travel)
		if !recheck && !p.budget.available(now, cpu) {
			return
		}
	}

	// Transfer the sampled pixel buffer once. Copy the observation because
	// a notification can still reference it while recognition adds text.
	// The settled result and every new input recheck the latest picture.
	frame := *s
	s = nil
	if moving {
		if !recheck {
			band = enteringBand(p.travel)
		}
		p.budget = previewBudget{now, cpu}
	} else if !p.readOnly && p.base != nil {
		changed, diff := changes(p.base, &frame.screen)
		if diff {
			band = changed.includeLines(p.base.Items)
		}
	}
	if band == fullScreen {
		p.full.Add(1)
	} else {
		p.regional.Add(1)
	}
	p.next = now.Add(visionInterval)
	if early {
		p.next = quietAt
	}
	p.check = nil
	p.travel = 0
	p.busy = true
	// The one completion slot can outlive the loop without retaining the session.
	done := p.done
	readOnly := p.readOnly
	worker := p.worker
	go func() {
		var err error
		if readOnly {
			err = frame.recognize()
		} else {
			err = worker.read(&frame, band, moving && !recheck)
		}
		frame.release()
		if remaining := time.Until(quietAt); p.settledOnly && err == nil && remaining > 0 {
			select {
			case <-p.stopped:
				return
			case <-time.After(remaining):
			}
		}
		done <- livePass{screen: &frame.screen, band: band, moving: moving, recheck: recheck, target: target, err: err}
	}()
}

func (p *liveLoop) track(now time.Time, cur *observation) {
	prev := p.last
	p.last = cur
	region, diff := changes(prev, cur)
	if !diff {
		if known := p.stable.Load(); known != nil {
			region, diff = changes(known, cur)
		}
		if !diff {
			return
		}
	}
	if known := p.stable.Swap(nil); prev == nil || known != nil {
		p.started = now
		p.announced = time.Time{}
		p.travel = 0
		p.label = newTrack(p.target.Load(), known, 0)
	}
	p.changed = now
	p.shift = 0
	// A feedback client needs the final row positions. Keep invalidating
	// stale targets during motion without running unused scroll previews.
	if p.settledOnly {
		return
	}
	if prev != nil && prev.Width == cur.Width && prev.Height == cur.Height && region.bottom-region.top > .24 {
		p.shift = verticalShift(&prev.grid, &cur.grid)
	}
	if p.shift != 0 {
		p.moves.Add(1)
		if p.travel*p.shift < 0 {
			p.travel = 0
			p.check = nil
		}
		p.travel = max(-rows, min(rows, p.travel+p.shift))
	} else {
		p.check = nil
	}
	var tracked *trackedLabel
	if p.label != nil {
		tracked = p.label.advance(p.target.Load(), cur, p.shift)
		if tracked == nil {
			p.label = nil
			p.announced = time.Time{}
		}
	}
	if now.Sub(p.announced) >= 150*time.Millisecond {
		p.announced = now
		box := region.region()
		p.notify(screenUpdate{Phase: "moving", ShiftY: float64(p.shift) / rows, Region: &box, Tracked: tracked, observation: cur})
	}
}

func (p *liveLoop) observeLabel(pass livePass) {
	target := p.target.Load()
	if target == nil || target != pass.target {
		return
	}
	item, err := pass.screen.unique(*target)
	if err == errMissing {
		// The entering band need not include a label already being tracked.
		return
	}
	p.announced = time.Time{}
	p.label, p.check = nil, nil
	if err != nil {
		return
	}
	p.label = newTrack(target, pass.screen, p.travel)
	if p.label == nil && !pass.recheck {
		p.check = &labelCheck{target, item.Bounds}
	}
}

func (p *liveLoop) complete(pass livePass) {
	p.busy = false
	o := pass.screen
	if o == nil {
		p.needsWorker = pass.err != nil
		if p.needsWorker {
			p.next = time.Now().Add(time.Second)
		}
		return
	}
	if pass.err != nil && p.worker != nil {
		p.needsWorker = true
		p.next = time.Time{}
		p.budget = previewBudget{}
	}
	if pass.err == errStale || p.last == nil || o.focus != p.focus.Load() || o.focus != p.last.focus || p.last.Width != o.Width || p.last.Height != o.Height {
		p.discarded.Add(1)
		return
	}
	if pass.err != nil {
		p.failed.Add(1)
		p.stable.Store(nil)
		p.base = nil
		p.label, p.check = nil, nil
		p.notify(screenUpdate{Phase: "unavailable", observation: &observation{Generation: p.generation}})
		return
	}
	if pass.moving {
		if time.Since(p.changed) < quietPeriod && o.fresh() {
			p.observeLabel(pass)
			box := pass.band.region()
			p.notify(screenUpdate{Phase: "partial", Region: &box, observation: o})
		} else {
			p.discarded.Add(1)
		}
		return
	}
	// The device may already have replaced the picture during recognition.
	current, err := p.display.sample(p.generation)
	if err != nil {
		p.discarded.Add(1)
		return
	}
	current.release()
	current.screen.limitTo(o.focus)
	if _, changed := changes(o, &current.screen); changed || time.Since(p.changed) < quietPeriod {
		p.discarded.Add(1)
		return
	}
	items := o.Items
	if pass.band != fullScreen {
		if p.base == nil {
			p.discarded.Add(1)
			return
		}
		items, err = pass.band.update(p.base.Items, o.Items)
		if err != nil {
			p.base = nil
			p.failed.Add(1)
			p.notify(screenUpdate{Phase: "unavailable", observation: &observation{Generation: p.generation}})
			return
		}
	}
	current.screen.Items = o.focus.elements(items)
	p.label, p.check = nil, nil
	current.screen.Revision = p.settled.Add(1)
	current.screen.settledAt = time.Now()
	p.base = &current.screen
	if p.settledOnly {
		// A verified transition ends this read's cooldown. A new transition
		// must establish its own quiet period before publication.
		p.next = time.Time{}
	}
	p.stable.Store(p.base)
	p.notify(screenUpdate{Phase: "settled", observation: p.base})
}
