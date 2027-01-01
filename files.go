// Package files holds the files of this repository that bear-bridge needs at
// run time.
package files

import "embed"

// AgentGuide is the template for the guide note.
//
//go:embed agent-guide.md
var AgentGuide string

// Worker is the front door: the small program that setup puts at Cloudflare.
//
//go:embed worker/worker.js
var Worker string

// Deploy has the LaunchAgents.
//
//go:embed deploy/*.plist
var Deploy embed.FS
