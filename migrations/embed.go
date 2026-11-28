// Package migrations holds the goose SQL migrations, embedded so the API can
// apply them at startup without shipping the files alongside the binary.
package migrations

import "embed"

//go:embed *.sql
var FS embed.FS
