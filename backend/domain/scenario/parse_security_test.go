package scenario

import (
	"slices"
	"testing"

	"heracles/backend/schema"

	"gopkg.in/yaml.v3"
)

// TestParseHostAccess checks a node's binds and published ports parse into their
// typed fields and are encoded as they are written.
func TestParseHostAccess(t *testing.T) {
	const y = `
nodes:
  - name: plc1
    image: img
    binds: ["/opt/plugin:/opt/plugin:ro", "/data:/data:rw", "files/telegraf.conf:/etc/telegraf/telegraf.conf:copy"]
    published_ports: ["8888:8888", "9000:9000/udp"]
`
	sc, err := Parse([]byte(y))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	n := sc.Nodes[0]
	want := []schema.Bind{
		{Source: "/opt/plugin", Path: "/opt/plugin", Mode: schema.BindReadOnly},
		{Source: "/data", Path: "/data", Mode: schema.BindReadWrite},
		{Source: "files/telegraf.conf", Path: "/etc/telegraf/telegraf.conf", Mode: schema.BindCopy},
	}
	if !slices.Equal(n.Binds, want) {
		t.Fatalf("Binds = %v, want %v", n.Binds, want)
	}
	if raw := toRawNodes(sc.Nodes)[0].Binds; !slices.Equal(raw, []string{"/opt/plugin:/opt/plugin", "/data:/data:rw", "files/telegraf.conf:/etc/telegraf/telegraf.conf:copy"}) {
		t.Fatalf("encoded binds = %q", raw)
	}
	if got := schema.PublishedPortRules(n.PublishedPorts); !slices.Equal(got, []string{"8888:8888", "9000:9000/udp"}) {
		t.Fatalf("PublishedPorts = %v, want the parsed ports", n.PublishedPorts)
	}
}

// TestParseContainerSecurityRoundTrips checks a fully-populated security
// block survives Parse.
func TestParseContainerSecurityRoundTrips(t *testing.T) {
	const y = `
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

	raw := rawScenario{Nodes: toRawNodes(sc.Nodes)}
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
