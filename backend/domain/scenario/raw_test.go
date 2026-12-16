package scenario

import (
	"errors"
	"reflect"
	"testing"

	"gopkg.in/yaml.v3"
)

// fullOverRawNode returns a rawNode with every mergeable field set to a
// distinct, recognisable value, so a test can assert each one survives an
// overlay.
func fullOverRawNode() rawNode {
	return rawNode{
		Name:           "over",
		Runtime:        "image",
		Image:          &rawImage{Ref: "over/image:latest"},
		Cmd:            listOf([]string{"over-cmd"}),
		Script:         "over.py",
		Binds:          listOf([]string{"/over:/over"}),
		SeedFiles:      listOf([]rawSeedFile{{Src: "over.md", Dst: "/over.md"}}),
		PublishedPorts: listOf([]string{"1111:1111"}),
		Plant:          &rawPlant{Script: "plant-over.py"},
		Controller:     &rawController{Script: "ctrl-over.py"},
		VM:             &rawVM{Disk: "over.qcow2"},
		OpenPLC:        &rawOpenPLC{Program: "over.st"},
		Hardware:       &rawHardwareSpec{Kind: "ethernet", Port: "over-port"},
		Protocols:      listOf([]rawProtocolBinding{{Protocol: "modbus_tcp"}}),
		UI:             &rawUI{Icon: "over-icon"},
		URL:            stringOf("https://over.example"),
		Interfaces:     listOf([]rawInterface{{Name: "over-wlan0", Radio: &rawRadio{Role: "ap", SSID: "over-ssid", FrequencyMHz: 2412}}}),
		Gateway:        "10.9.0.1",
		Resources:      &rawResources{CPU: 2},
		Egress:         &rawEgress{Mode: "internet"},
		Resolver:       "1.1.1.1",
		Actor:          true,
	}
}

// baseRawNode returns a rawNode with every mergeable field set to a distinct
// value disjoint from fullOverRawNode's, standing in for a node type an
// instance may or may not override.
func baseRawNode() rawNode {
	return rawNode{
		Name:           "base",
		Runtime:        "image",
		Image:          &rawImage{Ref: "base/image:latest"},
		Cmd:            listOf([]string{"base-cmd"}),
		Script:         "base.py",
		Binds:          listOf([]string{"/base:/base"}),
		SeedFiles:      listOf([]rawSeedFile{{Src: "base.md", Dst: "/base.md"}}),
		PublishedPorts: listOf([]string{"2222:2222"}),
		Plant:          &rawPlant{Script: "plant-base.py"},
		Controller:     &rawController{Script: "ctrl-base.py"},
		VM:             &rawVM{Disk: "base.qcow2"},
		OpenPLC:        &rawOpenPLC{Program: "base.st"},
		Hardware:       &rawHardwareSpec{Kind: "ethernet", Port: "base-port"},
		Protocols:      listOf([]rawProtocolBinding{{Protocol: "opcua"}}),
		UI:             &rawUI{Icon: "base-icon"},
		URL:            stringOf("https://base.example"),
		Interfaces:     listOf([]rawInterface{{Name: "base-wlan0", Radio: &rawRadio{Role: "station", SSID: "base-ssid", FrequencyMHz: 5180}}}),
		Gateway:        "10.8.0.1",
		Resources:      &rawResources{CPU: 1},
		Egress:         &rawEgress{Mode: "allowlist", Allow: []string{"base.example.com:443"}},
		Resolver:       "9.9.9.9",
	}
}

// TestMergeRawNodeOverridesEveryField checks every top-level block an
// instance sets replaces the type's wholesale.
func TestMergeRawNodeOverridesEveryField(t *testing.T) {
	base, over := baseRawNode(), fullOverRawNode()
	got := mergeRawNode(base, over)

	want := over
	// The reference survives the merge, marked resolved: the encoder writes it
	// back so the type stays a live reference rather than a one-shot template.
	want.resolved = true
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("mergeRawNode overlay mismatch:\n got  = %+v\n want = %+v", got, want)
	}
}

// TestMergeRawNodeKeepsBaseWhenInstanceOmitsEveryField checks the inverse: an
// instance that sets nothing but its identity inherits every one of the
// type's blocks unchanged.
func TestMergeRawNodeKeepsBaseWhenInstanceOmitsEveryField(t *testing.T) {
	base := baseRawNode()
	over := rawNode{Name: "instance", Type: "some-type"}
	got := mergeRawNode(base, over)

	want := base
	want.Name = "instance"
	want.Type = "some-type"
	want.resolved = true
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("mergeRawNode inheritance mismatch:\n got  = %+v\n want = %+v", got, want)
	}
}

// TestMergeEnvNoEqualsSign checks envKey treats an entry with no '=' as a
// whole-entry key (e.g. a bare flag), rather than panicking or misparsing it,
// and that mergeEnv still de-duplicates it against a same-shaped base entry.
func TestMergeEnvNoEqualsSign(t *testing.T) {
	got := mergeEnv([]string{"DEBUG"}, []string{"DEBUG"})
	want := []string{"DEBUG"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("mergeEnv(%q, %q) = %v, want %v", []string{"DEBUG"}, []string{"DEBUG"}, got, want)
	}
}

// TestResolveTypesLoaderError checks a typeLoader's own error (as opposed to
// "not found") is wrapped and surfaced, rather than treated as a missing type.
func TestResolveTypesLoaderError(t *testing.T) {
	raw, _ := decodeScenario([]byte("id: s\nnodes:\n  - {name: a, type: broken}\n"))
	wantErr := errors.New("disk on fire")
	loader := func(string) (rawNode, bool, error) { return rawNode{}, false, wantErr }
	if _, err := raw.resolveTypes(loader); err == nil || !errors.Is(err, wantErr) {
		t.Fatalf("resolveTypes() error = %v, want it to wrap %v", err, wantErr)
	}
}

// TestMergeRawNodeInheritsActor checks an instance of an actor type stays an
// actor when it does not mention the flag.
func TestMergeRawNodeInheritsActor(t *testing.T) {
	got := mergeRawNode(rawNode{Runtime: "image", Actor: true}, rawNode{Name: "instance", Type: "agent"})
	if !got.Actor {
		t.Fatal("instance lost the type's actor flag")
	}
}

// TestRawPackageEntryUnmarshal checks the scalar and mapping forms, and that
// a mapping with an unknown key is refused rather than silently dropped.
func TestRawPackageEntryUnmarshal(t *testing.T) {
	var e rawPackageEntry
	if err := yaml.Unmarshal([]byte("tcpdump"), &e); err != nil || e.Name != "tcpdump" {
		t.Fatalf("scalar = %+v, %v", e, err)
	}
	if err := yaml.Unmarshal([]byte("{name: tcpdump, default: true, requires_cap: [NET_RAW]}"), &e); err != nil || !e.Default || len(e.RequiresCap) != 1 {
		t.Fatalf("mapping = %+v, %v", e, err)
	}
	if err := yaml.Unmarshal([]byte("{name: tcpdump, requires_caps: [NET_RAW]}"), &e); err == nil {
		t.Fatal("unknown key accepted")
	}
}
