// Command heracles is the backend's composition root: it loads config.toml,
// builds the host adapters, verifies the environment, wires the
// orchestration services and serves the API until SIGINT or SIGTERM, then
// tears down every running scenario. One process at a time serves a home.
package main

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"net"
	"os"
	"os/signal"
	"syscall"

	"heracles/backend/adapters/docker"
	"heracles/backend/adapters/dot11"
	"heracles/backend/adapters/host"
	"heracles/backend/adapters/netlink"
	"heracles/backend/adapters/nftables"
	"heracles/backend/adapters/packetcap"
	"heracles/backend/adapters/socketcan"
	"heracles/backend/config"
	"heracles/backend/domain/deployment"
	"heracles/backend/logging"
	"heracles/backend/orchestration"
	"heracles/backend/orchestration/diagnostics"
)

// main runs the server and exits with finish's code.
func main() {
	os.Exit(finish(os.Stdout, run(os.Args[1:], os.Stdout)))
}

// run walks the startup stages, serves until interrupted, and stops in the
// order of who calls whom: the API, the running scenarios, then the model proxy
// their actors call. -h prints usage and returns nil.
func run(args []string, stdout io.Writer) error {
	if help, err := checkArgs(args, stdout); help || err != nil {
		return err
	}
	printBanner(stdout)
	warnIfRoot(stdout, os.Geteuid())
	lock, file, cfg, err := prepareConfig(stdout)
	if err != nil {
		return err
	}
	defer lock.Close()
	rootLogger := logging.New(cfg.Logging.Level, cfg.Logging.Format, cfg.Logging.Color)
	// Work no request drives logs on cmd's logger, carried by ctx
	ctx := logging.IntoContext(context.Background(), logging.WithComponent(rootLogger, "cmd/heracles"))

	var adapters hostAdapters
	if err := stage(stdout, "Wiring host adapters", func() (string, error) {
		var err error
		adapters, err = buildAdapters(cfg)
		return "Host adapters ready (Docker, netlink, nftables, dot11, socketcan, packet capture)", err
	}); err != nil {
		return err
	}
	defer adapters.Close()

	ctx, stop := signal.NotifyContext(ctx, os.Interrupt, syscall.SIGTERM)
	defer stop()
	streams := newStreamScope()
	svc, bound, err := startControlPlane(ctx, stdout, cfg, file, adapters, streams, rootLogger)
	if err != nil {
		return err
	}
	defer bound.Close()
	if err := lock.Announce(bound.url()); err != nil {
		return err
	}

	// Streams never end by themselves, and a call may wait for GitHub's answer
	serveErr := serve(ctx, cfg, bound, func() {
		streams.End()
		svc.Close()
	})
	// A second signal during teardown terminates the process at once
	stop()
	return errors.Join(serveErr, shutdownScenarios(ctx, cfg, svc.orch))
}

// startControlPlane verifies the environment, builds the services and
// binds their servers, reports the GitHub integration and reaps what a
// crashed previous run left behind. On failure nothing is left open.
func startControlPlane(ctx context.Context, w io.Writer, cfg *config.AppConfig, file *config.File, adapters hostAdapters, streams *streamScope, logger *slog.Logger) (*services, *listening, error) {
	diag := diagnostics.New(diagnosticsConfig(cfg), adapters.deployer,
		deployment.NewDeviceProbe(adapters.deployer, adapters.home, cfg.Deployment.DefaultPidsLimit, cfg.Deployment.CleanupTimeout), adapters.probe)
	if err := verifyEnvironment(ctx, diag, adapters.egress.Probe, w); err != nil {
		return nil, nil, err
	}
	svc, bound, err := bindControlPlane(ctx, w, cfg, file, adapters, diag, streams, logger)
	if err != nil {
		return nil, nil, err
	}
	printGitHubIntegration(w, svc.github.auth.Integration())
	if err := reconcileStaleState(ctx, adapters.home, adapters.deployer, adapters.egress); err != nil {
		bound.Close()
		svc.Close()
		return nil, nil, err
	}
	if err := adapters.radio.Reset(ctx); err != nil {
		logging.FromContext(ctx, nil).Warn("could not remove the wifi files a previous run left", "error", err)
	}
	return svc, bound, nil
}

// hostAdapters are the concrete host adapters this process builds once.
type hostAdapters struct {
	// home is the instance's home id (deployment.HomeID), which scopes the
	// firewall table and the startup sweep.
	home string
	// deployer runs node containers on the Docker daemon.
	deployer *docker.Client
	// linker is netlink: veths, host ports, radio interfaces, management
	// bridge isolation.
	linker *netlink.Client
	// probe reads host facts for diagnostics, hardware and host usage.
	probe *host.Probe
	// radio drives mac80211_hwsim and the wireless daemons.
	radio *dot11.Client
	// canMedium relays SocketCAN buses.
	canMedium *socketcan.Client
	// egress is nftables egress filtering plus the management bridge ports.
	egress deployment.HostBoundary
	// capture opens the observer's link captures inside node namespaces.
	capture packetcap.Client
}

// buildAdapters constructs the host adapters; the one netlink client serves
// the ethernet, hardware, wifi and host-boundary ports.
func buildAdapters(cfg *config.AppConfig) (hostAdapters, error) {
	deployer, err := docker.New(cfg.Deployment.StopTimeout)
	if err != nil {
		return hostAdapters{}, err
	}
	home := deployment.HomeID(cfg.Paths.ScenariosDir)
	egress, err := nftables.New(home)
	if err != nil {
		_ = deployer.Close()
		return hostAdapters{}, err
	}
	linker := netlink.New(uint32(cfg.Ethernet.NetemLimit)) // #nosec G115 -- config validation bounds it to uint32
	radio := dot11.NewClient(dot11.Options{
		WorkDir:      cfg.Wireless.WorkDir,
		HwsimModule:  cfg.Diagnostics.HwsimModule,
		StopTimeout:  cfg.Wireless.DaemonStopTimeout,
		StartGrace:   cfg.Wireless.DaemonStartGrace,
		LogTailBytes: cfg.Wireless.DaemonLogTailBytes,
		MoveTimeout:  cfg.Wireless.RadioRenameTimeout,
		MovePoll:     cfg.Wireless.RadioRenamePollInterval,
	})
	return hostAdapters{
		home:      home,
		deployer:  deployer,
		linker:    linker,
		probe:     host.New(),
		radio:     radio,
		canMedium: &socketcan.Client{},
		egress:    deployment.HostBoundary{Client: egress, Ports: linker},
		capture:   packetcap.Client{},
	}, nil
}

// ports are the adapters as the orchestrator's ports.
func (a hostAdapters) ports() orchestration.Adapters {
	return orchestration.Adapters{
		Deployer:   a.deployer,
		Linker:     a.linker,
		Port:       a.linker,
		Host:       a.probe,
		Radio:      a.radio,
		RadioLinks: a.linker,
		CANMedium:  a.canMedium,
		Egress:     a.egress,
		Resolver:   net.DefaultResolver,
		Capturer:   a.capture,
		PortProbe:  host.PortProber{},
		Disk:       a.probe,
	}
}

// Close releases the Docker client.
func (a hostAdapters) Close() {
	_ = a.deployer.Close()
}
