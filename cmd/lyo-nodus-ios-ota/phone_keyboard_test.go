package main

import (
	"context"
	"encoding/json"
	"math"
	"testing"
	"time"

	"github.com/zjz-connect/ios-ota/internal/linkcore"
)

func phoneLabel(label string, x, y float64) element {
	return element{Text: label, Bounds: rect{x - .02, y - .012, .04, .024}, Confidence: .97}
}
func keyboardFixture() []element {
	els := []element{phoneLabel("Editor", .5, .08), phoneLabel("123", .13, .88)}
	for i, line := range letterRows {
		for j, r := range line {
			if r == 'o' || r == 'a' || r == 'l' {
				continue
			}
			x := .055 + .098*(float64(j)+float64(10-len(line))/2)
			els = append(els, phoneLabel(string(r), x, .708+.058*float64(i)))
		}
	}
	return els
}
func TestPhoneKeyboardLayout(t *testing.T) {
	screen := &observation{Items: keyboardFixture()}
	k, ok := phoneKeys(screen)
	if !ok || k.numbers {
		t.Fatal(k)
	}
	for _, tt := range []struct {
		letter byte
		x, y   float64
	}{{'a', .104, .766}, {'z', .202, .824}, {'o', .839, .708}, {'p', .937, .708}} {
		p := k.point(tt.letter)
		if len(p) != 2 || math.Abs(p[0]-tt.x) > .001 || math.Abs(p[1]-tt.y) > .001 {
			t.Fatal(tt, p)
		}
	}
	if k.point('\n') != nil || k.point(' ') != nil {
		t.Fatal("non-letter key inferred")
	}
	screen.Items = append(screen.Items, phoneLabel("示例", .3, .3), phoneLabel("示例", .2, .65))
	if p := k.candidatePoint(screen, "示例"); len(p) != 2 || math.Abs(p[0]-.2) > .001 {
		t.Fatal(p)
	}
	screen.Items = append(screen.Items, phoneLabel("示例", .4, .65))
	if k.candidatePoint(screen, "示例") != nil || k.candidatePoint(screen, "示") != nil {
		t.Fatal("ambiguous or partial prediction")
	}
	screen.Items = screen.Items[:9]
	if _, ok := phoneKeys(screen); ok {
		t.Fatal("partial row accepted")
	}
	screen.Items = nil
	for i, r := range "1234567890" {
		screen.Items = append(screen.Items, phoneLabel(string(r), .05+float64(i)/10, .707))
	}
	if d, ok := phoneKeys(screen); !ok || !d.numbers || d.point('q') != nil {
		t.Fatal(d)
	}
}
func TestPhoneKeyboardScope(t *testing.T) {
	first := &observation{Items: keyboardFixture(), Revision: 4, Generation: 9, Width: 1280, Height: 2700, Frame: 110}
	board, _ := phoneKeys(first)
	// The iOS insertion point extends below the text baseline.
	for y, want := range map[int]bool{15: false, 65: false, 118: true, 125: false, 136: false} {
		caret := *first
		for j := 0; j < 5; j++ {
			caret.grid[(y+j)*cols+24] = 48
		}
		if keyboardContext(first, &caret, board) != want {
			t.Fatal("incorrect blink region", y)
		}
	}
	now := *first
	now.Frame++
	now.Revision++
	for i := 115; i < 120; i++ {
		now.grid[i*cols+16] = 40
	}
	if !keyboardContext(first, &now, board) || board.edited(first, &now) {
		t.Fatal("caret mistaken for a typed key")
	}
	for _, index := range []int{12, 115*cols + 24, 155*cols + 48} {
		different := now
		different.grid[index] = 88
		if keyboardContext(first, &different, board) {
			t.Fatal("changed header, field or key", index)
		}
	}
	now.grid[118*cols+25] = 88
	if !board.edited(first, &now) {
		t.Fatal("missing input update")
	}
	now = *first
	now.Generation++
	if keyboardContext(first, &now, board) {
		t.Fatal("generation rollover")
	}
}
func TestPhoneKeyboardRefusesUnobservedInput(t *testing.T) {
	c, o := fixtureLive(t)
	c.feedback = "text"
	o.Items = keyboardFixture()
	c.presented = o
	for _, bad := range []struct{ name, params string }{
		{"type", `{"value":"hi","revision":3}`},
		{"type", `{"anchor":"Editor","value":"a\\n","revision":3}`},
		{"type", `{"anchor":"Editor","value":"a","revision":1}`},
		{"type", `{"anchor":"Elsewhere","value":"a","revision":3}`},
		{"type", `{"anchor":"Editor","value":"a","candidate":"no!","revision":3}`},
		{"key", `{"anchor":"Editor","revision":3,"point":[0.4,0.2]}`},
		{"key", `{"anchor":"Editor","revision":3,"name":"return"}`},
		{"key", `{"anchor":"Editor","revision":3,"point":[0.4,0.7],"value":"a"}`},
	} {
		if _, e := c.execute(t.Context(), rpcRequest{Method: bad.name, Params: json.RawMessage(bad.params)}); e == nil || len(c.actions) > 0 {
			t.Fatal(bad)
		}
	}
	at := time.Now()
	c.receipts <- linkcore.Response{Generation: 8, Swipe: &linkcore.SwipeReceipt{ReleasedAt: &at}}
	result, e := c.execute(t.Context(), rpcRequest{Method: "type", Params: []byte(`{"anchor":"Editor","revision":3,"value":"a"}`)})
	if e != nil || result.(actionResult).Taps != 1 || result.(actionResult).Outcome != "sent" {
		t.Fatal(result, e)
	}
	if a := <-c.actions; a.Action != "tap" || len(a.Point) != 2 || math.Abs(a.Point[0]-.104) > .001 {
		t.Fatal(a)
	}
	if c.presented != nil {
		t.Fatal("last view reused after a touch")
	}
	c.presented = o
	c.receipts <- linkcore.Response{Generation: 8, Swipe: &linkcore.SwipeReceipt{ReleasedAt: &at}}
	ctx, stop := context.WithTimeout(t.Context(), 60*time.Millisecond)
	defer stop()
	r, e := c.execute(ctx, rpcRequest{Method: "type", Params: []byte(`{"anchor":"Editor","revision":3,"value":"abc"}`)})
	if e != nil || r.(actionResult).Outcome != "unknown" || r.(actionResult).Taps != 1 || len(c.actions) != 1 {
		t.Fatal(r, e)
	}
	if a := <-c.actions; a.Action != "tap" {
		t.Fatal(a)
	}
	if c.live.spelling.Load() || c.presented != nil {
		t.Fatal("partial input did not release the observer")
	}
}

func TestSpellingBoundaries(t *testing.T) {
	for _, tc := range []struct {
		value, candidate string
		valid            bool
	}{
		{"ceshi xiaoxi", "测试 消息", true},
		{"hi", "", true},
		{"abc def", "", false},
		{"ceshi xiaoxi", "测试消息", false},
		{"ceshi xiaoxi", "测试 ", false},
		{"ceshi  xiaoxi", "测试  消息", false},
		{"ceshi\nxiaoxi", "测试 消息", false},
		{"ceshi xiaoxi", "测试 消息!", false},
		{"ceshi xiaoxi", "测试\n消息", false},
		{"ceshi", "测试 消息", false},
	} {
		p := phoneRequest{Revision: 1, Anchor: "Editor", Value: tc.value, Candidate: tc.candidate}
		if p.valid("type") != tc.valid {
			t.Fatal(tc)
		}
	}
}

func TestWordDoesNotRunPastUnknownInput(t *testing.T) {
	c, o := fixtureLive(t)
	o.Items = keyboardFixture()
	c.feedback, c.presented = "text", o
	// No confirmed lift, so even a valid phrase can dispatch only once.
	c.receipts <- linkcore.Response{Generation: 8}
	raw := []byte(`{"jsonrpc":"2.0","id":11,"method":"type","params":{"anchor":"Editor","revision":3,"value":"ceshi xiaoxi","candidate":"测试 消息"}}`)
	reply, _ := c.dispatch(t.Context(), raw, map[string]bool{})
	r, ok := reply.Result.(actionResult)
	if !ok || r.Outcome != "unknown" || r.Reason != "receipt_unavailable" || r.Sent != nil || r.Taps != 0 || r.Timing == nil || r.ResponseMS == nil ||
		len(c.actions) != 1 || c.presented != nil || c.live.spelling.Load() {
		t.Fatal(reply)
	}
	if a := <-c.actions; a.Action != "tap" || a.Value != "" {
		t.Fatal(a)
	}
}

func TestWordRequiresVisibleDraft(t *testing.T) {
	c, o := fixtureLive(t)
	c.feedback, c.presented = "text", o
	o.Items = keyboardFixture()
	f := sampleFocus()
	o.limitTo(f)
	c.live.focus.Store(f)
	ctx, stop := context.WithTimeout(t.Context(), time.Second)
	defer stop()
	_, err := c.execute(ctx, rpcRequest{Method: "type", Params: []byte(`{"anchor":"Editor","revision":3,"value":"cs xx","candidate":"测试 消息"}`)})
	if err == nil || err.Error() != "draft_outside_focus" || len(c.actions) > 0 {
		t.Fatal(err)
	}
}

func TestFreshLetterEvidence(t *testing.T) {
	ref := &observation{Width: 1320, Height: 2868, Generation: 8, Frame: 15, Items: keyboardFixture()}
	k, _ := phoneKeys(ref)
	anchor := ref.Items[0].Bounds
	key := k.point('x')
	edit := *ref
	edit.Frame++
	for i := 0; i < 5; i++ {
		edit.grid[117*cols+14+i] = 120
	}
	if ok, err := k.progress(ref, ref, &edit, anchor, key); !ok || err != nil {
		t.Fatal(ok, err)
	}
	for _, test := range []struct {
		name   string
		modify func(*observation)
	}{
		{"old frame", func(o *observation) { o.Frame = ref.Frame }},
		{"session", func(o *observation) { o.Generation++ }},
		{"focus", func(o *observation) { o.focus = sampleFocus() }},
		{"other-app", func(o *observation) {
			for i := 0; i < 8; i++ {
				o.grid[15*cols+45+i] = 220
			}
		}},
		{"next-key", func(o *observation) {
			for i := 0; i < 4; i++ {
				o.grid[158*cols+27+i] = 220
			}
		}},
		{"layout", func(o *observation) {
			for i := 0; i < 30; i++ {
				o.grid[135*cols+13+i] = 198
			}
		}},
		{"language switch", func(o *observation) {
			for i := 0; i < 35; i++ {
				o.grid[169*cols+20+i] = 120
			}
		}},
		{"hidden", func(o *observation) {
			for i := 125 * cols; i < 175*cols; i++ {
				o.grid[i] = 127
			}
		}},
	} {
		o := edit
		test.modify(&o)
		if ok, _ := k.progress(ref, ref, &o, anchor, key); ok {
			t.Fatal(test.name)
		}
	}
	edit.Items = []element{phoneLabel("文本测试", .17, .613), phoneLabel("测试", .12, .66)}
	if !k.draftEcho(ref, &edit, "测试") || k.draftEcho(ref, &edit, "文本") || k.draftEcho(&edit, &edit, "测试") {
		t.Fatal("incorrect draft source or suffix")
	}
	edit.Items[0].Secure = true
	if k.draftEcho(ref, &edit, "测试") {
		t.Fatal("protected field")
	}
}

func TestEditorStripBlinkAndNarrowLetter(t *testing.T) {
	var before, after editorStrip
	for y := 4; y < 14; y++ {
		for x := 14; x < 20; x++ {
			after[y*editorCols+x] = 149
		}
	}
	if before.changed(&after, nil) {
		t.Fatal("caret blink")
	}
	after[3*editorCols+73] = 250
	if before.changed(&after, nil) {
		t.Fatal("isolated stray point")
	}
	for y := 6; y < 13; y++ {
		after[y*editorCols+22] = 100
	}
	if !before.changed(&after, nil) {
		t.Fatal("missing narrow edit")
	}
	if before.changed(&after, &controlFocus{Area: []float64{.2, .5, .8, .48}}) {
		t.Fatal("outside focus")
	}
}
func TestFeedbackLaunchNeedsNewVisualLabel(t *testing.T) {
	c, _ := fixtureLive(t)
	c.feedback = "text"
	_, e := c.launch(t.Context(), []byte(`{"bundle_identifier":"dev.lyo.control-fixture","expect":{"text":"Play"}}`))
	if e == nil || e.Error() != "already_visible" || len(c.actions) != 0 {
		t.Fatal(e)
	}
	c.feedback = ""
	_, e = c.launch(t.Context(), []byte(`{"bundle_identifier":"dev.lyo.control-fixture","expect":{"text":"Next"}}`))
	if e != errParams || len(c.actions) != 0 {
		t.Fatal(e)
	}
}
