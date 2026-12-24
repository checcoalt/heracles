package scenario

import (
	"reflect"
	"strings"
	"testing"

	"heracles/backend/schema"
)

// TestParseActor checks an image node's actor flag survives parse and
// encode, and that it is refused on another runtime or beside an authored
// egress, which the deploy derives for an actor.
func TestParseActor(t *testing.T) {
	const y = `
id: s
nodes:
  - name: attacker
    image: img
    actor: true
`
	sc, err := Parse([]byte(y))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	if !sc.Nodes[0].Actor {
		t.Fatal("Actor = false, want true")
	}
	if raw := toRawNodes(sc.Nodes); !raw[0].Actor {
		t.Fatal("encoded Actor = false, want true")
	}

	cases := map[string]string{
		"non-image runtime": strings.Replace(y, "    image: img\n", "    runtime: network\n    image: frr\n", 1),
		"authored egress":   y + "    egress:\n      mode: internet\n",
	}
	for name, doc := range cases {
		t.Run(name, func(t *testing.T) {
			if _, err := Parse([]byte(doc)); err == nil || !strings.Contains(err.Error(), "actor") {
				t.Fatalf("Parse = %v, want an error naming the actor", err)
			}
		})
	}
}

// TestParseModelProviders checks an actor's provider chain survives parse
// and encode, and every rejection path of validateModelProviders.
func TestParseModelProviders(t *testing.T) {
	const y = `
id: s
nodes:
  - name: attacker
    image: img
    actor: true
    model_providers:
      - {name: cloud, base_url: "https://api.example.com/v1", model: big, api_key: k, export_key: true}
      - {name: local, base_url: "http://localhost:11434/v1", model: small}
      - {name: lan, base_url: "http://192.168.1.20:8000/v1", model: mid, allow_insecure_http: true}
`
	sc, err := Parse([]byte(y))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	want := []schema.ModelProvider{
		{Name: "cloud", BaseURL: "https://api.example.com/v1", Model: "big", APIKey: "k", ExportKey: true},
		{Name: "local", BaseURL: "http://localhost:11434/v1", Model: "small"},
		{Name: "lan", BaseURL: "http://192.168.1.20:8000/v1", Model: "mid", AllowInsecureHTTP: true},
	}
	if !reflect.DeepEqual(sc.Nodes[0].ModelProviders, want) {
		t.Fatalf("ModelProviders = %+v, want %+v", sc.Nodes[0].ModelProviders, want)
	}
	if raw := toRawNodes(sc.Nodes); raw[0].ModelProviders == nil || len(raw[0].ModelProviders) != 3 || !raw[0].ModelProviders[2].AllowInsecureHTTP {
		t.Fatalf("encoded ModelProviders = %v", raw[0].ModelProviders)
	}

	// The store takes a key out of the source on write, so the grammar
	// accepts both a clear key and its placeholder without export_key.
	for _, key := range []string{`"` + schema.RedactedSecret + `"`, "clear"} {
		doc := strings.Replace(y, "model: small}", "model: small, api_key: "+key+"}", 1)
		if _, err := Parse([]byte(doc)); err != nil {
			t.Fatalf("Parse with local key %s: %v", key, err)
		}
	}

	cases := map[string]struct{ old, new string }{
		"not an actor":       {"    actor: true\n", ""},
		"no name":            {"name: local, ", ""},
		"duplicate name":     {"name: local", "name: cloud"},
		"relative base_url":  {`"http://localhost:11434/v1"`, `"localhost:11434/v1"`},
		"non-http base_url":  {`"http://localhost:11434/v1"`, `"ftp://localhost/v1"`},
		"http to a LAN host": {", allow_insecure_http: true", ""},
		"no model":           {", model: small", ""},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			doc := strings.Replace(y, tc.old, tc.new, 1)
			if doc == y {
				t.Fatalf("mutation %q did not match", tc.old)
			}
			if _, err := Parse([]byte(doc)); err == nil {
				t.Fatalf("Parse accepted %s", name)
			}
		})
	}
}

// TestParseSeedFiles checks a node's seed files survive parse and encode.
func TestParseSeedFiles(t *testing.T) {
	const y = `
id: s
nodes:
  - name: agent
    image: img
    seed_files:
      - {src: files/notebook.md, dst: /home/agent/notebook.md}
`
	sc, err := Parse([]byte(y))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	want := []schema.SeedFile{{Src: "files/notebook.md", Dst: "/home/agent/notebook.md"}}
	if !reflect.DeepEqual(sc.Nodes[0].SeedFiles, want) {
		t.Fatalf("SeedFiles = %v, want %v", sc.Nodes[0].SeedFiles, want)
	}
	wantRaw := []rawSeedFile{{Src: "files/notebook.md", Dst: "/home/agent/notebook.md"}}
	if raw := toRawNodes(sc.Nodes); raw[0].SeedFiles == nil || !reflect.DeepEqual(raw[0].SeedFiles, wantRaw) {
		t.Fatalf("encoded SeedFiles = %v, want %v", raw[0].SeedFiles, wantRaw)
	}
}

// TestValidateSeedFiles checks every rejection path of validateSeedFiles and
// that a well-formed list passes unchanged.
func TestValidateSeedFiles(t *testing.T) {
	ok := []rawSeedFile{{Src: "files/a.md", Dst: "/home/agent/a.md"}, {Src: "b.yaml", Dst: "/etc/b.yaml"}}
	want := []schema.SeedFile{{Src: "files/a.md", Dst: "/home/agent/a.md"}, {Src: "b.yaml", Dst: "/etc/b.yaml"}}
	if got, err := validateSeedFiles(schema.RuntimeImage, ok); err != nil || !reflect.DeepEqual(got, want) {
		t.Fatalf("validateSeedFiles(ok) = %v, %v", got, err)
	}
	if got, err := validateSeedFiles(schema.RuntimeImage, nil); err != nil || got != nil {
		t.Fatalf("validateSeedFiles(nil) = %v, %v, want nil, nil", got, err)
	}

	cases := map[string]struct {
		runtime schema.Runtime
		seeds   []rawSeedFile
	}{
		"empty source":          {schema.RuntimeImage, []rawSeedFile{{Src: "", Dst: "/a.md"}}},
		"empty destination":     {schema.RuntimeImage, []rawSeedFile{{Src: "a.md", Dst: ""}}},
		"absolute source":       {schema.RuntimeImage, []rawSeedFile{{Src: "/etc/passwd", Dst: "/a"}}},
		"source leaves src":     {schema.RuntimeImage, []rawSeedFile{{Src: "../a.md", Dst: "/a.md"}}},
		"relative destination":  {schema.RuntimeImage, []rawSeedFile{{Src: "a.md", Dst: "home/a.md"}}},
		"destination dot-dot":   {schema.RuntimeImage, []rawSeedFile{{Src: "a.md", Dst: "/home/../a.md"}}},
		"destination root":      {schema.RuntimeImage, []rawSeedFile{{Src: "a.md", Dst: "/"}}},
		"destination directory": {schema.RuntimeImage, []rawSeedFile{{Src: "a.md", Dst: "/home/"}}},
		"duplicate destination": {schema.RuntimeImage, []rawSeedFile{{Src: "a.md", Dst: "/x/a.md"}, {Src: "b.md", Dst: "/x//a.md"}}},
		"vm runtime":            {schema.RuntimeVM, ok},
		"hardware runtime":      {schema.RuntimeHardware, ok},
		"bus runtime":           {schema.RuntimeBus, ok},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			if _, err := validateSeedFiles(tc.runtime, tc.seeds); err == nil {
				t.Fatalf("validateSeedFiles(%s, %v) succeeded, want an error", tc.runtime, tc.seeds)
			}
		})
	}
}

// TestParseSeedFilesNeedWritableRootfs checks seed files are refused beside a
// read-only root filesystem, where the daemon could not copy them.
func TestParseSeedFilesNeedWritableRootfs(t *testing.T) {
	const y = `
id: s
nodes:
  - name: agent
    image: img
    seed_files: [{src: n.md, dst: /n.md}]
    security:
      readonly_rootfs: true
`
	if _, err := Parse([]byte(y)); err == nil || !strings.Contains(err.Error(), "seed_files") {
		t.Fatalf("Parse = %v, want an error naming seed_files", err)
	}
}
