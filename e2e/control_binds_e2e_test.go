//go:build e2e

// This file covers what a node gets from outside its image: the scenario files
// and host folders of its binds, in each mode, and the OPC UA keys a deploy
// issues.
package e2e

import (
	"context"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/types/known/durationpb"

	heraclesv1 "heracles/proto/gen/heracles/v1"

	"heracles/e2e/harness"
)

// allowBinds lets the nodes of a server bind the host paths under dir.
func allowBinds(dir string) harness.Option {
	return harness.EditConfig(func(text string) string {
		return strings.Replace(text, "bind_mount_allowlist = []", "bind_mount_allowlist = ["+strconv.Quote(dir)+"]", 1)
	})
}

// putFile writes path of scenario id at its current revision.
func putFile(t *testing.T, srv *harness.Server, id, path, content string) {
	t.Helper()
	if _, err := srv.Management.PutScenarioFile(context.Background(), connect.NewRequest(&heraclesv1.PutScenarioFileRequest{
		ScenarioId: id, ExpectedRevision: currentRevision(t, srv, id), Path: path, Content: []byte(content),
	})); err != nil {
		t.Fatalf("PutScenarioFile(%s): %v", path, err)
	}
}

// bindsScript tries to write each file a node of TestNodeBindsInEachMode is given
// and logs what happened: try NAME PATH appends a line to PATH. The copy is then
// replaced by rename, as sed does, which a mounted file does not allow.
const bindsScript = `try() { if echo changed >> "$2"; then echo "$1 written"; else echo "$1 refused"; fi; }
try file /etc/app.conf
try hostro /ro/out.txt
try hostrw /rw/out.txt
try copy /etc/own.conf
sed -i s/authored/mine/ /etc/own.conf && echo "copy lines $(wc -l < /etc/own.conf)"
exec sleep 3600`

// TestNodeBindsInEachMode checks a scenario file and a host folder bound with no
// mode cannot be written, a ":rw" host folder is written in place and keeps the
// change after the scenario stops, and a ":copy" scenario file is the node's own:
// a restart keeps its changes, a new container and a new deploy start from the
// scenario's file, which never changes.
func TestNodeBindsInEachMode(t *testing.T) {
	shared := t.TempDir()
	for _, dir := range []string{"ro", "rw"} {
		if err := os.Mkdir(filepath.Join(shared, dir), 0o750); err != nil {
			t.Fatal(err)
		}
	}
	srv := harness.Start(t, allowBinds(shared))
	const id = "e2e-binds"
	createScenario(t, srv, id)
	putFile(t, srv, id, "files/app.conf", "authored\n")
	node := alpineNode(boxNode)
	node.Cmd = []string{"sh", "-c", bindsScript}
	node.Binds = []string{
		"files/app.conf:/etc/app.conf",
		"files/app.conf:/etc/own.conf:copy",
		filepath.Join(shared, "ro") + ":/ro",
		filepath.Join(shared, "rw") + ":/rw:rw",
	}
	putTopology(t, srv, id, &heraclesv1.Topology{Nodes: []*heraclesv1.Node{node}})
	waitLog := func(want string) {
		t.Helper()
		var log string
		if !waitFor(20*time.Second, 200*time.Millisecond, func() bool {
			log = nodeLog(t, srv, id, boxNode)
			return strings.Contains(log, want)
		}) {
			t.Fatalf("the node's log never held %q:\n%s", want, log)
		}
	}
	deploy(t, srv, id)
	for _, want := range []string{"file refused", "hostro refused", "hostrw written", "copy written", "copy lines 2"} {
		waitLog(want)
	}

	ctx := context.Background()
	if _, err := srv.Control.RestartNode(ctx, connect.NewRequest(&heraclesv1.RestartNodeRequest{ScenarioId: id, Node: boxNode})); err != nil {
		t.Fatalf("RestartNode: %v", err)
	}
	waitLog("copy lines 3")

	// A new container has a log of its own, with its first count
	if _, err := srv.Control.RemoveNode(ctx, connect.NewRequest(&heraclesv1.RemoveNodeRequest{ScenarioId: id, Node: boxNode})); err != nil {
		t.Fatalf("RemoveNode: %v", err)
	}
	waitLog("copy lines 2")
	destroy(t, srv, id)
	deploy(t, srv, id)
	waitLog("copy lines 2")
	destroy(t, srv, id)

	// Written at the deploy, the restart, the new container and the second deploy
	if got, err := os.ReadFile(filepath.Join(shared, "rw", "out.txt")); err != nil || strings.Count(string(got), "changed") != 4 {
		t.Errorf("the host's file after Stop = %q, %v; want the node's four lines", got, err)
	}
	file, err := srv.Management.GetScenarioFile(ctx, connect.NewRequest(&heraclesv1.GetScenarioFileRequest{ScenarioId: id, Path: "files/app.conf"}))
	if err != nil || file.Msg.GetContent() != "authored\n" {
		t.Errorf("the scenario's file = %q, %v; want it unchanged", file.Msg.GetContent(), err)
	}
}

// TestABindWithoutItsSourceFailsTheStart checks a host folder that is not there
// fails the restart of a running node, and then the deploy, with the node's name,
// and that nothing creates the folder.
func TestABindWithoutItsSourceFailsTheStart(t *testing.T) {
	shared := t.TempDir()
	folder := filepath.Join(shared, "data")
	if err := os.Mkdir(folder, 0o750); err != nil {
		t.Fatal(err)
	}
	srv := harness.Start(t, allowBinds(shared))
	const id = "e2e-bind-gone"
	node := alpineNode(boxNode)
	node.Binds = []string{folder + ":/data"}
	deployTopology(t, srv, id, &heraclesv1.Topology{Nodes: []*heraclesv1.Node{node}})
	if err := os.Remove(folder); err != nil {
		t.Fatal(err)
	}

	ctx := context.Background()
	requireNamed := func(what string, err error) {
		t.Helper()
		if err == nil || !strings.Contains(err.Error(), strconv.Quote(boxNode)) {
			t.Errorf("%s = %v, want an error naming node %q", what, err, boxNode)
		}
		if _, err := os.Stat(folder); !os.IsNotExist(err) {
			t.Fatalf("%s left something at the missing folder: %v", what, err)
		}
	}
	_, err := srv.Control.RestartNode(ctx, connect.NewRequest(&heraclesv1.RestartNodeRequest{ScenarioId: id, Node: boxNode}))
	requireNamed("RestartNode", err)
	destroy(t, srv, id)
	requireNamed("Deploy", streamErr(srv.Control.Deploy(ctx, connect.NewRequest(&heraclesv1.DeployRequest{
		ScenarioId: id, ExpectedRevision: currentRevision(t, srv, id),
	}))))
}

// opcuaWriter is a controller that keeps its output at 42; opcuaIdle one that does
// nothing.
const (
	opcuaWriter = "INPUTS = ()\nOUTPUTS = (\"wanted\",)\n\n\ndef scan(io, dt):\n    io.bus.write(\"wanted\", 42.0)\n"
	opcuaIdle   = "INPUTS = ()\nOUTPUTS = ()\n\n\ndef scan(io, dt):\n    pass\n"
)

// TestOpcuaKeysStayOutOfTheSources checks two nodes talk OPC UA over the secured
// channel with the keys the deploy issued, that these are in the scenario's
// .heracles/pki, the same after a second deploy, and that neither the revision nor
// an export knows of them.
func TestOpcuaKeysStayOutOfTheSources(t *testing.T) {
	srv := harness.Start(t)
	const id = "e2e-opcua-keys"
	createScenario(t, srv, id)
	putFile(t, srv, id, "files/hmi.py", opcuaWriter)
	putFile(t, srv, id, "files/plc.py", opcuaIdle)
	controller := func(name, address, role, signal string, config map[string]string) *heraclesv1.Node {
		return &heraclesv1.Node{
			Name: name, Runtime: "controller",
			Controller: &heraclesv1.Controller{Script: "files/" + name + ".py", Step: durationpb.New(100 * time.Millisecond)},
			Interfaces: []*heraclesv1.Interface{{Name: "eth1", Address: address}},
			Protocols: []*heraclesv1.ProtocolBinding{{
				Protocol: "opcua", Role: role, Config: config, Signals: map[string]string{signal: "ns=2;s=SP:float:output"},
			}},
		}
	}
	putTopology(t, srv, id, &heraclesv1.Topology{
		Signals: []*heraclesv1.Signal{{Id: "wanted"}, {Id: "setpoint"}},
		Nodes: []*heraclesv1.Node{
			controller("plc", "10.0.1.10/24", "server", "setpoint", map[string]string{"port": "4840"}),
			controller("hmi", "10.0.1.20/24", "client", "wanted", map[string]string{"host": "10.0.1.10", "port": "4840"}),
		},
		Links: []*heraclesv1.Link{{
			A: &heraclesv1.Endpoint{Node: "plc", Iface: "eth1"},
			B: &heraclesv1.Endpoint{Node: "hmi", Iface: "eth1"},
		}},
	})
	revision := currentRevision(t, srv, id)
	pki := filepath.Join(filepath.Dir(srv.ConfigPath()), "scenarios", id, ".heracles", "pki")

	var keys []string
	for range 2 {
		deploy(t, srv, id)
		// What a server receives stays in its node, which logs it
		if !waitFor(30*time.Second, 200*time.Millisecond, func() bool {
			return strings.Contains(nodeLog(t, srv, id, "plc"), "setpoint=42.0")
		}) {
			t.Fatalf("the server never received the client's value: %s", nodeLog(t, srv, id, "plc"))
		}
		key, err := os.ReadFile(filepath.Join(pki, "nodes", "plc.key.pem"))
		if err != nil {
			t.Fatalf("the server's key: %v", err)
		}
		keys = append(keys, string(key))
		destroy(t, srv, id)
	}
	if keys[0] != keys[1] {
		t.Error("the second deploy issued another key")
	}
	if got := currentRevision(t, srv, id); got != revision {
		t.Errorf("revision after the deploys = %s, want %s", got, revision)
	}
	if archiveHolds(t, export(t, srv, id, true), "PRIVATE KEY") {
		t.Error("the export holds a private key")
	}
}
