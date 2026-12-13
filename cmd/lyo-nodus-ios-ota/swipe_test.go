package main

import (
	"strings"
	"testing"
)

func TestSwipeFlags(t *testing.T) {
	for _, s := range []string{"", "1", "1,2", ",", "0,0,0", "NaN,0", "+Inf,0", "0,-0.01"} {
		if _, err := swipePoint(s); err == nil {
			t.Fatalf("accepted %q", s)
		}
	}
	if point, err := swipePoint("0.4,1"); err != nil || point[0] != 0.4 || point[1] != 1 {
		t.Fatal(point, err)
	}
	for _, extra := range [][]string{{"--duration", "400ms"}, {"--from", "0,0"}, {"--metric", "fps"}, {"--app-id", "dev.example.app"}, {"extra"}} {
		err := swipe(append([]string{"--profile", "unused", "--check"}, extra...))
		if err == nil || !strings.Contains(err.Error(), "--check") {
			t.Fatalf("check accepted %v, %v", extra, err)
		}
	}
	if err := swipe([]string{"--profile", "unused", "--from", "0,0", "--to", "1,1", "--duration", "50.1ms"}); err == nil || !strings.Contains(err.Error(), "whole milliseconds") {
		t.Fatal(err)
	}
}
