package main

import (
	"context"
	"errors"
	"flag"
	"math"
	"time"

	"github.com/zjz-connect/ios-ota/internal/linkcore"
)

func location(args []string) error {
	if len(args) < 1 {
		return errors.New("location requires status, set, restore or export")
	}
	action := args[0]
	flags := flag.NewFlagSet("location "+action, flag.ContinueOnError)
	profile := flags.String("profile", "", "absolute profile path")
	req := linkcore.LocationRequest{Action: action}
	var output string
	switch action {
	case "set":
		req.Latitude = flags.Float64("latitude", math.NaN(), "latitude in degrees")
		req.Longitude = flags.Float64("longitude", math.NaN(), "longitude in degrees")
	case "export":
		flags.StringVar(&output, "output", "", "new private connection document")
	case "status", "restore":
	default:
		return errors.New("unknown location action")
	}
	if err := flags.Parse(args[1:]); err != nil {
		return err
	}
	if flags.NArg() != 0 {
		return errors.New("unexpected location argument")
	}
	if err := required(*profile, "--profile"); err != nil {
		return err
	}
	if action == "export" {
		if err := required(output, "--output"); err != nil {
			return err
		}
		if err := linkcore.ExportLocation(*profile, output); err != nil {
			return err
		}
		emit(map[string]any{"ok": true, "event": "location_exported"})
		return nil
	}
	if action == "set" && (math.IsNaN(*req.Latitude) || math.IsNaN(*req.Longitude) || math.Abs(*req.Latitude) > 90 || math.Abs(*req.Longitude) > 180) {
		return errors.New("set requires a valid latitude and longitude")
	}
	if _, err := linkcore.LoadConfig(*profile); err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	return callAndEmit(ctx, *profile, linkcore.Request{Command: "location", Location: &req})
}
