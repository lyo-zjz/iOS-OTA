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
