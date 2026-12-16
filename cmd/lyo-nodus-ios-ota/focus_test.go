package main

import (
	"context"
	"github.com/zjz-connect/ios-ota/internal/linkcore"
	"testing"
	"time"
)

func sampleFocus() *controlFocus {
	return &controlFocus{Anchor: "Editor", Heading: []float64{.2, .04, .6, .07}, Area: []float64{0, .64, 1, .34}}
}

func TestFocusResistsOnlyUnrelatedMotion(t *testing.T) {
	f := sampleFocus()
	if !f.valid() {
		t.Fatal(f)
	}
	a := observation{Width: 1280, Height: 2790, Frame: 2, Generation: 7}
	b := a
	for j := 40; j < 91; j++ {
		for i := 8; i < 36; i++ {
			b.grid[j*cols+i] = 180
		}
	}
	if _, diff := changes(&a, &b); !diff {
		t.Fatal("expected animation")
	}
	a.limitTo(f)
	b.limitTo(f)
	if _, diff := changes(&a, &b); diff {
		t.Fatal("animation changed a focused decision")
	}
	for _, row := range []int{16, 152} {
		c := b
		c.grid[cols*row+42] = 127
		c.grid[cols*row+43] = 127
		if _, diff := changes(&a, &c); !diff {
			t.Fatal("missed a change to the heading or target")
		}
	}
	list := append(keyboardFixture(), phoneLabel("Background", .5, .34))
	a.Items = f.elements(list)
	if len(a.Items) != len(list)-1 || !f.admits(&a, []float64{.5, .8}) || f.admits(&a, []float64{.5, .46}) || f.admits(&a, nil) {
		t.Fatal("focus boundary")
	}
	a.Items = append(a.Items, a.Items[0])
	if f.admits(&a, []float64{.5, .8}) {
		t.Fatal("ambiguous anchor")
	}
}
func TestFocusedInputRefusesUnseenTargets(t *testing.T) {
	c, initial := fixtureLive(t)
	c.feedback = "image"
	f := sampleFocus()
	c.live.focus.Store(f)
	if _, e := c.live.read(time.Time{}); e != errStale {
		t.Fatal("pre-focus frame admitted")
	}
	initial.limitTo(f)
	initial.Items = keyboardFixture()
	if e := c.checkRevision(&initial.Revision, []float64{.2, .7}); e != nil {
		t.Fatal(e)
	}
	for _, target := range [][]float64{nil, {.2, .4}, {.3, .08}} {
		if c.checkRevision(&initial.Revision, target) == nil {
			t.Fatal("unfocused target admitted")
		}
	}
	if c.checkRevision(&initial.Revision) == nil {
		t.Fatal("drag admitted")
	}
	if _, e := c.execute(t.Context(), rpcRequest{Method: "read", Params: []byte(`{"focus":{"anchor":"Title","heading":[0,0,1,0.1],"area":[0,0,2,2]}}`)}); e != errParams {
		t.Fatal(e)
	}
	ctx, stop := context.WithTimeout(t.Context(), time.Second)
	defer stop()
	now := time.Now()
	c.receipts <- linkcore.Response{Generation: 8, Swipe: &linkcore.SwipeReceipt{ReleasedAt: &now}}
	v, e := c.execute(ctx, rpcRequest{Method: "tap", Params: []byte(`{"revision":3,"point":[0.6,0.8]}`)})
	if e != nil || v.(actionResult).Outcome != "sent" || len(c.actions) != 1 {
		t.Fatal(v, e)
	}
	initial.Items = nil
	if c.checkRevision(&initial.Revision, []float64{.2, .7}) == nil {
		t.Fatal("missing anchor")
	}
	c.live.focus.Store(nil)
	if _, e := c.live.read(time.Time{}); e != errStale {
		t.Fatal("focused reading survived focus reset")
	}
}
