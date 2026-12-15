package linkcore

import (
	"context"
	"crypto/rand"
	"encoding/binary"
	"strings"
	"time"

	"github.com/danielpaulus/go-ios/ios"
	"github.com/danielpaulus/go-ios/ios/xpc"
	"golang.org/x/sys/unix"
)

// Universal HID keyboard layout from idevice 0.1.68 (MIT). The device
// expects a report ID, 232 keyboard bits, one pad byte and its clock.
var keyDescriptor = []byte{
	0x85, 1, 5, 7, 0x19, 1, 0x29, 0xe7, 0x96, 0xe8, 0, 0x75, 1, 0x15, 1, 0x26,
	0xe7, 0, 0x81, 2, 0xa1, 2, 6, 0x1a, 0xff, 0x0a, 0xf1, 0xe0, 0x19, 0, 0x29, 0,
	0x75, 8, 0x95, 1, 0x81, 1, 0xc0, 6, 0, 0xff, 0x0a, 2, 1, 0x15, 0, 0x26,
	0xff, 0, 0x75, 8, 0x95, 8, 0x81, 2,
}

type keyPress struct{ key, modifier byte }

func keyboardKey(name string) (keyPress, bool) {
	codes := map[string]byte{"return": 40, "escape": 41, "backspace": 42, "tab": 43, "space": 44, "right": 79, "left": 80, "down": 81, "up": 82}
	if code, ok := codes[name]; ok {
		return keyPress{key: code}, true
	}
	if len(name) != 1 {
		return keyPress{}, false
	}
	for i, chars := range []string{"abcdefghijklmnopqrstuvwxyz1234567890", "ABCDEFGHIJKLMNOPQRSTUVWXYZ!@#$%^&*()", " -=[]\\\x00;'\x60,./", " _+{}|\x00:\"~<>?"} {
		if off := strings.IndexByte(chars, name[0]); off >= 0 && name[0] != 0 {
			k := keyPress{key: byte(4 + off)}
			if i >= 2 {
				k.key = byte(44 + off)
			}
			if i%2 == 1 {
				k.modifier = 0xe1
			}
			return k, true
		}
	}
	return keyPress{}, false
}

func keyboardProperties(id uint64) map[string]any {
	const product = "Control"
	const vendor, model = int64(0x05ac), int64(0x250)
	field := func(kind string, val any) map[string]any { return map[string]any{kind: val} }
	usage := map[string]any{"DeviceUsage": int64(6), "DeviceUsagePage": int64(1)}
	pair := map[string]any{"DeviceUsage": field("int", int64(6)), "DeviceUsagePage": field("int", int64(1))}
	storage := map[string]any{
		"Manufacturer": field("string", "iOS OTA"), "Product": field("string", product),
		"VendorID": field("int", vendor), "ProductID": field("int", model),
		"PrimaryUsagePage": field("int", int64(1)), "PrimaryUsage": field("int", int64(6)),
		"Transport": field("string", "USB"), "UniversalControlVirtualService": field("bool", true),
		"ReportDescriptor": field("data", keyDescriptor), "_ServiceID": field("uint", id),
		"DeviceUsagePairs": field("array", []any{field("dictionary", pair)}),
	}
	return map[string]any{
		"PrimaryUsagePage": uint64(1), "PrimaryUsage": uint64(6), "Product": product,
		"ProductID": model, "VendorID": vendor, "_ServiceID": id, "DeviceUsagePairs": []any{usage},
		"_CoreDevice_codablePropertyStorage": storage,
	}
}

func keyboardReport(press keyPress, ticks uint64) []byte {
	b := make([]byte, 39)
	b[0] = 1
	for _, code := range []byte{press.key, press.modifier} {
		if code > 0 && code <= 0xe7 {
			b[1+code/8] |= 1 << (code % 8)
		}
	}
	binary.LittleEndian.PutUint64(b[31:], ticks&0xffffffffffff)
	return b
}

type keyboard struct {
	channel touchChannel
	handle  uint64
}

func (k keyboard) report(p keyPress) error {
	var now unix.Timespec
	if err := unix.ClockGettime(unix.CLOCK_UPTIME_RAW, &now); err != nil {
		return err
	}
	ticks := uint64(now.Sec)*24000000 + uint64(now.Nsec)*24/1000
	return k.channel.Send(touchRequest("send", map[string]any{"_0": keyboardReport(p, ticks), "_1": k.handle}))
}

func grace(ctx context.Context, d time.Duration) bool {
	select {
	case <-ctx.Done():
		return false
	case <-time.After(d):
		return true
	}
}

func (k keyboard) press(ctx context.Context, p keyPress) (err error) {
	defer func() {
		if e := k.report(keyPress{}); err == nil {
			err = e
		}
		grace(ctx, 12*time.Millisecond)
	}()
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if p.modifier != 0 {
		if err = k.report(keyPress{modifier: p.modifier}); err != nil {
			return err
		}
		if !grace(ctx, 20*time.Millisecond) {
			return ctx.Err()
		}
	}
	if err = k.report(p); err != nil {
		return err
	}
	if !grace(ctx, 26*time.Millisecond) {
		return ctx.Err()
	}
	return nil
}

func (k keyboard) detach() error {
	_ = k.channel.Send(touchRequest("resetGestureState", map[string]any{"_0": k.handle}))
	return k.channel.Send(touchRequest("removeService", map[string]any{"_0": k.handle}))
}

func attachKeyboard(c touchChannel) (keyboard, error) {
	// A private service ID prevents collision with another Mac. Only remove
	// the newly acknowledged keyboard from this connection.
	var seed [4]byte
	rand.Read(seed[:])
	id := uint64(binary.LittleEndian.Uint32(seed[:])) | 0x100000000
	if err := c.Send(touchRequest("createService", map[string]any{"_0": keyboardProperties(id)}), xpc.HeartbeatRequestFlag); err != nil {
		return keyboard{}, err
	}
	reply, err := c.ReceiveOnServerClientStream()
	if err != nil {
		return keyboard{}, err
	}
	if handle, ok := sampleInteger(reply["serviceID"]); !ok || handle != id {
		return keyboard{}, coded("keyboard_invalid", "missing keyboard acknowledgement", nil)
	}
	return keyboard{channel: c, handle: id}, nil
}

func focusedField(tree *ControlTree, identifier string) bool {
	count := 0
	for _, n := range tree.Nodes {
		if !n.Focused {
			continue
		}
		if n.Secure || n.Disabled || (n.Role != "field" && n.Role != "search") || identifier != "" && n.Identifier != identifier {
			return false
		}
		count++
	}
	return count == 1
}

type attachedKeyboard struct {
	keyboard
	ready   time.Time
	release func()
}

func (k *attachedKeyboard) close() {
	if k.release != nil {
		k.release()
	}
	*k = attachedKeyboard{}
}

func (k *attachedKeyboard) attach(ctx context.Context, device ios.DeviceEntry) error {
	if k.release != nil {
		return nil
	}
	service, disarm, closeKeyboard := touchServiceContext(ctx, 5*time.Second)
	conn, err := ios.ConnectToXpcServiceTunnelIfaceContext(service, device, touchService)
	if err != nil {
		closeKeyboard()
		return coded("keyboard_unavailable", "could not open a temporary keyboard", err)
	}
	board, err := attachKeyboard(conn)
	if err != nil {
		_ = conn.Close()
		closeKeyboard()
		return coded("keyboard_unavailable", "the phone did not accept a temporary keyboard", err)
	}
	k.keyboard = board
	k.release = func() { _ = board.detach(); _ = conn.Close(); closeKeyboard() }
	k.ready = time.Now().Add(800 * time.Millisecond)
	if !disarm() {
		k.close()
		return coded("keyboard_interrupted", "keyboard setup interrupted", nil)
	}
	return nil
}

func (owner *inputOwner) sendKeyboard(ctx context.Context, a VideoAction, result *InputResult) error {
	k := &owner.keyboard
	if err := k.attach(ctx, owner.device); err != nil {
		return err
	}
	if d := time.Until(k.ready); d > 0 && !grace(ctx, d) {
		return coded("keyboard_interrupted", "keyboard setup interrupted", nil)
	}
	tree, err := owner.inspector.read(ctx, owner.device)
	if err != nil {
		return err
	}
	if !focusedField(tree, a.Identifier) {
		return coded("field_unavailable", "select one editable, non-secure field first", nil)
	}
	press := func(p keyPress) error {
		if ctx.Err() != nil {
			return coded("keyboard_interrupted", "input cancelled", ctx.Err())
		}
		result.Outcome = "unknown"
		if pressErr := k.press(ctx, p); pressErr != nil {
			k.close()
			return coded("key_failed", "check the field before any further input", pressErr)
		}
		result.Outcome = "sent"
		result.At = time.Now().UTC()
		return nil
	}
	if a.Action == "type" {
		return withClipboard(ctx, owner.device, a, result, func() error { return press(keyPress{key: 0x19, modifier: 0xe3}) })
	}
	p, ok := keyboardKey(a.Name)
	if !ok {
		return coded("key_invalid", "unsupported key", nil)
	}
	return press(p)
}
