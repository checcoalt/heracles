package api

import (
	"context"
	"errors"
	"strings"
	"testing"

	"heracles/backend/schema"
	heraclesv1 "heracles/proto/gen/heracles/v1"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/proto"
)

// secretNode is a node holding one secret of each kind a read must hide:
// an env value, a protocol credential and an actor's provider key.
func secretNode() schema.Node {
	return schema.Node{
		Name:    "plc1",
		Runtime: schema.RuntimeImage,
		Image:   &schema.ImageSource{Ref: "alpine:3.20"},
		Env:     []string{"TOKEN=env-secret"},
		Protocols: []schema.ProtocolBinding{{
			Protocol: "mqtt", Role: "client",
			Config: map[string]string{"password": "mqtt-secret", "host": "broker"},
		}},
		Actor:          true,
		ModelProviders: []schema.ModelProvider{{Name: "p", BaseURL: "https://api.example.invalid/v1", Model: "m", APIKey: "key-secret"}},
	}
}

// secretProtocols marks the mqtt binding's password as a credential.
var secretProtocols = []schema.ProtocolType{{ID: "mqtt", Config: []schema.FieldSpec{{Key: "password", Secret: true}, {Key: "host"}}}}

// assertRedacted fails when msg's JSON carries a secret of secretNode, or
// lost one of its plain values.
func assertRedacted(t *testing.T, msg proto.Message) {
	t.Helper()
	data, err := protojson.Marshal(msg)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	text := string(data)
	for _, secret := range []string{"env-secret", "mqtt-secret", "key-secret"} {
		if strings.Contains(text, secret) {
			t.Errorf("response carries %q: %s", secret, text)
		}
	}
	for _, kept := range []string{schema.RedactedSecret, "alpine:3.20", "broker"} {
		if !strings.Contains(text, kept) {
			t.Errorf("response lacks %q: %s", kept, text)
		}
	}
}

// TestReadsRedactSecrets checks every read of authored nodes returns their
// secrets as the placeholder and their other values as they are.
func TestReadsRedactSecrets(t *testing.T) {
	ctx := context.Background()
	mgmt := &fakeManagement{
		topologyNodes: []schema.Node{secretNode()},
		nodeTypes:     []schema.NodeType{{ID: "box", Category: "custom", Node: secretNode()}},
		template:      &schema.Scenario{Name: "t", Nodes: []schema.Node{secretNode()}},
		protocolTypes: secretProtocols,
	}
	client := newMgmtClient(t, mgmt)
	tutorials := newTutorialClient(t, mgmt)

	topology, err := client.GetTopology(ctx, connect.NewRequest(&heraclesv1.GetTopologyRequest{ScenarioId: "demo"}))
	if err != nil {
		t.Fatalf("GetTopology: %v", err)
	}
	assertRedacted(t, topology.Msg)
	types, err := client.ListNodeTypes(ctx, connect.NewRequest(&heraclesv1.ListNodeTypesRequest{}))
	if err != nil {
		t.Fatalf("ListNodeTypes: %v", err)
	}
	assertRedacted(t, types.Msg)
	template, err := tutorials.GetTemplate(ctx, connect.NewRequest(&heraclesv1.GetTemplateRequest{TemplateId: "t"}))
	if err != nil {
		t.Fatalf("GetTemplate: %v", err)
	}
	assertRedacted(t, template.Msg)
}

// TestReadsFailClosedWithoutProtocolLibrary checks a read whose protocol
// credentials cannot be named fails Internal instead of answering
// unredacted.
func TestReadsFailClosedWithoutProtocolLibrary(t *testing.T) {
	ctx := context.Background()
	mgmt := &fakeManagement{
		topologyNodes:        []schema.Node{secretNode()},
		nodeTypes:            []schema.NodeType{{ID: "box", Node: secretNode()}},
		template:             &schema.Scenario{Name: "t", Nodes: []schema.Node{secretNode()}},
		listProtocolTypesErr: errors.New("protocols unreadable"),
	}
	client := newMgmtClient(t, mgmt)
	tutorials := newTutorialClient(t, mgmt)
	reads := map[string]error{}
	_, reads["GetTopology"] = client.GetTopology(ctx, connect.NewRequest(&heraclesv1.GetTopologyRequest{ScenarioId: "demo"}))
	_, reads["ListNodeTypes"] = client.ListNodeTypes(ctx, connect.NewRequest(&heraclesv1.ListNodeTypesRequest{}))
	_, reads["GetTemplate"] = tutorials.GetTemplate(ctx, connect.NewRequest(&heraclesv1.GetTemplateRequest{TemplateId: "t"}))
	for name, err := range reads {
		if connect.CodeOf(err) != connect.CodeInternal {
			t.Errorf("%s = %v, want Internal", name, err)
		}
	}
}
