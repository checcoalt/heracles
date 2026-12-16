package api

import (
	"net/netip"

	"heracles/backend/config"
	"heracles/backend/orchestration"
	heraclesv1 "heracles/proto/gen/heracles/v1"
)

// toProtoResolvedConfig maps r like toProtoConfig, with each framework
// image's resolved build arguments in its [deployment] message.
func toProtoResolvedConfig(r orchestration.ResolvedConfig) *heraclesv1.AppConfig {
	out := toProtoConfig(r.AppConfig)
	if out.GetDeployment() != nil {
		out.Deployment.BuildArgs = toProtoBuildArgs(r.BuildArgs)
	}
	return out
}

// toProtoBuildArgs maps each image's build arguments; an unreadable
// Dockerfile becomes the image's error text.
func toProtoBuildArgs(images []orchestration.FrameworkBuildArgs) []*heraclesv1.FrameworkImageBuildArgs {
	out := make([]*heraclesv1.FrameworkImageBuildArgs, 0, len(images))
	for _, img := range images {
		msg := &heraclesv1.FrameworkImageBuildArgs{Image: img.Image}
		if img.Err != nil {
			msg.Error = img.Err.Error()
		}
		for _, a := range img.Args {
			msg.Args = append(msg.Args, &heraclesv1.BuildArg{
				Name:         a.Name,
				Value:        a.Value,
				DefaultValue: a.Default,
				HasDefault:   a.HasDefault,
				Overridden:   a.Overridden,
				Declared:     a.Declared,
			})
		}
		out = append(out, msg)
	}
	return out
}

// toProtoConfig maps backend config.AppConfig into the wire
// heraclesv1.AppConfig message, every key included.
func toProtoConfig(cfg *config.AppConfig) *heraclesv1.AppConfig {
	if cfg == nil {
		return &heraclesv1.AppConfig{}
	}
	return &heraclesv1.AppConfig{
		Paths: &heraclesv1.PathsConfig{
			ScenariosDir:       cfg.Paths.ScenariosDir,
			NodeTypesDir:       cfg.Paths.NodeTypesDir,
			CustomNodeTypesDir: cfg.Paths.CustomNodeTypesDir,
			ProtocolTypesDir:   cfg.Paths.ProtocolTypesDir,
			VmDir:              cfg.Paths.VMDir,
			FrontendDistDir:    cfg.Paths.FrontendDistDir,
			TutorialsDir:       cfg.Paths.TutorialsDir,
		},
		Orchestration: &heraclesv1.OrchestrationConfig{
			EventBufferSize:     clampInt32(cfg.Orchestration.EventBufferSize),
			TeardownTimeout:     cfg.Orchestration.TeardownTimeout.String(),
			EvidenceTimeout:     cfg.Orchestration.EvidenceTimeout.String(),
			SourceLockWarnAfter: cfg.Orchestration.SourceLockWarnAfter.String(),
		},
		Api: &heraclesv1.ApiConfig{
			Address:           cfg.API.Address,
			ReadHeaderTimeout: cfg.API.ReadHeaderTimeout.String(),
			ShutdownTimeout:   cfg.API.ShutdownTimeout.String(),
			CorsOrigin:        cfg.API.CORSOrigin,
			AllowedOrigins:    cfg.API.AllowedOrigins,
			IdleTimeout:       cfg.API.IdleTimeout.String(),
		},
		Deployment: toProtoDeploymentConfig(cfg.Deployment),
		Wireless: &heraclesv1.WirelessConfig{
			WorkDir:                 cfg.Wireless.WorkDir,
			DaemonStopTimeout:       cfg.Wireless.DaemonStopTimeout.String(),
			DaemonStartGrace:        cfg.Wireless.DaemonStartGrace.String(),
			DaemonLogTailBytes:      clampInt32(cfg.Wireless.DaemonLogTailBytes),
			RadioRenameTimeout:      cfg.Wireless.RadioRenameTimeout.String(),
			RadioRenamePollInterval: cfg.Wireless.RadioRenamePollInterval.String(),
		},
		Management: &heraclesv1.ManagementConfig{
			ImportMaxBytes:    cfg.Management.ImportMaxBytes,
			ExportChunkBytes:  clampInt32(cfg.Management.ExportChunkBytes),
			MaxFileBytes:      cfg.Management.MaxFileBytes,
			VmImageMaxBytes:   cfg.Management.VMImageMaxBytes,
			UploadDir:         cfg.Management.UploadDir,
			UploadChunkBytes:  clampInt32(cfg.Management.UploadChunkBytes),
			UploadTtl:         cfg.Management.UploadTTL.String(),
			MaxUploadSessions: clampInt32(cfg.Management.MaxUploadSessions),
		},
		Shell: &heraclesv1.ShellConfig{
			ReadBufferBytes:      clampInt32(cfg.Shell.ReadBufferBytes),
			MaxTerminalDimension: clampInt32(cfg.Shell.MaxTerminalDimension),
		},
		Display: &heraclesv1.DisplayConfig{
			ReadBufferBytes: clampInt32(cfg.Display.ReadBufferBytes),
		},
		Diagnostics: &heraclesv1.DiagnosticsConfig{
			WirelessBinaries: cfg.Diagnostics.WirelessBinaries,
			HwsimModule:      cfg.Diagnostics.HwsimModule,
			MinFreeBytes:     cfg.Diagnostics.MinFreeBytes,
			NetworkModules:   cfg.Diagnostics.NetworkModules,
			CanModules:       cfg.Diagnostics.CANModules,
			KvmModules:       cfg.Diagnostics.KVMModules,
		},
		HostUsage: &heraclesv1.HostUsageConfig{
			SampleWindow: cfg.HostUsage.SampleWindow.String(),
		},
		Hardware: &heraclesv1.HardwareConfig{
			Image:            cfg.Hardware.Image,
			IdleCmd:          cfg.Hardware.IdleCmd,
			HandshakeTimeout: cfg.Hardware.HandshakeTimeout.String(),
			Ports:            cfg.Hardware.Ports,
			Devices:          cfg.Hardware.Devices,
		},
		Logging: &heraclesv1.LoggingConfig{
			Level:              cfg.Logging.Level,
			Format:             cfg.Logging.Format,
			Color:              cfg.Logging.Color,
			IoSnapshotInterval: cfg.Logging.IOSnapshotInterval.String(),
		},
		Ui: toProtoUIConfig(cfg.UI),
		Signal: &heraclesv1.SignalConfig{
			MaxConnections:  clampInt32(cfg.Signal.MaxConnections),
			ExchangeTimeout: cfg.Signal.ExchangeTimeout.String(),
			StartMargin:     cfg.Signal.StartMargin.String(),
			StartTimeout:    cfg.Signal.StartTimeout.String(),
		},
		Can: &heraclesv1.CanConfig{
			DefaultBitrate: clampInt32(cfg.CAN.DefaultBitrate),
			TxQueueFrames:  clampInt32(cfg.CAN.TxQueueFrames),
			Restart:        cfg.CAN.Restart.String(),
		},
		Ethernet: &heraclesv1.EthernetConfig{
			NetemLimit: cfg.Ethernet.NetemLimit,
		},
		Vcs: toProtoVCSConfig(cfg.VCS),
		Editing: &heraclesv1.EditingConfig{
			UnreachableAfter: cfg.Editing.UnreachableAfter.String(),
		},
		Github:   toProtoGitHubConfig(cfg.GitHub),
		Observer: toProtoObserverConfig(cfg.Observer),
	}
}

// toProtoDeploymentConfig maps the [deployment] section.
func toProtoDeploymentConfig(d config.Deployment) *heraclesv1.DeploymentConfig {
	return &heraclesv1.DeploymentConfig{
		RunnerImage:              d.RunnerImage,
		RunnerContext:            d.RunnerContext,
		QemuImage:                d.QEMUImage,
		QemuContext:              d.QEMUContext,
		FrrImage:                 d.FRRImage,
		FrrContext:               d.FRRContext,
		OpenplcImage:             d.OpenPLCImage,
		OpenplcContext:           d.OpenPLCContext,
		OpenplcDockerfile:        d.OpenPLCDockerfile,
		OpenplcStep:              d.OpenPLCStep.String(),
		OpenplcCompileTimeout:    d.OpenPLCCompileTimeout.String(),
		OpenplcProjectMaxBytes:   d.OpenPLCProjectMaxBytes,
		StopTimeout:              d.StopTimeout.String(),
		CleanupTimeout:           d.CleanupTimeout.String(),
		ReadinessTimeout:         d.ReadinessTimeout.String(),
		ReadinessInterval:        d.ReadinessInterval.String(),
		NetworkAttachTimeout:     d.NetworkAttachTimeout.String(),
		NetworkAttachInterval:    d.NetworkAttachInterval.String(),
		FailureLogLines:          clampInt32(d.FailureLogLines),
		PullAlways:               d.PullAlways,
		OpcuaKeyBits:             clampInt32(d.OpcuaKeyBits),
		OpcuaCertificateValidity: d.OpcuaCertificateValidity.String(),
		BindMountAllowlist:       d.BindMountAllowlist,
		DefaultPidsLimit:         d.DefaultPidsLimit,
		DnsBlackhole:             addrText(d.DNSBlackhole),
		PublishedPortAddress:     addrText(d.PublishedPortAddress),
	}
}

// addrText is a's text form, empty for an unset address rather than the
// "invalid IP" netip prints.
func addrText(a netip.Addr) string {
	if !a.IsValid() {
		return ""
	}
	return a.String()
}

// toProtoVCSConfig maps the [vcs] section.
func toProtoVCSConfig(v config.VCS) *heraclesv1.VcsConfig {
	return &heraclesv1.VcsConfig{
		AuthorName:            v.AuthorName,
		AuthorEmail:           v.AuthorEmail,
		ImportMaxBytes:        v.ImportMaxBytes,
		ImportMaxObjects:      v.ImportMaxObjects,
		SubtreeMaxFiles:       clampInt32(v.SubtreeMaxFiles),
		SubtreeMaxFileBytes:   v.SubtreeMaxFileBytes,
		SubtreeMaxBytes:       v.SubtreeMaxBytes,
		SubtreeMaxPathBytes:   clampInt32(v.SubtreeMaxPathBytes),
		BranchNameMaxBytes:    clampInt32(v.BranchNameMaxBytes),
		DiffMaxBytes:          v.DiffMaxBytes,
		DiffMaxFileBytes:      v.DiffMaxFileBytes,
		OperationTimeout:      v.OperationTimeout.String(),
		PreparationTtl:        v.PreparationTTL.String(),
		PreparationMax:        clampInt32(v.PreparationMax),
		CommitMessageMaxBytes: clampInt32(v.CommitMessageMaxBytes),
		HistoryPageSize:       clampInt32(v.HistoryPageSize),
		LocalRepositoryRoots:  v.LocalRepositoryRoots,
		RecoveryDir:           v.RecoveryDir,
	}
}

// toProtoGitHubConfig maps the [github] section.
func toProtoGitHubConfig(g config.GitHub) *heraclesv1.GithubConfig {
	return &heraclesv1.GithubConfig{
		Enabled:                     g.Enabled,
		RequestTimeout:              g.RequestTimeout.String(),
		MaxResponseBytes:            g.MaxResponseBytes,
		RetryLimit:                  clampInt32(g.RetryLimit),
		RetryBackoff:                g.RetryBackoff.String(),
		RefreshMargin:               g.RefreshMargin.String(),
		RefreshRetryLimit:           clampInt32(g.RefreshRetryLimit),
		SessionIdleTimeout:          g.SessionIdleTimeout.String(),
		SessionMaxLifetime:          g.SessionMaxLifetime.String(),
		MaxSessions:                 clampInt32(g.MaxSessions),
		SessionPollInterval:         g.SessionPollInterval.String(),
		AttemptPollInterval:         g.AttemptPollInterval.String(),
		FetchMaxBytes:               g.FetchMaxBytes,
		FetchMaxObjects:             g.FetchMaxObjects,
		ObjectMaxBytes:              g.ObjectMaxBytes,
		PushMaxBytes:                g.PushMaxBytes,
		ListingMaxBytes:             g.ListingMaxBytes,
		RemoteOperationTimeout:      g.RemoteOperationTimeout.String(),
		RemoteStaleAfter:            g.RemoteStaleAfter.String(),
		RemoteMessageMaxBytes:       g.RemoteMessageMaxBytes,
		PullRequestPageSize:         clampInt32(g.PullRequestPageSize),
		PullRequestMaxPages:         clampInt32(g.PullRequestMaxPages),
		PullRequestResponseMaxBytes: g.PullRequestResponseMaxBytes,
		PullRequestMaxFiles:         clampInt32(g.PullRequestMaxFiles),
		PullRequestDiffMaxBytes:     g.PullRequestDiffMaxBytes,
		PullRequestTitleMaxBytes:    clampInt32(g.PullRequestTitleMaxBytes),
		PullRequestBodyMaxBytes:     clampInt32(g.PullRequestBodyMaxBytes),
		PullRequestRenameSimilarity: clampInt32(g.PullRequestRenameSimilarity),
		PullRequestRenameLimit:      clampInt32(g.PullRequestRenameLimit),
		ClientId:                    g.ClientID,
		AppSlug:                     g.AppSlug,
		UseEnvironmentProxy:         g.UseEnvironmentProxy,
	}
}

// toProtoObserverConfig maps the [observer] section.
func toProtoObserverConfig(o config.Observer) *heraclesv1.ObserverConfig {
	return &heraclesv1.ObserverConfig{
		ChunkBytes:           o.ChunkBytes,
		MaxRunBytes:          o.MaxRunBytes,
		SignalSampleInterval: o.SignalSampleInterval.String(),
		ActorWorkspace:       o.ActorWorkspace,
		MediaQueueRecords:    clampInt32(o.MediaQueueRecords),
		ModelProxy: &heraclesv1.ModelProxyConfig{
			Enabled:           o.ModelProxy.Enabled,
			ReadHeaderTimeout: o.ModelProxy.ReadHeaderTimeout.String(),
			ReadTimeout:       o.ModelProxy.ReadTimeout.String(),
			IdleTimeout:       o.ModelProxy.IdleTimeout.String(),
			FailoverErrors:    clampInt32(o.ModelProxy.FailoverErrors),
			MaxRequestBytes:   o.ModelProxy.MaxRequestBytes,
			WatchBufferEvents: clampInt32(o.ModelProxy.WatchBufferEvents),
			Listen:            o.ModelProxy.Listen,
			AllowedPaths:      o.ModelProxy.AllowedPaths,
		},
	}
}

// toProtoUIConfig maps the [ui] timings to whole milliseconds, the unit the
// web client schedules its timers in.
func toProtoUIConfig(u config.UI) *heraclesv1.UiConfig {
	backoff := make([]int64, len(u.ScenarioListRetryBackoff))
	for i, d := range u.ScenarioListRetryBackoff {
		backoff[i] = d.Milliseconds()
	}
	return &heraclesv1.UiConfig{
		DeploymentPollIntervalMs:   u.DeploymentPollInterval.Milliseconds(),
		ScenarioListRetryBackoffMs: backoff,
		NodeMetricsPollIntervalMs:  u.NodeMetricsPollInterval.Milliseconds(),
		HostUsagePollIntervalMs:    u.HostUsagePollInterval.Milliseconds(),
		SignalsPollIntervalMs:      u.SignalsPollInterval.Milliseconds(),
		AutosaveDebounceMs:         u.AutosaveDebounce.Milliseconds(),
		UndoCoalesceWindowMs:       u.UndoCoalesceWindow.Milliseconds(),
		CopyFeedbackMs:             u.CopyFeedback.Milliseconds(),
		ToastDurationMs:            u.ToastDuration.Milliseconds(),
		ErrorToastDurationMs:       u.ErrorToastDuration.Milliseconds(),
		ToolbarAutoHideDelayMs:     u.ToolbarAutoHideDelay.Milliseconds(),
		UploadRowLingerMs:          u.UploadRowLinger.Milliseconds(),
		EditingHeartbeatMs:         u.EditingHeartbeat.Milliseconds(),
		CanvasRefitDebounceMs:      u.CanvasRefitDebounce.Milliseconds(),
		SourceRequestTimeoutMs:     u.SourceRequestTimeout.Milliseconds(),
	}
}
