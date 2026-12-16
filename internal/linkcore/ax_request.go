package linkcore

import (
	"context"
	"crypto/rand"
	"encoding/binary"
	"fmt"
	"math"
	"time"

	"github.com/danielpaulus/go-ios/ios"
	"github.com/danielpaulus/go-ios/ios/deviceinfo"
	dtx "github.com/danielpaulus/go-ios/ios/dtx_codec"
	"howett.net/plist"
)

// One bounded, read-only request sequence. No method, object or attribute
// selection comes from a client. Tokens live only for this DTX connection.
const (
	axApplication = 1
	axSnapshot    = 2
	axField       = 5
	axHit         = 6
	attrSnapshot  = 52
)

type axToken struct {
	axKey
	app, populated bool
	data, bridge   []byte
}
type axBuilder struct {
	objects []any
	classes map[string]plist.UID
}

func (b *axBuilder) put(v any) plist.UID {
	b.objects = append(b.objects, v)
	return plist.UID(len(b.objects) - 1)
}
func (b *axBuilder) object(kind string, m map[string]any) plist.UID {
	id, ok := b.classes[kind]
	if !ok {
		id = b.put(map[string]any{"$classname": kind, "$classes": []string{kind, "NSObject"}})
		b.classes[kind] = id
	}
	m["$class"] = id
	return b.put(m)
}
func (b *axBuilder) dict(fields ...any) plist.UID {
	var keys, values []plist.UID
	for i := 0; i < len(fields); i += 2 {
		keys = append(keys, b.put(fields[i]))
		values = append(values, fields[i+1].(plist.UID))
	}
	return b.object("NSDictionary", map[string]any{"NS.keys": keys, "NS.objects": values})
}
func (b *axBuilder) token(t axToken) plist.UID {
	m := map[string]any{
		"pid": t.pid, "objectID": b.put(t.id), "isApplicationElement": t.app,
		"didPopuldateAppInfo": t.populated, "rawElementData": plist.UID(0), "bridgeDelegateToken": plist.UID(0),
	}
	if len(t.data) > 0 {
		m["rawElementData"] = b.put(t.data)
	}
	if len(t.bridge) > 0 {
		m["bridgeDelegateToken"] = b.put(t.bridge)
	}
	return b.object("AXPTranslationObject", m)
}

func buildAXRequest(kind int, token axToken, point [2]float64) ([]byte, error) {
	b := axBuilder{objects: []any{"$null"}, classes: map[string]plist.UID{}}
	var translation, params plist.UID
	attr := 0
	switch kind {
	case axHit:
		var seed [8]byte
		rand.Read(seed[:])
		translation = b.token(axToken{axKey: axKey{id: binary.LittleEndian.Uint64(seed[:])}})
		p := b.object("NSValue", map[string]any{"NS.pointval": b.put(fmt.Sprintf("{%g, %g}", point[0], point[1])), "NS.special": 1})
		params = b.dict("point", p, "displayId", b.put(0))
	case axApplication:
		params = b.dict("pid", b.put(token.pid))
	case axField:
		translation = b.token(token)
		var ids []plist.UID
		for _, id := range []int{25, 27, 32, 77} {
			ids = append(ids, b.put(id))
		}
		params = b.dict("attributes", b.object("NSArray", map[string]any{"NS.objects": ids}))
	case axSnapshot:
		attr = attrSnapshot
		translation = b.token(token)
		// Label, frame, traits, identifier, visibility and first responder.
		// Values, hints and app-private metadata are deliberately omitted.
		var ids []plist.UID
		for _, id := range []int{2001, 2003, 2004, 5019, 2025, 3002} {
			ids = append(ids, b.put(id))
		}
		attributes := b.object("NSArray", map[string]any{"NS.objects": ids})
		options := b.dict("attributes", attributes, "maxDepth", b.put(48), "maxChildren", b.put(512),
			"maxArrayCount", b.put(512), "traverseFromParentsToChildren", b.put(true), "snapshotKeyHonorModalViews", b.put(true))
		params = b.dict("parameter", options)
	default:
		return nil, coded("tree_invalid", "unknown query", nil)
	}
	root := b.object("AXPTranslatorRequest", map[string]any{"requestType": kind, "clientType": 0,
		"actionType": 0, "attributeType": attr, "translation": translation, "parameters": params})
	return plist.Marshal(map[string]any{"$version": 100000, "$archiver": "NSKeyedArchiver",
		"$top": map[string]any{"root": root}, "$objects": b.objects}, plist.BinaryFormat)
}

func (a axArchive) token(v any) axToken {
	t := axToken{axKey: a.key(v), app: a.field(v, "isApplicationElement") == true, populated: a.field(v, "didPopuldateAppInfo") == true}
	t.data, _ = a.field(v, "rawElementData").([]byte)
	t.bridge, _ = a.field(v, "bridgeDelegateToken").([]byte)
	return t
}

type axClient struct {
	conn  *dtx.Connection
	inbox accessibilityInbox
	point [2]float64
}

func (c axClient) ask(ctx context.Context, kind int, t axToken) (axArchive, any, error) {
	data, err := buildAXRequest(kind, t, c.point)
	if err != nil {
		return nil, nil, err
	}
	if err := c.conn.GlobalChannel().MethodCallAsync("processDataFromHost:", data); err != nil {
		return nil, nil, coded("tree_request_failed", "could not request native controls", err)
	}
	for range 32 {
		select {
		case <-ctx.Done():
			return nil, nil, coded("tree_timeout", "the application did not return its controls in time", ctx.Err())
		case <-c.conn.Closed():
			return nil, nil, coded("tree_closed", "accessibility connection closed", nil)
		case data := <-c.inbox:
			a, root, err := openAX(data)
			if err != nil {
				return nil, nil, err
			}
			if a.number(a.field(root, "associatedRequestType")) != uint64(kind) {
				continue
			}
			if a.number(a.field(root, "error")) != 0 {
				return nil, nil, coded("tree_refused", "the phone refused a control query", nil)
			}
			// Single-field batches on iOS 27 may omit the associated object.
			// Only this request is outstanding and a timed-out inbox is retired.
			if token := a.field(root, "associatedTranslationObject"); kind == axField && token != nil && a.key(token) != t.axKey {
				return nil, nil, coded("field_changed", "field identity changed", nil)
			}
			if kind == axSnapshot && (a.number(a.field(root, "attribute")) != attrSnapshot || a.key(a.field(root, "associatedTranslationObject")) != t.axKey) {
				return nil, nil, coded("tree_changed", "application root changed", nil)
			}
			return a, a.field(root, "resultData"), nil
		}
	}
	return nil, nil, coded("tree_overflow", "too many unrelated events during inspection", nil)
}

func (c axClient) target(ctx context.Context, kind int, t axToken) (axToken, error) {
	a, root, err := c.ask(ctx, kind, t)
	if err != nil {
		return axToken{}, err
	}
	actual := a.token(root)
	if actual.pid == 0 || kind == axApplication && (!actual.app || actual.pid != t.pid) {
		return axToken{}, coded("tree_target_changed", "could not confirm a foreground application", nil)
	}
	return actual, nil
}

func displaySize(info map[string]any) (width, height float64, err error) {
	invalid := coded("tree_geometry", "expected one primary portrait display", nil)
	displays, _ := info["displays"].([]any)
	for _, raw := range displays {
		screen, _ := raw.(map[string]any)
		if screen["primary"] != true {
			continue
		}
		bounds, _ := screen["bounds"].([]any)
		scale, ok := sampleNumber(screen["pointScale"])
		if width != 0 || len(bounds) != 2 || !ok || scale <= 0 || screen["currentOrientation"] != "rot0" {
			return 0, 0, invalid
		}
		size, _ := bounds[1].([]any)
		if len(size) != 2 {
			return 0, 0, invalid
		}
		w, _ := sampleNumber(size[0])
		h, _ := sampleNumber(size[1])
		width, height = w/scale, h/scale
	}
	if !(width > 0 && width < height && height < 16384) || math.IsNaN(width) {
		return 0, 0, invalid
	}
	return width, height, nil
}

// The input owner serializes requests. Never cache the previous screen.
// A deadline or protocol error retires both connections and their inbox.
type inspector struct {
	root   axToken
	editor axToken
	probe  [2]float64

	service  *deviceinfo.Connection
	client   axClient
	lifetime context.Context
	cancel   context.CancelFunc
}

func (i *inspector) close() {
	if i.cancel != nil {
		i.cancel()
	}
	if i.service != nil {
		_ = i.service.Close()
	}
	if i.client.conn != nil {
		_ = i.client.conn.Close()
	}
	*i = inspector{}
}

func (i *inspector) read(parent context.Context, device ios.DeviceEntry) (*ControlTree, error) {
	return i.inspect(parent, device, false)
}

func (i *inspector) inspect(parent context.Context, device ios.DeviceEntry, editorOnly bool) (tree *ControlTree, err error) {
	if device.Rsd.GetPort(accessibilityService) == 0 {
		return nil, coded("tree_unavailable", "remote accessibility is not advertised", nil)
	}
	if i.lifetime == nil {
		i.lifetime, i.cancel = context.WithCancel(parent)
	}
	timeout := time.AfterFunc(4*time.Second, i.cancel)
	defer func() {
		if !timeout.Stop() || err != nil || i.lifetime.Err() != nil {
			i.close()
		}
	}()
	ctx := i.lifetime
	if i.service == nil {
		i.service, err = deviceinfo.NewDeviceInfoWithContext(ctx, device)
		if err != nil {
			return nil, coded("display_info_failed", "could not open device information", err)
		}
	}
	c := &i.client
	if c.conn == nil {
		c.inbox = make(accessibilityInbox, 8)
		c.conn, err = dtx.NewTunnelConnectionWithDispatcher(ctx, device, accessibilityService, c.inbox)
		if err != nil {
			return nil, coded("tree_unavailable", "could not open accessibility on the paired tunnel", err)
		}
		if err = c.conn.GlobalChannel().MethodCallAsync("clientNeedsAccessibility:", true); err != nil {
			return nil, coded("tree_request_failed", "could not enable the accessibility query", err)
		}
	}
	// Only unsolicited data can arrive between completed operations.
	for range len(c.inbox) {
		<-c.inbox
	}
	// Display metadata and hit testing use independent services. The first
	// read establishes geometry. Subsequent reads check it concurrently.
	var start axToken
	var hitErr error
	var finished chan struct{}
	if c.point != [2]float64{} {
		finished = make(chan struct{})
		go func() { defer close(finished); start, hitErr = c.target(ctx, axHit, axToken{}) }()
	}
	info, err := i.service.GetDisplayInfo()
	if finished != nil {
		<-finished
	}
	if err != nil {
		return nil, coded("display_info_failed", "display metadata is unavailable", err)
	}
	w, h, err := displaySize(info)
	if err != nil {
		return nil, err
	}
	pt := [2]float64{w / 2, h / 4}
	if finished == nil {
		c.point = pt
		start, hitErr = c.target(ctx, axHit, axToken{})
	} else if pt != c.point {
		return nil, coded("tree_geometry", "display bounds changed", nil)
	}
	if hitErr != nil {
		return nil, hitErr
	}
	if i.root.pid != start.pid {
		i.root, err = c.target(ctx, axApplication, start)
		if err != nil {
			return nil, err
		}
	}
	root := i.root
	a, view, err := c.ask(ctx, axSnapshot, root)
	if err != nil {
		return nil, err
	}
	received := time.Now().UTC()
	i.editor = axToken{}
	if editorOnly {
		// A sheet can hide siblings of the editor. Scope this request to
		// the first responder itself, never to a partial control tree.
		i.editor, err = a.firstResponder(view, root.axKey)
		if err != nil {
			return nil, err
		}
		a, view, err = c.ask(ctx, axSnapshot, i.editor)
		if err != nil {
			return nil, err
		}
		i.probe, err = a.editorPoint(view, i.editor.axKey, w, h)
	} else {
		tree, err = a.snapshot(view, root.axKey, w, h, received)
	}
	if err != nil {
		return nil, err
	}
	end, err := c.target(ctx, axHit, axToken{})
	if err != nil {
		return nil, err
	}
	if end.pid != start.pid {
		return nil, coded("tree_changed", "a different app became active", nil)
	}
	return tree, nil
}

func (i *inspector) confirmFocus(parent context.Context, device ios.DeviceEntry, identifier string) (err error) {
	unavailable := coded("field_unavailable", "select one editable, non-secure field first", nil)
	if i.editor.pid == 0 {
		if _, e := i.inspect(parent, device, true); e != nil {
			return e
		}
	}
	if parent.Err() != nil {
		return unavailable
	}
	stop := time.AfterFunc(3*time.Second, i.cancel)
	defer func() {
		if !stop.Stop() || err != nil || i.lifetime.Err() != nil {
			i.close()
		}
	}()
	c := &i.client
	for range len(c.inbox) {
		<-c.inbox
	}
	field := *c
	field.point = i.probe
	hit, e := field.target(i.lifetime, axHit, axToken{})
	if e != nil {
		return e
	}
	if hit.axKey != i.editor.axKey {
		return unavailable
	}
	a, answer, e := c.ask(i.lifetime, axField, i.editor)
	if e != nil {
		return e
	}
	if !a.editorMatches(answer, identifier) {
		return unavailable
	}
	return nil
}

func editableTraits(traits uint64) bool {
	return traits&(1<<21) != 0 && traits&((1<<24)|(1<<8)) == 0 &&
		traits&((1<<18)|(1<<10)) != 0
}

func (a axArchive) editorMatches(v any, identifier string) bool {
	fields := a.numericFields(v)
	return editableTraits(a.number(fields[77])) && a.number(fields[27]) == 1 && a.number(fields[32]) == 1 &&
		(identifier == "" || a.text(fields[25]) == identifier)
}
