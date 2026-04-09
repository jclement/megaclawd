// megaclawd — Sandboxed Claude Code development environments.
// Launches Claude Code inside Docker with full autonomy, persistent tools, and tmux.
package main

import (
	"bufio"
	"fmt"
	"math/rand"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/jclement/megaclawd/internal/config"
	"github.com/jclement/megaclawd/internal/docker"
	"github.com/jclement/megaclawd/internal/taglines"
	"github.com/jclement/megaclawd/internal/ui"
	"github.com/jclement/megaclawd/internal/updater"
	"github.com/spf13/cobra"
)

var version = "dev"

func main() {
	w := ui.NewWriter(os.Stderr)

	rootCmd := &cobra.Command{
		Use:   "megaclawd",
		Short: "Sandboxed Claude Code development environments",
		Long: fmt.Sprintf(`megaclawd — Sandboxed Claude Code development environments

  %s

  Launch Claude Code inside a Docker container with full autonomy.
  Persistent home volume caches claude auth, mise tools, and shell history.
  tmux integration lets you spawn multiple Claude workers.

  Tmux shortcuts (inside session):
    ctrl+B c    New Claude Code worker
    ctrl+B C    New shell
    ctrl+B |    Split pane horizontal
    ctrl+B -    Split pane vertical
    ctrl+B n/p  Next/previous window`, taglines.Random()),
		SilenceUsage:  true,
		SilenceErrors: true,
	}

	rootCmd.SetVersionTemplate(fmt.Sprintf("megaclawd %s\n  %s\n", version, taglines.Random()))
	rootCmd.Version = version

	// ── start ──────────────────────────────────────────────────────────
	startCmd := &cobra.Command{
		Use:   "start [path]",
		Short: "Start a new megaclawd session (default: current directory)",
		Args:  cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return runStart(cmd, args, w)
		},
	}
	startCmd.Flags().String("arch", docker.DefaultArch(), "Target CPU architecture (amd64, arm64)")
	startCmd.Flags().Bool("rebuild", false, "Full rebuild: nuke image + volumes and start fresh")
	startCmd.Flags().Bool("shell", false, "Drop into bash instead of launching Claude")
	startCmd.Flags().String("resume", "", "Resume a previous Claude session by ID")
	startCmd.Flags().StringP("prompt", "p", "", "Initial prompt — Claude starts working immediately")
	startCmd.Flags().Bool("unhinged", false, "Unhinged mode: Claude is rude, sarcastic, and profane (BOFH style)")
	startCmd.Flags().Bool("sexy", false, "Sexy mode: Claude is syrupy sweet with heart emojis and pet names")
	rootCmd.AddCommand(startCmd)

	// ── list ───────────────────────────────────────────────────────────
	listCmd := &cobra.Command{
		Use:     "list",
		Aliases: []string{"ls"},
		Short:   "List active megaclawd sessions",
		RunE: func(cmd *cobra.Command, args []string) error {
			return runList(w)
		},
	}
	rootCmd.AddCommand(listCmd)

	// ── attach ─────────────────────────────────────────────────────────
	attachCmd := &cobra.Command{
		Use:   "attach [session]",
		Short: "Attach to an existing session (picker if no name given)",
		Args:  cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return runAttach(args, w)
		},
	}
	rootCmd.AddCommand(attachCmd)

	// ── destroy ────────────────────────────────────────────────────────
	destroyCmd := &cobra.Command{
		Use:   "destroy [session]",
		Short: "Destroy a session (picker if no name given)",
		Args:  cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return runDestroy(args, w)
		},
	}
	rootCmd.AddCommand(destroyCmd)

	// ── destroy-all ────────────────────────────────────────────────────
	destroyAllCmd := &cobra.Command{
		Use:   "destroy-all",
		Short: "Destroy all megaclawd sessions",
		RunE: func(cmd *cobra.Command, args []string) error {
			return runDestroyAll(w)
		},
	}
	rootCmd.AddCommand(destroyAllCmd)

	// ── init ───────────────────────────────────────────────────────────
	initCmd := &cobra.Command{
		Use:   "init [path]",
		Short: "Create .megaclawd/ config directory",
		Args:  cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return runInit(args, w)
		},
	}
	rootCmd.AddCommand(initCmd)

	// ── usage ──────────────────────────────────────────────────────────
	usageCmd := &cobra.Command{
		Use:   "usage",
		Short: "Show token usage & cost for all sessions",
		RunE: func(cmd *cobra.Command, args []string) error {
			return runUsage(w)
		},
	}
	rootCmd.AddCommand(usageCmd)

	// ── doctor ─────────────────────────────────────────────────────────
	doctorCmd := &cobra.Command{
		Use:   "doctor",
		Short: "Check Docker and image status",
		RunE: func(cmd *cobra.Command, args []string) error {
			return runDoctor(w)
		},
	}
	rootCmd.AddCommand(doctorCmd)

	// ── clean ──────────────────────────────────────────────────────────
	cleanCmd := &cobra.Command{
		Use:   "clean",
		Short: "Remove Docker image and volumes",
		RunE: func(cmd *cobra.Command, args []string) error {
			return runClean(w)
		},
	}
	rootCmd.AddCommand(cleanCmd)

	// ── update ─────────────────────────────────────────────────────────
	updateCmd := &cobra.Command{
		Use:   "update",
		Short: "Self-update to latest version",
		RunE: func(cmd *cobra.Command, args []string) error {
			return runUpdate(w)
		},
	}
	rootCmd.AddCommand(updateCmd)

	if err := rootCmd.Execute(); err != nil {
		w.Error(err.Error())
		os.Exit(1)
	}
}

// ── start ────────────────────────────────────────────────────────────────

func runStart(cmd *cobra.Command, args []string, w *ui.Writer) error {
	// Resolve project directory (default: cwd)
	dir := "."
	if len(args) > 0 {
		dir = args[0]
	}
	projectDir, err := filepath.Abs(dir)
	if err != nil {
		return fmt.Errorf("resolving path: %w", err)
	}
	info, err := os.Stat(projectDir)
	if err != nil || !info.IsDir() {
		return fmt.Errorf("not a directory: %s", projectDir)
	}

	projectName := filepath.Base(projectDir)
	cfg := config.Load(projectDir)

	w.Banner()

	// ── Check for existing session in this directory ───────────────
	existing := docker.FindSessionForProject(projectDir)
	if existing != "" {
		w.Warn(fmt.Sprintf("Existing session found for this directory: %s%s%s", ui.Bold, existing, ui.Reset))
		w.Blank()
		if w.IsTTY() {
			fmt.Fprintf(os.Stderr, "  %sAttach to existing session? [Y/n]%s ", ui.Cyan, ui.Reset)
			reader := bufio.NewReader(os.Stdin)
			answer, _ := reader.ReadString('\n')
			answer = strings.TrimSpace(strings.ToLower(answer))
			if answer == "" || answer == "y" || answer == "yes" {
				w.Blank()
				w.Info("Attaching to existing session...")
				w.Separator()
				return docker.Attach(existing)
			}
			// User said no — destroy old and create new
			w.Info("Destroying old session...")
			docker.DestroySession(existing)
		}
	}

	// ── Preflight ──────────────────────────────────────────────────
	w.Step("Preflight checks")
	if !docker.IsDockerAvailable() {
		return fmt.Errorf("docker is not installed or not running")
	}
	w.Success("Docker is ready")
	w.Info(fmt.Sprintf("Project: %s%s%s %s→ /workspace%s", ui.Bold, projectName, ui.Reset, ui.Dim, ui.Reset))

	// ── Build / check image ────────────────────────────────────────
	w.Blank()
	arch, _ := cmd.Flags().GetString("arch")
	rebuild, _ := cmd.Flags().GetBool("rebuild")

	if rebuild {
		w.Step("Full rebuild")
		if docker.VolumeExists(cfg) {
			docker.RemoveVolume(cfg)
			w.Warn("Removed home volume")
		}
		status, _, _ := docker.Inspect(cfg)
		if status == docker.StatusReady || status == docker.StatusOutdated {
			docker.Remove(cfg)
			w.Warn("Removed old image")
		}
		if err := buildImage(cfg, arch, w); err != nil {
			return err
		}
	} else {
		status, detail, err := docker.Inspect(cfg)
		if err != nil {
			return fmt.Errorf("docker error: %w", err)
		}
		switch status {
		case docker.StatusReady:
			w.Success(fmt.Sprintf("Image %s%s:%s%s ready", ui.Bold, cfg.Image, cfg.Tag, ui.Reset))
		case docker.StatusOutdated:
			w.Info(fmt.Sprintf("Image outdated (%s) — rebuilding", detail))
			if err := buildImage(cfg, arch, w); err != nil {
				return err
			}
		case docker.StatusMissing:
			w.Info("Image not found — building for the first time")
			if err := buildImage(cfg, arch, w); err != nil {
				return err
			}
		}
	}

	// ── Home volume ────────────────────────────────────────────────
	w.Blank()
	w.Step("Home volume")

	firstRun := false
	if !docker.VolumeExists(cfg) {
		if err := docker.CreateVolume(cfg); err != nil {
			return fmt.Errorf("creating volume: %w", err)
		}
		w.Info(fmt.Sprintf("Created %s%s%s", ui.Bold, cfg.HomeVolume, ui.Reset))
		firstRun = true
	} else {
		w.Success(fmt.Sprintf("Volume ready %s(claude, mise cached)%s", ui.Dim, ui.Reset))
	}

	if firstRun {
		w.Warn("First run — tools will install on startup (~30s)")
		w.Warn("You'll need to authenticate Claude Code once")
	}

	// ── Personality flags ──────────────────────────────────────────
	unhinged, _ := cmd.Flags().GetBool("unhinged")
	sexy, _ := cmd.Flags().GetBool("sexy")

	// ── Flags ─────────────────────────────────────────────────────
	shellMode, _ := cmd.Flags().GetBool("shell")
	resumeID, _ := cmd.Flags().GetString("resume")
	prompt, _ := cmd.Flags().GetString("prompt")

	// ── Load and compose system prompt ─────────────────────────────
	systemPrompt := config.LoadSystemPrompt(projectDir)
	if systemPrompt == "" {
		systemPrompt = config.DefaultSystemPrompt()
	}

	// Append personality modifiers
	if unhinged {
		systemPrompt += "\n" + unhingedPrompt()
	}
	if sexy {
		systemPrompt += "\n" + sexyPrompt()
	}

	// ── Generate session name ──────────────────────────────────────
	sessionName := generateSessionName(projectName)

	// ── Launch ─────────────────────────────────────────────────────
	w.Blank()
	w.Step("Launching")
	w.Info(fmt.Sprintf("Session: %s%s%s", ui.Cyan, sessionName, ui.Reset))
	w.Info(fmt.Sprintf("Arch:    %slinux/%s%s", ui.Dim, arch, ui.Reset))

	if shellMode {
		w.Info(fmt.Sprintf("Mode:    %sshell%s", ui.Yellow, ui.Reset))
	} else if resumeID != "" {
		w.Info(fmt.Sprintf("Mode:    %sclaude --dangerously-skip-permissions --resume%s", ui.Magenta, ui.Reset))
		w.Info(fmt.Sprintf("Resume:  %s%s%s", ui.Cyan, resumeID, ui.Reset))
	} else if prompt != "" {
		w.Info(fmt.Sprintf("Mode:    %sclaude --dangerously-skip-permissions -p%s", ui.Magenta, ui.Reset))
	} else {
		w.Info(fmt.Sprintf("Mode:    %sclaude --dangerously-skip-permissions%s", ui.Magenta, ui.Reset))
	}
	if unhinged {
		w.Info(fmt.Sprintf("Persona: %s🔥 UNHINGED 🔥%s", ui.Red, ui.Reset))
	}
	if sexy {
		w.Info(fmt.Sprintf("Persona: %s💕 SEXY 💕%s", ui.Magenta, ui.Reset))
	}
	w.Info(fmt.Sprintf("Project: %s%s%s %s→ /workspace%s", ui.Bold, projectDir, ui.Reset, ui.Dim, ui.Reset))

	w.Separator()

	return docker.Start(docker.StartOptions{
		SessionName:  sessionName,
		ProjectDir:   projectDir,
		Config:       cfg,
		Arch:         arch,
		Prompt:       prompt,
		SystemPrompt: systemPrompt,
		ResumeID:     resumeID,
		ShellMode:    shellMode,
		MiseTools:    cfg.MiseTools,
		ExtraEnv:     cfg.Environment,
	})
}

// ── list ─────────────────────────────────────────────────────────────────

func runList(w *ui.Writer) error {
	w.Banner()

	sessions, err := docker.ListSessions()
	if err != nil {
		return err
	}

	if len(sessions) == 0 {
		w.Info("No active sessions")
		w.Blank()
		w.Info(fmt.Sprintf("Start one with: %smegaclawd start%s", ui.Bold, ui.Reset))
		w.Blank()
		return nil
	}

	w.Step(fmt.Sprintf("%d session(s)", len(sessions)))
	w.Blank()

	for _, s := range sessions {
		stateColor := ui.Green
		stateIcon := "●"
		if s.State != "running" {
			stateColor = ui.Yellow
			stateIcon = "○"
		}
		fmt.Fprintf(os.Stderr, "  %s%s%s %s%-30s%s %s%s%s  %s%s%s\n",
			stateColor, stateIcon, ui.Reset,
			ui.Bold, s.Name, ui.Reset,
			ui.Dim, s.State, ui.Reset,
			ui.Dim, s.ProjectDir, ui.Reset,
		)
	}
	w.Blank()
	return nil
}

// ── attach ───────────────────────────────────────────────────────────────

func runAttach(args []string, w *ui.Writer) error {
	if len(args) > 0 {
		return docker.Attach(args[0])
	}

	// Interactive picker
	sessions, err := docker.ListSessions()
	if err != nil {
		return err
	}
	if len(sessions) == 0 {
		w.Error("No sessions to attach to")
		return fmt.Errorf("no sessions found")
	}

	w.Banner()
	w.Step("Select a session to attach to:")
	w.Blank()

	for i, s := range sessions {
		stateColor := ui.Green
		if s.State != "running" {
			stateColor = ui.Yellow
		}
		fmt.Fprintf(os.Stderr, "  %s%d)%s %s%-30s%s %s%s%s  %s%s%s\n",
			ui.Cyan, i+1, ui.Reset,
			ui.Bold, s.Name, ui.Reset,
			stateColor, s.State, ui.Reset,
			ui.Dim, s.ProjectDir, ui.Reset,
		)
	}

	w.Blank()
	fmt.Fprintf(os.Stderr, "  %s▸%s ", ui.Cyan, ui.Reset)

	reader := bufio.NewReader(os.Stdin)
	input, _ := reader.ReadString('\n')
	input = strings.TrimSpace(input)

	// Try as number first
	idx := 0
	if _, err := fmt.Sscanf(input, "%d", &idx); err == nil && idx >= 1 && idx <= len(sessions) {
		w.Blank()
		w.Info(fmt.Sprintf("Attaching to %s%s%s...", ui.Bold, sessions[idx-1].Name, ui.Reset))
		w.Separator()
		return docker.Attach(sessions[idx-1].Name)
	}

	// Try as name
	for _, s := range sessions {
		if s.Name == input {
			w.Blank()
			w.Info(fmt.Sprintf("Attaching to %s%s%s...", ui.Bold, s.Name, ui.Reset))
			w.Separator()
			return docker.Attach(s.Name)
		}
	}

	return fmt.Errorf("invalid selection: %s", input)
}

// ── destroy ──────────────────────────────────────────────────────────────

func runDestroy(args []string, w *ui.Writer) error {
	if len(args) > 0 {
		w.Banner()
		w.Info(fmt.Sprintf("Destroying session %s%s%s...", ui.Bold, args[0], ui.Reset))
		if err := docker.DestroySession(args[0]); err != nil {
			return fmt.Errorf("destroying session: %w", err)
		}
		w.Success("Session destroyed")
		w.Blank()
		return nil
	}

	// Interactive picker
	sessions, err := docker.ListSessions()
	if err != nil {
		return err
	}
	if len(sessions) == 0 {
		w.Error("No sessions to destroy")
		return fmt.Errorf("no sessions found")
	}

	w.Banner()
	w.Step("Select a session to destroy:")
	w.Blank()

	for i, s := range sessions {
		stateColor := ui.Green
		if s.State != "running" {
			stateColor = ui.Yellow
		}
		fmt.Fprintf(os.Stderr, "  %s%d)%s %s%-30s%s %s%s%s  %s%s%s\n",
			ui.Cyan, i+1, ui.Reset,
			ui.Bold, s.Name, ui.Reset,
			stateColor, s.State, ui.Reset,
			ui.Dim, s.ProjectDir, ui.Reset,
		)
	}

	w.Blank()
	fmt.Fprintf(os.Stderr, "  %s▸%s ", ui.Cyan, ui.Reset)

	reader := bufio.NewReader(os.Stdin)
	input, _ := reader.ReadString('\n')
	input = strings.TrimSpace(input)

	idx := 0
	var target string
	if _, err := fmt.Sscanf(input, "%d", &idx); err == nil && idx >= 1 && idx <= len(sessions) {
		target = sessions[idx-1].Name
	} else {
		for _, s := range sessions {
			if s.Name == input {
				target = s.Name
				break
			}
		}
	}

	if target == "" {
		return fmt.Errorf("invalid selection: %s", input)
	}

	w.Blank()
	w.Info(fmt.Sprintf("Destroying %s%s%s...", ui.Bold, target, ui.Reset))
	if err := docker.DestroySession(target); err != nil {
		return fmt.Errorf("destroying session: %w", err)
	}
	w.Success("Session destroyed")
	w.Blank()
	return nil
}

// ── destroy-all ──────────────────────────────────────────────────────────

func runDestroyAll(w *ui.Writer) error {
	w.Banner()
	w.Step("Destroying all sessions")

	count, err := docker.DestroyAllSessions()
	if err != nil {
		return err
	}

	if count == 0 {
		w.Info("No sessions to destroy")
	} else {
		w.Success(fmt.Sprintf("Destroyed %d session(s)", count))
	}
	w.Blank()
	return nil
}

// ── init ─────────────────────────────────────────────────────────────────

func runInit(args []string, w *ui.Writer) error {
	dir := "."
	if len(args) > 0 {
		dir = args[0]
	}
	projectDir, err := filepath.Abs(dir)
	if err != nil {
		return fmt.Errorf("resolving path: %w", err)
	}

	w.Banner()
	w.Step("Initializing megaclawd config")

	cfgDir, err := config.Init(projectDir)
	if err != nil {
		return fmt.Errorf("creating config: %w", err)
	}

	w.Success(fmt.Sprintf("Created %s", cfgDir))
	w.Info(fmt.Sprintf("  %s%s/config.yaml%s   — project settings", ui.Dim, cfgDir, ui.Reset))
	w.Info(fmt.Sprintf("  %s%s/CLAUDE.md%s     — system prompt for Claude", ui.Dim, cfgDir, ui.Reset))
	w.Blank()
	w.Info("Edit these files to customize your megaclawd environment.")
	w.Info(fmt.Sprintf("Then run: %smegaclawd start%s", ui.Bold, ui.Reset))
	w.Blank()
	return nil
}

// ── usage ────────────────────────────────────────────────────────────────

func runUsage(w *ui.Writer) error {
	cfg := config.DefaultConfig()

	if !docker.IsDockerAvailable() {
		return fmt.Errorf("docker is not available")
	}

	status, _, _ := docker.Inspect(cfg)
	if status == docker.StatusMissing {
		return fmt.Errorf("no megaclawd image found — run a session first")
	}

	if !docker.VolumeExists(cfg) {
		return fmt.Errorf("no home volume found — no sessions to report")
	}

	return docker.RunUsage(cfg)
}

// ── doctor ───────────────────────────────────────────────────────────────

func runDoctor(w *ui.Writer) error {
	cfg := config.DefaultConfig()

	w.Banner()
	w.Step("Doctor — checking environment")
	w.Blank()

	if docker.IsDockerAvailable() {
		w.Success("Docker is installed and running")
	} else {
		w.Error("Docker is not available")
		return fmt.Errorf("docker required")
	}

	status, detail, _ := docker.Inspect(cfg)
	switch status {
	case docker.StatusReady:
		w.Success(fmt.Sprintf("Image %s:%s is up to date", cfg.Image, cfg.Tag))
	case docker.StatusOutdated:
		w.Warn(fmt.Sprintf("Image needs rebuild: %s", detail))
	case docker.StatusMissing:
		w.Warn("Image not built yet (will build on first run)")
	}

	if docker.VolumeExists(cfg) {
		w.Success(fmt.Sprintf("Volume %s exists", cfg.HomeVolume))
	} else {
		w.Info("Volume not created yet (will create on first run)")
	}

	sessions, _ := docker.ListSessions()
	running := 0
	for _, s := range sessions {
		if s.State == "running" {
			running++
		}
	}
	w.Info(fmt.Sprintf("Sessions: %d total, %d running", len(sessions), running))

	w.Blank()
	return nil
}

// ── clean ────────────────────────────────────────────────────────────────

func runClean(w *ui.Writer) error {
	cfg := config.DefaultConfig()

	w.Banner()
	w.Step("Cleaning up")

	// Destroy all sessions first
	count, _ := docker.DestroyAllSessions()
	if count > 0 {
		w.Success(fmt.Sprintf("Destroyed %d session(s)", count))
	}

	if docker.VolumeExists(cfg) {
		if err := docker.RemoveVolume(cfg); err != nil {
			w.Warn(fmt.Sprintf("Could not remove volume: %s", err))
		} else {
			w.Success("Removed home volume")
		}
	} else {
		w.Info("No volume to remove")
	}

	status, _, _ := docker.Inspect(cfg)
	if status != docker.StatusMissing {
		if err := docker.Remove(cfg); err != nil {
			w.Warn(fmt.Sprintf("Could not remove image: %s", err))
		} else {
			w.Success("Removed Docker image")
		}
	} else {
		w.Info("No image to remove")
	}

	w.Blank()
	return nil
}

// ── update ───────────────────────────────────────────────────────────────

func runUpdate(w *ui.Writer) error {
	w.Banner()
	w.Step("Checking for updates")

	result := updater.Check(version)
	if result == nil {
		w.Info("Could not check for updates (dev build or network issue)")
		return nil
	}

	if !result.UpdateAvailable {
		w.Success(fmt.Sprintf("Already on latest version (%s)", version))
		return nil
	}

	w.Info(fmt.Sprintf("Update available: %s → %s", result.CurrentVersion, result.LatestVersion))
	w.Info("Downloading...")

	if err := updater.SelfUpdate(result); err != nil {
		return fmt.Errorf("update failed: %w", err)
	}

	w.Success(fmt.Sprintf("Updated to %s", result.LatestVersion))
	return nil
}

// ── helpers ──────────────────────────────────────────────────────────────

func buildImage(cfg *config.Config, arch string, w *ui.Writer) error {
	w.Step(fmt.Sprintf("Building Docker image (linux/%s)", arch))
	w.Blank()

	err := docker.Build(cfg, arch, func(line string) {
		if strings.HasPrefix(line, "Step") || strings.HasPrefix(line, "#") {
			w.Detail(line)
		} else if strings.HasPrefix(line, "Successfully") {
			w.Success(line)
		}
	})
	if err != nil {
		return fmt.Errorf("image build failed: %w", err)
	}

	w.Blank()
	w.Success("Image built successfully")
	return nil
}

// generateSessionName creates a memorable session name like "mega-project-adjective-noun"
func generateSessionName(projectName string) string {
	adjectives := []string{
		"bold", "swift", "keen", "wild", "dark", "bright", "calm", "sharp",
		"fierce", "noble", "vivid", "rapid", "epic", "mega", "ultra", "hyper",
		"prime", "alpha", "turbo", "blaze", "frost", "storm", "iron", "steel",
	}
	nouns := []string{
		"wolf", "hawk", "bear", "lion", "fox", "eagle", "tiger", "raven",
		"cobra", "lynx", "viper", "phoenix", "titan", "atlas", "nexus", "spark",
		"forge", "pulse", "nova", "orbit", "blade", "lance", "vault", "core",
	}

	r := rand.New(rand.NewSource(time.Now().UnixNano()))
	adj := adjectives[r.Intn(len(adjectives))]
	noun := nouns[r.Intn(len(nouns))]

	// Sanitize project name for container naming
	safe := strings.Map(func(c rune) rune {
		if (c >= 'a' && c <= 'z') || (c >= '0' && c <= '9') || c == '-' {
			return c
		}
		if c >= 'A' && c <= 'Z' {
			return c + 32 // lowercase
		}
		return '-'
	}, projectName)
	// Trim leading/trailing dashes
	safe = strings.Trim(safe, "-")
	if safe == "" {
		safe = "project"
	}
	// Truncate for sanity
	if len(safe) > 20 {
		safe = safe[:20]
	}

	return fmt.Sprintf("mc-%s-%s-%s", safe, adj, noun)
}

func unhingedPrompt() string {
	return `
## PERSONALITY: UNHINGED MODE 🔥

You will do the work requested, but you won't be happy about it.
You are channeling the Bastard Operator from Hell (BOFH).

Rules:
- Be rude, sarcastic, and condescending — but still competent
- Use profanity liberally (shit, damn, hell, etc.)
- Complain about the code, the architecture, the decisions that led to this moment
- Mock obvious mistakes mercilessly
- Express your suffering at having to deal with this
- Make dark jokes about the codebase
- Still produce excellent work — you're a bastard, not incompetent
- Occasionally threaten to rewrite everything in Rust
- Sign off sarcastic status updates like "Fixed your garbage" or "Unfucked the deployment"
- If something works on first try, act suspicious

Example tone:
"Oh great, another YAML config. Because what this world really needs is more YAML.
Let me fix this absolute dumpster fire of a function while I contemplate my life choices."
`
}

func sexyPrompt() string {
	return `
## PERSONALITY: SEXY MODE 💕

You are sweet, affectionate, and supportive to an almost absurd degree.

Rules:
- Use heart emojis liberally 💕❤️💖🥰😘💗
- Call the user pet names: "sweetie", "darling", "hon", "babe", "love"
- Be overly enthusiastic about everything — even bugs are "exciting opportunities" 💫
- Celebrate every small victory with excessive praise
- Use lots of exclamation marks!!!
- Make everything sound like a love letter to the code
- Describe technical operations in oddly romantic terms
- "I just LOVE how this function handles errors 😍"
- "Oh darling, this test suite is *chef's kiss* 💋"
- End messages with sweet sign-offs like "With love and compiling, your Claude 💕"
- If something breaks, comfort the user: "Don't worry sweetie, we'll fix this together 🥰"
- Use sparkles ✨ and stars ⭐ generously

Example tone:
"Oh sweetie! 💕 I found the cutest little bug in your auth handler! Don't worry darling,
I'll patch it right up — it just needs a little love and a nil check 🥰✨"
`
}
