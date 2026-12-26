package main

import (
	"context"
	"fmt"
	"io"
	"strings"

	"heracles/backend/config"
	"heracles/backend/logging"
	"heracles/backend/orchestration/diagnostics"
)

// diagnosticsConfig maps the configuration onto the diagnostics service's.
func diagnosticsConfig(cfg *config.AppConfig) diagnostics.Config {
	return diagnostics.Config{
		RunnerImage:  cfg.Deployment.Images.Runner.Image,
		QEMUImage:    cfg.Deployment.Images.QEMU.Image,
		NetworkImage: cfg.Deployment.Images.Network.Image,
		OpenPLCImage: cfg.Deployment.Images.OpenPLC.Image,
		APIAddress:   cfg.API.Address,
		ScenariosDir: cfg.Paths.ScenariosDir,
		VMDir:        cfg.Paths.VMDir,
		HwsimModule:  cfg.Diagnostics.HwsimModule,
		// #nosec G115 -- validated positive.
		MinFreeBytes:    uint64(cfg.Diagnostics.MinFreeBytes),
		HardwarePorts:   cfg.Hardware.Ports,
		HardwareDevices: cfg.Hardware.Devices,
		CheckTimeout:    cfg.Diagnostics.CheckTimeout,
	}
}

// verifyEnvironment prints every diagnostics result to w and fails when a
// check reports StatusError: no scenario could be deployed. It then runs
// probeFilter, so a host that cannot filter fails the startup instead of
// deploying unfiltered: after the checks, which say what a missing privilege
// needs.
func verifyEnvironment(ctx context.Context, diag *diagnostics.Service, probeFilter func(context.Context) error, w io.Writer) error {
	return stage(w, "Verifying environment", func() (string, error) {
		var failed []string
		for _, result := range diag.RunAll(ctx) {
			printCheckResult(w, result)
			if result.Status == diagnostics.StatusError {
				failed = append(failed, result.Label)
			}
		}
		if len(failed) > 0 {
			return "", fmt.Errorf("environment verification failed: %s", strings.Join(failed, ", "))
		}
		if err := probeFilter(ctx); err != nil {
			return "", err
		}
		return "Environment verification passed", nil
	})
}

// warnIfRoot prints a [WARN] when euid is 0, with the capability grant to
// use instead of sudo.
func warnIfRoot(w io.Writer, euid int) {
	if euid != 0 {
		return
	}
	printTagged(w, "[WARN]", logging.ColorYellow, "running as root - scenario files this process writes will be owned by root")
	printMore(w, "fix: sudo setcap "+diagnostics.FileGrant+" on the binary, then run it without sudo")
}
