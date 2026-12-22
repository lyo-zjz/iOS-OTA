package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"path/filepath"
	"strconv"
	"sync/atomic"
	"time"
	"unicode/utf8"

	"github.com/zjz-connect/ios-ota/internal/linkcore"
)

type rpcRequest struct {
	previous *navigationLink
	Version  string          `json:"jsonrpc"`
	ID       json.RawMessage `json:"id"`
	Method   string          `json:"method"`
	Params   json.RawMessage `json:"params,omitempty"`
}

type rpcError struct {
	Code    int           `json:"code"`
	Message string        `json:"message"`
	Outcome string        `json:"outcome"`
	Data    *feedbackView `json:"data,omitempty"`
}

func notSent(code int, message string) *rpcError {
	return &rpcError{Code: code, Message: message, Outcome: "not_sent"}
}

type rpcReply struct {
	Version string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id"`
	Result  any             `json:"result,omitempty"`
	Error   *rpcError       `json:"error,omitempty"`
}

func requestKey(id json.RawMessage) (string, bool) {
	if len(id) == 0 || len(id) > 200 {
		return "", false
	}
	if id[0] == '"' {
		var key string
		err := json.Unmarshal(id, &key)
		return "s:" + key, err == nil && key != ""
	}
	n, err := strconv.ParseInt(string(id), 10, 64)
	return strconv.FormatInt(n, 10), err == nil
}

// Reject unknown keys, duplicate keys and explicit nulls before Go can merge
// objects or interpret a malformed argument as a default.
func jsonValue(d *json.Decoder, depth int) error {
	if depth > 5 {
		return errParams
	}
	token, err := d.Token()
	if err != nil || token == nil {
		return errParams
	}
	switch token {
	case json.Delim('{'):
		seen := map[string]bool{}
		for d.More() {
			k, e := d.Token()
			label, ok := k.(string)
			if e != nil || !ok || seen[label] || label == "" {
				return errParams
			}
			for _, c := range label {
				if (c < 'a' || c > 'z') && c != '_' {
					return errParams
				}
			}
			seen[label] = true
			if err := jsonValue(d, depth+1); err != nil {
				return err
			}
		}
	case json.Delim('['):
		for d.More() {
			if err := jsonValue(d, depth+1); err != nil {
				return err
			}
		}
	default:
		return nil
	}
	_, err = d.Token()
	return err
}

func strictObject(raw []byte, target any) bool {
	if len(raw) == 0 {
		return true
	}
	if raw[0] != '{' {
		return false
	}
	d := json.NewDecoder(bytes.NewReader(raw))
	d.DisallowUnknownFields()
	return d.Decode(target) == nil && d.Decode(new(any)) == io.EOF
}

func (c *controller) serve(ctx context.Context, in io.Reader, out *json.Encoder) error {
	var updates <-chan screenUpdate
	params := map[string]any{"generation": c.generation, "session_id": c.sessionID, "native": c.native, "live": c.live != nil}
	if c.live != nil {
		if c.pictures != nil {
			params["capture"] = "screenshots"
		} else {
			params["capture"] = "display"
		}
	}
	switch {
	case c.localExecution:
		params["mode"] = "local-execution"
		params["goals"] = []string{"locate", "open", "adjust", "navigate"}
	case c.live != nil:
		params["mode"] = "live"
	case c.native:
		params["mode"] = "native"
		if c.treeFeedback {
			params["feedback"] = "tree"
		}
	}
	if c.feedback != "" {
		params["feedback"] = c.feedback
		if view := c.nextView(ctx, 0, time.Time{}); view != nil {
			params["view"] = view
		}
	} else if c.live != nil {
		updates = c.live.updates
	}
	ready := map[string]any{"jsonrpc": "2.0", "method": "ready", "params": params}
	if err := out.Encode(ready); err != nil {
		return err
	}
	readerCtx, stop := context.WithCancel(ctx)
	defer stop()
	// An explicit stop or a closed input must interrupt even a multi-step
	// goal that is waiting on a new picture. The reader never sends input.
	work, interrupt := context.WithCancel(ctx)
	defer interrupt()
	// Keep reading linked navigation segments while a gesture is in flight.
	// A stop or EOF behind them must cancel the owner before another dispatch.
	var inFlight atomic.Int32
	window := 0
	if c.localExecution {
		window = maxRoute
	}
	lines := make(chan []byte, window)
	readErr := make(chan error, 1)
	go func() {
		defer close(lines)
		if c.localExecution {
			defer interrupt()
		}
		scan := bufio.NewScanner(in)
		scan.Buffer(make([]byte, 4096), 65537)
		for scan.Scan() {
			line := bytes.TrimSpace(scan.Bytes())
			if len(line) == 0 {
				continue
			}
			if c.localExecution {
				var req rpcRequest
				_ = json.Unmarshal(line, &req)
				if req.Method == "stop" {
					interrupt()
				} else if inFlight.Load() != 0 {
					// Only linked decisions can arrive ahead of a reply.
					// The owner validates the exact ID, schema and prior outcome.
					var link struct {
						After json.RawMessage `json:"after"`
					}
					if req.Method != "navigate" || json.Unmarshal(req.Params, &link) != nil || len(link.After) == 0 {
						readErr <- errors.New("unlinked_request")
						return
					}
				}
				if len(lines) == cap(lines) {
					readErr <- errors.New("control_queue_full")
					return
				}
				inFlight.Add(1)
			}
			select {
			case lines <- bytes.Clone(line):
			case <-readerCtx.Done():
				return
			}
		}
		readErr <- scan.Err()
	}()
	seen := map[string]bool{}
	for count := 0; count < 4096; {
		select {
		case <-ctx.Done():
			return nil
		case event := <-updates:
			if event.Tracked != nil && event.Tracked.target != c.live.target.Load() {
				event.Tracked = nil
			}
			if err := out.Encode(map[string]any{"jsonrpc": "2.0", "method": "screen", "params": event}); err != nil {
				return err
			}
		case line, ok := <-lines:
			if !ok {
				return <-readErr
			}
			count++
			reply, end := c.dispatch(work, line, seen)
			if c.localExecution {
				inFlight.Add(-1)
			}
			if err := out.Encode(reply); err != nil {
				return err
			}
			if end {
				return nil
			}
		}
	}
	return errors.New("request_limit")
}

var errMethod = errors.New("method_not_found")

func (c *controller) dispatch(ctx context.Context, line []byte, seen map[string]bool) (rpcReply, bool) {
	reply := rpcReply{Version: "2.0"}
	// Even an invalid request consumes the single-use continuation.
	req := rpcRequest{previous: c.continuation}
	c.continuation = nil
	if !utf8.Valid(line) || !json.Valid(line) {
		reply.Error = notSent(-32700, "parse_error")
		return reply, false
	}
	if jsonValue(json.NewDecoder(bytes.NewReader(line)), 0) != nil || !strictObject(line, &req) || req.Version != "2.0" || req.Method == "" {
		reply.Error = notSent(-32600, "invalid_request")
		return reply, false
	}
	key, valid := requestKey(req.ID)
	if !valid {
		reply.Error = notSent(-32600, "invalid_id")
		return reply, false
	}
	reply.ID = req.ID
	if seen[key] {
		reply.Error = notSent(-32600, "duplicate_id")
		return reply, false
	}
	seen[key] = true
	started := time.Now()
	var before uint64
	if c.feedback != "" {
		before = c.live.settled.Load()
	}
	result, err := c.execute(ctx, req)
	if err != nil {
		code := -32000
		switch err {
		case errParams:
			code = -32602
		case errMethod:
			code = -32601
		}
		reply.Error = notSent(code, err.Error())
		if err == errStale && c.feedback != "" {
			reply.Error.Data = c.nextView(ctx, 0, time.Time{})
		}
		return reply, false
	}
	if action, ok := result.(actionResult); ok && c.feedback != "" && (!action.releasedAt.IsZero() || action.Timing != nil) {
		finished := time.Now()
		var hold time.Duration
		if req.Method == "swipe" && !action.Verified {
			hold = visionInterval
		}
		if !action.releasedAt.IsZero() {
			action.View = c.settledView(ctx, before, action.releasedAt, hold)
		}
		if t := action.Timing; t != nil {
			t.ObservationMS = max(0, finished.Sub(started).Milliseconds()-t.TouchMS)
			t.FeedbackMS = time.Since(finished).Milliseconds()
		}
		action.ResponseMS = new(time.Since(started).Milliseconds())
		result = action
	}
	reply.Result = result
	return reply, req.Method == "stop"
}

type waitOptions struct {
	Timeout int `json:"timeout_ms,omitempty"`
}

func (w waitOptions) duration() (time.Duration, error) {
	if w.Timeout == 0 {
		return 5 * time.Second, nil
	}
	if w.Timeout < 100 || w.Timeout > 15000 {
		return 0, errParams
	}
	return time.Duration(w.Timeout) * time.Millisecond, nil
}

func (c *controller) execute(ctx context.Context, r rpcRequest) (any, error) {
	if ctx.Err() != nil && r.Method != "stop" {
		return nil, errStale
	}
	switch r.Method {
	case "locate", "open", "adjust", "navigate":
		if !c.localExecution || c.live == nil || c.feedback == "" {
			return nil, errMethod
		}
		return c.runGoal(ctx, r)
	case "track":
		var p struct {
			Text *string `json:"text,omitempty"`
		}
		if c.live == nil || c.live.readOnly || c.feedback != "" || !strictObject(r.Params, &p) {
			return nil, errParams
		}
		var target *selector
		if p.Text != nil {
			target = &selector{Text: *p.Text}
			if !target.valid() {
				return nil, errParams
			}
		}
		c.live.target.Store(target)
		return true, nil
	case "stats":
		if c.live == nil || !strictObject(r.Params, &struct{}{}) {
			return nil, errParams
		}
		return c.live.stats(), nil
	case "stop", "read", "tree":
		var options struct {
			Source string        `json:"source,omitempty"`
			Focus  *controlFocus `json:"focus,omitempty"`
		}
		if !strictObject(r.Params, &options) || options.Source != "" && (r.Method != "read" || !c.native || options.Source != "vision") {
			return nil, errParams
		}
		if f := options.Focus; f != nil {
			if r.Method != "read" || c.feedback == "" {
				return nil, errParams
			}
			if f.Anchor == "" && f.Area == nil && f.Heading == nil {
				f = nil
			} else if !f.valid() {
				return nil, errParams
			}
			c.setFocus(f)
		}
		if r.Method == "stop" {
			return true, nil
		}
		if options.Source == "vision" {
			return c.still(ctx, "")
		}
		if c.native || r.Method == "tree" {
			return c.nativeRead(ctx, time.Time{})
		}
		if c.feedback != "" {
			if view := c.nextView(ctx, 0, time.Time{}); view != nil {
				return view, nil
			}
			if c.feedback == "image" && ctx.Err() == nil {
				c.presented = nil
				if s, e := c.display.sample(c.generation); e == nil {
					defer s.release()
					if preview := s.feedbackView("image"); preview != nil {
						return preview, nil
					}
				}
			}
			return nil, errTimeout
		}
		return c.observe(ctx, time.Time{})
	case "find", "wait":
		var p struct {
			selector
			waitOptions
		}
		if !strictObject(r.Params, &p) || !p.valid() || r.Method == "find" && p.Timeout != 0 {
			return nil, errParams
		}
		if r.Method == "wait" {
			timeout, err := p.duration()
			if err != nil {
				return nil, err
			}
			o, match, err := c.wait(ctx, p.selector, time.Time{}, timeout)
			if err != nil {
				return nil, err
			}
			o.Items = []element{match}
			return o, nil
		}
		o, err := c.query(ctx, p.selector, time.Time{})
		if err != nil {
			return nil, err
		}
		o.Items = o.find(p.selector)
		return o, nil
	case "frame":
		var p struct {
			Output string `json:"output"`
		}
		if !strictObject(r.Params, &p) || !filepath.IsAbs(p.Output) || filepath.Ext(p.Output) != ".png" {
			return nil, errParams
		}
		if c.native {
			return c.still(ctx, p.Output)
		}
		f, n, err := c.display.snapshot(p.Output)
		if err != nil {
			return nil, errors.New("frame_export_failed")
		}
		return map[string]any{"frame": f, "image_bytes": n}, nil
	case "key", "button", "type", "clipboard.read", "clipboard.write":
		if c.feedback != "" && (r.Method == "key" || r.Method == "type") {
			return c.phoneInput(ctx, r)
		}
		if c.live != nil && !c.keyboard && (r.Method == "key" || r.Method == "type") {
			return nil, errors.New("keyboard_disabled")
		}
		return c.input(ctx, r)
	case "launch":
		return c.launch(ctx, r.Params)
	case "touch.down", "touch.move", "touch.up":
		var p struct {
			Point    []float64 `json:"point"`
			Revision *uint64   `json:"revision,omitempty"`
		}
		if !strictObject(r.Params, &p) || r.Method != "touch.down" && p.Revision != nil {
			return nil, errParams
		}
		a := linkcore.VideoAction{Action: r.Method, Point: p.Point}
		if a.Validate() != nil {
			return nil, errParams
		}
		if a.Action == "touch.down" {
			if err := c.checkRevision(p.Revision); err != nil {
				return nil, err
			}
		}
		if !c.native && c.live == nil && a.Action == "touch.down" {
			sample, err := c.display.sample(c.generation)
			if err != nil {
				return nil, err
			}
			sample.release()
		}
		reply, err := c.exchange(ctx, a)
		if err != nil || reply.Input == nil {
			return actionResult{Outcome: "unknown", Reason: "receipt_unavailable"}, nil
		}
		return reply.Input, nil
	case "tap", "swipe":
		return c.perform(ctx, r)
	default:
		return nil, errMethod
	}
}

type actionResult struct {
	releasedAt time.Time
	Taps       int                    `json:"taps,omitempty"`
	Timing     *inputTiming           `json:"timing,omitempty"`
	ResponseMS *int64                 `json:"response_ms,omitempty"`
	View       *feedbackView          `json:"view,omitempty"`
	Restored   *bool                  `json:"clipboard_restored,omitempty"`
	Outcome    string                 `json:"outcome"`
	Sent       *bool                  `json:"sent"`
	Verified   bool                   `json:"verified"`
	Reason     string                 `json:"reason,omitempty"`
	Tree       *observation           `json:"tree,omitempty"`
	Evidence   *observation           `json:"evidence,omitempty"`
	Receipt    *linkcore.SwipeReceipt `json:"receipt,omitempty"`
}

type actionCheck struct {
	Expect *selector `json:"expect,omitempty"`
	waitOptions
}

// Live clients must name the settled screen they were looking at. Check once
// more after potentially slow accessibility reads, right before dispatch.
func (c *controller) checkRevision(revision *uint64, point ...[]float64) error {
	if c.live == nil {
		if revision != nil {
			return errParams
		}
		return nil
	}
	if revision == nil || *revision == 0 {
		return errors.New("revision_required")
	}
	current, err := c.live.read(time.Time{})
	if err != nil {
		return errStale
	}
	return current.authorizes(*revision, point...)
}

func (current *observation) authorizes(revision uint64, point ...[]float64) error {
	if current.Revision != revision {
		return errStale
	}
	if f := current.focus; f != nil && (len(point) != 1 || !f.admits(current, point[0])) {
		return errors.New("control_outside_focus")
	}
	return nil
}

func (c *controller) perform(ctx context.Context, r rpcRequest) (any, error) {
	var check actionCheck
	var target selector
	var anchor string
	var revision *uint64
	a := linkcore.VideoAction{Action: r.Method}
	if r.Method == "tap" {
		var p struct {
			selector
			Anchor   *string   `json:"anchor,omitempty"`
			Point    []float64 `json:"point,omitempty"`
			Revision *uint64   `json:"revision,omitempty"`
			actionCheck
		}
		if !strictObject(r.Params, &p) || (p.selector != selector{}) == (p.Point != nil) ||
			(p.Point == nil && !p.valid()) {
			return nil, errParams
		}
		if p.Anchor != nil {
			if c.feedback == "" || p.Revision == nil || p.Text == "" || normalized(*p.Anchor) == "" || len(*p.Anchor) > 256 {
				return nil, errParams
			}
			anchor = *p.Anchor
		}
		a.Point = p.Point
		revision = p.Revision
		check = p.actionCheck
		target = p.selector
	} else {
		var p struct {
			From     []float64 `json:"from"`
			To       []float64 `json:"to"`
			Duration int       `json:"duration_ms"`
			Revision *uint64   `json:"revision,omitempty"`
			actionCheck
		}
		if !strictObject(r.Params, &p) {
			return nil, errParams
		}
		a.From, a.To, a.DurationMS = p.From, p.To, p.Duration
		revision = p.Revision
		check = p.actionCheck
	}
	if !target.valid() && a.Validate() != nil {
		return nil, errParams
	}
	timeout, err := check.duration()
	if err != nil || check.Expect == nil && check.Timeout != 0 || check.Expect != nil && !check.Expect.valid() {
		return nil, errParams
	}
	if check.Expect != nil && (!target.valid() || target.native() != check.Expect.native()) {
		before, err := c.query(ctx, *check.Expect, time.Time{})
		if err != nil {
			return nil, err
		}
		if len(before.find(*check.Expect)) != 0 {
			return nil, errors.New("already_visible")
		}
		if !c.unchanged(before, rect{}) {
			return nil, errStale
		}
	}
	if target.valid() {
		var before *observation
		if anchor != "" {
			before, err = c.live.current(ctx)
		} else {
			before, err = c.query(ctx, target, time.Time{})
		}
		if err != nil {
			return nil, err
		}
		if check.Expect != nil && target.native() == check.Expect.native() && len(before.find(*check.Expect)) != 0 {
			return nil, errors.New("already_visible")
		}
		item, err := before.unique(target)
		if err != nil {
			return nil, err
		}
		if item.Disabled || item.Secure {
			return nil, errors.New("target_unavailable")
		}
		if !target.native() && item.Confidence < 0.5 {
			return nil, errors.New("low_confidence")
		}
		if anchor != "" {
			if !c.anchoredTap(*revision, anchor, target, before) {
				return nil, errStale
			}
			revision = &before.Revision
		}
		if !c.unchanged(before, item.Bounds) {
			return nil, errStale
		}
		a.Point = item.Bounds.center()
	} else if check.Expect == nil && !c.native && c.live == nil {
		current, err := c.display.sample(c.generation)
		if err != nil {
			return nil, err
		}
		current.release()
	}
	if a.Validate() != nil {
		return nil, errParams
	}
	if err := c.checkRevision(revision, a.Point); err != nil {
		return nil, err
	}
	return c.send(ctx, a, check.Expect, timeout)
}

func (c *controller) send(ctx context.Context, a linkcore.VideoAction, expect *selector, timeout time.Duration) (actionResult, error) {
	result, err := c.sendGesture(ctx, a)
	if err != nil || result.Receipt == nil {
		return result, err
	}
	return c.verify(ctx, result, expect, timeout, *result.Receipt.ReleasedAt), nil
}

func (c *controller) sendGesture(ctx context.Context, a linkcore.VideoAction) (actionResult, error) {
	if c.pictures != nil {
		if err := c.reservePicture(ctx, a); err != nil {
			return actionResult{}, err
		}
		defer c.pictures.release(true)
	}
	if ctx.Err() != nil {
		return actionResult{}, errStale
	}
	started := time.Now()
	select {
	case <-ctx.Done():
		return actionResult{}, errStale
	case c.actions <- a:
		c.presented = nil
	}
	result := actionResult{Outcome: "unknown", Reason: "receipt_unavailable"}
	select {
	case <-ctx.Done():
		// The operation may have reached the phone. Retire this inner
		// stream so that a late receipt can never satisfy the next action.
		if c.abort != nil {
			c.abort()
		}
		return result, nil
	case r := <-c.receipts:
		if r.Generation != c.generation || r.Swipe == nil || r.Swipe.ReleasedAt == nil ||
			c.localExecution && (r.Swipe.ReleasedAt.Before(started) || r.Swipe.ReleasedAt.After(time.Now())) {
			if c.abort != nil {
				c.abort()
			}
			return result, nil
		}
		result.Receipt = r.Swipe
	}
	result.Sent = new(true)
	result.Reason = ""
	return result, nil
}

func (c *controller) verify(ctx context.Context, result actionResult, expect *selector, timeout time.Duration, at time.Time) actionResult {
	result.releasedAt = at
	result.Reason = ""
	if expect == nil {
		result.Outcome = "sent"
		return result
	}
	observed, match, err := c.wait(ctx, *expect, at, timeout)
	if err != nil {
		result.Reason = err.Error()
		return result
	}
	return c.verified(result, observed, match)
}

// Both outputs describe one post-action read. Neither may authorize a future gesture.
func (c *controller) verified(result actionResult, observed *observation, match element) actionResult {
	if c.treeFeedback && observed.Source == "accessibility" {
		tree := *observed
		result.Tree = &tree
	}
	observed.Items = []element{match}
	result.Outcome, result.Verified, result.Evidence, result.Reason = "done", true, observed, ""
	return result
}

func (c *controller) input(ctx context.Context, r rpcRequest) (any, error) {
	var p struct {
		Name       string `json:"name,omitempty"`
		Value      string `json:"value,omitempty"`
		Identifier string `json:"identifier,omitempty"`
		actionCheck
	}
	if !strictObject(r.Params, &p) {
		return nil, errParams
	}
	if !c.clipboard && (r.Method == "type" || r.Method == "clipboard.read" || r.Method == "clipboard.write") {
		return nil, errors.New("clipboard_disabled")
	}
	a := linkcore.VideoAction{Action: r.Method, Name: p.Name, Value: p.Value, Identifier: p.Identifier}
	timeout, err := p.duration()
	if !a.ValidInput(c.clipboard) || err != nil || p.Expect == nil && p.Timeout != 0 {
		return nil, errParams
	}
	if p.Expect != nil {
		if !p.Expect.valid() || r.Method == "clipboard.read" || r.Method == "clipboard.write" {
			return nil, errParams
		}
		before, err := c.query(ctx, *p.Expect, time.Time{})
		if err != nil {
			return nil, err
		}
		if len(before.find(*p.Expect)) > 0 {
			return nil, errors.New("already_visible")
		}
	}
	reply, err := c.exchange(ctx, a)
	if reply.Input == nil {
		return actionResult{Outcome: "unknown", Reason: "receipt_unavailable"}, nil
	}
	result := reply.Input
	if err != nil {
		if result.Outcome == "not_sent" && result.Restored == nil {
			return nil, err
		}
		return actionResult{Outcome: result.Outcome, Reason: reply.ErrorCode, Restored: result.Restored}, nil
	}
	if result.Text != nil || r.Method == "clipboard.write" {
		return result, nil
	}
	if result.At.IsZero() {
		return actionResult{Outcome: "unknown", Reason: "receipt_unavailable"}, nil
	}
	return c.verify(ctx, actionResult{Outcome: "unknown", Sent: new(true), Restored: result.Restored}, p.Expect, timeout, result.At), nil
}
