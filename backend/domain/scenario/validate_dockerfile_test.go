package scenario

import (
	"strings"
	"testing"

	"heracles/backend/schema"
)

// TestValidateDockerfileOwnershipBuildRejects checks a build source refuses
// cmd, env and security.user, which belong in its Dockerfile.
func TestValidateDockerfileOwnershipBuildRejects(t *testing.T) {
	build := &schema.ImageSource{Build: &schema.ImageBuild{Dockerfile: "FROM debian:12-slim\n"}}
	cases := []struct {
		name     string
		cmd      []string
		env      []string
		security *schema.ContainerSecurity
	}{
		{"cmd", []string{"python3", "server.py"}, nil, nil},
		{"env", nil, []string{"KEY=value"}, nil},
		{"security.user", nil, nil, &schema.ContainerSecurity{User: "1000:1000"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if err := validateDockerfileOwnership(build, tc.cmd, tc.env, tc.security); err == nil {
				t.Fatalf("expected %s alongside image.build to be rejected", tc.name)
			}
		})
	}
}

// TestValidateDockerfileOwnershipBuildAccepts checks the fields a Dockerfile
// cannot express are untouched by the rule, and that a security block setting
// only host-side hardening passes.
func TestValidateDockerfileOwnershipBuildAccepts(t *testing.T) {
	build := &schema.ImageSource{Build: &schema.ImageBuild{Dockerfile: "FROM debian:12-slim\n"}}
	pidsLimit := int64(100)
	security := &schema.ContainerSecurity{ReadonlyRootfs: true, PidsLimit: &pidsLimit, CapAdd: []schema.Capability{schema.CapabilityChown}}
	if err := validateDockerfileOwnership(build, nil, nil, security); err != nil {
		t.Fatalf("host-side hardening alongside image.build = %v, want nil", err)
	}
}

// TestValidateDockerfileOwnershipOtherSources checks ref and packages sources
// accept cmd, env and security.user in the descriptor.
func TestValidateDockerfileOwnershipOtherSources(t *testing.T) {
	cmd := []string{"bash", "-c", "sleep infinity"}
	env := []string{"KEY=value"}
	security := &schema.ContainerSecurity{User: "1000:1000"}
	sources := map[string]*schema.ImageSource{
		"nil":      nil,
		"ref":      {Ref: "kalilinux/kali-rolling:latest"},
		"packages": {Packages: &schema.ImagePackages{Base: "debian:12-slim", Apt: []string{"iproute2"}}},
	}
	for name, src := range sources {
		t.Run(name, func(t *testing.T) {
			if err := validateDockerfileOwnership(src, cmd, env, security); err != nil {
				t.Fatalf("validateDockerfileOwnership(%s, ...) = %v, want nil", name, err)
			}
		})
	}
}

// TestNodeValidateRejectsCmdWithBuild checks the rule is reached through a
// node's own validation, not only when called directly -- the path every
// scenario load and every authored type body goes through.
func TestNodeValidateRejectsCmdWithBuild(t *testing.T) {
	rn := rawNode{
		Name:    "caldera",
		Runtime: "image",
		Image:   &rawImage{Build: &rawImageBuild{Dockerfile: "FROM debian:12-slim\n"}},
		Cmd:     listOf([]string{"python3", "server.py"}),
	}
	if _, err := rn.validate(); err == nil {
		t.Fatal("expected node validation to reject cmd alongside image.build")
	}
	rn.Cmd = nil
	if _, err := rn.validate(); err != nil {
		t.Fatalf("the same node without cmd = %v, want nil", err)
	}
}

// TestValidateTypeBodyRejectsCmdWithBuild checks a type body saved through
// the authoring API is refused when it sets cmd beside image.build, naming
// the Dockerfile's CMD.
func TestValidateTypeBodyRejectsCmdWithBuild(t *testing.T) {
	body := []byte("runtime: image\nimage:\n  build:\n    dockerfile: |\n      FROM debian:12-slim\ncmd:\n  - sleep\n  - infinity\n")
	err := ValidateTypeBody("my_box", body)
	if err == nil || !strings.Contains(err.Error(), "CMD") {
		t.Fatalf("ValidateTypeBody = %v, want it to point at the Dockerfile's CMD", err)
	}
}
