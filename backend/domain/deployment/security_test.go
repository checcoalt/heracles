package deployment

import (
	"reflect"
	"slices"
	"testing"

	"heracles/backend/adapters/docker"
	"heracles/backend/domain/scenario"
	"heracles/backend/schema"
)

// TestApplySecurityDefaults checks a node with no authored security block
// gets the secure defaults: CapDrop ["ALL"], SecurityOpt
// ["no-new-privileges:true"], and the configured default pids limit, with
// User/ReadonlyRootfs/UsernsMode left at their unset zero values.
func TestApplySecurityDefaults(t *testing.T) {
	var spec docker.ContainerSpec
	applySecurity(&spec, schema.Node{}, 512)

	if !reflect.DeepEqual(spec.CapDrop, []string{"ALL"}) {
		t.Errorf("CapDrop = %v, want [ALL]", spec.CapDrop)
	}
	if !reflect.DeepEqual(spec.SecurityOpt, []string{"no-new-privileges:true"}) {
		t.Errorf("SecurityOpt = %v, want [no-new-privileges:true]", spec.SecurityOpt)
	}
	if spec.PidsLimit != 512 {
		t.Errorf("PidsLimit = %d, want 512 (the configured default)", spec.PidsLimit)
	}
	if spec.User != "" || spec.ReadonlyRootfs || spec.UsernsMode != "" {
		t.Errorf("User = %q, ReadonlyRootfs = %v, UsernsMode = %q, want all unset", spec.User, spec.ReadonlyRootfs, spec.UsernsMode)
	}
}

// TestApplySecurityAuthorOverrides checks every authored field overrides its
// secure default, and that an authored PidsLimit wins over the configured
// default. CapDrop has no authored override at all (see ContainerSecurity's
// own doc comment) -- it always stays the secure default, covered instead by
// TestApplySecurityDefaults.
func TestApplySecurityAuthorOverrides(t *testing.T) {
	var spec docker.ContainerSpec
	authoredPidsLimit := int64(64)
	applySecurity(&spec, schema.Node{Security: &schema.ContainerSecurity{
		User:           "1000:1000",
		ReadonlyRootfs: true,
		SecurityOpt:    []string{"seccomp=unconfined"},
		PidsLimit:      &authoredPidsLimit,
		UsernsMode:     "host",
	}}, 512)

	if spec.User != "1000:1000" {
		t.Errorf("User = %q, want 1000:1000", spec.User)
	}
	if !spec.ReadonlyRootfs {
		t.Error("ReadonlyRootfs = false, want true")
	}
	if !reflect.DeepEqual(spec.SecurityOpt, []string{"no-new-privileges:true", "seccomp=unconfined"}) {
		t.Errorf("SecurityOpt = %v, want the authored option added to the default", spec.SecurityOpt)
	}
	if spec.PidsLimit != 64 {
		t.Errorf("PidsLimit = %d, want the authored 64, not the configured default", spec.PidsLimit)
	}
	if !reflect.DeepEqual(spec.CapDrop, []string{"ALL"}) {
		t.Errorf("CapDrop = %v, want the secure default (no authored override exists for it)", spec.CapDrop)
	}
	if spec.UsernsMode != "host" {
		t.Errorf("UsernsMode = %q, want host", spec.UsernsMode)
	}
}

// TestApplySecurityEmptySecurityOptKeepsTheDefault checks an empty authored
// SecurityOpt is the same as an absent one: options only add, and
// allow_new_privileges alone can lift no-new-privileges.
func TestApplySecurityEmptySecurityOptKeepsTheDefault(t *testing.T) {
	var spec docker.ContainerSpec
	applySecurity(&spec, schema.Node{Security: &schema.ContainerSecurity{SecurityOpt: []string{}}}, 512)

	if !reflect.DeepEqual(spec.SecurityOpt, []string{"no-new-privileges:true"}) {
		t.Errorf("SecurityOpt = %v, want the secure default kept", spec.SecurityOpt)
	}
}

// TestApplySecurityExplicitZeroPidsLimit checks an author-declared
// pids_limit: 0 is honored verbatim (Docker's own unconstrained default),
// distinct from omitting the field entirely (which applies the configured
// default) -- the nil-vs-value distinction PidsLimit alone keeps.
func TestApplySecurityExplicitZeroPidsLimit(t *testing.T) {
	var spec docker.ContainerSpec
	explicitZero := int64(0)
	applySecurity(&spec, schema.Node{Security: &schema.ContainerSecurity{PidsLimit: &explicitZero}}, 512)

	if spec.PidsLimit != 0 {
		t.Errorf("PidsLimit = %d, want 0 (the author's explicit unconstrained request), not 512 (the configured default)", spec.PidsLimit)
	}
}

// TestApplySecurityAllowNewPrivilegesDropsTheDefaultOpt checks an authored
// AllowNewPrivileges: true removes "no-new-privileges:true" from the
// resolved SecurityOpt, without requiring the author to also re-list every
// other entry they still want -- the fix for a vendor image (e.g.
// nodes/debugging/wireshark.yaml) whose own process needs Linux file
// capabilities to work as its unprivileged runtime user, which
// no-new-privileges blocks by design.
func TestApplySecurityAllowNewPrivilegesDropsTheDefaultOpt(t *testing.T) {
	var spec docker.ContainerSpec
	allow := true
	applySecurity(&spec, schema.Node{Security: &schema.ContainerSecurity{AllowNewPrivileges: &allow}}, 512)

	if len(spec.SecurityOpt) != 0 {
		t.Errorf("SecurityOpt = %v, want no-new-privileges:true removed", spec.SecurityOpt)
	}
}

// TestApplySecurityAllowNewPrivilegesFalseKeepsTheDefaultOpt checks an
// explicit AllowNewPrivileges: false behaves exactly like an omitted field
// -- the secure default stays applied. This is what makes the field a real
// wire-safe presence bit rather than a second copy of SecurityOpt's own
// nil-vs-empty convention: "explicitly false" and "unset" differ on the
// wire, but must not differ in the resulting container.
func TestApplySecurityAllowNewPrivilegesFalseKeepsTheDefaultOpt(t *testing.T) {
	var spec docker.ContainerSpec
	deny := false
	applySecurity(&spec, schema.Node{Security: &schema.ContainerSecurity{AllowNewPrivileges: &deny}}, 512)

	if !reflect.DeepEqual(spec.SecurityOpt, []string{"no-new-privileges:true"}) {
		t.Errorf("SecurityOpt = %v, want the secure default kept", spec.SecurityOpt)
	}
}

// TestApplySecurityAllowNewPrivilegesComposesWithAuthoredSecurityOpt checks
// lifting no-new-privileges keeps the author's other options.
func TestApplySecurityAllowNewPrivilegesComposesWithAuthoredSecurityOpt(t *testing.T) {
	var spec docker.ContainerSpec
	allow := true
	applySecurity(&spec, schema.Node{Security: &schema.ContainerSecurity{
		SecurityOpt:        []string{"seccomp=unconfined"},
		AllowNewPrivileges: &allow,
	}}, 512)

	if !reflect.DeepEqual(spec.SecurityOpt, []string{"seccomp=unconfined"}) {
		t.Errorf("SecurityOpt = %v, want only seccomp=unconfined left", spec.SecurityOpt)
	}
}

// TestSpecForAppliesSecureDefaults checks specFor itself (not just
// applySecurity in isolation) wires the secure defaults onto a node with no
// authored security block -- the actual deploy path every node goes
// through.
func TestSpecForAppliesSecureDefaults(t *testing.T) {
	node := schema.Node{
		Name:    "plc1",
		Runtime: schema.RuntimeImage,
		Image:   &schema.ImageSource{Ref: "img1"},
	}
	spec, err := testManager(&fakeDeployer{}).specFor(t.Context(), node, nil, nil, nil, Layout{})
	if err != nil {
		t.Fatalf("specFor: %v", err)
	}
	if !reflect.DeepEqual(spec.CapDrop, []string{"ALL"}) {
		t.Errorf("CapDrop = %v, want [ALL]", spec.CapDrop)
	}
	if spec.PidsLimit != 512 {
		t.Errorf("PidsLimit = %d, want 512 (testManagerConfig's default)", spec.PidsLimit)
	}
}

// TestApplySecurityCapAddComposesWithRuntimeCapAdd checks an author-declared
// security.cap_add is appended to whatever the node's runtimeProfile already
// put on spec, rather than replacing it -- unlike CapDrop/SecurityOpt/
// PidsLimit, CapAdd has no default to override, so it always composes
// regardless of whether sec is otherwise empty.
func TestApplySecurityCapAddComposesWithRuntimeCapAdd(t *testing.T) {
	spec := docker.ContainerSpec{CapAdd: []string{"NET_ADMIN", "NET_RAW"}}
	applySecurity(&spec, schema.Node{Security: &schema.ContainerSecurity{CapAdd: []schema.Capability{schema.CapabilitySysPtrace}}}, 512)

	want := []string{"NET_ADMIN", "NET_RAW", "SYS_PTRACE"}
	if !reflect.DeepEqual(spec.CapAdd, want) {
		t.Errorf("CapAdd = %v, want %v (runtime grants followed by the authored addition)", spec.CapAdd, want)
	}
}

// TestApplySecurityNilCapAddAddsNothing checks an author with no security
// block, or one that sets other fields but not cap_add, leaves the runtime's
// own CapAdd untouched.
func TestApplySecurityNilCapAddAddsNothing(t *testing.T) {
	spec := docker.ContainerSpec{CapAdd: []string{"NET_ADMIN"}}
	applySecurity(&spec, schema.Node{Security: &schema.ContainerSecurity{ReadonlyRootfs: true}}, 512)

	if !reflect.DeepEqual(spec.CapAdd, []string{"NET_ADMIN"}) {
		t.Errorf("CapAdd = %v, want the runtime's own grant untouched", spec.CapAdd)
	}
}

// TestApplySecurityCapAddAloneIsLeastPrivilege checks the intended everyday
// pattern: an author sets only cap_add, never touching cap_drop, so the
// secure "drop everything" default stays in force and the node ends up with
// exactly the requested capability -- nothing else from Docker's own default
// set. This is simpler and more minimal than restoring Docker's default set
// via an enumerated cap_drop (the mistake nodes/debugging/wireshark.yaml and
// an early hand-authored scenario both made before settling on this).
func TestApplySecurityCapAddAloneIsLeastPrivilege(t *testing.T) {
	var spec docker.ContainerSpec
	applySecurity(&spec, schema.Node{Security: &schema.ContainerSecurity{CapAdd: []schema.Capability{schema.CapabilityNetRaw}}}, 512)

	if !reflect.DeepEqual(spec.CapDrop, []string{"ALL"}) {
		t.Errorf("CapDrop = %v, want [ALL] (untouched secure default)", spec.CapDrop)
	}
	if !reflect.DeepEqual(spec.CapAdd, []string{"NET_RAW"}) {
		t.Errorf("CapAdd = %v, want exactly [NET_RAW], nothing more", spec.CapAdd)
	}
}

// TestGrantedCaps checks which capabilities a node gets beside its runtime's:
// those it authors, and NET_RAW once when a binding speaks GOOSE.
func TestGrantedCaps(t *testing.T) {
	speaks := func(protocols ...string) (out []schema.ProtocolBinding) {
		for _, p := range protocols {
			out = append(out, schema.ProtocolBinding{Protocol: p})
		}
		return out
	}
	authored := func(caps ...schema.Capability) *schema.ContainerSecurity {
		return &schema.ContainerSecurity{CapAdd: caps}
	}
	for name, tc := range map[string]struct {
		node schema.Node
		want []schema.Capability
	}{
		"nothing":            {schema.Node{}, nil},
		"another protocol":   {schema.Node{Protocols: speaks(scenario.MmsProtocol)}, nil},
		"goose":              {schema.Node{Protocols: speaks(scenario.MmsProtocol, scenario.GooseProtocol)}, []schema.Capability{schema.CapabilityNetRaw}},
		"goose of a model":   {schema.Node{Protocols: speaks(scenario.GooseIcdProtocol)}, []schema.Capability{schema.CapabilityNetRaw}},
		"two goose bindings": {schema.Node{Protocols: speaks(scenario.GooseProtocol, scenario.GooseIcdProtocol)}, []schema.Capability{schema.CapabilityNetRaw}},
		"goose and another":  {schema.Node{Protocols: speaks(scenario.GooseProtocol), Security: authored(schema.CapabilityNetAdmin)}, []schema.Capability{schema.CapabilityNetAdmin, schema.CapabilityNetRaw}},
		"goose and itself":   {schema.Node{Protocols: speaks(scenario.GooseProtocol), Security: authored(schema.CapabilityNetRaw)}, []schema.Capability{schema.CapabilityNetRaw}},
		"authored alone":     {schema.Node{Security: authored(schema.CapabilityNetRaw)}, []schema.Capability{schema.CapabilityNetRaw}},
	} {
		if got := grantedCaps(tc.node); !slices.Equal(got, tc.want) {
			t.Errorf("%s: %v, want %v", name, got, tc.want)
		}
	}
}

// TestSpecForNetworkNodeKeepsCapAddWithCapDrop checks a network node's
// runtime-fixed CapAdd (NET_ADMIN/NET_RAW) survives alongside the secure
// CapDrop default -- Docker applies CapDrop before CapAdd, so the two
// compose rather than the drop defeating the runtime's own grant.
func TestSpecForNetworkNodeKeepsCapAddWithCapDrop(t *testing.T) {
	node := schema.Node{
		Name:          "router1",
		Runtime:       schema.RuntimeNetwork,
		NetworkDevice: &schema.NetworkDeviceConfig{Mode: schema.NetworkModeRouter},
	}
	spec, err := testManager(&fakeDeployer{}).specFor(t.Context(), node, nil, nil, nil, Layout{SpecDir: t.TempDir()})
	if err != nil {
		t.Fatalf("specFor: %v", err)
	}
	if !reflect.DeepEqual(spec.CapDrop, []string{"ALL"}) {
		t.Errorf("CapDrop = %v, want [ALL]", spec.CapDrop)
	}
	found := false
	for _, c := range spec.CapAdd {
		if c == "NET_ADMIN" {
			found = true
		}
	}
	if !found {
		t.Errorf("CapAdd = %v, want it to still include NET_ADMIN despite CapDrop", spec.CapAdd)
	}
}
