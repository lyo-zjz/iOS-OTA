package linkcore

import (
	"context"
	"net"
	"net/netip"
	"runtime"
	"strconv"
	"strings"
	"time"
)

const ModuleVersion = "2.20.0"
const PinnedLinkCoreCommit = "ce32daee2115b3d25eebb1f23cfa892df0e82503"

type DoctorReport struct {
	MacOS              bool   `json:"macos"`
	Arm64              bool   `json:"arm64"`
	BuildMetadataValid bool   `json:"build_metadata_valid"`
	BuildVersion       string `json:"build_version"`
	LinkCoreCommit     string `json:"link_core_commit"`
	PatchSHA256        string `json:"patch_sha256"`
	ProfileValid       bool   `json:"profile_valid"`
	PairRecordValid    bool   `json:"pair_record_valid"`
	*Continuity
	SessionVerified      bool   `json:"session_verified"`
	SessionCheck         string `json:"session_check"`
	RemoteListenerOpen   bool   `json:"remote_listener_open"`
	RemoteListenerStatus string `json:"remote_listener_status"`
}

type BuildMetadata struct {
	Version        string
	LinkCoreCommit string
	PatchSHA256    string
}

func listenerOpen(ctx context.Context, config Config) bool {
	dialer := net.Dialer{Timeout: min(3*time.Second, config.ConnectTimeout())}
	connection, err := dialer.DialContext(ctx, "tcp", net.JoinHostPort(config.TargetTailnetIP, strconv.Itoa(config.RemotePairingPort)))
	if err != nil {
		return false
	}
	_ = connection.Close()
	return true
}

// ValidateBuildMetadata checks the actual executable before version/doctor success.
func ValidateBuildMetadata(metadata BuildMetadata) error {
	if metadata.Version != ModuleVersion || metadata.LinkCoreCommit != PinnedLinkCoreCommit {
		return coded("build_metadata_invalid", "binary version or Link Core commit does not match the pinned module", nil)
	}
	if len(metadata.PatchSHA256) != 64 {
		return coded("build_metadata_invalid", "binary has no valid downstream patch hash", nil)
	}
	for _, character := range metadata.PatchSHA256 {
		if !strings.ContainsRune("0123456789abcdef", character) {
			return coded("build_metadata_invalid", "binary downstream patch hash is malformed", nil)
		}
	}
	return nil
}

func Doctor(ctx context.Context, profilePath string, metadata BuildMetadata) (DoctorReport, error) {
	report := DoctorReport{
		MacOS:          runtime.GOOS == "darwin",
		Arm64:          runtime.GOARCH == "arm64",
		BuildVersion:   metadata.Version,
		LinkCoreCommit: metadata.LinkCoreCommit,
		PatchSHA256:    metadata.PatchSHA256,
	}
	if !report.MacOS || !report.Arm64 {
		return report, coded("platform_unsupported", ServiceName+" requires macOS arm64", nil)
	}
	if err := ValidateBuildMetadata(metadata); err != nil {
		return report, err
	}
	report.BuildMetadataValid = true
	config, err := LoadConfig(profilePath)
	if err != nil {
		return report, err
	}
	report.ProfileValid = true
	if err := ValidatePairRecord(config); err != nil {
		return report, err
	}
	report.PairRecordValid = true
	report.RemoteListenerOpen = listenerOpen(ctx, config)
	report.RemoteListenerStatus = "cold"
	if report.RemoteListenerOpen {
		report.RemoteListenerStatus = "open"
	}
	var reply Response
	err = Call(ctx, profilePath, Request{Command: "services"}, func(r Response) { reply = r })
	return finishDoctor(report, reply, err)
}

func IsTailnetAddress(value string) bool {
	address, err := netip.ParseAddr(strings.TrimSpace(value))
	return err == nil && (tailscaleIPv4.Contains(address) || tailscaleIPv6.Contains(address))
}
