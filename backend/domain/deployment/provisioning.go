package deployment

import (
	"context"
	"fmt"
	"net"
	"strings"
	"time"

	"heracles/backend/domain/openplc"
	"heracles/backend/schema"
)

// checkReady runs the readiness probe in a vm node's container.
func (m *Manager) checkReady(ctx context.Context, node string) (bool, error) {
	id, ok := m.ContainerID(node)
	if !ok {
		return false, fmt.Errorf("readiness for unknown node %q", node)
	}
	code, out, err := m.dep.Exec(ctx, id, vmReadyArgv)
	if err != nil {
		return false, fmt.Errorf("probe node %q: %w", node, err)
	}
	switch code {
	case readyExit:
		return true, nil
	case notReadyExit:
		return false, nil
	default:
		return false, fmt.Errorf("node %q readiness probe failed (exit %d): %s", node, code, strings.TrimSpace(out))
	}
}

// WaitReady polls a vm node's readiness every interval until its guest is up
// or timeout expires.
func (m *Manager) WaitReady(ctx context.Context, node string, timeout, interval time.Duration) error {
	deadline, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		ready, err := m.checkReady(deadline, node)
		if err != nil {
			if deadline.Err() != nil {
				return notReadyError(ctx, node, timeout)
			}
			return err
		}
		if ready {
			return nil
		}
		select {
		case <-deadline.Done():
			return notReadyError(ctx, node, timeout)
		case <-ticker.C:
		}
	}
}

// notReadyError reports why the wait for node's guest ended: the caller's
// cancellation of ctx, or the timeout.
func notReadyError(ctx context.Context, node string, timeout time.Duration) error {
	if ctx.Err() != nil {
		return fmt.Errorf("guest %q: %w", node, ctx.Err())
	}
	return fmt.Errorf("guest %q not ready within %s", node, timeout)
}

// WaitVMsReady waits for every vm node's guest in turn, reporting progress
// to report.
func (m *Manager) WaitVMsReady(ctx context.Context, nodes []schema.Node, timeout, interval time.Duration, report func(string)) error {
	if report == nil {
		report = func(string) {}
	}
	for _, node := range nodes {
		if node.Runtime != schema.RuntimeVM {
			continue
		}
		report(fmt.Sprintf("waiting for guest %q", node.Name))
		if err := m.WaitReady(ctx, node.Name, timeout, interval); err != nil {
			return err
		}
		report(fmt.Sprintf("guest %q ready", node.Name))
	}
	return nil
}

// uploadOpenPLC hands node's program to its runtime, which starts building it,
// through its REST API at the container's address.
func (m *Manager) uploadOpenPLC(ctx context.Context, node schema.Node, programZip []byte, waitTimeout, pollInterval time.Duration) (uploadedOpenPLC, error) {
	id, ok := m.ContainerID(node.Name)
	if !ok {
		return uploadedOpenPLC{}, fmt.Errorf("provision openplc node %q: container id not found", node.Name)
	}
	st, err := m.dep.Inspect(ctx, id)
	if err != nil {
		return uploadedOpenPLC{}, fmt.Errorf("provision openplc node %q: %w", node.Name, err)
	}
	if st.IP == "" {
		return uploadedOpenPLC{}, fmt.Errorf("provision openplc node %q: container has no IP address", node.Name)
	}
	baseURL := "https://" + net.JoinHostPort(st.IP, openplcAPIPort)
	loaded, err := uploadOpenPLCAt(ctx, baseURL, programZip, waitTimeout, pollInterval)
	if err != nil {
		return uploadedOpenPLC{}, fmt.Errorf("provision openplc node %q: %w", node.Name, err)
	}
	return loaded, nil
}

// ProvisionOpenPLCNodes hands every openplc node its program, compiling an
// Editor project first, waits for the runtimes to build them, which they do
// together, then starts them all.
func (m *Manager) ProvisionOpenPLCNodes(ctx context.Context, nodes []schema.Node, srcDir string, timeout, interval time.Duration, report func(string)) error {
	if report == nil {
		report = func(string) {}
	}
	type loadedNode struct {
		name   string
		loaded uploadedOpenPLC
	}
	var ready []loadedNode
	for _, node := range nodes {
		if node.Runtime != schema.RuntimeOpenPLC || node.OpenPLC == nil || node.OpenPLC.Program == "" {
			continue
		}
		report(fmt.Sprintf("provisioning openplc node %q", node.Name))
		programZip, err := m.openPLCProgram(ctx, node, srcDir, report)
		if err != nil {
			return err
		}
		loaded, err := m.uploadOpenPLC(ctx, node, programZip, timeout, interval)
		if err != nil {
			return err
		}
		ready = append(ready, loadedNode{name: node.Name, loaded: loaded})
	}
	for _, n := range ready {
		if err := n.loaded.wait(ctx, timeout, interval); err != nil {
			return fmt.Errorf("provision openplc node %q: %w", n.name, err)
		}
	}
	for _, n := range ready {
		if err := n.loaded.start(ctx); err != nil {
			return fmt.Errorf("provision openplc node %q: %w", n.name, err)
		}
		report(fmt.Sprintf("openplc node %q running", n.name))
	}
	return nil
}

// openPLCProgram reads node's program archive and returns the program the
// runtime runs: compiled from it when it is an Editor project.
func (m *Manager) openPLCProgram(ctx context.Context, node schema.Node, srcDir string, report func(string)) ([]byte, error) {
	archive, err := readOpenPLCProgram(srcDir, node.OpenPLC.Program)
	if err != nil {
		return nil, err
	}
	kind, err := openplc.ClassifyArchive(archive)
	if err != nil {
		return nil, fmt.Errorf("openplc node %q: %s: %w", node.Name, node.OpenPLC.Program, err)
	}
	if kind == openplc.Compiled {
		return archive, nil
	}
	report(fmt.Sprintf("compiling the openplc project of node %q", node.Name))
	program, err := m.cfg.OpenPLCCompiler.Compile(ctx, archive)
	if err != nil {
		return nil, fmt.Errorf("openplc node %q: %w", node.Name, err)
	}
	return program, nil
}
