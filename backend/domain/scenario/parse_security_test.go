package scenario

import (
	"slices"
	"testing"

	"heracles/backend/schema"

	"gopkg.in/yaml.v3"
)

// TestParseHostAccess checks a node's bind mounts -- an arbitrary absolute
// host path and a scenario-relative one alike -- and published ports parse
// into their typed Node fields, independent of runtime.
func TestParseHostAccess(t *testing.T) {
	const y = `
id: s
nodes:
  - name: plc1
    image: img
    binds: ["/opt/plugin:/opt/plugin:ro", "/data:/data", "files/telegraf.conf:/etc/telegraf/telegraf.conf"]
    published_ports: ["8888:8888", "9000:9000/udp"]
`
	sc, err := Parse([]byte(y))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	n := sc.Nodes[0]
	wantBinds := []string{
		"/opt/plugin:/opt/plugin:ro", "/data:/data", "files/telegraf.conf:/etc/telegraf/telegraf.conf",
	}
	if len(n.Binds) != len(wantBinds) {
		t.Fatalf("Binds = %v, want %v", n.Binds, wantBinds)
	}
	for i, want := range wantBinds {
		if n.Binds[i] != want {
			t.Fatalf("Binds[%d] = %q, want %q", i, n.Binds[i], want)
		}
	}
	if got := schema.PublishedPortRules(n.PublishedPorts); !slices.Equal(got, []string{"8888:8888", "9000:9000/udp"}) {
		t.Fatalf("PublishedPorts = %v, want the parsed ports", n.PublishedPorts)
	}
}

// TestParseContainerSecurityRoundTrips checks a fully-populated security
// block survives Parse.
func TestParseContainerSecurityRoundTrips(t *testing.T) {
	const y = `
id: s
nodes:
  - name: sniffer
    image: img
    security:
      user: "1000:1000"
      readonly_rootfs: true
      security_opt: ["seccomp=unconfined"]
      pids_limit: 64
      cap_add: ["NET_ADMIN", "NET_RAW"]
      userns_mode: host
      allow_new_privileges: true
`
	sc, err := Parse([]byte(y))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	sec := sc.Nodes[0].Security
	if sec == nil {
		t.Fatal("Security = nil, want the parsed block")
	}
	if sec.User != "1000:1000" || !sec.ReadonlyRootfs || sec.UsernsMode != "host" {
		t.Errorf("User/ReadonlyRootfs/UsernsMode = %q/%v/%q, want the authored values", sec.User, sec.ReadonlyRootfs, sec.UsernsMode)
	}
	if sec.PidsLimit == nil || *sec.PidsLimit != 64 {
		t.Errorf("PidsLimit = %v, want 64", sec.PidsLimit)
	}
	if len(sec.CapAdd) != 2 || sec.CapAdd[0] != "NET_ADMIN" || sec.CapAdd[1] != "NET_RAW" {
		t.Errorf("CapAdd = %v, want [NET_ADMIN NET_RAW]", sec.CapAdd)
	}
	if sec.AllowNewPrivileges == nil || !*sec.AllowNewPrivileges {
		t.Errorf("AllowNewPrivileges = %v, want true", sec.AllowNewPrivileges)
	}

	raw := rawScenario{ID: sc.ID, Nodes: toRawNodes(sc.Nodes)}
	out, err := yaml.Marshal(raw)
	if err != nil {
		t.Fatalf("marshal exported yaml: %v", err)
	}
	back, err := Parse(out)
	if err != nil {
		t.Fatalf("re-Parse exported yaml: %v", err)
	}
	if len(back.Nodes[0].Security.CapAdd) != 2 {
		t.Errorf("CapAdd after round trip = %v, want it preserved", back.Nodes[0].Security.CapAdd)
	}
	if got := back.Nodes[0].Security.AllowNewPrivileges; got == nil || !*got {
		t.Errorf("AllowNewPrivileges after round trip = %v, want true (still preserved)", got)
	}
}

// TestParseContainerSecurityRejectsEmptyCapAddEntry checks an empty cap_add
// entry is rejected.
func TestParseContainerSecurityRejectsEmptyCapAddEntry(t *testing.T) {
	const y = `
id: s
nodes:
  - name: sniffer
    image: img
    security:
      cap_add: ["NET_ADMIN", ""]
`
	if _, err := Parse([]byte(y)); err == nil {
		t.Fatal("expected an error for an empty cap_add entry")
	}
}

// TestParseBindRelativeMountRejected checks a bind's container path must be
// absolute for both absolute and scenario-relative host paths.
func TestParseBindRelativeMountRejected(t *testing.T) {
	const y = `
id: s
nodes:
  - name: box
    image: {ref: "alpine:3.20"}
    binds: ["files/telegraf.conf:etc/telegraf/telegraf.conf"]
`
	if _, err := Parse([]byte(y)); err == nil {
		t.Fatal("expected an error for a bind with a relative container path")
	}
}

// TestParseBindMountTraversalRejected checks a bind's container path cannot
// contain a ".." traversal segment.
func TestParseBindMountTraversalRejected(t *testing.T) {
	const y = `
id: s
nodes:
  - name: box
    image: {ref: "alpine:3.20"}
    binds: ["files/telegraf.conf:/etc/../root/telegraf.conf"]
`
	if _, err := Parse([]byte(y)); err == nil {
		t.Fatal("expected an error for a bind mount path containing ..")
	}
}

// TestParseBindRelativeExplicitRWRejected checks a scenario-relative bind
// marked ":rw" is rejected.
func TestParseBindRelativeExplicitRWRejected(t *testing.T) {
	const y = `
id: s
nodes:
  - name: box
    image: {ref: "alpine:3.20"}
    binds: ["files/telegraf.conf:/etc/telegraf/telegraf.conf:rw"]
`
	if _, err := Parse([]byte(y)); err == nil {
		t.Fatal("expected an error for an explicit :rw on a scenario-relative bind")
	}
}
