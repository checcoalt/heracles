package api

import (
	"errors"
	"math"
	"net/netip"
	"slices"
	"testing"
	"time"

	"google.golang.org/protobuf/proto"

	"heracles/backend/config"
	"heracles/backend/orchestration"
	heraclesv1 "heracles/proto/gen/heracles/v1"
)

func TestToProtoConfigNil(t *testing.T) {
	got := toProtoConfig(nil)
	if got == nil {
		t.Fatal("toProtoConfig(nil) returned nil, want a zero-value message")
	}
	if got.GetPaths() != nil || got.GetOrchestration() != nil {
		t.Errorf("toProtoConfig(nil) = %+v, want every field unset", got)
	}
}

func TestToProtoConfigMapsEveryField(t *testing.T) {
	cfg := &config.AppConfig{
		Paths: config.Paths{
			ScenariosDir:       "scenarios",
			NodeTypesDir:       "node-types",
			CustomNodeTypesDir: "custom-node-types",
			ProtocolTypesDir:   "protocol-types",
			VMDir:              "vm",
			FrontendDistDir:    "frontend-dist",
			TutorialsDir:       "tutorials",
		},
		Orchestration: config.Orchestration{
			EventBufferSize: 128,
			TeardownTimeout: 30 * time.Second,
		},
		API: config.API{
			Address:           "127.0.0.1:8080",
			ReadHeaderTimeout: 5 * time.Second,
			ShutdownTimeout:   10 * time.Second,
			IdleTimeout:       11 * time.Second,
			CORSOrigin:        "https://example.test",
			AllowedOrigins:    []string{"http://127.0.0.1:8080", "http://localhost:5173"},
		},
		Deployment: config.Deployment{
			RunnerImage:           "runner:latest",
			RunnerContext:         "runner-context",
			QEMUImage:             "qemu:latest",
			QEMUContext:           "qemu-context",
			FRRImage:              "frr:latest",
			FRRContext:            "frr-context",
			OpenPLCImage:          "openplc:latest",
			OpenPLCContext:        "openplc-context",
			OpenPLCDockerfile:     "openplc/Dockerfile",
			OpenPLCStep:           250 * time.Millisecond,
			OpenPLCCompileTimeout: 90 * time.Second,
			StopTimeout:           15 * time.Second,
			ReadinessTimeout:      20 * time.Second,
			ReadinessInterval:     time.Second,
			FailureLogLines:       200,
		},
		Wireless: config.Wireless{
			WorkDir:           "wireless-work",
			DaemonStopTimeout: 3 * time.Second,
		},
		Management: config.Management{
			ImportMaxBytes:   1 << 20,
			ExportChunkBytes: 4096,
			MaxFileBytes:     1 << 16,
		},
		Shell: config.Shell{
			ReadBufferBytes: 8192,
		},
		Diagnostics: config.Diagnostics{
			WirelessBinaries: []string{"hostapd", "wpa_supplicant"},
			HwsimModule:      "mac80211_hwsim",
			NetworkModules:   []string{"veth", "bridge"},
			CANModules:       []string{"vcan"},
			KVMModules:       []string{"kvm_intel", "kvm_amd"},
		},
		Hardware: config.Hardware{
			Image:   "hardware:latest",
			IdleCmd: []string{"sleep", "infinity"},
			Ports:   map[string]string{"uplink-a": "/dev/ttyUSB0"},
			Devices: map[string]string{"mcu-a": "/dev/kvm"},
		},
		Logging: config.Logging{
			Level:              "info",
			Format:             "json",
			Color:              true,
			IOSnapshotInterval: time.Second,
		},
		// Distinct values per timing, so a crossed field fails.
		UI: config.UI{
			DeploymentPollInterval:   2 * time.Second,
			ScenarioListRetryBackoff: []time.Duration{600 * time.Millisecond, 1500 * time.Millisecond},
			NodeMetricsPollInterval:  3 * time.Second,
			HostUsagePollInterval:    4 * time.Second,
			SignalsPollInterval:      1100 * time.Millisecond,
			AutosaveDebounce:         5 * time.Second,
			UndoCoalesceWindow:       300 * time.Millisecond,
			CopyFeedback:             6 * time.Second,
			ToastDuration:            7 * time.Second,
			ErrorToastDuration:       8 * time.Second,
			ToolbarAutoHideDelay:     9 * time.Second,
			UploadRowLinger:          1500 * time.Millisecond,
			EditingHeartbeat:         15 * time.Second,
			CanvasRefitDebounce:      250 * time.Millisecond,
			SourceRequestTimeout:     31 * time.Second,
		},
	}

	got := toProtoConfig(cfg)

	if got.GetPaths().GetScenariosDir() != cfg.Paths.ScenariosDir ||
		got.GetPaths().GetNodeTypesDir() != cfg.Paths.NodeTypesDir ||
		got.GetPaths().GetCustomNodeTypesDir() != cfg.Paths.CustomNodeTypesDir ||
		got.GetPaths().GetProtocolTypesDir() != cfg.Paths.ProtocolTypesDir ||
		got.GetPaths().GetVmDir() != cfg.Paths.VMDir ||
		got.GetPaths().GetFrontendDistDir() != cfg.Paths.FrontendDistDir ||
		got.GetPaths().GetTutorialsDir() != cfg.Paths.TutorialsDir {
		t.Errorf("Paths mismatch: got %+v, from %+v", got.GetPaths(), cfg.Paths)
	}

	if got.GetOrchestration().GetEventBufferSize() != int32(cfg.Orchestration.EventBufferSize) ||
		got.GetOrchestration().GetTeardownTimeout() != cfg.Orchestration.TeardownTimeout.String() {
		t.Errorf("Orchestration mismatch: got %+v, from %+v", got.GetOrchestration(), cfg.Orchestration)
	}

	if got.GetApi().GetAddress() != cfg.API.Address ||
		got.GetApi().GetCorsOrigin() != cfg.API.CORSOrigin ||
		!slices.Equal(got.GetApi().GetAllowedOrigins(), cfg.API.AllowedOrigins) ||
		got.GetApi().GetReadHeaderTimeout() != cfg.API.ReadHeaderTimeout.String() ||
		got.GetApi().GetShutdownTimeout() != cfg.API.ShutdownTimeout.String() ||
		got.GetApi().GetIdleTimeout() != "11s" {
		t.Errorf("Api mismatch: got %+v, from %+v", got.GetApi(), cfg.API)
	}

	dep := got.GetDeployment()
	if dep.GetRunnerImage() != cfg.Deployment.RunnerImage ||
		dep.GetRunnerContext() != cfg.Deployment.RunnerContext ||
		dep.GetQemuImage() != cfg.Deployment.QEMUImage ||
		dep.GetQemuContext() != cfg.Deployment.QEMUContext ||
		dep.GetFrrImage() != cfg.Deployment.FRRImage ||
		dep.GetFrrContext() != cfg.Deployment.FRRContext ||
		dep.GetOpenplcImage() != cfg.Deployment.OpenPLCImage ||
		dep.GetOpenplcContext() != cfg.Deployment.OpenPLCContext ||
		dep.GetOpenplcDockerfile() != cfg.Deployment.OpenPLCDockerfile ||
		dep.GetOpenplcStep() != "250ms" ||
		dep.GetOpenplcCompileTimeout() != "1m30s" ||
		dep.GetStopTimeout() != cfg.Deployment.StopTimeout.String() ||
		dep.GetReadinessTimeout() != cfg.Deployment.ReadinessTimeout.String() ||
		dep.GetReadinessInterval() != cfg.Deployment.ReadinessInterval.String() ||
		dep.GetFailureLogLines() != int32(cfg.Deployment.FailureLogLines) {
		t.Errorf("Deployment mismatch: got %+v, from %+v", dep, cfg.Deployment)
	}

	wl := got.GetWireless()
	if wl.GetWorkDir() != cfg.Wireless.WorkDir ||
		wl.GetDaemonStopTimeout() != cfg.Wireless.DaemonStopTimeout.String() {
		t.Errorf("Wireless mismatch: got %+v, from %+v", wl, cfg.Wireless)
	}

	mgmt := got.GetManagement()
	if mgmt.GetImportMaxBytes() != cfg.Management.ImportMaxBytes ||
		mgmt.GetExportChunkBytes() != int32(cfg.Management.ExportChunkBytes) ||
		mgmt.GetMaxFileBytes() != cfg.Management.MaxFileBytes {
		t.Errorf("Management mismatch: got %+v, from %+v", mgmt, cfg.Management)
	}

	if got.GetShell().GetReadBufferBytes() != int32(cfg.Shell.ReadBufferBytes) {
		t.Errorf("Shell mismatch: got %+v, from %+v", got.GetShell(), cfg.Shell)
	}

	diag := got.GetDiagnostics()
	if len(diag.GetWirelessBinaries()) != len(cfg.Diagnostics.WirelessBinaries) ||
		diag.GetHwsimModule() != cfg.Diagnostics.HwsimModule ||
		!slices.Equal(diag.GetNetworkModules(), cfg.Diagnostics.NetworkModules) ||
		!slices.Equal(diag.GetCanModules(), cfg.Diagnostics.CANModules) ||
		!slices.Equal(diag.GetKvmModules(), cfg.Diagnostics.KVMModules) {
		t.Errorf("Diagnostics mismatch: got %+v, from %+v", diag, cfg.Diagnostics)
	}

	hw := got.GetHardware()
	if hw.GetImage() != cfg.Hardware.Image ||
		len(hw.GetIdleCmd()) != len(cfg.Hardware.IdleCmd) ||
		len(hw.GetPorts()) != len(cfg.Hardware.Ports) ||
		len(hw.GetDevices()) != len(cfg.Hardware.Devices) {
		t.Errorf("Hardware mismatch: got %+v, from %+v", hw, cfg.Hardware)
	}

	lg := got.GetLogging()
	if lg.GetLevel() != cfg.Logging.Level ||
		lg.GetFormat() != cfg.Logging.Format ||
		lg.GetColor() != cfg.Logging.Color ||
		lg.GetIoSnapshotInterval() != cfg.Logging.IOSnapshotInterval.String() {
		t.Errorf("Logging mismatch: got %+v, from %+v", lg, cfg.Logging)
	}

	ui := got.GetUi()
	if ui.GetDeploymentPollIntervalMs() != 2000 ||
		!slices.Equal(ui.GetScenarioListRetryBackoffMs(), []int64{600, 1500}) ||
		ui.GetNodeMetricsPollIntervalMs() != 3000 ||
		ui.GetHostUsagePollIntervalMs() != 4000 ||
		ui.GetSignalsPollIntervalMs() != 1100 ||
		ui.GetAutosaveDebounceMs() != 5000 ||
		ui.GetUndoCoalesceWindowMs() != 300 ||
		ui.GetCopyFeedbackMs() != 6000 ||
		ui.GetToastDurationMs() != 7000 ||
		ui.GetErrorToastDurationMs() != 8000 ||
		ui.GetToolbarAutoHideDelayMs() != 9000 ||
		ui.GetUploadRowLingerMs() != 1500 ||
		ui.GetEditingHeartbeatMs() != 15000 ||
		ui.GetCanvasRefitDebounceMs() != 250 ||
		ui.GetSourceRequestTimeoutMs() != 31000 {
		t.Errorf("UI mismatch: got %+v, from %+v", ui, cfg.UI)
	}
}

// TestToProtoConfigMapsTheRemainingSections covers the sections and keys
// beyond the ones above, with distinct values so a crossed field fails.
func TestToProtoConfigMapsTheRemainingSections(t *testing.T) {
	cfg := &config.AppConfig{
		Orchestration: config.Orchestration{EvidenceTimeout: 41 * time.Second, SourceLockWarnAfter: 42 * time.Second},
		Deployment: config.Deployment{
			OpenPLCProjectMaxBytes:   1001,
			CleanupTimeout:           42 * time.Second,
			NetworkAttachTimeout:     43 * time.Second,
			NetworkAttachInterval:    44 * time.Millisecond,
			PullAlways:               true,
			OpcuaKeyBits:             3072,
			OpcuaCertificateValidity: 46 * time.Hour,
			BindMountAllowlist:       []string{"/srv/binds"},
			DefaultPidsLimit:         1035,
			DNSBlackhole:             netip.MustParseAddr("192.0.2.1"),
		},
		Wireless: config.Wireless{
			DaemonStartGrace:        45 * time.Millisecond,
			DaemonLogTailBytes:      1002,
			RadioRenameTimeout:      46 * time.Second,
			RadioRenamePollInterval: 47 * time.Millisecond,
		},
		Management: config.Management{
			VMImageMaxBytes:   1003,
			UploadDir:         "uploads",
			UploadChunkBytes:  1004,
			UploadTTL:         48 * time.Second,
			MaxUploadSessions: 5,
		},
		Shell:       config.Shell{MaxTerminalDimension: 1005},
		Display:     config.Display{ReadBufferBytes: 1006},
		Diagnostics: config.Diagnostics{MinFreeBytes: 1007},
		HostUsage:   config.HostUsage{SampleWindow: 49 * time.Second},
		Signal:      config.Signal{MaxConnections: 6, ExchangeTimeout: 51 * time.Second, StartMargin: 2 * time.Second, StartTimeout: 7 * time.Second},
		CAN:         config.CAN{DefaultBitrate: 500000, TxQueueFrames: 7, Restart: 100 * time.Millisecond},
		Ethernet:    config.Ethernet{NetemLimit: 1009},
		Editing:     config.Editing{UnreachableAfter: 52 * time.Second},
		VCS: config.VCS{
			LocalRepositoryRoots: []string{"/srv/repos"},
			AuthorName:           "Ada", AuthorEmail: "ada@example.test",
			ImportMaxBytes: 1010, ImportMaxObjects: 1011, SubtreeMaxFiles: 1012,
			SubtreeMaxFileBytes: 1013, SubtreeMaxBytes: 1014, SubtreeMaxPathBytes: 1015,
			BranchNameMaxBytes: 1016, DiffMaxBytes: 1017, DiffMaxFileBytes: 1018,
			OperationTimeout: 53 * time.Second, PreparationTTL: 54 * time.Second,
			PreparationMax: 8, CommitMessageMaxBytes: 1019, HistoryPageSize: 9,
			RecoveryDir: "/srv/recovery",
		},
		GitHub: config.GitHub{
			Enabled: true, ClientID: "Iv1.client", AppSlug: "lab-app", UseEnvironmentProxy: true,
			RequestTimeout: 55 * time.Second, MaxResponseBytes: 1020, RetryLimit: 10,
			RetryBackoff: 56 * time.Millisecond, RefreshMargin: 57 * time.Second, RefreshRetryLimit: 11,
			SessionIdleTimeout: 58 * time.Minute, SessionMaxLifetime: 59 * time.Hour, MaxSessions: 12,
			SessionPollInterval: 61 * time.Millisecond, AttemptPollInterval: 62 * time.Millisecond,
			FetchMaxBytes: 1021, FetchMaxObjects: 1022, ObjectMaxBytes: 1023, PushMaxBytes: 1024,
			ListingMaxBytes: 1025, RemoteOperationTimeout: 63 * time.Second, RemoteStaleAfter: 64 * time.Second,
			RemoteMessageMaxBytes: 1026, PullRequestPageSize: 13, PullRequestMaxPages: 14,
			PullRequestResponseMaxBytes: 1027, PullRequestMaxFiles: 15, PullRequestDiffMaxBytes: 1028,
			PullRequestTitleMaxBytes: 1029, PullRequestBodyMaxBytes: 1030,
			PullRequestRenameSimilarity: 16, PullRequestRenameLimit: 17,
		},
		Observer: config.Observer{
			ChunkBytes: 1031, MaxRunBytes: 1032, SignalSampleInterval: 65 * time.Millisecond,
			ActorWorkspace: "/workspace", MediaQueueRecords: 18,
			ModelProxy: config.ModelProxy{
				Enabled: true, Listen: "0.0.0.0:11434",
				ReadHeaderTimeout: 66 * time.Second, ReadTimeout: 67 * time.Second, IdleTimeout: 68 * time.Second,
				AllowedPaths: []string{"/v1/chat/completions"}, FailoverErrors: 22, MaxRequestBytes: 1034, WatchBufferEvents: 35,
			},
		},
	}
	got := toProtoConfig(cfg)

	if o := got.GetOrchestration(); o.GetEvidenceTimeout() != "41s" || o.GetSourceLockWarnAfter() != "42s" {
		t.Errorf("Orchestration = %v", got.GetOrchestration())
	}
	dep := got.GetDeployment()
	if dep.GetOpenplcProjectMaxBytes() != 1001 || dep.GetCleanupTimeout() != "42s" ||
		dep.GetNetworkAttachTimeout() != "43s" || dep.GetNetworkAttachInterval() != "44ms" || !dep.GetPullAlways() ||
		dep.GetOpcuaKeyBits() != 3072 || dep.GetOpcuaCertificateValidity() != "46h0m0s" {
		t.Errorf("Deployment = %v", dep)
	}
	wl := got.GetWireless()
	if wl.GetDaemonStartGrace() != "45ms" || wl.GetDaemonLogTailBytes() != 1002 ||
		wl.GetRadioRenameTimeout() != "46s" || wl.GetRadioRenamePollInterval() != "47ms" {
		t.Errorf("Wireless = %v", wl)
	}
	mg := got.GetManagement()
	if mg.GetVmImageMaxBytes() != 1003 || mg.GetUploadDir() != "uploads" || mg.GetUploadChunkBytes() != 1004 ||
		mg.GetUploadTtl() != "48s" || mg.GetMaxUploadSessions() != 5 {
		t.Errorf("Management = %v", mg)
	}
	if got.GetShell().GetMaxTerminalDimension() != 1005 || got.GetDisplay().GetReadBufferBytes() != 1006 ||
		got.GetDiagnostics().GetMinFreeBytes() != 1007 || got.GetHostUsage().GetSampleWindow() != "49s" {
		t.Errorf("Shell/Display/Diagnostics/HostUsage = %v %v %v %v", got.GetShell(), got.GetDisplay(), got.GetDiagnostics(), got.GetHostUsage())
	}
	if s := got.GetSignal(); s.GetMaxConnections() != 6 || s.GetExchangeTimeout() != "51s" || s.GetStartMargin() != "2s" || s.GetStartTimeout() != "7s" {
		t.Errorf("Signal = %v", s)
	}
	if c := got.GetCan(); c.GetDefaultBitrate() != 500000 || c.GetTxQueueFrames() != 7 || c.GetRestart() != "100ms" {
		t.Errorf("Can = %v", c)
	}
	if got.GetEthernet().GetNetemLimit() != 1009 || got.GetEditing().GetUnreachableAfter() != "52s" {
		t.Errorf("Ethernet/Editing = %v %v", got.GetEthernet(), got.GetEditing())
	}
	v := got.GetVcs()
	if v.GetAuthorName() != "Ada" || v.GetAuthorEmail() != "ada@example.test" || v.GetImportMaxBytes() != 1010 ||
		v.GetImportMaxObjects() != 1011 || v.GetSubtreeMaxFiles() != 1012 || v.GetSubtreeMaxFileBytes() != 1013 ||
		v.GetSubtreeMaxBytes() != 1014 || v.GetSubtreeMaxPathBytes() != 1015 || v.GetBranchNameMaxBytes() != 1016 ||
		v.GetDiffMaxBytes() != 1017 || v.GetDiffMaxFileBytes() != 1018 || v.GetOperationTimeout() != "53s" ||
		v.GetPreparationTtl() != "54s" || v.GetPreparationMax() != 8 || v.GetCommitMessageMaxBytes() != 1019 ||
		v.GetHistoryPageSize() != 9 {
		t.Errorf("Vcs = %v", v)
	}
	g := got.GetGithub()
	if !g.GetEnabled() || g.GetRequestTimeout() != "55s" || g.GetMaxResponseBytes() != 1020 || g.GetRetryLimit() != 10 ||
		g.GetRetryBackoff() != "56ms" || g.GetRefreshMargin() != "57s" || g.GetRefreshRetryLimit() != 11 ||
		g.GetSessionIdleTimeout() != "58m0s" || g.GetSessionMaxLifetime() != "59h0m0s" || g.GetMaxSessions() != 12 ||
		g.GetSessionPollInterval() != "61ms" || g.GetAttemptPollInterval() != "62ms" || g.GetFetchMaxBytes() != 1021 ||
		g.GetFetchMaxObjects() != 1022 || g.GetObjectMaxBytes() != 1023 || g.GetPushMaxBytes() != 1024 ||
		g.GetListingMaxBytes() != 1025 || g.GetRemoteOperationTimeout() != "1m3s" || g.GetRemoteStaleAfter() != "1m4s" ||
		g.GetRemoteMessageMaxBytes() != 1026 || g.GetPullRequestPageSize() != 13 || g.GetPullRequestMaxPages() != 14 ||
		g.GetPullRequestResponseMaxBytes() != 1027 || g.GetPullRequestMaxFiles() != 15 ||
		g.GetPullRequestDiffMaxBytes() != 1028 || g.GetPullRequestTitleMaxBytes() != 1029 ||
		g.GetPullRequestBodyMaxBytes() != 1030 || g.GetPullRequestRenameSimilarity() != 16 ||
		g.GetPullRequestRenameLimit() != 17 {
		t.Errorf("Github = %v", g)
	}
	o := got.GetObserver()
	mp := o.GetModelProxy()
	if o.GetChunkBytes() != 1031 || o.GetMaxRunBytes() != 1032 || o.GetSignalSampleInterval() != "65ms" ||
		o.GetActorWorkspace() != "/workspace" || o.GetMediaQueueRecords() != 18 || !mp.GetEnabled() ||
		mp.GetReadHeaderTimeout() != "1m6s" || mp.GetReadTimeout() != "1m7s" ||
		mp.GetIdleTimeout() != "1m8s" || mp.GetFailoverErrors() != 22 || mp.GetMaxRequestBytes() != 1034 || mp.GetWatchBufferEvents() != 35 {
		t.Errorf("Observer = %v", o)
	}
	// The keys bounding what the host exposes cross the wire like any other.
	dep = got.GetDeployment()
	if !slices.Equal(dep.GetBindMountAllowlist(), []string{"/srv/binds"}) || dep.GetDefaultPidsLimit() != 1035 ||
		dep.GetDnsBlackhole() != "192.0.2.1" || dep.GetPublishedPortAddress() != "" {
		t.Errorf("Deployment exposure keys = %v", dep)
	}
	vcs := got.GetVcs()
	if !slices.Equal(vcs.GetLocalRepositoryRoots(), []string{"/srv/repos"}) || vcs.GetRecoveryDir() != "/srv/recovery" {
		t.Errorf("Vcs exposure keys = %v", vcs)
	}
	gh := got.GetGithub()
	if gh.GetClientId() != "Iv1.client" || gh.GetAppSlug() != "lab-app" || !gh.GetUseEnvironmentProxy() {
		t.Errorf("Github identity keys = %v", gh)
	}
	mp = got.GetObserver().GetModelProxy()
	if mp.GetListen() != "0.0.0.0:11434" || !slices.Equal(mp.GetAllowedPaths(), []string{"/v1/chat/completions"}) {
		t.Errorf("ModelProxy exposure keys = %v", mp)
	}
}

// TestToProtoConfigEmptyBackoff checks an empty retry backoff reaches the
// wire as an empty list, the client's "no retries".
func TestToProtoConfigEmptyBackoff(t *testing.T) {
	got := toProtoConfig(&config.AppConfig{}).GetUi()
	if got == nil || len(got.GetScenarioListRetryBackoffMs()) != 0 {
		t.Errorf("Ui = %+v, want a message with an empty backoff", got)
	}
}

// TestToProtoConfigClampsOverflowingCounts confirms toProtoConfig actually
// routes its int fields through safeInt32's clamp rather than a bare cast,
// so a config field that somehow exceeds int32 range degrades to the
// clamped bound instead of silently wrapping.
func TestToProtoConfigClampsOverflowingCounts(t *testing.T) {
	cfg := &config.AppConfig{
		Orchestration: config.Orchestration{EventBufferSize: math.MaxInt32 + 1000},
		Management:    config.Management{ExportChunkBytes: math.MaxInt32 + 1000},
		Shell:         config.Shell{ReadBufferBytes: math.MaxInt32 + 1000},
	}
	got := toProtoConfig(cfg)
	if got.GetOrchestration().GetEventBufferSize() != math.MaxInt32 {
		t.Errorf("EventBufferSize = %d, want clamped to MaxInt32", got.GetOrchestration().GetEventBufferSize())
	}
	if got.GetManagement().GetExportChunkBytes() != math.MaxInt32 {
		t.Errorf("ExportChunkBytes = %d, want clamped to MaxInt32", got.GetManagement().GetExportChunkBytes())
	}
	if got.GetShell().GetReadBufferBytes() != math.MaxInt32 {
		t.Errorf("ReadBufferBytes = %d, want clamped to MaxInt32", got.GetShell().GetReadBufferBytes())
	}
}

// TestToProtoResolvedConfigCarriesBuildArgs checks each image's resolved
// build arguments, and an unreadable Dockerfile's error, reach the
// [deployment] message, and a nil configuration maps to an empty message.
func TestToProtoResolvedConfigCarriesBuildArgs(t *testing.T) {
	r := orchestration.ResolvedConfig{
		AppConfig: &config.AppConfig{},
		BuildArgs: []orchestration.FrameworkBuildArgs{
			{Image: "frr", Args: []orchestration.BuildArg{
				{Name: "FRR_VERSION", Value: "frr-2", Default: "frr-1", HasDefault: true, Overridden: true, Declared: true},
				{Name: "TYPO", Value: "x", Overridden: true},
			}},
			{Image: "qemu", Err: errors.New("open runners/qemu-runner/Dockerfile: no such file")},
		},
	}
	got := toProtoResolvedConfig(r).GetDeployment().GetBuildArgs()
	want := []*heraclesv1.FrameworkImageBuildArgs{
		{Image: "frr", Args: []*heraclesv1.BuildArg{
			{Name: "FRR_VERSION", Value: "frr-2", DefaultValue: "frr-1", HasDefault: true, Overridden: true, Declared: true},
			{Name: "TYPO", Value: "x", Overridden: true},
		}},
		{Image: "qemu", Error: "open runners/qemu-runner/Dockerfile: no such file"},
	}
	if len(got) != len(want) {
		t.Fatalf("build args = %v, want %v", got, want)
	}
	for i := range want {
		if !proto.Equal(got[i], want[i]) {
			t.Errorf("build args[%d] = %v, want %v", i, got[i], want[i])
		}
	}
	if empty := toProtoResolvedConfig(orchestration.ResolvedConfig{}); empty.GetDeployment() != nil {
		t.Fatalf("toProtoResolvedConfig(nil config) = %v, want an empty message", empty)
	}
}
