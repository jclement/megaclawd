// Package taglines provides fun one-liners for megaclawd CLI output.
package taglines

import (
	"math/rand"
)

// All contains every tagline.
var All = []string{
	"Sandboxed Claude Code environments for the bold",
	"Break things fearlessly — it's just a container",
	"Docker-powered AI development on steroids",
	"Where Claude Code meets unlimited freedom",
	"Your code, Claude's brain, Docker's isolation",
	"Greenfield projects at the speed of thought",
	"Because --dangerously-skip-permissions deserves a sandbox",
	"Containers: the safety net for autonomous AI",
	"From zero to shipped in one tmux session",
	"The missing link between Claude and production",
	"mise + Claude = unstoppable",
	"Giving Claude Code root so you don't have to worry",
	"AI pair programming without the guardrails (in a good way)",
	"Spawning Claude workers like it's nothing",
	"ctrl+B c — your new favorite shortcut",
	"Sandboxed chaos, beautiful results",
	"Where every project gets its own universe",
	"Docker volumes: because Claude's tools should persist",
	"One command to rule them all",
	"The bold way to build software with AI",
	"Turning missions into code since 2026",
	"Your personal AI development swarm",
	"tmux + Claude = parallel universe of productivity",
	"Because real developers let Claude install things",
	"Container-native AI development",
	"The tool your greenfield projects deserve",
	"Making autonomous Claude Code safe and easy",
	"Bootstrap, build, ship — all from a container",
	"Where mise manages tools and Claude manages everything else",
	"Persisted home volumes — authenticate once, code forever",
	"The nuclear option for AI-assisted development",
	"Full send, full sandbox, full productivity",
	"Claude Code unleashed (safely)",
}

// Random returns a random tagline.
func Random() string {
	return All[rand.Intn(len(All))]
}
