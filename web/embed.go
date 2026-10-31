package web

import "embed"

// Files is the production web UI. FLOWPAN_WEB_DIR enables an explicit disk
// override for local development.
//
//go:embed index.html logs.html manifest.webmanifest service-worker.js assets
var Files embed.FS
