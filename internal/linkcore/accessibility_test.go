package linkcore

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"howett.net/plist"
)

func axFixture(t *testing.T, extra bool) []byte {
	t.Helper()
	archive := func(objects []any, root any) []byte {
		data, err := plist.Marshal(map[string]any{"$objects": objects, "$top": map[string]any{"root": root}, "$archiver": "NSKeyedArchiver"}, plist.BinaryFormat)
		if err != nil {
			t.Fatal(err)
		}
		return data
	}
	table := []any{"$null"}
	ref := func(v any) plist.UID { table = append(table, v); return plist.UID(len(table) - 1) }
	subject := func(id int) any { return ref(map[string]any{"pid": 42, "objectID": id}) }
	batch := func(id any, attrs map[int]any) any {
		var keys, values []any
		for k, v := range attrs {
			keys = append(keys, ref(k))
			values = append(values, ref(v))
		}
		return ref(map[string]any{"associatedRequestType": 5, "associatedTranslationObject": id, "resultData": ref(map[string]any{"NS.keys": keys, "NS.objects": values})})
	}
	box := func(r string) any { return map[string]any{"NS.rectval": ref(r)} }
	app, button, secure, child := subject(10), subject(20), subject(30), subject(40)
	attrs := map[int]any{3: map[string]any{"NSString": ref("设置")}, 21: box("{{20, 50}, {80, 40}}"), 77: 1}
	kind := "AXPTreeDumpTypeInitialDump"
	if extra {
		kind = "AXPTreeDumpTypeAdditionalData"
		attrs = map[int]any{25: "view.settings"}
	}
	entries := []any{
		ref(map[string]any{"associatedRequestType": 4, "resultData": app}),
		batch(app, map[int]any{8: []any{button, secure, child}, 9: map[string]any{"NS.objects": []any{button, secure, app}}, 21: box("{{0,0},{400,800}}")}),
		batch(button, attrs),
		batch(secure, map[int]any{3: "never_return", 25: "never_return", 53: "never_return", 77: 1 << 24, 8: []any{child}, 21: box("{{0,400},{280,40}}")}),
		batch(child, map[int]any{3: "never_return", 77: 1, 21: box("{{0,400},{40,40}}")}),
	}
	payload := ref(map[string]any{"NS.keys": []any{ref("treeDump"), ref("treeDumpType")}, "NS.objects": []any{ref(map[string]any{"NS.objects": entries}), ref(kind)}})
	root := ref(map[string]any{"resultData": payload})
	return archive([]any{"$null", archive(table, root)}, plist.UID(1))
}

func TestTreeJoinsMatchingIdentifiersAndProtectsSecureSubviews(t *testing.T) {
	first, err := decodeAX(axFixture(t, false))
	if err != nil || first == nil || first.additional {
		t.Fatal(err)
	}
	more, err := decodeAX(axFixture(t, true))
	if err != nil || more == nil || !more.additional {
		t.Fatal(err)
	}
	tree, err := first.tree(more, time.Now())
	if err != nil || len(tree.Nodes) != 3 {
		t.Fatal(tree, err)
	}
	b := tree.Nodes[1]
	if b.Label != "设置" || b.Identifier != "view.settings" || b.Parent != 1 || b.Role != "button" || b.Bounds != [4]float64{.05, .0625, .2, .05} {
		t.Fatal(b)
	}
	raw, _ := json.Marshal(tree)
	if !tree.Nodes[2].Secure || strings.Contains(string(raw), "never_return") || strings.Contains(string(raw), "objectID") {
		t.Fatal("unexpected private content")
	}
	for _, s := range []string{"", "[x]", "{{0, NaN}, {2,3}}", "{{0,0},{1,Inf}}"} {
		if axRect(s) != [4]float64{} {
			t.Fatal("invalid geometry")
		}
	}
	if _, err = decodeAX([]byte("malformed")); err == nil {
		t.Fatal("invalid archive accepted")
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
