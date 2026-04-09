<p align="center">
  <img src="logo.png" alt="MegaClawd — The Robotic Lobster of Doom" width="400">
</p>

<h3 align="center">Sandboxed Claude Code development environments</h3>
<p align="center"><em>Giving Claude Code root so you don't have to worry</em></p>

---

## What is it?

MegaClawd launches [Claude Code](https://docs.anthropic.com/en/docs/claude-code) inside a Docker container with full autonomy (`--dangerously-skip-permissions`), persistent tooling via Docker volumes, and tmux for multiple Claude workers. It's the best way to let Claude loose on greenfield projects without risking your host machine.

**Key features:**

- **Sandboxed** — Claude runs in a Docker container. It can install packages, start databases, go wild. Your host stays clean.
- **Persistent** — A Docker volume caches Claude auth, mise tools, and shell history across sessions.
- **Multi-worker** — tmux lets you spawn multiple Claude Code instances side by side.
- **Cross-platform** — Works on Linux, macOS, and Windows (anywhere Docker runs). Native arm64 and amd64 support.
- **Configurable** — Project-level `.megaclawd/` config directory with custom system prompts, extra packages, mounts, and environment variables.
- **Cost tracking** — Per-session and all-time token usage and cost reporting by model.
- **Personality modes** — `--unhinged` (BOFH) and `--sexy` (syrupy sweet) because why not.

## Quick Start

1. [Install Docker](https://docs.docker.com/get-docker/)
2. Install MegaClawd:
   ```bash
   brew install jclement/tap/megaclawd
   ```
   Or with Go:
   ```bash
   go install github.com/jclement/megaclawd/cmd/megaclawd@latest
   ```
3. Start a session:
   ```bash
   cd my-project
   megaclawd start
   ```

On first run, MegaClawd builds a Docker image (~2 min) and bootstraps Claude Code + mise inside it. Subsequent runs start in seconds.

## Commands

```
megaclawd start [path]       Start a new session (default: current directory)
megaclawd list               List active sessions
megaclawd attach [session]   Attach to an existing session
megaclawd destroy [session]  Destroy a session
megaclawd destroy-all        Destroy all sessions
megaclawd init [path]        Create .megaclawd/ config directory
megaclawd usage              Show all-time token usage & cost by model
megaclawd doctor             Check Docker and image status
megaclawd clean              Remove Docker image, volumes, and all sessions
megaclawd update             Self-update to latest version
```

### Start Flags

| Flag | Description |
|------|-------------|
| `--arch ARCH` | Target CPU architecture (`amd64`, `arm64`). Defaults to host native. |
| `--rebuild` | Full rebuild: nuke image + volumes and start fresh |
| `--shell` | Drop into bash instead of launching Claude |
| `--resume ID` | Resume a previous Claude session |
| `-p, --prompt TEXT` | Initial prompt — Claude starts working immediately |
| `--unhinged` | BOFH mode: rude, sarcastic, and profane |
| `--sexy` | Syrupy mode: heart emojis, pet names, excessive praise |

## How It Works

1. `megaclawd start` builds a Docker image (Ubuntu 24.04 + dev tools + helix editor)
2. Creates a persistent Docker volume for the home directory
3. On first run, bootstraps Claude Code and mise inside the container
4. Asks for a "mission" (or use `-p` to provide one upfront)
5. Launches Claude Code inside tmux with `--dangerously-skip-permissions`
6. On exit, shows session cost summary (tokens + USD by model)

### Tmux Shortcuts (Inside Session)

| Shortcut | Action |
|----------|--------|
| `ctrl+B c` | New Claude Code worker |
| `ctrl+B C` | New shell |
| `ctrl+B \|` | Split pane horizontal |
| `ctrl+B -` | Split pane vertical |
| `ctrl+B n/p` | Next/previous window |
| `ctrl+B h/j/k/l` | Navigate panes (vim-style) |

### Session Detection

If you `megaclawd start` in a directory that already has an active session, it will offer to reattach instead of creating a new one.

## Configuration

Run `megaclawd init` to create a `.megaclawd/` directory in your project with:

- **`config.yaml`** — Project settings (extra packages, mounts, mise tools, env vars)
- **`CLAUDE.md`** — System prompt for Claude (customizable per-project)

### Example config.yaml

```yaml
# Pre-install mise tools
mise_tools:
  - go@1.25
  - node@22

# Additional apt packages in the container
extra_packages:
  - postgresql-client

# Mount SSH keys (read-only)
extra_mounts:
  - ~/.ssh:/home/dev/.ssh:ro

# Environment variables
environment:
  GOFLAGS: "-count=1"
  NODE_ENV: development
```

## What's in the Container?

The Docker image includes:

- **Ubuntu 24.04** base
- **Dev tools**: git, curl, jq, ripgrep, build-essential, cmake, vim, tmux, helix
- **Languages**: Python 3 (system), plus anything via mise (Go, Node, Rust, etc.)
- **mise**: Tool version manager — install any runtime on demand
- **Claude Code**: Installed on first run, cached in the home volume

Claude's default system prompt tells it to install whatever it needs (Postgres, Redis, etc.), run tests after changes, and use formatters/linters.

## Development

```bash
# Build
mise run build

# Test
mise run test

# Lint
mise run lint

# Test goreleaser build (all platforms)
mise run build:release

# Run locally
mise run dev
```
