package docker

import (
	cerrdefs "github.com/containerd/errdefs"
	"github.com/moby/moby/client"
)

// DaemonUnreachable reports whether err, returned by any Client method,
// means the daemon could not be reached at all, as opposed to a request it
// answered with an error: its socket is missing or refuses the connection,
// the socket's permissions keep this process out, its host does not resolve
// or does not answer the connection in time, or its TLS setup rejects the
// client. A request the daemon accepted and never answered ends with the
// caller's context error instead, and is not one of these.
func DaemonUnreachable(err error) bool {
	return client.IsErrConnectionFailed(err)
}

// NotFound reports whether err, returned by any Client method, means the
// daemon knows no such container, image or network.
func NotFound(err error) bool {
	return cerrdefs.IsNotFound(err)
}

// Refused reports whether err, returned by any Client method, means the
// daemon answered that it will not do what was asked in the resource's present
// state: an image, volume or network in use, one of its own networks, or a
// prune while another one runs.
func Refused(err error) bool {
	return cerrdefs.IsConflict(err) || cerrdefs.IsPermissionDenied(err)
}
