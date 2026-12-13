package main

import (
	"context"
	"errors"
	"flag"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/zjz-connect/ios-ota/internal/linkcore"
)

func swipePoint(text string) ([]float64, error) {
	parts := strings.Split(text, ",")
	if len(parts) != 2 {
		return nil, errors.New("swipe requires two points in x,y form")
	}
	point := make([]float64, 2)
	for i, part := range parts {
		value, err := strconv.ParseFloat(part, 64)
		if err != nil || !(value >= 0 && value <= 1) {
			return nil, errors.New("each coordinate must be between zero and one")
		}
		point[i] = value
	}
	return point, nil
}

func swipe(args []string) error {
	flags := flag.NewFlagSet("swipe", flag.ContinueOnError)
	profile := flags.String("profile", "", "paired device profile")
	var r linkcore.SwipeRequest
	flags.BoolVar(&r.Check, "check", false, "discover the touchscreen without sending input")
	from := flags.String("from", "", "normalized starting point x,y")
	to := flags.String("to", "", "normalized ending point x,y")
	duration := flags.Duration("duration", 400*time.Millisecond, "drag duration (50ms–10s, whole milliseconds)")
	flags.StringVar(&r.Metric, "metric", "", "optional simultaneous observation (fps or process)")
	flags.StringVar(&r.BundleIdentifier, "app-id", "", "running app identifier for process observations")
	if err := flags.Parse(args); err != nil {
		return err
	}
	if err := required(*profile, "--profile"); err != nil {
		return err
	}
	if flags.NArg() != 0 || (r.Check && flags.NFlag() != 2) {
		return errors.New("swipe accepts flags only, use --check with --profile alone")
	}
	if !r.Check {
		var err error
		if r.From, err = swipePoint(*from); err != nil {
			return err
		}
		if r.To, err = swipePoint(*to); err != nil {
			return err
		}
		if *duration%time.Millisecond != 0 {
			return errors.New("swipe duration must use whole milliseconds")
		}
		r.DurationMS = int(duration.Milliseconds())
	}
	if _, err := linkcore.LoadConfig(*profile); err != nil {
		return err
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	ctx, cancel := context.WithTimeout(ctx, 45*time.Second)
	defer cancel()
	return callAndEmit(ctx, *profile, linkcore.Request{Command: "swipe", Swipe: &r})
}
