package orchestration

import (
	"errors"
	"log/slog"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"heracles/backend/config"
	"heracles/backend/domain/deployment"
)

// configOrchestrator is an orchestrator over cfg, whose catalogs it creates,
// read at boot from a home whose user changed nothing, and that home's
// config.toml.
func configOrchestrator(t *testing.T, cfg *config.AppConfig) (*Orchestrator, string) {
	t.Helper()
	for _, dir := range []string{cfg.Paths.NodeTypesDir, cfg.Paths.TutorialsDir} {
		if err := os.MkdirAll(dir, 0o750); err != nil {
			t.Fatal(err)
		}
	}
	defaults := *cfg
	file := &config.File{Path: filepath.Join(t.TempDir(), "config.toml"), Defaults: &defaults}
	return New(cfg, file, Adapters{Deployer: &recordingDeployer{}, Linker: &recordingLinker{}}, testCoordinator(t, cfg), slog.New(slog.DiscardHandler)), file.Path
}

// TestPutConfigSavesTheChange checks an edit reaches config.toml alone, that
// the answer is what GetConfig then gives, and that the running configuration
// stays the one of the boot.
func TestPutConfigSavesTheChange(t *testing.T) {
	cfg := fullTestConfig(t.TempDir())
	o, path := configOrchestrator(t, cfg)
	if before := o.GetConfig(); !reflect.DeepEqual(before.Running, cfg) || !reflect.DeepEqual(before.Saved, cfg) {
		t.Fatalf("GetConfig before any edit = %+v, want the boot configuration twice", before)
	}
	answer, err := o.PutConfig(t.Context(), map[string]string{"logging.level": "debug"}, nil, nil)
	if err != nil {
		t.Fatalf("PutConfig: %v", err)
	}
	if answer.Saved.Logging.Level != "debug" || answer.Running.Logging.Level != "info" || cfg.Logging.Level != "info" {
		t.Fatalf("saved level %q, running %q; want debug saved and info running", answer.Saved.Logging.Level, answer.Running.Logging.Level)
	}
	if got := o.GetConfig(); !reflect.DeepEqual(got, answer) {
		t.Fatalf("PutConfig answered %+v, GetConfig then %+v", answer, got)
	}
	data, err := os.ReadFile(path)
	if err != nil || !strings.HasSuffix(string(data), "\n\n[logging]\n  level = \"debug\"\n") {
		t.Fatalf("config.toml = %q, %v; want only the change", data, err)
	}
}

// TestTheCommitAuthorIsUsedAsSaved checks the author, alone among the settings,
// is read as saved, by the commits and as the running value.
func TestTheCommitAuthorIsUsedAsSaved(t *testing.T) {
	cfg := fullTestConfig(t.TempDir())
	o, _ := configOrchestrator(t, cfg)
	if name, email := o.CommitAuthor(); name != "" || email != "" {
		t.Fatalf("CommitAuthor = %q, %q before any is saved", name, email)
	}
	updates := map[string]string{"vcs.author_name": " Ada ", "vcs.author_email": "ada@example.org", "vcs.history_page_size": "7"}
	view, err := o.PutConfig(t.Context(), updates, nil, nil)
	if err != nil {
		t.Fatalf("PutConfig: %v", err)
	}
	if name, email := o.CommitAuthor(); name != "Ada" || email != "ada@example.org" {
		t.Fatalf("CommitAuthor = %q, %q; want the saved author, trimmed", name, email)
	}
	if view.Running.VCS.AuthorEmail != "ada@example.org" || view.Running.VCS.HistoryPageSize != 10 || cfg.VCS.AuthorEmail != "" {
		t.Fatalf("running = %+v; want the author alone as saved", view.Running.VCS)
	}
}

// TestPutConfigListsAndRemovals checks a list lands entry by entry, a comma
// inside one not splitting it, and that a removal lands after the updates.
func TestPutConfigListsAndRemovals(t *testing.T) {
	cfg := fullTestConfig(t.TempDir())
	cfg.Hardware.Devices = map[string]string{"mcu-a": "/dev/ttyACM0"}
	o, _ := configOrchestrator(t, cfg)
	view, err := o.PutConfig(t.Context(), map[string]string{"hardware.devices.mcu-b": "/dev/ttyACM1"},
		map[string][]string{"vcs.local_repository_roots": {"/r", "/a,b"}}, []string{"hardware.devices.mcu-a"})
	if err != nil {
		t.Fatalf("PutConfig: %v", err)
	}
	want := config.Hardware{Image: cfg.Hardware.Image, Devices: map[string]string{"mcu-b": "/dev/ttyACM1"}, HandshakeTimeout: time.Second}
	if roots := view.Saved.VCS.LocalRepositoryRoots; !reflect.DeepEqual(view.Saved.Hardware, want) || !slices.Equal(roots, []string{"/r", "/a,b"}) {
		t.Fatalf("saved = %+v and roots %q, want %+v and both roots", view.Saved.Hardware, roots, want)
	}
}

// TestPutConfigRefusals checks an edit that cannot be kept is refused once by
// the key at fault, saves nothing and leaves the saved configuration as it was;
// a scenarios directory whose disk is not mounted is one of them.
func TestPutConfigRefusals(t *testing.T) {
	cfg := fullTestConfig(t.TempDir())
	o, path := configOrchestrator(t, cfg)
	cases := []struct {
		name     string
		updates  map[string]string
		lists    map[string][]string
		removals []string
		want     string
	}{
		{"invalid value", map[string]string{"logging.level": "loud"}, nil, nil, "config: logging.level"},
		{"unknown path", map[string]string{"logging.nope": "x"}, nil, nil, "logging.nope"},
		{"a list given as a value and as a list", map[string]string{"api.allowed_origins": "x"}, map[string][]string{"api.allowed_origins": {"x"}}, nil, "api.allowed_origins"},
		{"unknown entry", nil, nil, []string{"hardware.devices.missing"}, "hardware.devices.missing"},
		{"scenarios on a disk not mounted", map[string]string{"paths.scenarios_dir": "/nonexistent/disk/scenarios"}, nil, nil, "config: paths.scenarios_dir"},
		{"a missing catalog", map[string]string{"paths.tutorials_dir": "/nonexistent"}, nil, nil, "config: paths.tutorials_dir"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := o.PutConfig(t.Context(), tc.updates, tc.lists, tc.removals)
			if err == nil || !strings.Contains(err.Error(), tc.want) || strings.Contains(err.Error(), "config: config:") || errors.Is(err, ErrConfigSaveFailed) {
				t.Fatalf("PutConfig = %v, want a refusal naming %q once", err, tc.want)
			}
			if _, err := os.Stat(path); err == nil || !reflect.DeepEqual(o.GetConfig().Saved, cfg) {
				t.Fatal("a refused edit was saved")
			}
		})
	}
}

// TestPutConfigChecksOnlyEditedDirectories checks a directory gone since the
// start does not block an edit of something else.
func TestPutConfigChecksOnlyEditedDirectories(t *testing.T) {
	cfg := fullTestConfig(t.TempDir())
	cfg.Paths.VMDir = "/nonexistent/disk/vm"
	o, _ := configOrchestrator(t, cfg)
	if _, err := o.PutConfig(t.Context(), map[string]string{"logging.level": "debug"}, nil, nil); err != nil {
		t.Fatalf("PutConfig = %v, want it saved", err)
	}
}

// TestPutConfigSaveFailure checks a file that cannot be written is
// ErrConfigSaveFailed, told apart from a refused edit, and changes nothing.
func TestPutConfigSaveFailure(t *testing.T) {
	cfg := fullTestConfig(t.TempDir())
	o, path := configOrchestrator(t, cfg)
	if err := os.RemoveAll(filepath.Dir(path)); err != nil {
		t.Fatal(err)
	}
	if _, err := o.PutConfig(t.Context(), map[string]string{"logging.level": "debug"}, nil, nil); !errors.Is(err, ErrConfigSaveFailed) {
		t.Fatalf("PutConfig = %v, want ErrConfigSaveFailed", err)
	}
	if got := o.GetConfig().Saved.Logging.Level; got != "info" {
		t.Fatalf("saved level after a failed save = %q, want info", got)
	}
}

// TestPutConfigScenariosDirDoesNotReachLibrary checks a paths.scenarios_dir
// edit leaves the Library resolving scenarios under the boot root until a
// restart.
func TestPutConfigScenariosDirDoesNotReachLibrary(t *testing.T) {
	root := t.TempDir()
	cfg := fullTestConfig(root)
	o, _ := configOrchestrator(t, cfg)
	lib := newTestLibrary(t, cfg, o, o.sources)
	writeScenario(t, root, "demo", "nodes: []\n")
	if _, err := o.PutConfig(t.Context(), map[string]string{"paths.scenarios_dir": t.TempDir()}, nil, nil); err != nil {
		t.Fatalf("PutConfig: %v", err)
	}
	if _, _, err := lib.GetScenario(t.Context(), "demo"); err != nil {
		t.Fatalf("GetScenario(demo) = %v, want it still read under the boot scenarios_dir", err)
	}
}

// TestDeploymentConfigCarriesTheImages checks each [deployment.images] table
// reaches the framework image the deployment knows by the same name, and that the
// container of a hardware node gets a command that keeps it alive.
func TestDeploymentConfigCarriesTheImages(t *testing.T) {
	image := func(name string) config.Image {
		return config.Image{Image: name + ":1", Context: "runners/" + name, Dockerfile: name + "/Dockerfile", BuildArgs: map[string]string{"A": name}}
	}
	images := config.Images{Runner: image("runner"), QEMU: image("qemu"), Network: image("network"), OpenPLC: image("openplc")}
	cfg := fullTestConfig(t.TempDir())
	cfg.Deployment.Images = images
	o, _ := configOrchestrator(t, cfg)
	framework := o.deploymentConfig().Framework
	for _, key := range []deployment.FrameworkImageKey{deployment.FrameworkRunner, deployment.FrameworkQemu, deployment.FrameworkNetwork, deployment.FrameworkOpenPLC} {
		name := string(key)
		want := deployment.FrameworkImage{Ref: name + ":1", ContextDir: "runners/" + name, Dockerfile: name + "/Dockerfile", BuildArgs: map[string]string{"A": name}}
		if !reflect.DeepEqual(framework[key], want) {
			t.Errorf("%s image = %+v, want %+v", key, framework[key], want)
		}
	}
	want := deployment.FrameworkImage{Ref: cfg.Hardware.Image, Cmd: []string{"sleep", "infinity"}}
	if got := framework[deployment.FrameworkHardware]; !reflect.DeepEqual(got, want) {
		t.Errorf("hardware image = %+v, want %+v", got, want)
	}
}

// TestGetConfigListsTheBuildArgs checks every built image is listed by table
// name with the ARGs its Dockerfile declares, whatever is overridden, an
// unreadable Dockerfile with its error.
func TestGetConfigListsTheBuildArgs(t *testing.T) {
	cfg := fullTestConfig(t.TempDir())
	cfg.Deployment.Images.Network.Context = t.TempDir()
	if err := os.WriteFile(filepath.Join(cfg.Deployment.Images.Network.Context, "Dockerfile"), []byte("ARG FRR_VERSION=frr-1\nFROM scratch\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	o, _ := configOrchestrator(t, cfg)
	view, err := o.PutConfig(t.Context(), map[string]string{"deployment.images.network.build_args.FRR_VERSION": "frr-2"}, nil, nil)
	if err != nil {
		t.Fatalf("PutConfig: %v", err)
	}
	var names []string
	for _, img := range view.BuildArgs {
		names = append(names, img.Image)
		if img.Image != "network" && img.Err == nil {
			t.Errorf("%s without a Dockerfile has no error", img.Image)
		}
	}
	if want := []string{"network", "openplc", "qemu", "runner"}; !reflect.DeepEqual(names, want) {
		t.Fatalf("images = %v, want %v", names, want)
	}
	want := []deployment.DockerfileArg{{Name: "FRR_VERSION", Default: "frr-1", HasDefault: true}}
	if got := view.BuildArgs[0]; got.Err != nil || !reflect.DeepEqual(got.Args, want) {
		t.Fatalf("network = %+v, want %+v", got, want)
	}
}
