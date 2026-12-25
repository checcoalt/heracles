package deployment

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"heracles/backend/schema"
)

// binds parses entries, the binds of a node.
func binds(entries ...string) []schema.Bind {
	parsed, err := schema.ParseBinds(entries)
	if err != nil {
		panic(err)
	}
	return parsed
}

// TestValidateHostBind checks which host paths the
// allowlist and the fixed denylist let through, by whole path segments.
func TestValidateHostBind(t *testing.T) {
	cases := []struct {
		name, bind string
		allowlist  []string
		ok         bool
	}{
		{"empty allowlist denies everything", "/srv/data:/data", nil, false},
		{"under an allowlisted prefix", "/srv/data/plugin:/plugin:ro", []string{"/srv/data"}, true},
		{"the allowlisted prefix itself", "/srv/data:/data", []string{"/srv/data/"}, true},
		{"outside the allowlist", "/opt/other:/data", []string{"/srv/data"}, false},
		{"sibling sharing the prefix string", "/srv/database:/data", []string{"/srv/data"}, false},
		{"denylist overrides the allowlist", "/etc/shadow:/shadow", []string{"/etc"}, false},
		{"the host root", "/:/x", []string{"/"}, false},
		{"/run, the /var/run alias", "/run/docker.sock:/x", []string{"/"}, false},
		{"/var/run", "/var/run/docker.sock:/x", []string{"/"}, false},
		{"/root", "/root/.ssh:/x", []string{"/"}, false},
		{"/boot", "/boot:/x", []string{"/"}, false},
		{"/sys", "/sys:/x", []string{"/"}, false},
		{"/proc", "/proc:/x", []string{"/"}, false},
		{"/dev", "/dev:/x", []string{"/"}, false},
		{"/var/lib/docker", "/var/lib/docker:/x", []string{"/"}, false},
		{"lexically cleaned into /etc", "/srv/../etc/passwd:/x", []string{"/"}, false},
		{"anything else under /", "/srv/data:/x", []string{"/"}, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := validateHostBind(binds(tc.bind)[0], ManagerConfig{BindMountAllowlist: tc.allowlist})
			if (err == nil) != tc.ok {
				t.Fatalf("validateHostBind(%q, %v) = %v, want ok=%v", tc.bind, tc.allowlist, err, tc.ok)
			}
		})
	}
}

// TestValidateHostBindFollowsSymlinks checks a bind under an allowlisted
// directory that is a symlink out of it, or into a denylisted root, is
// refused.
func TestValidateHostBindFollowsSymlinks(t *testing.T) {
	dir := t.TempDir()
	allowed := filepath.Join(dir, "allowed")
	outside := filepath.Join(dir, "outside")
	for _, d := range []string{allowed, outside} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	cases := []struct {
		name, link, target, wantErr string
	}{
		{"out of the allowlist", "escape", outside, "is not under"},
		{"into a denylisted root", "etc", "/etc", "is never permitted"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			link := filepath.Join(allowed, tc.link)
			if err := os.Symlink(tc.target, link); err != nil {
				t.Skipf("symlinks not supported: %v", err)
			}
			err := validateHostBind(binds(link + ":/x")[0], ManagerConfig{BindMountAllowlist: []string{allowed}})
			if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
				t.Fatalf("validateHostBind = %v, want an error containing %q", err, tc.wantErr)
			}
		})
	}
}

// TestValidateHostBindKeepsHeraclesOwnFolders checks a host path that is one of
// Heracles' own folders, is inside one or contains one is refused with the reason,
// also through a link on either side, and that a neighbour is not.
func TestValidateHostBindKeepsHeraclesOwnFolders(t *testing.T) {
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	home := filepath.Join(root, "real", "heracles")
	for _, dir := range []string{filepath.Join(home, "scenarios"), filepath.Join(root, "real", "heracles-data"), filepath.Join(root, "data")} {
		if err := os.MkdirAll(dir, 0o750); err != nil {
			t.Fatal(err)
		}
	}
	for link, target := range map[string]string{"home": home, "data/in": filepath.Join(home, "scenarios")} {
		if err := os.Symlink(target, filepath.Join(root, link)); err != nil {
			t.Fatal(err)
		}
	}
	// The home as its user names it, through a link
	cfg := ManagerConfig{BindMountAllowlist: []string{root}, OwnDirs: []string{filepath.Join(root, "home")}}
	for path, refused := range map[string]bool{
		"home": true, "home/scenarios/x": true, "real/heracles/scenarios": true, "real": true, "": true, "data/in": true,
		"data": false, "real/heracles-data": false,
	} {
		err := validateHostBind(binds(filepath.Join(root, path) + ":/x:rw")[0], cfg)
		if refused != (err != nil) || refused && !strings.Contains(err.Error(), "where Heracles keeps the scenarios, their passwords and keys") {
			t.Errorf("bind of %q = %v, want refused = %v", path, err, refused)
		}
	}
}

// TestValidateHostBindRefusesAPathItCannotResolve checks a path whose links cannot
// be followed is refused, unless it does not exist, which Docker refuses.
func TestValidateHostBindRefusesAPathItCannotResolve(t *testing.T) {
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	loop := filepath.Join(root, "loop")
	if err := os.Symlink(loop, loop); err != nil {
		t.Fatal(err)
	}
	cfg := ManagerConfig{BindMountAllowlist: []string{root}}
	if err := validateHostBind(binds(loop + ":/x")[0], cfg); err == nil || !strings.Contains(err.Error(), "too many links") {
		t.Errorf("a link that loops = %v, want its error", err)
	}
	if err := validateHostBind(binds(filepath.Join(root, "gone") + ":/x")[0], cfg); err != nil {
		t.Errorf("a missing path = %v, want it left to Docker", err)
	}
}
