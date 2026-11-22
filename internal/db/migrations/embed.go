package migrations

import "embed"

// FS embeds all ordered SQLite/SQLCipher schema migration files.
//
//go:embed *.sql
var FS embed.FS
