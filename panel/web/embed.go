package web

import "embed"

// Dist contains the built Vue3 PWA assets.
//
//go:embed all:dist
var Dist embed.FS
