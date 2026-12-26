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
		"non-image runtime": strings.Replace(y, "    image: img\n", "    runtime: network\n    network_device: {mode: switch}\n", 1),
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

// TestParseCopiesNeedWritableRootfs checks a copied file is refused beside a
// read-only root filesystem, where no copy can be made, and a mounted one is not.
func TestParseCopiesNeedWritableRootfs(t *testing.T) {
	node := func(mode string) []byte {
		return []byte("nodes:\n  - {name: agent, image: img, binds: [\"files/n.md:/n.md" + mode + "\"], security: {readonly_rootfs: true}}\n")
	}
	if _, err := Parse(node(":copy")); err == nil || !strings.Contains(err.Error(), "readonly_rootfs") {
		t.Fatalf("Parse of a copy = %v, want an error naming readonly_rootfs", err)
	}
	if _, err := Parse(node("")); err != nil {
		t.Fatalf("Parse of a read-only bind = %v", err)
	}
}
