package docker

import (
	"strings"
	"testing"
)

const testContainerID = "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"

// TestContainerIDFromMountinfo covers a Docker container table (the ID is taken
// from the /etc/hostname bind source), a host table, a host table holding
// another container's shm mount, and an empty table.
func TestContainerIDFromMountinfo(t *testing.T) {
	inContainer := "36 35 8:1 / / rw - overlay overlay rw\n" +
		"40 36 8:1 /var/lib/docker/containers/" + testContainerID + "/hostname /etc/hostname rw - ext4 /dev/sda1 rw\n"
	host := "25 1 8:1 / / rw - ext4 /dev/sda1 rw\n26 25 0:5 / /proc rw - proc proc rw\n"
	hostWithShm := host + "50 25 0:60 / /var/lib/docker/containers/" + testContainerID + "/mounts/shm rw - tmpfs shm rw\n"
	tests := []struct {
		name   string
		table  string
		wantID string
		wantOK bool
	}{
		{"docker container", inContainer, testContainerID, true},
		{"host", host, "", false},
		{"host with another container's shm", hostWithShm, "", false},
		{"empty", "", "", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			id, ok := containerIDFromMountinfo(strings.NewReader(tt.table))
			if id != tt.wantID || ok != tt.wantOK {
				t.Fatalf("containerIDFromMountinfo() = (%q, %v), want (%q, %v)", id, ok, tt.wantID, tt.wantOK)
			}
		})
	}
}
