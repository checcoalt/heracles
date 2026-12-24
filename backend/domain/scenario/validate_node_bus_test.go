package scenario

import (
	"strings"
	"testing"

	"heracles/backend/schema"
)

// TestBusRuntimeRejectedAsNodeSaysWhereToDeclareIt checks that a scenario node
// with runtime bus is rejected with a message pointing at the buses: section.
func TestBusRuntimeRejectedAsNodeSaysWhereToDeclareIt(t *testing.T) {
	_, err := rawScenario{ID: "s", Nodes: []placedNode{{rawNode: rawNode{Name: "canbus", Runtime: string(schema.RuntimeBus)}, configured: []string{"runtime"}}}}.validate(nil)
	if err == nil {
		t.Fatal("a node with runtime bus was accepted; it deploys nothing and would carry no frames")
	}
	for _, want := range []string{"canbus", "shared medium", "buses:"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error %q does not mention %q", err, want)
		}
	}
}

// TestBusStaysAValidNodeTypeRuntime checks a node type may carry runtime bus
// (the CAN bus catalog entry): only a scenario node is refused it.
func TestBusStaysAValidNodeTypeRuntime(t *testing.T) {
	if _, err := (rawNode{Name: "can-bus", Runtime: string(schema.RuntimeBus)}).validate(); err != nil {
		t.Fatalf("a node type carrying runtime bus was rejected: %v", err)
	}
}
