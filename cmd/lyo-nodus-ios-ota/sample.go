package main

import (
	"context"
	"errors"
	"flag"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/zjz-connect/ios-ota/internal/linkcore"
)

func sample(args []string) error {
	flags := flag.NewFlagSet("sample", flag.ContinueOnError)
	profile := flags.String("profile", "", "paired device profile")
	metric := flags.String("metric", "", "process, fps, network or notifications")
	launch := flags.Bool("launch", false, "bring the selected app to the foreground before sampling")
	app := flags.String("app-id", "", "running app bundle identifier for process sampling")
	duration := flags.Duration("duration", 60*time.Second, "observation period (1s–30m, whole seconds)")
	if err := flags.Parse(args); err != nil {
		return err
	}
	if flags.NArg() != 0 || *duration%time.Second != 0 || *duration < time.Second || *duration > 30*time.Minute {
		return errors.New("sample requires a whole-second duration from 1s to 30m and no positional arguments")
	}
	if err := required(*profile, "--profile"); err != nil {
		return err
	}
	if _, err := linkcore.LoadConfig(*profile); err != nil {
		return err
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	ctx, cancel := context.WithTimeout(ctx, *duration+45*time.Second)
	defer cancel()
	return linkcore.Call(ctx, *profile, linkcore.Request{Command: "sample", Sample: &linkcore.SampleRequest{Launch: *launch, Metric: *metric, BundleIdentifier: *app, DurationSeconds: int(*duration / time.Second)}}, func(r linkcore.Response) { emit(r) })
}
