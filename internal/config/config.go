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

## Environment

- **mise** is available for managing tool versions (Go, Node, Python, Rust, etc.)
  - Project tools from .mise.toml / .tool-versions are pre-installed and on your PATH
  - Run ` + "`mise ls`" + ` to see all installed tools and their versions
  - Run ` + "`mise tasks`" + ` to see available project tasks (test, lint, fmt, etc.)
  - **Always prefer mise-provided tools** — use them for builds, tests, linting, formatting
  - If you need additional tools: ` + "`mise use go@latest`" + `, ` + "`mise use node@22`" + `, etc.
- **tmux** is running — you're in a tmux session
  - The user can open more Claude workers with ctrl+B c
  - The user can open shells with ctrl+B C
- Standard dev tools are pre-installed: git, curl, jq, ripgrep, build-essential, etc.

## Services

If the project needs a database, cache, or other service — just install and start it:
- PostgreSQL: ` + "`apt-get install -y postgresql && pg_ctlcluster 16 main start`" + `
- Redis: ` + "`apt-get install -y redis-server && redis-server --daemonize yes`" + `
- SQLite: already available (libsqlite3-dev is pre-installed)

You have full root access. Don't hesitate to install whatever the project needs.

## Quality

- **First**: Run ` + "`mise ls`" + ` and ` + "`mise tasks`" + ` to discover available tools and tasks
- **Tests**: Run tests after every change. Prefer ` + "`mise run test`" + ` if available, otherwise use the language-specific command (` + "`go test ./...`" + `, ` + "`npm test`" + `, ` + "`pytest`" + `, etc.)
- **Formatting**: Prefer ` + "`mise run fmt`" + ` if available, otherwise use the formatter from mise (gofmt, prettier, black, rustfmt, etc.)
- **Linting**: Prefer ` + "`mise run lint`" + ` if available, otherwise use the linter from mise (golangci-lint, eslint, clippy, ruff, etc.)
- Also check Makefiles, package.json scripts, and CI configs for the project's standard commands

## Approach

1. Explore the codebase first to understand what you're working with
2. Use mise to install any language runtimes or tools you need
3. Execute completely — build, test, verify
4. If something fails, diagnose and fix it autonomously
5. Always run tests, formatters, and linters before considering work complete
6. Show your work as you go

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
