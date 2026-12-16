package linkcore

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"howett.net/plist"
)

func TestSnapshotKeepsVisibleControlsAndRedactsSecureFields(t *testing.T) {
	b := axBuilder{objects: []any{"$null"}, classes: map[string]plist.UID{}}
	root := axKey{11, 10}
	row := func(id, bits int, label string, children ...plist.UID) plist.UID {
		attrs := b.dict(2001, b.put(label), 2003, b.object("NSValue", map[string]any{"NS.rectval": b.put("{{20, 50}, {80, 40}}")}), 5019, b.put(label), 2004, b.put(bits))
		el := b.token(axToken{axKey: axKey{11, uint64(id)}})
		kids := b.object("NSArray", map[string]any{"NS.objects": children})
		return b.dict(elementKey, el, attributesKey, attrs, childrenKey, kids, countKey, b.put(len(children)))
	}
	record := row(10, 0, "App", row(11, 1, "设置"), row(12, 1<<24, "private", row(13, 1, "private child")))
	marshal := func(objects []any, ref plist.UID) []byte {
		data, err := plist.Marshal(map[string]any{"$objects": objects, "$top": map[string]any{"root": ref}, "$archiver": "NSKeyedArchiver"}, plist.BinaryFormat)
		if err != nil {
			t.Fatal(err)
		}
		return data
	}
	a, r, err := openAX(marshal([]any{"$null", marshal(b.objects, record)}, 1))
	if err != nil {
		t.Fatal(err)
	}
	tree, err := a.snapshot(r, root, 400, 800, time.Now())
	if err != nil || len(tree.Nodes) != 3 {
		t.Fatal(tree, err)
	}
	n := tree.Nodes[1]
	if n.Label != "设置" || n.Identifier != "设置" || n.Parent != 1 || n.Role != "button" || n.Bounds != [4]float64{.05, .0625, .2, .05} {
		t.Fatal(n)
	}
	raw, _ := json.Marshal(tree)
	if !tree.Nodes[2].Secure || strings.Contains(string(raw), "private") || strings.Contains(string(raw), "objectID") {
		t.Fatal("unexpected private content")
	}
	if _, err = a.snapshot(r, axKey{11, 88}, 400, 800, time.Now()); err == nil {
		t.Fatal("accepted foreign application")
	}
	for _, s := range []string{"", "[x]", "{{0, NaN}, {2,3}}", "{{0,0},{1,Inf}}"} {
		if axRect(s) != [4]float64{} {
			t.Fatal("invalid geometry")
		}
	}
	if _, _, err = openAX([]byte("malformed")); err == nil {
		t.Fatal("invalid archive accepted")
	}
}

func TestNativeQueriesOnly(t *testing.T) {
	for _, k := range []int{axHit, axApplication, axSnapshot} {
		msg, err := buildAXRequest(k, axToken{axKey: axKey{42, 55}, app: true}, [2]float64{100, 100})
		if err != nil {
			t.Fatal(err)
		}
		a, root, err := openAX(msg)
		if err != nil || a.number(a.field(root, "requestType")) != uint64(k) || a.number(a.field(root, "actionType")) != 0 {
			t.Fatal("invalid request", err)
		}
	}
	if _, err := buildAXRequest(7, axToken{}, [2]float64{}); err == nil {
		t.Fatal("action in read scope")
	}
	screen := map[string]any{"primary": true, "currentOrientation": "rot0", "pointScale": 3.0, "bounds": []any{[]any{0, 0}, []any{1320, 2868}}}
	device := map[string]any{"displays": []any{screen}}
	if w, h, err := displaySize(device); err != nil || w != 440 || h != 956 {
		t.Fatal(w, h, err)
	}
	screen["currentOrientation"] = "rot90"
	if _, _, err := displaySize(device); err == nil {
		t.Fatal("landscape accepted")
	}
}

func TestAccessibilityInputScope(t *testing.T) {
	active := VideoRequest{Interactive: true, Control: true, Seconds: 2}
	action := VideoAction{Action: "tree"}
	if action.validateFor(active) != nil || action.Validate() == nil {
		t.Fatal("tree must require Control")
	}
	action.Point = []float64{.1, .2}
	if action.validateFor(active) == nil {
		t.Fatal("unexpected target on read")
	}
	if validateVideo(&VideoRequest{Control: true, Seconds: 2}) == nil {
		t.Fatal("Control requires interactive channel")
	}
	d := testDaemon(t)
	d.session = &fakeSession{}
	if r := d.inspect(t.Context(), "tree"); !r.OK || r.Tree == nil || r.Services != nil {
		t.Fatal(r)
	}
}

func TestNativeLeaseRequiresControl(t *testing.T) {
	for _, r := range []VideoRequest{{Native: true, Interactive: true, Seconds: 1}, {Native: true, Control: true, Seconds: 1}, {Native: true, Check: true}} {
		if validateVideo(&r) == nil {
			t.Fatalf("unsafe native request: %+v", r)
		}
	}
	if err := validateVideo(&VideoRequest{Native: true, Control: true, Interactive: true, Seconds: 1}); err != nil {
		t.Fatal(err)
	}
}

func TestModalEditorUsesOnlyTheCurrentAppsResponder(t *testing.T) {
	b := axBuilder{objects: []any{"$null"}, classes: map[string]plist.UID{}}
	app, field := axKey{11, 10}, axKey{11, 16}
	archive := func(id plist.UID) (axArchive, any) {
		t.Helper()
		data, err := plist.Marshal(map[string]any{"$objects": b.objects, "$top": map[string]any{"root": id}}, plist.BinaryFormat)
		if err != nil {
			t.Fatal(err)
		}
		a, raw, err := openAX(data)
		if err != nil {
			t.Fatal(err)
		}
		return a, raw
	}
	root := func(editors ...axKey) (axArchive, any) {
		var attrs []any
		for _, k := range editors {
			attrs = append(attrs, 3002, b.dict(elementKey, b.token(axToken{axKey: k})))
		}
		return archive(b.dict(elementKey, b.token(axToken{axKey: app, app: true}),
			attributesKey, b.dict(attrs...), countKey, b.put(5)))
	}
	a, raw := root(field)
	if _, err := a.snapshot(raw, app, 400, 800, time.Now()); errorCode(err) != "tree_incomplete" {
		t.Fatal("partial application was made available to selectors", err)
	}
	owner, err := a.firstResponder(raw, app)
	if err != nil || owner.axKey != field {
		t.Fatal(err)
	}
	for _, ids := range [][]axKey{nil, {app}, {{12, 16}}, {{11, 0}}, {field, field}, {field, {11, 17}}} {
		a, raw := root(ids...)
		if _, err := a.firstResponder(raw, app); err == nil {
			t.Fatal("unsafe responder", ids)
		}
	}
	const active = 1<<18 | 1<<21
	point := func(k axKey, traits int, rect string) ([2]float64, error) {
		attrs := b.dict(2004, b.put(traits), 2003, b.object("NSValue", map[string]any{"NS.rectval": b.put(rect)}))
		s, v := archive(b.dict(elementKey, b.token(axToken{axKey: k}), attributesKey, attrs))
		return s.editorPoint(v, field, 400, 800)
	}
	const valid = "{{20, 500}, {360, 500}}"
	if p, e := point(field, active, valid); e != nil || p != [2]float64{200, 650} {
		t.Fatal(p, e)
	}
	if _, e := point(app, active, valid); e == nil {
		t.Fatal("accepted the root")
	}
	if _, e := point(field, active, "{{2, 850}, {20, 10}}"); e == nil {
		t.Fatal("accepted hidden editor")
	}
	for _, traits := range []int{0, 1 << 18, active | 1<<24, active | 1<<8, 1 << 21} {
		if _, e := point(field, traits, valid); e == nil {
			t.Fatal("unsafe field", traits)
		}
	}
}

func TestFreshEditorAttributes(t *testing.T) {
	test := func(bits int, visible, enabled bool, id string, want bool) {
		t.Helper()
		builder := axBuilder{objects: []any{"$null"}, classes: map[string]plist.UID{}}
		ref := builder.dict(25, builder.put("draft"), 27, builder.put(enabled), 32, builder.put(visible), 77, builder.put(bits))
		data, _ := plist.Marshal(map[string]any{"$objects": builder.objects, "$top": map[string]any{"root": ref}}, plist.BinaryFormat)
		a, raw, err := openAX(data)
		if err != nil || a.editorMatches(raw, id) != want {
			t.Fatalf("traits %d enabled %v visible %v match %v", bits, enabled, visible, want)
		}
	}
	editing := 1<<18 | 1<<21
	test(editing, true, true, "draft", true)
	test(editing|1<<24, true, true, "draft", false)
	test(editing, false, true, "draft", false)
	test(editing, true, false, "draft", false)
	test(1<<18, true, true, "draft", false)
	test(editing, true, true, "different", false)
}
