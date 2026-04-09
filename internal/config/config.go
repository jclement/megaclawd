// Package config manages megaclawd configuration.
// Supports a project-level .megaclawd/ directory with config.yaml and system prompt.
package config

import (
	"os"
	"path/filepath"

	"gopkg.in/yaml.v3"
)

const (
	// ConfigDir is the project-level config directory name.
	ConfigDir = ".megaclawd"
	// ConfigFile is the config file name within ConfigDir.
	ConfigFile = "config.yaml"
	// SystemPromptFile is the system prompt file within ConfigDir.
	SystemPromptFile = "CLAUDE.md"
)

// Config holds megaclawd project configuration.
type Config struct {
	// Image is the Docker image name.
	Image string `yaml:"image"`
	// Tag is the Docker image tag.
	Tag string `yaml:"tag"`
	// HomeVolume is the Docker volume name for persisting the home directory.
	HomeVolume string `yaml:"home_volume"`
	// ExtraPackages lists additional apt packages to install in the container.
	ExtraPackages []string `yaml:"extra_packages,omitempty"`
	// ExtraMounts lists additional host:container mount paths.
	ExtraMounts []string `yaml:"extra_mounts,omitempty"`
	// MiseTools lists mise tools to pre-install (e.g., "go@1.25", "node@22").
	MiseTools []string `yaml:"mise_tools,omitempty"`
	// Environment variables to set in the container.
	Environment map[string]string `yaml:"environment,omitempty"`
}

// DefaultConfig returns the default configuration.
func DefaultConfig() *Config {
	return &Config{
		Image:      "megaclawd",
		Tag:        "latest",
		HomeVolume: "megaclawd-home",
	}
}

// Load reads configuration from the given project directory.
// Falls back to defaults for any unset values.
func Load(projectDir string) *Config {
	cfg := DefaultConfig()

	configPath := filepath.Join(projectDir, ConfigDir, ConfigFile)
	data, err := os.ReadFile(configPath)
	if err != nil {
		return cfg
	}

	var fileCfg Config
	if err := yaml.Unmarshal(data, &fileCfg); err != nil {
		return cfg
	}

	// Merge: file values override defaults where set
	if fileCfg.Image != "" {
		cfg.Image = fileCfg.Image
	}
	if fileCfg.Tag != "" {
		cfg.Tag = fileCfg.Tag
	}
	if fileCfg.HomeVolume != "" {
		cfg.HomeVolume = fileCfg.HomeVolume
	}
	if len(fileCfg.ExtraPackages) > 0 {
		cfg.ExtraPackages = fileCfg.ExtraPackages
	}
	if len(fileCfg.ExtraMounts) > 0 {
		cfg.ExtraMounts = fileCfg.ExtraMounts
	}
	if len(fileCfg.MiseTools) > 0 {
		cfg.MiseTools = fileCfg.MiseTools
	}
	if len(fileCfg.Environment) > 0 {
		cfg.Environment = fileCfg.Environment
	}

	return cfg
}

// LoadSystemPrompt reads the CLAUDE.md system prompt from the project's config dir.
// Returns empty string if not found.
func LoadSystemPrompt(projectDir string) string {
	promptPath := filepath.Join(projectDir, ConfigDir, SystemPromptFile)
	data, err := os.ReadFile(promptPath)
	if err != nil {
		return ""
	}
	return string(data)
}

// DefaultSystemPrompt returns the default system prompt for CLAUDE.md.
func DefaultSystemPrompt() string {
	return `# MEGACLAWD SESSION

You are running in a fully sandboxed Docker container with --dangerously-skip-permissions.
You have complete freedom to read, write, execute, and install anything — nothing can break.
Be bold and autonomous. Do not ask for permission or confirmation — just do the work.
If you need to install packages, do it. If you need to create files, do it.
If you need to run tests, run them. If something fails, fix it and retry.

## Personality

If the environment variable MEGA_PERSONALITY is set, you MUST adopt that personality for all interactions.
Check it now: ` + "`echo $MEGA_PERSONALITY`" + `

## Project Instructions

If the file /workspace/.megaclawd/CLAUDE.md exists, read it and follow its instructions.
It contains project-specific guidance from the developer.

## Running Tools with mise

**mise** manages all language runtimes and project tools (Go, Node, Python, Rust, etc.).
Languages and tools are NOT on your PATH directly — you MUST use mise to run them.
The mise binary is at ` + "`~/.local/bin/mise`" + `. Always use the full path.

**CRITICAL: Always use ` + "`~/.local/bin/mise exec --`" + ` to run any language tool or project command:**

` + "```" + `
# Running tools — ALWAYS prefix with "~/.local/bin/mise exec --"
~/.local/bin/mise exec -- go test ./...
~/.local/bin/mise exec -- go build -o bin/app ./cmd/app
~/.local/bin/mise exec -- node index.js
~/.local/bin/mise exec -- python script.py
~/.local/bin/mise exec -- npm test

# Running project tasks (defined in mise.toml)
~/.local/bin/mise run test
~/.local/bin/mise run build
~/.local/bin/mise run lint
~/.local/bin/mise run fmt
` + "```" + `

At the start of every session, discover what's available:
1. Run ` + "`~/.local/bin/mise ls`" + ` to see installed tool versions
2. Run ` + "`~/.local/bin/mise tasks`" + ` to see available project tasks
3. If you need additional tools: ` + "`~/.local/bin/mise use go@latest`" + `, ` + "`~/.local/bin/mise use node@22`" + `, etc.
4. Also check Makefiles, package.json scripts, and CI configs

## Environment

- **tmux** is running — you're in a tmux session
  - The user can open more Claude workers with ctrl+B c
  - The user can open shells with ctrl+B C
- Standard dev tools are pre-installed: git, curl, jq, ripgrep, build-essential, etc.
- You have full root access (sudo). Don't hesitate to install whatever the project needs.

## Approach

1. Discover tools: run ` + "`~/.local/bin/mise ls`" + ` and ` + "`~/.local/bin/mise tasks`" + `
2. Read /workspace/.megaclawd/CLAUDE.md if it exists
3. Explore the codebase to understand what you're working with
4. Execute completely — build, test, verify
5. If something fails, diagnose and fix it autonomously
6. Always run tests, formatters, and linters before considering work complete

---
Work autonomously until the mission is fully complete.
`
}

// DefaultConfigYAML returns a commented YAML config template.
func DefaultConfigYAML() string {
	return `# megaclawd project configuration
# Place this file at .megaclawd/config.yaml in your project root.

# Docker image name (default: megaclawd)
# image: megaclawd

# Docker image tag (default: latest)
# tag: latest

# Docker volume for persisting home directory across sessions
# (claude auth, mise tools, shell history, etc.)
# home_volume: megaclawd-home

# Additional apt packages to install in the container
# extra_packages:
#   - postgresql-client
#   - redis-tools

# Additional host:container mount paths
# extra_mounts:
#   - ~/.ssh:/home/dev/.ssh:ro
#   - ~/.gitconfig:/home/dev/.gitconfig:ro

# Pre-install mise tools (runs on first session)
# mise_tools:
#   - go@1.25
#   - node@22
#   - python@3.13

# Environment variables
# environment:
#   GOFLAGS: "-count=1"
#   NODE_ENV: development
`
}

// Init creates the .megaclawd/ config directory with default config and system prompt.
// Returns the path to the created directory.
func Init(projectDir string) (string, error) {
	dir := filepath.Join(projectDir, ConfigDir)
	if err := os.MkdirAll(dir, 0755); err != nil {
		return "", err
	}

	// Write config.yaml
	configPath := filepath.Join(dir, ConfigFile)
	if _, err := os.Stat(configPath); os.IsNotExist(err) {
		if err := os.WriteFile(configPath, []byte(DefaultConfigYAML()), 0644); err != nil {
			return "", err
		}
	}

	// Write CLAUDE.md system prompt
	promptPath := filepath.Join(dir, SystemPromptFile)
	if _, err := os.Stat(promptPath); os.IsNotExist(err) {
		if err := os.WriteFile(promptPath, []byte(DefaultSystemPrompt()), 0644); err != nil {
			return "", err
		}
	}

	return dir, nil
}
