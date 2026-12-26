// Package buildinfo holds build-time metadata injected via -ldflags.
package buildinfo

var (
	// Version is the gateway version (overridden at build time).
	Version = "0.1.0"
	// Commit is the git revision (overridden at build time).
	Commit = "dev"
	// BuildTime is the build timestamp (overridden at build time).
	BuildTime = "unknown"
)
