package host

import (
	"bytes"
	"errors"
	"io"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"heracles/backend/logging"
)

// errReader always fails, standing in for an interrupted /proc read.
type errReader struct{ err error }

// Read always fails with r.err.
func (r errReader) Read([]byte) (int, error) { return 0, r.err }

// writeFixture writes body to a fresh file named name and returns its path.
func writeFixture(t *testing.T, name, body string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), name)
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatalf("WriteFile(%q): %v", path, err)
	}
	return path
}

// TestParseFile checks the parser sees the file's content and a missing file
// is an error that still matches fs.ErrNotExist.
func TestParseFile(t *testing.T) {
	read := func(r io.Reader) (string, error) {
		b, err := io.ReadAll(r)
		return string(b), err
	}
	if got, err := parseFile(writeFixture(t, "f", "body"), read); err != nil || got != "body" {
		t.Fatalf("parseFile(fixture) = %q, %v; want \"body\", nil", got, err)
	}
	if _, err := parseFile(filepath.Join(t.TempDir(), "absent"), read); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("parseFile(absent) = %v; want an error wrapping fs.ErrNotExist", err)
	}
}

// TestValidEntryName accepts single path components and refuses empty, dot
// and slash-bearing names.
func TestValidEntryName(t *testing.T) {
	for name, want := range map[string]bool{
		"eth0": true, "mac80211_hwsim": true, "..eth": true,
		"": false, ".": false, "..": false, "eth0/": false, "x/..": false, "../eth0": false,
	} {
		if got := validEntryName(name); got != want {
			t.Errorf("validEntryName(%q) = %v, want %v", name, got, want)
		}
	}
}

// TestParseCapabilities reads both masks in any order among other lines and
// reports a missing or non-hexadecimal mask.
func TestParseCapabilities(t *testing.T) {
	cases := []struct {
		name    string
		status  string
		want    capMasks
		wantErr bool
	}{
		{
			name:   "both masks among other lines",
			status: "Name:\theracles\nCapInh:\t0000000000000000\nCapPrm:\t0000000000283000\nCapEff:\t0000000000283000\nSeccomp:\t0\n",
			want:   capMasks{effective: 0x283000, permitted: 0x283000},
		},
		{
			name:   "effective first and narrower than permitted",
			status: "CapEff:\t0000000000001000\nCapPrm:\t0000000000003000\n",
			want:   capMasks{effective: 0x1000, permitted: 0x3000},
		},
		{
			name:   "full masks",
			status: "CapPrm:\t000001ffffffffff\nCapEff:\t000001ffffffffff\n",
			want:   capMasks{effective: 0x1ffffffffff, permitted: 0x1ffffffffff},
		},
		{name: "empty masks hold none", status: "CapPrm:\t0000000000000000\nCapEff:\t0000000000000000\n"},
		{name: "no CapEff line is an error", status: "CapPrm:\t0000000000003000\n", wantErr: true},
		{name: "no CapPrm line is an error", status: "CapEff:\t0000000000003000\n", wantErr: true},
		{name: "empty status is an error", status: "", wantErr: true},
		{name: "non-hex CapEff is an error", status: "CapPrm:\t0\nCapEff:\tnot-a-mask\n", wantErr: true},
		{name: "non-hex CapPrm is an error", status: "CapPrm:\tzz\nCapEff:\t0\n", wantErr: true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := parseCapabilities(strings.NewReader(tc.status))
			if (err != nil) != tc.wantErr || got != tc.want {
				t.Fatalf("parseCapabilities(%q) = %+v, %v; want %+v, error %v", tc.status, got, err, tc.want, tc.wantErr)
			}
		})
	}
}

// TestParseCapabilitiesReadError reports a read failure, wrapped, apart from
// a missing mask.
func TestParseCapabilitiesReadError(t *testing.T) {
	want := errors.New("boom")
	if _, err := parseCapabilities(errReader{err: want}); !errors.Is(err, want) {
		t.Fatalf("parseCapabilities(errReader) = %v, want it to wrap %v", err, want)
	}
}

// TestCapabilities reads exact masks from a status file and reports a
// malformed or missing one.
func TestCapabilities(t *testing.T) {
	cases := []struct {
		name    string
		status  func(t *testing.T) string
		wantEff uint64
		wantPrm uint64
		wantErr bool
	}{
		{
			name:    "fixture masks",
			status:  func(t *testing.T) string { return writeFixture(t, "status", "CapPrm:\t3000\nCapEff:\t1000\n") },
			wantEff: 0x1000, wantPrm: 0x3000,
		},
		{
			name:    "malformed mask is an error",
			status:  func(t *testing.T) string { return writeFixture(t, "status", "CapPrm:\t0\nCapEff:\tzz\n") },
			wantErr: true,
		},
		{
			name:    "missing file is an error",
			status:  func(t *testing.T) string { return filepath.Join(t.TempDir(), "absent") },
			wantErr: true,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			p := New()
			p.paths.procStatus = tc.status(t)
			eff, prm, err := p.Capabilities(t.Context())
			if (err != nil) != tc.wantErr || eff != tc.wantEff || prm != tc.wantPrm {
				t.Fatalf("Capabilities() = %#x, %#x, %v; want %#x, %#x, error %v", eff, prm, err, tc.wantEff, tc.wantPrm, tc.wantErr)
			}
		})
	}
}

// TestCapabilitiesRealHost reads the real /proc/self/status, whose masks
// depend on how the test started: effective must be a subset of permitted.
func TestCapabilitiesRealHost(t *testing.T) {
	eff, prm, err := New().Capabilities(t.Context())
	if err != nil {
		t.Fatalf("Capabilities(): %v", err)
	}
	if eff&^prm != 0 {
		t.Fatalf("effective %#x holds bits outside permitted %#x", eff, prm)
	}
}

// TestEnsureWritable creates a missing directory and leaves no probe file
// behind, and reports a path that cannot be created or written into.
func TestEnsureWritable(t *testing.T) {
	t.Run("creates a nested directory and leaves it empty", func(t *testing.T) {
		dir := filepath.Join(t.TempDir(), "scenarios", "nested")
		if err := New().EnsureWritable(t.Context(), dir); err != nil {
			t.Fatalf("EnsureWritable(%q): %v", dir, err)
		}
		entries, err := os.ReadDir(dir)
		if err != nil || len(entries) != 0 {
			t.Fatalf("ReadDir(%q) = %v, %v; want an empty directory", dir, entries, err)
		}
	})
	t.Run("path under a regular file is an error", func(t *testing.T) {
		if err := New().EnsureWritable(t.Context(), filepath.Join(writeFixture(t, "f", "x"), "sub")); err == nil {
			t.Fatal("EnsureWritable under a regular file = nil, want an error")
		}
	})
	t.Run("read-only directory is an error", func(t *testing.T) {
		if os.Getuid() == 0 {
			t.Skip("root ignores directory permissions")
		}
		dir := t.TempDir()
		if err := os.Chmod(dir, 0o500); err != nil {
			t.Fatalf("Chmod(%q): %v", dir, err)
		}
		defer func() { _ = os.Chmod(dir, 0o750) }()
		if err := New().EnsureWritable(t.Context(), dir); err == nil {
			t.Fatal("EnsureWritable on a read-only directory = nil, want an error")
		}
	})
}

// TestDiskUsage reports some free space within the total on a real directory
// and an error on a missing one.
func TestDiskUsage(t *testing.T) {
	total, free, err := New().DiskUsage(t.Context(), t.TempDir())
	if err != nil || free == 0 || free > total {
		t.Fatalf("DiskUsage(temp dir) = %d total, %d free, %v; want a positive free amount within the total", total, free, err)
	}
	if _, _, err := New().DiskUsage(t.Context(), filepath.Join(t.TempDir(), "absent")); err == nil {
		t.Fatal("DiskUsage of a missing path = nil error, want an error")
	}
}

// TestLookPath resolves an executable on PATH and reports a missing one as
// not found.
func TestLookPath(t *testing.T) {
	p := New()
	if path, ok := p.LookPath(t.Context(), "sh"); !ok || path == "" {
		t.Fatalf("LookPath(\"sh\") = %q, %v, want a path and true", path, ok)
	}
	if path, ok := p.LookPath(t.Context(), "heracles-no-such-executable"); ok || path != "" {
		t.Fatalf("LookPath of a missing binary = %q, %v, want \"\" and false", path, ok)
	}
}

// TestParseModuleIndex matches both index shapes by module basename, whatever
// the compression suffix, with '-' and '_' equal, and never a dependency or a
// prefix.
func TestParseModuleIndex(t *testing.T) {
	const dep = "kernel/net/wireless/cfg80211.ko.zst:\n" +
		"kernel/drivers/net/wireless/virtual/mac80211_hwsim.ko.zst: kernel/net/mac80211/mac80211.ko.zst\n" +
		"kernel/drivers/net/can/vcan.ko:\n" +
		"kernel/drivers/foo/snd-hda-intel.ko.xz:\n"
	const builtin = "kernel/drivers/net/dummy.ko\n"
	cases := []struct {
		name  string
		index string
		mod   string
		want  bool
	}{
		{"compressed loadable module", dep, "mac80211_hwsim", true},
		{"uncompressed loadable module", dep, "vcan", true},
		{"dash in file, underscore asked", dep, "snd_hda_intel", true},
		{"underscore in file, dash asked", dep, "mac80211-hwsim", true},
		{"only a dependency", dep, "mac80211", false},
		{"prefix of a module name", dep, "mac80211_hw", false},
		{"builtin module", builtin, "dummy", true},
		{"absent module", builtin, "vcan", false},
		{"empty index", "", "vcan", false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got, err := parseModuleIndex(strings.NewReader(c.index), c.mod)
			if err != nil || got != c.want {
				t.Fatalf("parseModuleIndex(%q) = %v, %v, want %v and no error", c.mod, got, err, c.want)
			}
		})
	}
	if _, err := parseModuleIndex(io.MultiReader(strings.NewReader("x"), errReader{err: errors.New("read failed")}), "vcan"); err == nil {
		t.Fatal("parseModuleIndex on a failing reader = nil error, want an error")
	}
}

// fakeModuleTree returns a Probe whose release file, module root and loaded
// module list point at a temporary tree for release "6.0.0-test" holding the
// given index files and no loaded module, plus that release's directory.
func fakeModuleTree(t *testing.T, indexes map[string]string) (*Probe, string) {
	t.Helper()
	root := t.TempDir()
	releaseFile := filepath.Join(root, "osrelease")
	if err := os.WriteFile(releaseFile, []byte("6.0.0-test\n"), 0o600); err != nil {
		t.Fatalf("WriteFile(%q): %v", releaseFile, err)
	}
	dir := filepath.Join(root, "modules", "6.0.0-test")
	if err := os.MkdirAll(dir, 0o750); err != nil {
		t.Fatalf("MkdirAll(%q): %v", dir, err)
	}
	for name, body := range indexes {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o600); err != nil {
			t.Fatalf("WriteFile(%q): %v", name, err)
		}
	}
	p := New()
	p.paths.kernelRelease, p.paths.modulesRoot = releaseFile, filepath.Join(root, "modules")
	p.paths.sysModule = filepath.Join(root, "sys-module")
	if err := os.Mkdir(p.paths.sysModule, 0o750); err != nil {
		t.Fatalf("Mkdir(%q): %v", p.paths.sysModule, err)
	}
	return p, dir
}

// TestModuleAvailable finds a module in either index of the running release's
// tree or loaded, and reports an invalid name, a missing tree, an unreadable
// release and an unopenable index as errors.
func TestModuleAvailable(t *testing.T) {
	indexes := map[string]string{
		"modules.dep":     "kernel/drivers/net/wireless/virtual/mac80211_hwsim.ko.zst: kernel/net/mac80211/mac80211.ko.zst\n",
		"modules.builtin": "kernel/drivers/net/dummy.ko\n",
	}
	cases := []struct {
		name    string
		indexes map[string]string
		setup   func(t *testing.T, p *Probe, dir string)
		module  string
		want    bool
		wantErr bool
	}{
		{name: "listed in modules.dep", indexes: indexes, module: "mac80211_hwsim", want: true},
		{name: "listed in modules.builtin", indexes: indexes, module: "dummy", want: true},
		{name: "listed in neither index", indexes: indexes, module: "vcan"},
		{name: "no index files is none listed", module: "vcan"},
		{
			name: "loaded module needs no tree, dash matching underscore", module: "mac80211-hwsim", want: true,
			setup: func(t *testing.T, p *Probe, dir string) {
				mustRemove(t, dir)
				if err := os.Mkdir(filepath.Join(p.paths.sysModule, "mac80211_hwsim"), 0o750); err != nil {
					t.Fatalf("Mkdir: %v", err)
				}
			},
		},
		{name: "name with a slash is an error", module: "../modules", wantErr: true},
		{name: "empty name is an error", module: "", wantErr: true},
		{
			name: "no module tree is an error", module: "mac80211_hwsim", wantErr: true,
			setup: func(t *testing.T, _ *Probe, dir string) { mustRemove(t, dir) },
		},
		{
			name: "unreadable release is an error", module: "vcan", wantErr: true,
			setup: func(t *testing.T, p *Probe, _ string) { p.paths.kernelRelease = filepath.Join(t.TempDir(), "absent") },
		},
		{
			name: "unopenable index is an error", module: "vcan", wantErr: true,
			// A regular file in place of the release directory fails the index open with ENOTDIR
			setup: func(t *testing.T, _ *Probe, dir string) {
				mustRemove(t, dir)
				if err := os.WriteFile(dir, []byte("x"), 0o600); err != nil {
					t.Fatalf("WriteFile(%q): %v", dir, err)
				}
			},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			p, dir := fakeModuleTree(t, tc.indexes)
			if tc.setup != nil {
				tc.setup(t, p, dir)
			}
			got, err := p.ModuleAvailable(t.Context(), tc.module)
			if (err != nil) != tc.wantErr || got != tc.want {
				t.Fatalf("ModuleAvailable(%q) = %v, %v; want %v, error %v", tc.module, got, err, tc.want, tc.wantErr)
			}
		})
	}
}

// mustRemove removes path or fails the test.
func mustRemove(t *testing.T, path string) {
	t.Helper()
	if err := os.Remove(path); err != nil {
		t.Fatalf("Remove(%q): %v", path, err)
	}
}

// TestTraceUsesTheContextLogger routes a probe's trace lines to the logger
// its ctx carries.
func TestTraceUsesTheContextLogger(t *testing.T) {
	var buf bytes.Buffer
	logger := slog.New(slog.NewTextHandler(&buf, &slog.HandlerOptions{Level: logging.LevelTrace}))
	New().LookPath(logging.IntoContext(t.Context(), logger), "heracles-no-such-executable")
	if !strings.Contains(buf.String(), "executable not found on PATH") || !strings.Contains(buf.String(), "name=heracles-no-such-executable") {
		t.Fatalf("trace output %q lacks the lookup line", buf.String())
	}
}
