package main

import (
	"context"
	"testing"
	"time"

	"github.com/zjz-connect/ios-ota/internal/linkcore"
)

func sampleFocus() *controlFocus {
	return &controlFocus{Anchor: "Editor", Heading: []float64{.2, .04, .6, .07}, Area: []float64{0, .64, 1, .34}}
}

func TestNavigationFocus(t *testing.T) {
	for _, a := range [][]float64{
		{.04, .05, .1, .05}, {.86, .05, .1, .05}, {.45, .005, .1, .025}, {.3, .18, .4, .14},
	} {
		f := sampleFocus()
		f.Area = a
		o := &observation{Items: []element{phoneLabel("Editor", .5, .08)}}
		if !f.valid() || !f.admits(o, []float64{a[0] + a[2]/2, a[1] + a[3]/2}) || f.admits(o, []float64{.5, .08}) {
			t.Fatalf("navigation focus %+v", f)
		}
	}
	for _, a := range [][]float64{{.18, .06, .08, .05}, {.32, .05, .4, .04}, {0, 0, 1, 1}, {.65, .09, .3, .05}, {.1, .6}} {
		f := sampleFocus()
		f.Area = a
		if f.valid() {
			t.Fatalf("invalid navigation focus %+v", f)
		}
	}
}

func TestHeadingTapUsesOnlyTheLastDeliveryAndCurrentLabels(t *testing.T) {
	c, now := fixtureLive(t)
	c.feedback = "text"
	now.Items = []element{phoneLabel("Settings", .2, .14), phoneLabel("General", .25, .43)}
	old := *now
	old.Items = append([]element(nil), now.Items...)
	old.Revision = 2
	old.Frame = 0
	// An unrelated row changed while the agent was deciding.
	for i := 0; i < 35; i++ {
		old.grid[48*cols+10+i] ^= 128
	}
	c.presented = &old
	goTap := func(body string) (any, error) {
		ctx, stop := context.WithTimeout(t.Context(), time.Second)
		defer stop()
		return c.execute(ctx, rpcRequest{Method: "tap", Params: []byte(body)})
	}
	for _, bad := range []string{
		`{"revision":2,"text":"General"}`,
		`{"revision":1,"anchor":"Settings","text":"General"}`,
		`{"revision":2,"anchor":"General","text":"General"}`,
		`{"revision":2,"anchor":"General","text":"Settings"}`,
		`{"revision":2,"anchor":"Settings","point":[0.25,0.43]}`,
		`{"revision":2,"anchor":"Settings","label":"General"}`,
		`{"anchor":"Settings","text":"General"}`,
	} {
		if _, err := goTap(bad); err == nil || len(c.actions) > 0 {
			t.Fatal("unsafe tap", bad)
		}
	}
	const good = `{"revision":2,"anchor":"Settings","text":"General"}`
	for _, change := range []func(*observation){
		func(o *observation) { o.Generation++ },
		func(o *observation) { o.focus = sampleFocus() },
		func(o *observation) { o.Items[1].Bounds[1] += .02 },
		func(o *observation) { o.Items[0].Bounds[0] += .04 },
		func(o *observation) { o.Items[0].Confidence = .1 },
		func(o *observation) { o.Items[1].Disabled = true },
		func(o *observation) { o.Items[1].Secure = true },
		func(o *observation) { o.Items = append(o.Items, o.Items[0]) },
		func(o *observation) { o.Items = append(o.Items, o.Items[1]) },
		func(o *observation) { o.grid[82*cols+23] ^= 129; o.grid[82*cols+24] ^= 129 },
	} {
		altered := old
		altered.Items = append([]element(nil), old.Items...)
		change(&altered)
		c.presented = &altered
		if _, err := goTap(good); err != errStale || len(c.actions) > 0 {
			t.Fatal("unseen or changed label accepted", err)
		}
	}
	c.presented = &old
	lift := time.Now()
	c.receipts <- linkcore.Response{Generation: c.generation, Swipe: &linkcore.SwipeReceipt{ReleasedAt: &lift}}
	result, err := goTap(good)
	if err != nil || result.(actionResult).Outcome != "sent" || c.presented != nil || len(c.actions) != 1 {
		t.Fatal(result, err)
	}
	if a := <-c.actions; a.Action != "tap" || len(a.Point) != 2 || a.Point[0] != .25 || a.Point[1] != .43 {
		t.Fatal(a)
	}
	if _, err := goTap(good); err != errStale || len(c.actions) != 0 {
		t.Fatal("reused a prior decision", err)
	}
}

func TestLaunchDropsOldFocusAndConfirmsNewLabel(t *testing.T) {
	c, o := fixtureLive(t)
	c.feedback = "text"
	f := sampleFocus()
	c.live.focus.Store(f)
	c.presented = o
	sent := time.Now()
	c.receipts <- linkcore.Response{OK: true, Event: "control_reply", Generation: c.generation, Input: &linkcore.InputResult{Outcome: "sent", At: sent}}
	r, err := c.launch(t.Context(), []byte(`{"bundle_identifier":"dev.lyo.control-fixture"}`))
	if err != nil || r.(actionResult).Outcome != "sent" || c.presented != nil || c.live.focus.Load() != nil || c.live.stable.Load() != nil || len(c.actions) != 1 {
		t.Fatal(r, err)
	}
	c.live.stable.Store(o)
	verified := c.verify(t.Context(), actionResult{Outcome: "unknown", Reason: "receipt_unavailable"}, &selector{Text: "Play"}, time.Second, o.Received.Add(-time.Millisecond))
	if !verified.Verified || verified.Outcome != "done" || verified.Reason != "" {
		t.Fatal(verified)
	}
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
