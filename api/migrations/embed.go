// Package migrations embeds the SQL migrations so the server binary carries
// them. Files are named NNNN_name.up.sql; there are no down migrations.
package migrations

import "embed"

// FS holds every migration file.
//
//go:embed *.sql
var FS embed.FS
