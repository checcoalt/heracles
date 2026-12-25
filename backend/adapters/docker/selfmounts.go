package docker

import (
	"bufio"
	"io"
	"regexp"
	"strings"
)

// mountinfoPath is read to find this process's own container ID; it works
// under network_mode: host, where the hostname is the host's.
const mountinfoPath = "/proc/self/mountinfo"

// containerIDPattern captures the 64-hex container ID in a Docker
// containers/<id>/ path.
var containerIDPattern = regexp.MustCompile(`/containers/([0-9a-f]{64})/`)

// ownMountPoints are the files Docker bind-mounts into a container from its
// own containers/<id>/ directory.
var ownMountPoints = map[string]bool{"/etc/hostname": true, "/etc/hosts": true, "/etc/resolv.conf": true}

// containerIDFromMountinfo returns the ID of the container owning the mount
// table in r, read from its /etc/hostname, /etc/hosts or /etc/resolv.conf
// mount; empty means the process does not run in a Docker container.
func containerIDFromMountinfo(r io.Reader) (string, error) {
	scanner := bufio.NewScanner(r)
	for scanner.Scan() {
		// Fields: id parent major:minor root mountpoint ...
		fields := strings.Fields(scanner.Text())
		if len(fields) < 5 || !ownMountPoints[fields[4]] {
			continue
		}
		if m := containerIDPattern.FindStringSubmatch(fields[3]); m != nil {
			return m[1], nil
		}
	}
	return "", scanner.Err()
}
