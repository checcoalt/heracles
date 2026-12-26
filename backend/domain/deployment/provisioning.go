package deployment

import (
	"context"
	"errors"
	"fmt"
	"net"
	"strings"
	"time"

	"heracles/backend/schema"

	"golang.org/x/sync/errgroup"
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

// waitReady polls a vm node's readiness every interval until its guest is up
// or timeout expires.
func (m *Manager) waitReady(ctx context.Context, node string, timeout, interval time.Duration) error {
	err := poll(ctx, timeout, interval, func(ctx context.Context) (bool, error) { return m.checkReady(ctx, node) })
	switch {
	case errors.Is(err, errTimedOut):
		return fmt.Errorf("guest %q not ready within %s", node, timeout)
	case err != nil && ctx.Err() != nil:
		return fmt.Errorf("guest %q: %w", node, ctx.Err())
	}
	return err
}

// WaitVMsReady waits for the guests of every vm node, which boot side by side,
// reporting progress to report from several goroutines at once. A node whose
// container has exited is not waited for.
func (m *Manager) WaitVMsReady(ctx context.Context, nodes []schema.Node, timeout, interval time.Duration, report func(string)) error {
	g, waiting := errgroup.WithContext(ctx)
	for _, node := range nodes {
		if node.Runtime != schema.RuntimeVM {
			continue
		}
		report(fmt.Sprintf("waiting for guest %q", node.Name))
		g.Go(func() error {
			id, _ := m.ContainerID(node.Name)
			up, err := m.ifRunning(waiting, id, func() error { return m.waitReady(waiting, node.Name, timeout, interval) })
			if up && err == nil {
				report(fmt.Sprintf("guest %q ready", node.Name))
			}
			return err
		})
	}
	return g.Wait()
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
// together, then starts them all. A node whose container has exited is left out.
func (m *Manager) ProvisionOpenPLCNodes(ctx context.Context, nodes []schema.Node, srcDir string, timeout, interval time.Duration, report func(string)) error {
	type loadedNode struct {
		name, id string
		loaded   uploadedOpenPLC
	}
	var ready []loadedNode
	for _, node := range nodes {
		if node.Runtime != schema.RuntimeOpenPLC || node.OpenPLC == nil || node.OpenPLC.Program == "" {
			continue
		}
		report(fmt.Sprintf("provisioning openplc node %q", node.Name))
		programZip, err := m.openPLCProgram(ctx, node, srcDir)
		if err != nil {
			return err
		}
		n := loadedNode{name: node.Name}
		n.id, _ = m.ContainerID(node.Name)
		up, err := m.ifRunning(ctx, n.id, func() (err error) {
			n.loaded, err = m.uploadOpenPLC(ctx, node, programZip, timeout, interval)
			return err
		})
		if err != nil {
			return err
		}
		if up {
			ready = append(ready, n)
		}
	}
	for _, n := range ready {
		if _, err := m.ifRunning(ctx, n.id, func() error { return n.loaded.wait(ctx, timeout, interval) }); err != nil {
			return fmt.Errorf("provision openplc node %q: %w", n.name, err)
		}
	}
	for _, n := range ready {
		up, err := m.ifRunning(ctx, n.id, func() error { return n.loaded.start(ctx) })
		if err != nil {
			return fmt.Errorf("provision openplc node %q: %w", n.name, err)
		}
		if up {
			report(fmt.Sprintf("openplc node %q running", n.name))
		}
	}
	return nil
}

// openPLCProgram returns the program node's runtime runs, compiled from its
// archive when that is an Editor project.
func (m *Manager) openPLCProgram(ctx context.Context, node schema.Node, srcDir string) ([]byte, error) {
	archive, err := readOpenPLCProgram(srcDir, node.OpenPLC.Program)
	if err != nil {
		return nil, err
	}
	program, err := m.cfg.OpenPLCCompiler.Program(ctx, archive)
	if err != nil {
		return nil, fmt.Errorf("openplc node %q: %s: %w", node.Name, node.OpenPLC.Program, err)
	}
	return program, nil
}
