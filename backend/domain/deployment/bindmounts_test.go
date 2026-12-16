package deployment

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestValidateAuthoredBind checks which authored absolute binds the
// allowlist and the fixed denylist let through, by whole path segments.
func TestValidateAuthoredBind(t *testing.T) {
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
		{"no separator", "not-a-bind", []string{"/"}, false},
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
			err := validateAuthoredBind(tc.bind, tc.allowlist)
			if (err == nil) != tc.ok {
				t.Fatalf("validateAuthoredBind(%q, %v) = %v, want ok=%v", tc.bind, tc.allowlist, err, tc.ok)
			}
		})
	}
}

// TestValidateAuthoredBindFollowsSymlinks checks a bind under an allowlisted
// directory that is a symlink out of it, or into a denylisted root, is
// refused.
func TestValidateAuthoredBindFollowsSymlinks(t *testing.T) {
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
		{"out of the allowlist", "escape", outside, "which is not under"},
		{"into a denylisted root", "etc", "/etc", "never-permitted"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			link := filepath.Join(allowed, tc.link)
			if err := os.Symlink(tc.target, link); err != nil {
				t.Skipf("symlinks not supported: %v", err)
			}
			err := validateAuthoredBind(link+":/x", []string{allowed})
			if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
				t.Fatalf("validateAuthoredBind = %v, want an error containing %q", err, tc.wantErr)
			}
		})
	}
}
