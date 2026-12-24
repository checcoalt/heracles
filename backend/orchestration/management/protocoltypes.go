package management

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"slices"
	"strings"

	"heracles/backend/domain/scenario"
	"heracles/backend/logging"
	"heracles/backend/schema"
)

// protocolTypeExt is the extension of a protocol descriptor file, whose name
// without it is the protocol's id.
const protocolTypeExt = ".yaml"

// ListProtocolTypes returns every protocol descriptor in the shared library
// (paths.protocol_types_dir), sorted by id.
func (o *Library) ListProtocolTypes(ctx context.Context) ([]schema.ProtocolType, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return listProtocolTypes(ctx, o.cfg.Paths.ProtocolTypesDir)
}

// ProtocolTypesIn returns a reader of the protocol library under dir, for
// storage.WithProtocols.
func ProtocolTypesIn(dir string) func(context.Context) ([]schema.ProtocolType, error) {
	return func(ctx context.Context) ([]schema.ProtocolType, error) { return listProtocolTypes(ctx, dir) }
}

// listProtocolTypes decodes every descriptor file directly under dir, sorted
// by id; a missing directory is an empty library. Any unreadable or invalid
// descriptor fails the whole listing.
func listProtocolTypes(ctx context.Context, dir string) ([]schema.ProtocolType, error) {
	logging.Trace(ctx, nil, "list protocol types", "dir", dir)
	root, err := os.OpenRoot(dir)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("open protocol types dir %q: %w", dir, err)
	}
	defer func() { _ = root.Close() }()
	entries, err := fs.ReadDir(root.FS(), ".")
	if err != nil {
		return nil, fmt.Errorf("read protocol types dir %q: %w", dir, err)
	}
	var types []schema.ProtocolType
	for _, e := range entries {
		id, ok := strings.CutSuffix(e.Name(), protocolTypeExt)
		if e.IsDir() || !ok {
			continue
		}
		data, err := root.ReadFile(e.Name())
		if err != nil {
			return nil, fmt.Errorf("read protocol type %q: %w", id, err)
		}
		pt, err := scenario.DecodeProtocolType(data, id)
		if err != nil {
			return nil, err
		}
		types = append(types, pt)
	}
	slices.SortFunc(types, func(a, b schema.ProtocolType) int { return cmp.Compare(a.ID, b.ID) })
	return types, nil
}
