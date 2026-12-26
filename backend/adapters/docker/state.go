package docker

import (
	"fmt"
	"time"

	"github.com/moby/moby/api/types/container"
)

// ContainerStatus is the lifecycle word the daemon reports for a container.
type ContainerStatus string

const (
	// StatusRunning is the status of a container whose process is running.
	StatusRunning ContainerStatus = "running"
	// StatusPaused is the status of a container frozen by Pause.
	StatusPaused ContainerStatus = "paused"
	// StatusExited is the status of a container whose process has ended.
	StatusExited ContainerStatus = "exited"
	// StatusDead is the status of a container the daemon failed to remove
	// or stop cleanly; its process is gone as well.
	StatusDead ContainerStatus = "dead"
)

// ContainerState is an observed snapshot of one container.
type ContainerState struct {
	// State is the daemon's lifecycle status.
	State ContainerStatus
	// Uptime is how long the container has been running, zero in any other state.
	Uptime time.Duration
	// Health is the daemon's application healthcheck result, empty if absent.
	Health string
	// ExitCode is the process's last exit status, as the daemon reports it.
	ExitCode int
	// IP is the container's address on its first network, or "" when it has none.
	IP string
	// Image is the reference the container was created from.
	Image string
	// Netns is the host path of the container's network namespace
	// (/proc/<pid>/ns/net), or "" when it has no running process, frozen or not.
	Netns string
}

// uptime is how long a container in state st has been running at now: zero when it
// does not run, though the daemon keeps its start time, and for a start time
// that is not a past instant.
func uptime(st *container.State, now time.Time) time.Duration {
	started, err := time.Parse(time.RFC3339Nano, st.StartedAt)
	if err != nil || ContainerStatus(st.Status) != StatusRunning {
		return 0
	}
	return max(0, now.Sub(started))
}

// stopSeconds converts a stop grace period into the daemon's whole-second
// unit, rounding up so a sub-second setting still leaves the signal a moment.
func stopSeconds(d time.Duration) int {
	return int((d + time.Second - 1) / time.Second)
}

// netnsPath is the host path to a process's network namespace.
func netnsPath(pid int) string {
	return fmt.Sprintf("/proc/%d/ns/net", pid)
}

// firstIP returns the address of a container's first network endpoint that
// has a valid IP, or "" when it has none.
func firstIP(ns *container.NetworkSettings) string {
	if ns == nil {
		return ""
	}
	for _, ep := range ns.Networks {
		if ep != nil && ep.IPAddress.IsValid() {
			return ep.IPAddress.String()
		}
	}
	return ""
}
