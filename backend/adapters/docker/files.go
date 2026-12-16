package docker

import (
	"archive/tar"
	"bytes"
	"fmt"
	"os"
	"strings"
)

// ContainerFile is one file seeded into a container before it starts.
type ContainerFile struct {
	// Path is the file's absolute, clean path inside the container.
	Path string
	// Content is the file's bytes.
	Content []byte
	// Mode is the file's permission bits.
	Mode os.FileMode
}

// filesArchive packs files into the tar stream CopyToContainer extracts at
// the container's root. Only file entries are written, so an existing parent
// directory keeps its owner and mode.
func filesArchive(files []ContainerFile) (*bytes.Buffer, error) {
	var buf bytes.Buffer
	tw := tar.NewWriter(&buf)
	for _, f := range files {
		// Paths are relative to the extraction root "/"
		hdr := &tar.Header{
			Typeflag: tar.TypeReg,
			Name:     strings.TrimPrefix(f.Path, "/"),
			Mode:     int64(f.Mode.Perm()),
			Size:     int64(len(f.Content)),
		}
		if err := tw.WriteHeader(hdr); err != nil {
			return nil, fmt.Errorf("archive file %q: %w", f.Path, err)
		}
		if _, err := tw.Write(f.Content); err != nil {
			return nil, fmt.Errorf("archive file %q: %w", f.Path, err)
		}
	}
	if err := tw.Close(); err != nil {
		return nil, fmt.Errorf("close files archive: %w", err)
	}
	return &buf, nil
}
