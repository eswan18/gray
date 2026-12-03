package migrate

import (
	"context"
	"io/fs"
)

// UpFrom is Up with the migrations in fsys rather than the embedded ones.
func UpFrom(ctx context.Context, databaseURL string, fsys fs.FS) error {
	return up(ctx, databaseURL, fsys, nil)
}
