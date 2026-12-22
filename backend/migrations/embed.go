package migrations

import "embed"

// FS embeds all SQL migration files into the binary for deterministic startup and testing.
//
//go:embed *.sql
var FS embed.FS
