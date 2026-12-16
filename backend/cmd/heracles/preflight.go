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
		RunnerImage:      cfg.Deployment.RunnerImage,
		QEMUImage:        cfg.Deployment.QEMUImage,
		FRRImage:         cfg.Deployment.FRRImage,
		OpenPLCImage:     cfg.Deployment.OpenPLCImage,
		APIAddress:       cfg.API.Address,
		ScenariosDir:     cfg.Paths.ScenariosDir,
		VMDir:            cfg.Paths.VMDir,
		WirelessBinaries: cfg.Diagnostics.WirelessBinaries,
		HwsimModule:      cfg.Diagnostics.HwsimModule,
		NetworkModules:   cfg.Diagnostics.NetworkModules,
		CANModules:       cfg.Diagnostics.CANModules,
		KVMModules:       cfg.Diagnostics.KVMModules,
		// #nosec G115 -- validated positive.
		MinFreeBytes:    uint64(cfg.Diagnostics.MinFreeBytes),
		HardwarePorts:   cfg.Hardware.Ports,
		HardwareDevices: cfg.Hardware.Devices,
	}
}

// verifyEnvironment prints every diagnostics result to w and fails when a
// GroupCore check reports StatusError; other warnings only gate node kinds.
func verifyEnvironment(ctx context.Context, diag *diagnostics.Service, w io.Writer) error {
	return stage(w, "Verifying environment", func() (string, error) {
		var failed []string
		for _, result := range diag.RunAll(ctx) {
			printCheckResult(w, result)
			if result.Status == diagnostics.StatusError && result.Group == diagnostics.GroupCore {
				failed = append(failed, result.Label)
			}
		}
		if len(failed) > 0 {
			return "", fmt.Errorf("environment verification failed: %s", strings.Join(failed, ", "))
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
	printMore(w, "fix: sudo setcap cap_net_admin,cap_net_raw,cap_sys_ptrace,cap_sys_admin+eip on the binary, then run it without sudo")
}
