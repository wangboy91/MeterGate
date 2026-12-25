//go:build console

// Package metergate bundles the Vue build for the console-enabled server.
package metergate

import "embed"

//go:embed frontend/dist
var Console embed.FS
