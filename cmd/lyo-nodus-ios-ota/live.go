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
	Phase  string  `json:"phase"`
	ShiftY float64 `json:"shift_y,omitempty"`
	Region *rect   `json:"region,omitempty"`
	*observation
}

type liveFeed struct {
	display    *videoDisplay
	generation uint64
	initialCPU time.Duration
	readOnly   bool
	updates    chan screenUpdate
	stopped    chan struct{}
	stable     atomic.Pointer[observation]

	sampled, full, regional           atomic.Uint64
	discarded, failed, moves, settled atomic.Uint64
}

func (c *controller) startLive(ctx context.Context, readOnly bool) {
	cpu, _ := processUsage()
	c.live = &liveFeed{
		display: &c.display, generation: c.generation, initialCPU: cpu, readOnly: readOnly,
		updates: make(chan screenUpdate, 1), stopped: make(chan struct{}),
	}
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
	codec, decoded, hardware := l.display.decoderStats()
	stats := map[string]any{
		"codec": codec, "decoded": decoded, "hardware_decode": hardware,
		"sampled": l.sampled.Load(), "full": l.full.Load(), "regional": l.regional.Load(),
		"discarded": l.discarded.Load(), "failed": l.failed.Load(),
		"moves": l.moves.Load(), "settled": l.settled.Load(),
	}
	if cpu, rss := processUsage(); rss > 0 {
		stats["cpu_us"] = cpu.Microseconds()
		stats["stream_cpu_us"] = (cpu - l.initialCPU).Microseconds()
		stats["peak_rss_bytes"] = rss
	}
	return stats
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
	known := l.stable.Load()
	if known == nil {
		return nil, errStale
	}
	s, err := l.display.sample(l.generation)
	if err != nil {
		return nil, err
	}
	s.release()
	if !s.screen.Received.After(after) || s.screen.Frame < known.Frame || l.stable.Load() != known {
		return nil, errStale
	}
	if _, changed := changes(known, &s.screen); changed {
		return nil, errStale
	}
	s.screen.Revision = known.Revision
	s.screen.Items = known.Items
	return &s.screen, nil
}

const (
	liveInterval   = 50 * time.Millisecond
	quietPeriod    = 100 * time.Millisecond
	visionInterval = 250 * time.Millisecond
)

type livePass struct {
	screen *observation
	band   textBand
	moving bool
	err    error
}

// Spread the cost of previews across the stream. Leave headroom for a
// settled read and input. Never wait more than two seconds on this budget.
type previewBudget struct {
	last time.Time
	cpu  time.Duration
}

func (b previewBudget) available(now time.Time, cpu time.Duration) bool {
	elapsed := now.Sub(b.last)
	return elapsed >= 2*time.Second || (cpu-b.cpu)*7 <= elapsed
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
	busy                              bool
	done                              chan livePass
}

func (l *liveFeed) run(ctx context.Context) {
	ticker := time.NewTicker(liveInterval)
	defer close(l.stopped)
	defer l.stable.Store(nil)
	defer ticker.Stop()
	loop := liveLoop{liveFeed: l, done: make(chan livePass, 1)}
	for ctx.Err() == nil {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			loop.sample(time.Now())
		case pass := <-loop.done:
			loop.complete(pass)
		}
	}
}

func (p *liveLoop) sample(now time.Time) {
	var seq uint64
	if p.last != nil {
		seq = p.last.Frame
	}
	s, err := p.display.sampleAfter(p.generation, seq)
	if err != nil {
		if p.last != nil {
			p.stable.Store(nil)
			p.notify(screenUpdate{Phase: "stale", observation: &observation{Generation: p.generation}})
			p.last, p.base = nil, nil
			p.shift = 0
		}
		return
	}
	if s != nil {
		p.sampled.Add(1)
		p.track(now, &s.screen)
		s.release()
	}
	if p.last == nil || p.busy || p.stable.Load() != nil || now.Before(p.next) {
		return
	}
	moving := now.Sub(p.changed) < quietPeriod
	var cpu time.Duration
	if moving {
		if p.readOnly || p.shift == 0 || now.Sub(p.started) < visionInterval {
			return
		}
		cpu, _ = processUsage()
		if !p.budget.available(now, cpu) {
			return
		}
	}

	// Acquire pixels only for the one pass that can start now. Check the
	// source again to avoid treating a newly arriving transition as settled.
	frame, err := p.display.sample(p.generation)
	if err != nil {
		return
	}
	if frame.screen.Frame != p.last.Frame {
		if _, diff := changes(p.last, &frame.screen); diff {
			frame.release()
			return
		}
	}
	band := fullScreen
	if moving {
		band = enteringBand(p.travel)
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
	p.travel = 0
	p.busy = true
	// A native Vision call can finish after stop. Its retained buffer and
	// this one completion slot outlive the loop without retaining the session.
	done := p.done
	readOnly := p.readOnly
	go func() {
		var err error
		if readOnly {
			err = frame.recognize()
		} else {
			err = frame.screen.recognizeLive(frame.pixels, band, moving)
		}
		frame.release()
		done <- livePass{&frame.screen, band, moving, err}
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
	if prev == nil || p.stable.Swap(nil) != nil {
		p.started = now
		p.announced = time.Time{}
		p.travel = 0
	}
	p.changed = now
	p.shift = 0
	if prev != nil && prev.Width == cur.Width && prev.Height == cur.Height && region.bottom-region.top > .24 {
		p.shift = verticalShift(&prev.grid, &cur.grid)
	}
	if p.shift != 0 {
		p.moves.Add(1)
		if p.travel*p.shift < 0 {
			p.travel = 0
		}
		p.travel = max(-rows, min(rows, p.travel+p.shift))
	}
	if now.Sub(p.announced) >= 150*time.Millisecond {
		p.announced = now
		box := region.region()
		p.notify(screenUpdate{Phase: "moving", ShiftY: float64(p.shift) / rows, Region: &box, observation: cur})
	}
}

func (p *liveLoop) complete(pass livePass) {
	p.busy = false
	o := pass.screen
	if p.last == nil || p.last.Width != o.Width || p.last.Height != o.Height {
		p.discarded.Add(1)
		return
	}
	if pass.err != nil {
		p.failed.Add(1)
		p.next = time.Now().Add(time.Second)
		p.notify(screenUpdate{Phase: "unavailable", observation: &observation{Generation: p.generation}})
		return
	}
	if pass.moving {
		if time.Since(p.changed) < quietPeriod && o.fresh() {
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
	current.screen.Items = items
	current.screen.Revision = p.settled.Add(1)
	p.base = &current.screen
	p.stable.Store(p.base)
	p.notify(screenUpdate{Phase: "settled", observation: p.base})
}
