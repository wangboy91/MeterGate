// Package pointdesk bundles the local resources needed by the server.
package pointdesk

import "embed"

//go:embed db/schema.sql
var Schema string

//go:embed frontend/index.html frontend/src/*.css frontend/src/*.js docs/api.md docs/openapi.json
var Assets embed.FS
