// Module heracles/proto holds the Go code generated from the Heracles
// contract, shared by the backend (which serves it) and the Go clients (the
// e2e suite). It depends only on the protobuf runtime and Connect, never on
// the backend.
module heracles/proto

go 1.26.0

require (
	connectrpc.com/connect v1.21.1
	google.golang.org/protobuf v1.36.11
)
