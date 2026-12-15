package linkcore

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/danielpaulus/go-ios/ios/pasteboard"
)

type localBoard struct {
	items    []pasteboard.Item
	count    uint64
	promised bool
}

func (b *localBoard) GetText() (string, bool, error) { return "", false, nil }
func (b *localBoard) SetText(v string) error         { return b.Set([]pasteboard.Item{pasteboard.TextItem(v)}) }
func (b *localBoard) Set(items []pasteboard.Item) error {
	b.count++
	b.items = items
	return nil
}
func (b *localBoard) Get() (map[string]any, error) {
	var list = []any{}
	for _, item := range b.items {
		types := []any{}
		data := map[string]any{}
		for _, uti := range item.Types {
			types = append(types, uti)
			data[uti] = map[string]any{"data": item.Data[uti], "isPromised": b.promised}
		}
		list = append(list, map[string]any{"types": types, "data": data})
	}
	return map[string]any{"pasteboard": map[string]any{"metadata": map[string]any{"changeCount": b.count}, "items": list}}, nil
}

func TestPastePreservesInlineFormatsEvenOnFailure(t *testing.T) {
	for _, kind := range []string{"empty", "multi", "unknown", "changed", "unresolved", "cancel"} {
		t.Run(kind, func(t *testing.T) {
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			original := []pasteboard.Item{pasteboard.DataItem("public.png", []byte{1, 2, 3}), pasteboard.TextItem("previous")}
			if kind == "empty" {
				original = nil
			}
			board := &localBoard{items: original, promised: kind == "unresolved"}
			if kind == "cancel" {
				cancel()
			}
			result := &InputResult{Outcome: "not_sent"}
			called := 0
			value := "Hello 👋 你好 हिन्दी\nصباح"
			err := paste(ctx, board, value, func() error {
				called++
				staged, e := fetchCopy(board)
				if e != nil || !staged.isOnlyText(value) {
					t.Fatal("temporary text")
				}
				if kind == "unknown" {
					result.Outcome = "unknown"
					return errors.New("lost")
				}
				result.Outcome = "sent"
				if kind == "changed" {
					return board.SetText("new")
				}
				return nil
			}, result)
			switch kind {
			case "changed":
				current, e := fetchCopy(board)
				if e != nil || !current.isOnlyText("new") || err == nil || *result.Restored {
					t.Fatal("overwrote newer content")
				}
			case "cancel", "unresolved":
				if called != 0 || board.count != 0 || err == nil {
					t.Fatal("mutated on failed precondition")
				}
			default:
				restored, e := fetchCopy(board)
				if e != nil || !restored.sameItems(clipboardCopy{items: original}) || called != 1 || !*result.Restored || (err != nil) != (kind == "unknown") {
					t.Fatal("incorrect restoration", e, err)
				}
			}
			data, _ := json.Marshal(result)
			if bytes.Contains(data, []byte("previous")) || bytes.Contains(data, []byte("Hello")) {
				t.Fatal("clipboard content in receipt")
			}
		})
	}
}

func TestControlInputAdmission(t *testing.T) {
	for _, act := range []VideoAction{
		{Action: "type", Value: "中文🙂"}, {Action: "clipboard.read"}, {Action: "clipboard.write", Value: "null"},
		{Action: "button", Name: "home"}, {Action: "key", Name: "backspace", Identifier: "draft"},
	} {
		if act.validateFor(VideoRequest{Control: true, Interactive: true, Clipboard: true}) != nil || act.validateFor(VideoRequest{Interactive: true}) == nil {
			t.Fatal("wrong command scope", act.Action)
		}
		if (act.Action == "type" || strings.HasPrefix(act.Action, "clipboard.")) && act.ValidInput(false) {
			t.Fatal("implicit clipboard")
		}
		act.Point = []float64{0, 1}
		if act.validateFor(VideoRequest{Control: true, Clipboard: true}) == nil {
			t.Fatal("mixed operations")
		}
	}
	for _, act := range []VideoAction{
		{Action: "button", Name: "invalid"}, {Action: "key", Name: "command-v"}, {Action: "type", Value: strings.Repeat("q", maxInputBytes+1)},
		{Action: "clipboard.write", Identifier: "unrelated", Value: "test"}, {Action: "type", Value: string([]byte{0xff})},
	} {
		if act.ValidInput(true) {
			t.Fatal("bad action", act.Action)
		}
	}
	if !validInputJSON([]byte(`{"value":"null"}`)) || validInputJSON([]byte(`{"point":[null,1]}`)) {
		t.Fatal("invalid null handling")
	}
	tree := &ControlTree{Nodes: []ControlNode{{Role: "field", Focused: true, Identifier: "draft"}}}
	if !focusedField(tree, "draft") || focusedField(tree, "other") {
		t.Fatal("incorrect field")
	}
	tree.Nodes[0].Secure = true
	if focusedField(tree, "") {
		t.Fatal("password field accepted")
	}
	tree.Nodes = append(tree.Nodes, ControlNode{Role: "search", Focused: true})
	if focusedField(tree, "") {
		t.Fatal("multiple editors accepted")
	}
}

func TestKeyboardReportsAndRelease(t *testing.T) {
	for name, expected := range map[string]keyPress{"a": {4, 0}, "Z": {29, 225}, "!": {30, 225}, "9": {38, 0}, "/": {56, 0}, "right": {79, 0}, "return": {40, 0}} {
		p, ok := keyboardKey(name)
		if !ok || p != expected {
			t.Fatalf("unexpected usage %s %v", name, p)
		}
	}
	down := keyboardReport(keyPress{0x19, 0xe3}, 0x0102030405060708)
	if len(down) != 39 || down[0] != 1 || down[4] != 2 || down[29] != 8 || down[31] != 8 || down[37] != 0 {
		t.Fatal(down)
	}
	released := keyboardReport(keyPress{}, 0)
	if !bytes.Equal(released[1:], make([]byte, 38)) {
		t.Fatal("keys held")
	}
}

func TestKeyboardRequiresInteractiveControlAndClosesOnce(t *testing.T) {
	for _, r := range []VideoRequest{{Keyboard: true, Seconds: 1}, {Keyboard: true, Check: true}, {Keyboard: true, Interactive: true, Seconds: 1}} {
		if validateVideo(&r) == nil {
			t.Fatal("unexpected keyboard outside control")
		}
	}
	if validateVideo(&VideoRequest{Keyboard: true, Control: true, Native: true, Interactive: true, Seconds: 5}) != nil {
		t.Fatal("keyboard rejected")
	}
	closed := 0
	k := attachedKeyboard{release: func() { closed++ }}
	k.close()
	k.close()
	if closed != 1 || k.release != nil {
		t.Fatal("keyboard lifetime")
	}
}

func TestInspectionOwnsOnlyItsCurrentLifetime(t *testing.T) {
	parent := t.Context()
	life, cancel := context.WithCancel(parent)
	i := inspector{lifetime: life, cancel: cancel, client: axClient{inbox: make(accessibilityInbox, 1)}}
	i.client.inbox <- []byte("old")
	i.close()
	i.close()
	if life.Err() == nil || parent.Err() != nil || i.lifetime != nil || i.client.inbox != nil {
		t.Fatal("inner shutdown disturbed outer transport")
	}
}

func TestLaunchExclusiveScope(t *testing.T) {
	a := VideoAction{Action: "launch", BundleIdentifier: "dev.lyo.fixture"}
	r := VideoRequest{Control: true, Interactive: true, Seconds: 30}
	if a.validateFor(r) != nil || a.Validate() == nil {
		t.Fatal("launch allowed outside Control")
	}
	for _, other := range []VideoAction{
		{Action: "launch", Value: "--launch", BundleIdentifier: a.BundleIdentifier},
		{Action: "launch", BundleIdentifier: "file:///example"},
		{Action: "launch", Identifier: "field", BundleIdentifier: a.BundleIdentifier},
		{Action: "button", Name: "home", BundleIdentifier: a.BundleIdentifier},
		{Action: "tree", BundleIdentifier: a.BundleIdentifier},
		{Action: "touch.down", Point: []float64{0.5, 0.6}, BundleIdentifier: a.BundleIdentifier},
	} {
		if other.validateFor(r) == nil {
			t.Fatalf("accepted %v", other)
		}
	}
}
