package scenario

import (
	"strings"
	"testing"

	"heracles/backend/schema"

	"gopkg.in/yaml.v3"
)

// TestNodeToRawWritesOnlyWhatIsSet checks a node encodes only the fields it
// declares.
func TestNodeToRawWritesOnlyWhatIsSet(t *testing.T) {
	n := schema.Node{
		Name:       "plc-1",
		Runtime:    schema.RuntimeController,
		Category:   "control",
		Controller: &schema.Controller{Script: "files/controller.py"},
	}
	out, err := yaml.Marshal(nodeToRaw(n))
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	// Checked at column zero: a nested block legitimately carries some of these
	// keys (a controller has its own script), and only the node's own fields
	// are under test here.
	topLevel := make(map[string]bool)
	for _, line := range strings.Split(string(out), "\n") {
		if key, _, found := strings.Cut(line, ":"); found && !strings.HasPrefix(line, " ") {
			topLevel[key+":"] = true
		}
	}
	got := string(out)
	for _, absent := range []string{
		"image:", "cmd:", "script:", "binds:", "published_ports:", "protocols:",
		"interfaces:", "gateway:", "vm:", "openplc:", "hardware:", "security:",
		"egress:", "resources:", "url:", "type:", "step:",
	} {
		if topLevel[absent] {
			t.Errorf("encoded node carries %q, which the node never set:\n%s", absent, got)
		}
	}
	for _, present := range []string{"name: plc-1", "runtime: controller", "category: control"} {
		if !strings.Contains(got, present) {
			t.Errorf("encoded node is missing %q:\n%s", present, got)
		}
	}
}

// TestClearedListSurvivesEncoding checks a cleared list is written as an
// explicit empty list and an unmentioned one is left out.
func TestClearedListSurvivesEncoding(t *testing.T) {
	cleared := rawNode{Name: "a", Runtime: "image", PublishedPorts: &[]string{}}
	out, err := yaml.Marshal(cleared)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	if !strings.Contains(string(out), "published_ports: []") {
		t.Fatalf("a cleared list must be written explicitly:\n%s", out)
	}

	absent := rawNode{Name: "a", Runtime: "image"}
	out, err = yaml.Marshal(absent)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	if strings.Contains(string(out), "published_ports") {
		t.Fatalf("a list the node never mentioned must be omitted:\n%s", out)
	}
}

// toRawNodes converts validated nodes back to their on-disk shape.
func toRawNodes(nodes []schema.Node) []rawNode {
	out := make([]rawNode, len(nodes))
	for i, n := range nodes {
		out[i] = nodeToRaw(n)
	}
	return out
}

// TestEncodersKeepNil checks every optional block encodes nil as nil and a
// set block field for field.
func TestEncodersKeepNil(t *testing.T) {
	if egressToRaw(nil) != nil || networkDeviceToRaw(nil) != nil || passwordAuthToRaw(nil) != nil || enterpriseSecurityToRaw(nil) != nil {
		t.Fatal("a nil block encoded as non-nil")
	}
	if got := passwordAuthToRaw(&schema.PasswordAuth{Mode: schema.PasswordMD5, Key: "k"}); got.Mode != "md5" || got.Key != "k" {
		t.Fatalf("passwordAuthToRaw = %+v", got)
	}
	if got := egressToRaw(&schema.Egress{Mode: schema.EgressAllowlist, Allow: []string{"a:1"}}); got.Mode != "allowlist" || got.Allow[0] != "a:1" {
		t.Fatalf("egressToRaw = %+v", got)
	}
	e := &schema.EnterpriseSecurity{RadiusServerAddr: "r:1", RadiusSharedSecret: "s", EAPMethod: schema.EAPMethodTLS, Identity: "i", ClientCert: "c", ClientKey: "k", CACert: "ca"}
	if got := enterpriseSecurityToRaw(e); got.EAPMethod != "tls" || got.CACert != "ca" || got.ClientKey != "k" {
		t.Fatalf("enterpriseSecurityToRaw = %+v", got)
	}
}
