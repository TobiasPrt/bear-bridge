// Package files holds the files of this repository that bear-bridge needs at
// run time.
package files

import "embed"

// AgentGuide is the template for the guide note.
//
//go:embed agent-guide.md
var AgentGuide string

// Deploy has the LaunchAgents.
//
//go:embed deploy/*.plist
var Deploy embed.FS
