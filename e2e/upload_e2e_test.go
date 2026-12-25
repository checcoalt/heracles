//go:build e2e

package e2e

import (
	"bytes"
	"context"
	"slices"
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
// CommitUpload.
func upload(ctx context.Context, client heraclesv1connect.ManagementServiceClient, target *heraclesv1.BeginUploadRequest, payload []byte) error {
	target.SizeBytes = int64(len(payload))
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
			return err
		}
	}
	_, err = client.CommitUpload(ctx, connect.NewRequest(&heraclesv1.CommitUploadRequest{UploadId: id}))
	return err
}

// TestUploadSessionProtocol checks the session rules a client relies on
// against the real binary: an image larger than one chunk lands whole, an upload
// over the limit is refused before any byte, and a session ends with a chunk at
// the wrong offset or an abort.
func TestUploadSessionProtocol(t *testing.T) {
	srv := harness.Start(t)
	ctx := context.Background()
	const name = "e2e-session.img"
	stored := func() []*heraclesv1.VMImage {
		list, err := srv.Management.ListVMImages(ctx, connect.NewRequest(&heraclesv1.ListVMImagesRequest{}))
		if err != nil {
			t.Fatalf("ListVMImages: %v", err)
		}
		return slices.DeleteFunc(list.Msg.GetImages(), func(i *heraclesv1.VMImage) bool { return i.GetName() != name })
	}
	begin := func(size int64) (*heraclesv1.BeginUploadResponse, error) {
		target := vmImageTarget(name)
		target.SizeBytes = size
		begun, err := srv.Management.BeginUpload(ctx, connect.NewRequest(target))
		if err != nil {
			return nil, err
		}
		return begun.Msg, nil
	}
	commit := func(id string) error {
		_, err := srv.Management.CommitUpload(ctx, connect.NewRequest(&heraclesv1.CommitUploadRequest{UploadId: id}))
		return err
	}

	if _, err := begin(1 << 50); connect.CodeOf(err) != connect.CodeInvalidArgument {
		t.Fatalf("BeginUpload of a petabyte = %v, want INVALID_ARGUMENT", err)
	}
	const size = 8
	misplaced, err := begin(size)
	if err != nil {
		t.Fatalf("BeginUpload: %v", err)
	}
	_, err = srv.Management.AppendUpload(ctx, connect.NewRequest(&heraclesv1.AppendUploadRequest{UploadId: misplaced.GetUploadId(), Offset: 1, Chunk: []byte("a")}))
	if connect.CodeOf(err) != connect.CodeFailedPrecondition {
		t.Fatalf("AppendUpload at the wrong offset = %v, want FAILED_PRECONDITION", err)
	}
	if err := commit(misplaced.GetUploadId()); connect.CodeOf(err) != connect.CodeNotFound {
		t.Fatalf("CommitUpload after a refused chunk = %v, want NOT_FOUND", err)
	}
	aborted, err := begin(size)
	if err != nil {
		t.Fatalf("BeginUpload (to abort): %v", err)
	}
	if _, err := srv.Management.AbortUpload(ctx, connect.NewRequest(&heraclesv1.AbortUploadRequest{UploadId: aborted.GetUploadId()})); err != nil {
		t.Fatalf("AbortUpload: %v", err)
	}
	if err := commit(aborted.GetUploadId()); connect.CodeOf(err) != connect.CodeNotFound {
		t.Fatalf("CommitUpload after an abort = %v, want NOT_FOUND", err)
	}
	if got := stored(); len(got) != 0 {
		t.Fatalf("images after the failed uploads = %v, want none", got)
	}

	payload := bytes.Repeat([]byte("a"), int(aborted.GetChunkBytes())+4)
	if err := upload(ctx, srv.Management, vmImageTarget(name), payload); err != nil {
		t.Fatalf("upload: %v", err)
	}
	t.Cleanup(func() {
		_, _ = srv.Management.DeleteVMImage(context.Background(), connect.NewRequest(&heraclesv1.DeleteVMImageRequest{Name: name}))
	})
	if got := stored(); len(got) != 1 || got[0].GetSizeBytes() != int64(len(payload)) {
		t.Fatalf("images = %v, want %s whole", got, name)
	}
}
