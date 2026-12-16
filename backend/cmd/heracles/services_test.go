package main

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"heracles/backend/adapters/docker"
	"heracles/backend/adapters/host"
	"heracles/backend/api"
	"heracles/backend/config"
	domaingithub "heracles/backend/domain/github"
	"heracles/backend/domain/tutorial"
	"heracles/backend/logging"
	"heracles/backend/orchestration"
	"heracles/backend/orchestration/diagnostics"
	"heracles/backend/orchestration/editing"
	"heracles/backend/orchestration/githubauth"
	"heracles/backend/orchestration/hostusage"
	"heracles/backend/orchestration/management"
	"heracles/backend/orchestration/observer"
	"heracles/backend/orchestration/observer/modelproxy"
	"heracles/backend/orchestration/vcs"
)

// testServerHandler builds the server's handler as run does, over an
// orchestrator with no host adapters (no scenario is ever deployed), the
// given GitHub service and policy.
func testServerHandler(t *testing.T, cfg *config.AppConfig, githubAuth *githubauth.Service, policy *api.OriginPolicy) http.Handler {
	t.Helper()
	return buildServerHandler(t, cfg, githubAuth, policy, gitOpener{}, nil)
}

// buildServerHandler is testServerHandler with the version control's Git
// opener and GitHub repository reader chosen by the test.
func buildServerHandler(t *testing.T, cfg *config.AppConfig, githubAuth *githubauth.Service, policy *api.OriginPolicy, opener gitOpener, repos domaingithub.Repositories) http.Handler {
	t.Helper()
	logger := slog.New(slog.DiscardHandler)
	if cfg.Paths.ScenariosDir == "" {
		cfg.Paths.ScenariosDir = t.TempDir()
	}
	coord, err := orchestration.NewSourceCoordinator(t.Context(), cfg, gitOpener{}, logger)
	if err != nil {
		t.Fatalf("NewSourceCoordinator: %v", err)
	}
	orch := orchestration.New(cfg, filepath.Join(t.TempDir(), "config.toml"), orchestration.Adapters{}, coord, logger)
	editingSessions := editing.New(cfg, coord, time.Now)
	vcsService := vcs.New(cfg, logger, orch, coord, opener, repos, editingSessions)
	diag := diagnostics.New(diagnostics.Config{}, nil, host.New())
	lib, err := management.NewLibrary(cfg, logger, orch, coord, vcsService, orch, &tutorial.Catalog{}, host.New(), diag)
	if err != nil {
		t.Fatalf("NewLibrary: %v", err)
	}
	t.Cleanup(func() { _ = lib.Close() })
	svc := &services{
		orch:      orch,
		library:   lib,
		vcs:       vcsService,
		editing:   editingSessions,
		diag:      diag,
		hostUsage: hostusage.New(hostusage.Config{SampleWindow: time.Second}, nil),
		github:    gitHubIntegration{auth: githubAuth, policy: policy},
	}
	return newServerHandler(cfg, svc, newStreamScope(), logger)
}

// servicesConfig is a configuration buildServices accepts, every directory
// in a fresh temporary tree.
func servicesConfig(t *testing.T) *config.AppConfig {
	t.Helper()
	cfg := serveConfig()
	cfg.Paths.ScenariosDir = t.TempDir()
	cfg.Paths.NodeTypesDir = t.TempDir()
	cfg.Paths.CustomNodeTypesDir = t.TempDir()
	cfg.Paths.TutorialsDir = filepath.Join("..", "..", "..", "tutorials")
	cfg.HostUsage.SampleWindow = time.Second
	return cfg
}

// TestBuildServices checks the services are wired with the optional
// surfaces off by default, and that an enabled surface that cannot be
// built fails startup with its name.
func TestBuildServices(t *testing.T) {
	cases := []struct {
		name    string
		mutate  func(*config.AppConfig)
		wantErr string
	}{
		{name: "defaults", mutate: func(*config.AppConfig) {}},
		{name: "unusable model proxy", mutate: func(c *config.AppConfig) { c.Observer.ModelProxy.Enabled = true }, wantErr: "build model proxy"},
		{name: "no tutorial catalog", mutate: func(c *config.AppConfig) {
			c.Paths.TutorialsDir = t.TempDir()
		}, wantErr: "tutorial"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			cfg := servicesConfig(t)
			c.mutate(cfg)
			ctx := logging.IntoContext(t.Context(), slog.New(slog.DiscardHandler))
			svc, err := buildServices(ctx, cfg, filepath.Join(t.TempDir(), "config.toml"), orchestration.Adapters{}, diagnostics.New(diagnostics.Config{}, nil, nil), host.New(), slog.New(slog.DiscardHandler))
			if c.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), c.wantErr) {
					t.Fatalf("buildServices = %v, want an error naming %q", err, c.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatalf("buildServices = %v", err)
			}
			defer svc.Close()
			t.Cleanup(func() { _ = svc.github.auth.Shutdown(context.Background()) })
			if svc.orch == nil || svc.library == nil || svc.vcs == nil || svc.editing == nil || svc.hostUsage == nil {
				t.Fatalf("buildServices left a service nil: %+v", svc)
			}
			if svc.modelProxy != nil || svc.github.auth.Integration().State != githubauth.IntegrationDisabled {
				t.Fatalf("an optional surface is on by default: model proxy %v, github %v", svc.modelProxy, svc.github.auth.Integration().State)
			}
		})
	}
}

// TestServerHandlerServesTheStaticSite checks a configured frontend
// directory is served at the root.
func TestServerHandlerServesTheStaticSite(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "index.html"), []byte("<html>site</html>"), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg := serveConfig()
	cfg.Paths.FrontendDistDir = dir
	rec := httptest.NewRecorder()
	testServerHandler(t, cfg, disabledGitHub(t), nil).ServeHTTP(rec, httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/", nil))
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "site") {
		t.Fatalf("GET / = %d %q, want the index page", rec.Code, rec.Body.String())
	}
}

// TestBuildModelProxy checks the proxy is built from [observer.model_proxy]
// alone, and refused when its failover settings are unusable.
func TestBuildModelProxy(t *testing.T) {
	cfg := &config.AppConfig{}
	cfg.Observer.ModelProxy = config.ModelProxy{AllowedPaths: []string{"/chat/completions"}, FailoverErrors: 3, MaxRequestBytes: 1024}
	logger := slog.New(slog.DiscardHandler)

	if _, err := buildModelProxy(cfg, modelproxy.NewRegistry(), modelproxy.NewHub(1), observer.NewRuns(), logger); err != nil {
		t.Fatalf("buildModelProxy: %v", err)
	}
	cfg.Observer.ModelProxy.FailoverErrors = 0
	if _, err := buildModelProxy(cfg, modelproxy.NewRegistry(), modelproxy.NewHub(1), observer.NewRuns(), logger); err == nil {
		t.Fatal("buildModelProxy accepted a zero failover threshold")
	}
}

// fakeResource is one labelled container or network on the fake daemon.
type fakeResource struct {
	id     string
	labels map[string]string
}

// fakeStaleState is a fake daemon holding labelled containers and networks;
// it removes the ones a sweep matches, records which sweeps ran, and fails
// a step when told to.
type fakeStaleState struct {
	containers, networks                []fakeResource
	containerErr, networkErr, censusErr error
	calls                               []string
}

// matches reports whether r carries every one of labels, an empty value
// matching any value, as the daemon's label filter does.
func (r fakeResource) matches(labels map[string]string) bool {
	for key, value := range labels {
		got, ok := r.labels[key]
		if !ok || value != "" && got != value {
			return false
		}
	}
	return true
}

// sweep removes the resources matching labels and returns how many went.
func sweep(resources *[]fakeResource, labels map[string]string) int {
	kept := (*resources)[:0]
	for _, r := range *resources {
		if !r.matches(labels) {
			kept = append(kept, r)
		}
	}
	removed := len(*resources) - len(kept)
	*resources = kept
	return removed
}

// RemoveByLabels removes the matching containers, unless it fails.
func (f *fakeStaleState) RemoveByLabels(_ context.Context, labels map[string]string) (int, error) {
	f.calls = append(f.calls, "containers")
	if f.containerErr != nil {
		return 0, f.containerErr
	}
	return sweep(&f.containers, labels), nil
}

// RemoveNetworksByLabels removes the matching networks, and still fails
// when told to, like a sweep that removed some.
func (f *fakeStaleState) RemoveNetworksByLabels(_ context.Context, labels map[string]string) (int, error) {
	f.calls = append(f.calls, "networks")
	return sweep(&f.networks, labels), f.networkErr
}

// HomeCensus counts what is left by home label.
func (f *fakeStaleState) HomeCensus(context.Context) (docker.HomeCensus, error) {
	f.calls = append(f.calls, "census")
	if f.censusErr != nil {
		return docker.HomeCensus{}, f.censusErr
	}
	census := docker.HomeCensus{Containers: map[string]int{}, Networks: map[string]int{}}
	for _, r := range f.containers {
		census.Containers[r.labels[docker.HomeLabel]]++
	}
	for _, r := range f.networks {
		census.Networks[r.labels[docker.HomeLabel]]++
	}
	return census, nil
}

// ids are the ids of resources, in order.
func ids(resources []fakeResource) string {
	out := make([]string, len(resources))
	for i, r := range resources {
		out[i] = r.id
	}
	return strings.Join(out, ",")
}

// fakeFirewall records Reset and DropStale, with the homes DropStale's live
// function reported live among probeHomes, and returns their errors.
type fakeFirewall struct {
	reset, dropped    bool
	resetErr, dropErr error
	dropCount         int
	probeHomes, live  []string
}

// Reset records the call.
func (f *fakeFirewall) Reset(context.Context) error {
	f.reset = true
	return f.resetErr
}

// DropStale records the call and which of probeHomes live reports live.
func (f *fakeFirewall) DropStale(_ context.Context, live func(string) bool) (int, error) {
	f.dropped = true
	for _, home := range f.probeHomes {
		if live(home) {
			f.live = append(f.live, home)
		}
	}
	return f.dropCount, f.dropErr
}

// The homes of the sweep tests: this instance's, another live one's.
const (
	mineHome  = "aaaa1111"
	otherHome = "bbbb2222"
)

// twoHomesAndLegacy is a daemon holding containers and networks of this
// home, of another home and of an older binary (no home label).
func twoHomesAndLegacy() fakeStaleState {
	return fakeStaleState{
		containers: []fakeResource{
			{"mine-plc", map[string]string{docker.HomeLabel: mineHome, docker.ScenarioLabel: "demo", docker.NodeLabel: "plc"}},
			{"other-plc", map[string]string{docker.HomeLabel: otherHome, docker.ScenarioLabel: "demo", docker.NodeLabel: "plc"}},
			{"legacy-plc", map[string]string{docker.ScenarioLabel: "demo", docker.NodeLabel: "plc"}},
		},
		networks: []fakeResource{
			{"mine-net", map[string]string{docker.HomeLabel: mineHome, docker.ScenarioLabel: "demo", docker.NetworkLabel: "scenario"}},
			{"other-net", map[string]string{docker.HomeLabel: otherHome, docker.ScenarioLabel: "demo", docker.NetworkLabel: "scenario"}},
			{"legacy-net", map[string]string{docker.ScenarioLabel: "demo", docker.NetworkLabel: "scenario"}},
		},
	}
}

// TestReconcileStaleStateSweepsOnlyItsHome checks the sweep removes this
// home's containers and networks alone, keeps another home's and the legacy
// ones with one warning counting the latter, resets its own firewall table,
// and lets DropStale drop the tables of homes that own nothing any more.
func TestReconcileStaleStateSweepsOnlyItsHome(t *testing.T) {
	var logs bytes.Buffer
	ctx := logging.IntoContext(t.Context(), slog.New(slog.NewTextHandler(&logs, nil)))
	state := twoHomesAndLegacy()
	fw := &fakeFirewall{probeHomes: []string{mineHome, otherHome, "", "cccc3333"}, dropCount: 1}
	if err := reconcileStaleState(ctx, mineHome, &state, fw); err != nil {
		t.Fatalf("reconcileStaleState: %v", err)
	}
	if got := ids(state.containers); got != "other-plc,legacy-plc" {
		t.Errorf("containers left = %q, want another home's and the legacy one", got)
	}
	if got := ids(state.networks); got != "other-net,legacy-net" {
		t.Errorf("networks left = %q, want another home's and the legacy one", got)
	}
	if !fw.reset || !fw.dropped {
		t.Fatalf("firewall reset %v, stale tables dropped %v; want both", fw.reset, fw.dropped)
	}
	// Its own home is swept, so only the other home and legacy stay live
	if got := strings.Join(fw.live, ","); got != otherHome+"," {
		t.Errorf("live homes = %q, want the other home and legacy", got)
	}
	out := logs.String()
	for _, want := range []string{
		"removed stale containers left by a previous run", "home=" + mineHome,
		"removed stale scenario networks left by a previous run",
		"level=WARN", "without a home label", "containers=1", "networks=1", "docker network rm",
		"dropped the firewall tables of instances that left nothing running",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("logs %q lack %q", out, want)
		}
	}
	if strings.Count(out, "level=WARN") != 1 {
		t.Errorf("logs %q, want exactly one warning", out)
	}
}

// TestReconcileStaleState checks the container sweep is the only step that
// fails startup (and stops the others), and that the network, census and
// firewall steps only warn, each outcome logged on ctx's logger.
func TestReconcileStaleState(t *testing.T) {
	mine := func() fakeStaleState {
		return fakeStaleState{
			containers: []fakeResource{{"c1", map[string]string{docker.HomeLabel: mineHome}}, {"c2", map[string]string{docker.HomeLabel: mineHome}}},
			networks:   []fakeResource{{"n1", map[string]string{docker.HomeLabel: mineHome, docker.NetworkLabel: "scenario"}}},
		}
	}
	cases := []struct {
		name      string
		state     fakeStaleState
		fw        fakeFirewall
		wantErr   bool
		wantCalls string
		wantReset bool
		wantDrop  bool
		wantLogs  []string
	}{
		{
			name:      "sweeps everything of its home",
			state:     mine(),
			wantCalls: "containers,networks,census", wantReset: true, wantDrop: true,
			wantLogs: []string{"removed stale containers left by a previous run", "count=2", "removed stale scenario networks left by a previous run", "count=1"},
		},
		{
			name:      "nothing left behind logs nothing",
			wantCalls: "containers,networks,census", wantReset: true, wantDrop: true,
		},
		{
			name:      "container sweep failure aborts",
			state:     fakeStaleState{containerErr: errors.New("daemon down")},
			wantErr:   true,
			wantCalls: "containers",
		},
		{
			name:      "network and firewall failures only warn",
			state:     fakeStaleState{networks: mine().networks, networkErr: errors.New("network busy")},
			fw:        fakeFirewall{resetErr: errors.New("nft down"), dropErr: errors.New("nft refused")},
			wantCalls: "containers,networks,census", wantReset: true, wantDrop: true,
			wantLogs: []string{"could not remove every stale scenario network", "removed=1", "could not reset stale scenario firewall rules", "nft down",
				"could not drop the firewall tables", "nft refused"},
		},
		{
			name:      "census failure keeps other tables",
			state:     fakeStaleState{censusErr: errors.New("list failed")},
			wantCalls: "containers,networks,census", wantReset: true,
			wantLogs: []string{"could not count other instances' resources", "list failed"},
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			var logs bytes.Buffer
			ctx := logging.IntoContext(t.Context(), slog.New(slog.NewTextHandler(&logs, nil)))
			err := reconcileStaleState(ctx, mineHome, &c.state, &c.fw)
			if (err != nil) != c.wantErr {
				t.Fatalf("reconcileStaleState = %v, want error %v", err, c.wantErr)
			}
			if got := strings.Join(c.state.calls, ","); got != c.wantCalls || c.fw.reset != c.wantReset || c.fw.dropped != c.wantDrop {
				t.Fatalf("sweeps = %q, firewall reset %v, drop %v; want %q, %v, %v", got, c.fw.reset, c.fw.dropped, c.wantCalls, c.wantReset, c.wantDrop)
			}
			for _, want := range c.wantLogs {
				if !strings.Contains(logs.String(), want) {
					t.Errorf("logs %q lack %q", logs.String(), want)
				}
			}
			if len(c.wantLogs) == 0 && logs.Len() != 0 {
				t.Errorf("logged %q, want nothing", logs.String())
			}
		})
	}
}

// TestShutdownScenariosWithNothingRunning checks a shutdown with no
// running scenario returns nil at once, on a context the signal ended.
func TestShutdownScenariosWithNothingRunning(t *testing.T) {
	cfg := servicesConfig(t)
	cfg.Orchestration.TeardownTimeout = time.Second
	coord, err := orchestration.NewSourceCoordinator(t.Context(), cfg, gitOpener{}, slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatal(err)
	}
	orch := orchestration.New(cfg, filepath.Join(t.TempDir(), "config.toml"), orchestration.Adapters{}, coord, slog.New(slog.DiscardHandler))
	signalled, cancel := context.WithCancel(t.Context())
	cancel()
	if err := shutdownScenarios(signalled, cfg, orch); err != nil {
		t.Fatalf("shutdownScenarios = %v, want nil", err)
	}
}

// readyServices builds the services with the GitHub integration ready, for
// the tests that observe its shutdown.
func readyServices(t *testing.T) *services {
	t.Helper()
	cfg := servicesConfig(t)
	gh := githubConfig()
	cfg.API, cfg.GitHub = gh.API, gh.GitHub
	cfg.API.ShutdownTimeout = time.Second
	svc, err := buildServices(t.Context(), cfg, filepath.Join(t.TempDir(), "config.toml"), orchestration.Adapters{}, diagnostics.New(diagnostics.Config{}, nil, nil), host.New(), slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatalf("buildServices = %v", err)
	}
	if svc.github.auth.Integration().State != githubauth.IntegrationReady {
		t.Fatalf("integration = %+v, want ready", svc.github.auth.Integration())
	}
	return svc
}

// TestServicesCloseEndsGitHub checks Close ends the GitHub sessions, so a
// failed startup leaves no authorization worker behind, and that a second
// Close is harmless.
func TestServicesCloseEndsGitHub(t *testing.T) {
	svc := readyServices(t)
	if _, err := svc.github.auth.OpenSession(nil); err != nil {
		t.Fatalf("OpenSession before Close = %v", err)
	}
	svc.Close()
	if _, err := svc.github.auth.OpenSession(nil); !errors.Is(err, githubauth.ErrProviderUnavailable) {
		t.Fatalf("OpenSession after Close = %v, want the service closed", err)
	}
	svc.Close()
}

// TestBindControlPlane checks the stage reports the bound address, not the
// configured one, and that a bind failure is its [FAIL] line, printed once.
func TestBindControlPlane(t *testing.T) {
	taken, err := (&net.ListenConfig{}).Listen(t.Context(), "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = taken.Close() }()
	cases := []struct {
		name, address, want string
		wantErr             bool
	}{
		{name: "ephemeral port", address: "127.0.0.1:0", want: "  [OK]   Control plane ready on 127.0.0.1:"},
		{name: "address in use", address: taken.Addr().String(), want: "  [FAIL] listen on " + taken.Addr().String(), wantErr: true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			cfg := servicesConfig(t)
			cfg.API.Address = c.address
			var out bytes.Buffer
			svc, bound, err := bindControlPlane(t.Context(), &out, cfg, filepath.Join(t.TempDir(), "config.toml"), hostAdapters{}, diagnostics.New(diagnostics.Config{}, nil, nil), newStreamScope(), slog.New(slog.DiscardHandler))
			if c.wantErr != (err != nil) || !strings.Contains(out.String(), c.want) || strings.Count(out.String(), "\n") != 2 {
				t.Fatalf("bindControlPlane = %v, output %q; want error %v and %q", err, out.String(), c.wantErr, c.want)
			}
			if err != nil {
				return
			}
			defer svc.Close()
			defer bound.Close()
			if strings.HasSuffix(bound.address(), ":0") || !strings.Contains(out.String(), bound.address()) {
				t.Fatalf("ready line %q does not name the bound address %s", out.String(), bound.address())
			}
		})
	}
}
