//go:build e2e

package e2e

import (
	"bytes"
	"context"
	"testing"

	"connectrpc.com/connect"

	heraclesv1 "heracles/proto/gen/heracles/v1"
	"heracles/proto/gen/heracles/v1/heraclesv1connect"

	"heracles/e2e/harness"
)

// importTarget is a BeginUpload request for importing an archive as scenario id.
func importTarget(id string) *heraclesv1.BeginUploadRequest {
	return &heraclesv1.BeginUploadRequest{Target: &heraclesv1.BeginUploadRequest_ScenarioImport{
		ScenarioImport: &heraclesv1.ScenarioImportTarget{ScenarioId: id},
	}}
}

// vmImageTarget is a BeginUpload request for storing a disk image named name.
func vmImageTarget(name string) *heraclesv1.BeginUploadRequest {
	return &heraclesv1.BeginUploadRequest{Target: &heraclesv1.BeginUploadRequest_VmImage{
		VmImage: &heraclesv1.VMImageTarget{Name: name},
	}}
}

// upload sends payload through a whole upload session the way a client does:
// BeginUpload, one AppendUpload per chunk of the server-announced size, then
// CommitUpload. A failed append aborts the session before returning.
func upload(ctx context.Context, client heraclesv1connect.ManagementServiceClient, target *heraclesv1.BeginUploadRequest, payload []byte) error {
	begin, err := client.BeginUpload(ctx, connect.NewRequest(target))
	if err != nil {
		return err
	}
	id := begin.Msg.GetUploadId()
	size := int(begin.Msg.GetChunkBytes())
	for offset := 0; offset < len(payload); offset += size {
		end := min(offset+size, len(payload))
		if _, err := client.AppendUpload(ctx, connect.NewRequest(&heraclesv1.AppendUploadRequest{
			UploadId: id, Offset: int64(offset), Chunk: payload[offset:end],
		})); err != nil {
			_, _ = client.AbortUpload(ctx, connect.NewRequest(&heraclesv1.AbortUploadRequest{UploadId: id}))
			return err
		}
	}
	_, err = client.CommitUpload(ctx, connect.NewRequest(&heraclesv1.CommitUploadRequest{UploadId: id}))
	return err
}

// TestUploadSessionProtocol checks the session rules a client relies on
// against the real binary: a chunk at the wrong offset is refused with
// CodeFailedPrecondition without disturbing the session, a payload larger than
// one chunk lands whole, and an aborted session can no longer be committed.
func TestUploadSessionProtocol(t *testing.T) {
	srv := harness.Start(t)
	ctx := context.Background()
	const name = "e2e-session.img"

	begin, err := srv.Management.BeginUpload(ctx, connect.NewRequest(vmImageTarget(name)))
	if err != nil {
		t.Fatalf("BeginUpload: %v", err)
	}
	id := begin.Msg.GetUploadId()
	chunk := bytes.Repeat([]byte("a"), int(begin.Msg.GetChunkBytes()))
	appendAt := func(offset int64, data []byte) error {
		_, err := srv.Management.AppendUpload(ctx, connect.NewRequest(&heraclesv1.AppendUploadRequest{
			UploadId: id, Offset: offset, Chunk: data,
		}))
		return err
	}

	if err := appendAt(0, chunk); err != nil {
		t.Fatalf("AppendUpload (first chunk): %v", err)
	}
	if err := appendAt(0, chunk); connect.CodeOf(err) != connect.CodeFailedPrecondition {
		t.Fatalf("AppendUpload (stale offset) code = %v, want %v", connect.CodeOf(err), connect.CodeFailedPrecondition)
	}
	if err := appendAt(int64(len(chunk)), []byte("tail")); err != nil {
		t.Fatalf("AppendUpload (second chunk): %v", err)
	}
	if _, err := srv.Management.CommitUpload(ctx, connect.NewRequest(&heraclesv1.CommitUploadRequest{UploadId: id})); err != nil {
		t.Fatalf("CommitUpload: %v", err)
	}
	t.Cleanup(func() {
		_, _ = srv.Management.DeleteVMImage(context.Background(), connect.NewRequest(&heraclesv1.DeleteVMImageRequest{Name: name}))
	})
	list, err := srv.Management.ListVMImages(ctx, connect.NewRequest(&heraclesv1.ListVMImagesRequest{}))
	if err != nil {
		t.Fatalf("ListVMImages: %v", err)
	}
	want := int64(len(chunk) + len("tail"))
	var got int64 = -1
	for _, img := range list.Msg.GetImages() {
		if img.GetName() == name {
			got = img.GetSizeBytes()
		}
	}
	if got != want {
		t.Fatalf("stored image size = %d, want %d (the stale-offset chunk must not have been written)", got, want)
	}

	aborted, err := srv.Management.BeginUpload(ctx, connect.NewRequest(vmImageTarget("e2e-aborted.img")))
	if err != nil {
		t.Fatalf("BeginUpload (to abort): %v", err)
	}
	abortedID := aborted.Msg.GetUploadId()
	if _, err := srv.Management.AbortUpload(ctx, connect.NewRequest(&heraclesv1.AbortUploadRequest{UploadId: abortedID})); err != nil {
		t.Fatalf("AbortUpload: %v", err)
	}
	_, err = srv.Management.CommitUpload(ctx, connect.NewRequest(&heraclesv1.CommitUploadRequest{UploadId: abortedID}))
	if connect.CodeOf(err) != connect.CodeNotFound {
		t.Fatalf("CommitUpload (after abort) code = %v, want %v", connect.CodeOf(err), connect.CodeNotFound)
	}
}
