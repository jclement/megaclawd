// Package docker manages the megaclawd Docker image lifecycle and container sessions.
// All Docker operations go through exec.Command("docker", ...) so this works on
// any platform that has Docker installed (Linux, macOS, Windows).
package docker

import (
	"bytes"
	"crypto/sha256"
	_ "embed"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"time"

	"github.com/jclement/megaclawd/internal/config"
)

// DefaultArch returns the native architecture in Docker platform format (amd64, arm64).
func DefaultArch() string {
	return runtime.GOARCH
}

const (
	// ImageLabelVersion is the label key used to track the version that built the image.
	ImageLabelVersion = "dev.megaclawd.version"
	// SessionLabel marks containers as megaclawd sessions.
	SessionLabel = "dev.megaclawd.session"
	// ProjectLabel stores the project directory path.
	ProjectLabel = "dev.megaclawd.project"
)

//go:embed Dockerfile
var dockerfile string

//go:embed entrypoint.sh
var entrypoint string

// Status describes the current state of the Docker image.
type Status int

const (
	StatusReady    Status = iota // Image exists and is current
	StatusMissing                // Image doesn't exist
	StatusOutdated               // Image exists but was built by a different version
)

// Session represents a running or stopped megaclawd container.
type Session struct {
	Name       string
	ID         string
	State      string // "running", "exited", etc.
	ProjectDir string
	Created    string
}

// Inspect checks the state of the megaclawd Docker image.
func Inspect(cfg *config.Config) (Status, string, error) {
	if !IsDockerAvailable() {
		return StatusMissing, "Docker is not available", fmt.Errorf("docker not found in PATH")
	}

	imageName := cfg.Image + ":" + cfg.Tag
	cmd := exec.Command("docker", "image", "inspect", imageName, "--format",
		"{{index .Config.Labels \""+ImageLabelVersion+"\"}}")
	out, err := cmd.Output()
	if err != nil {
		return StatusMissing, "Image not found", nil
	}

	label := strings.TrimSpace(string(out))
	if label == "" || label == "<no value>" {
		return StatusOutdated, "Image has no version label", nil
	}

	currentHash := ContentHash()
	if label != currentHash {
		return StatusOutdated, fmt.Sprintf("Image hash %s != current %s", label[:8], currentHash[:8]), nil
	}

	return StatusReady, "Image is up to date", nil
}

// IsDockerAvailable returns true if docker is in PATH and responsive.
func IsDockerAvailable() bool {
	cmd := exec.Command("docker", "info")
	cmd.Stdout = nil
	cmd.Stderr = nil
	return cmd.Run() == nil
}

// ContentHash returns a SHA-256 hash of the embedded Dockerfile + entrypoint.
func ContentHash() string {
	h := sha256.Sum256([]byte(dockerfile + entrypoint))
	return fmt.Sprintf("%x", h)
}

// Build builds the megaclawd Docker image with progress output.
// The arch parameter should be a GOARCH value like "amd64" or "arm64".
func Build(cfg *config.Config, arch string, onProgress func(line string)) error {
	hash := ContentHash()
	imageName := cfg.Image + ":" + cfg.Tag

	buildDir, err := os.MkdirTemp("", "megaclawd-build-*")
	if err != nil {
		return fmt.Errorf("creating build dir: %w", err)
	}
	defer os.RemoveAll(buildDir)

	// Append entrypoint COPY to Dockerfile
	fullDockerfile := dockerfile + "\n# ── Entrypoint ──\nCOPY entrypoint.sh /entrypoint.sh\nRUN chmod +x /entrypoint.sh\nENTRYPOINT [\"/entrypoint.sh\"]\n"

	if err := os.WriteFile(buildDir+"/Dockerfile", []byte(fullDockerfile), 0644); err != nil {
		return fmt.Errorf("writing Dockerfile: %w", err)
	}
	if err := os.WriteFile(buildDir+"/entrypoint.sh", []byte(entrypoint), 0755); err != nil {
		return fmt.Errorf("writing entrypoint: %w", err)
	}

	platform := "linux/" + arch
	cmd := exec.Command("docker", "build",
		"--platform", platform,
		"-t", imageName,
		"--label", fmt.Sprintf("%s=%s", ImageLabelVersion, hash),
		buildDir,
	)

	var stderr bytes.Buffer
	cmd.Stderr = &stderr

	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return fmt.Errorf("creating stdout pipe: %w", err)
	}

	if err := cmd.Start(); err != nil {
		return fmt.Errorf("starting docker build: %w", err)
	}

	buf := make([]byte, 4096)
	for {
		n, readErr := stdout.Read(buf)
		if n > 0 && onProgress != nil {
			for _, line := range strings.Split(string(buf[:n]), "\n") {
				line = strings.TrimSpace(line)
				if line != "" {
					onProgress(line)
				}
			}
		}
		if readErr != nil {
			break
		}
	}

	if err := cmd.Wait(); err != nil {
		return fmt.Errorf("docker build failed: %w\n%s", err, stderr.String())
	}
	return nil
}

// Remove removes the megaclawd Docker image.
func Remove(cfg *config.Config) error {
	imageName := cfg.Image + ":" + cfg.Tag
	cmd := exec.Command("docker", "rmi", imageName)
	return cmd.Run()
}

// RemoveVolume removes the home volume.
func RemoveVolume(cfg *config.Config) error {
	cmd := exec.Command("docker", "volume", "rm", cfg.HomeVolume)
	return cmd.Run()
}

// VolumeExists checks if the home volume exists.
func VolumeExists(cfg *config.Config) bool {
	cmd := exec.Command("docker", "volume", "inspect", cfg.HomeVolume)
	cmd.Stdout = nil
	cmd.Stderr = nil
	return cmd.Run() == nil
}

// CreateVolume creates the home volume.
func CreateVolume(cfg *config.Config) error {
	cmd := exec.Command("docker", "volume", "create", cfg.HomeVolume)
	cmd.Stdout = nil
	return cmd.Run()
}

// StartOptions holds the options for starting a megaclawd session.
type StartOptions struct {
	SessionName  string
	ProjectDir   string
	Config       *config.Config
	Arch         string // GOARCH value like "amd64" or "arm64"
	Prompt       string
	SystemPrompt string
	Personality  string // Optional personality prompt (sexy/unhinged), passed as MEGA_PERSONALITY env var
	ResumeID     string
	ShellMode    bool
	MiseTools    []string
	ExtraEnv     map[string]string
}

// Start creates and starts a new megaclawd session container.
// Claude mode runs detached (-dit) so tmux detach keeps the container alive;
// shell mode runs interactively (-it) for a direct bash session.
func Start(opts StartOptions) error {
	imageName := opts.Config.Image + ":" + opts.Config.Tag

	// Use a cross-platform home directory approach:
	// We pass UID/GID as 1000 on non-Linux and let the entrypoint handle user creation.
	// On Linux, we use the actual UID/GID. On Mac/Windows, Docker Desktop maps these.
	uid, gid, username := getHostUserInfo()
	homeDir := "/home/" + username
	platform := "linux/" + opts.Arch

	// Shell mode: direct interactive. Claude mode: detached with tty so the
	// container stays alive when the user detaches from tmux.
	runFlag := "-dit"
	if opts.ShellMode {
		runFlag = "-it"
	}

	dockerArgs := []string{
		"run", runFlag,
		"--platform", platform,
		"--name", opts.SessionName,
		"-v", opts.ProjectDir + ":/workspace",
		"-v", opts.Config.HomeVolume + ":" + homeDir,
		"-e", "DEV_UID=" + uid,
		"-e", "DEV_GID=" + gid,
		"-e", "DEV_USER=" + username,
		"-e", "TERM=" + getEnvDefault("TERM", "xterm-256color"),
		"-e", "LANG=en_US.UTF-8",
		"-e", "MEGA_SESSION=" + opts.SessionName,
		"-e", "MEGA_PROJECT_DIR=" + opts.ProjectDir,
		"-e", "PATH=" + homeDir + "/.local/share/mise/shims:" + homeDir + "/.local/bin:/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin",
		"--hostname", "megaclawd",
		"--label", SessionLabel + "=true",
		"--label", ProjectLabel + "=" + opts.ProjectDir,
	}

	// System prompt and personality passed as env vars — entrypoint writes to ~/.claude/CLAUDE.md
	if opts.SystemPrompt != "" {
		dockerArgs = append(dockerArgs, "-e", "MEGA_SYSTEM_PROMPT="+opts.SystemPrompt)
	}
	if opts.Personality != "" {
		dockerArgs = append(dockerArgs, "-e", "MEGA_PERSONALITY="+opts.Personality)
	}

	if len(opts.MiseTools) > 0 {
		dockerArgs = append(dockerArgs, "-e", "MEGA_MISE_TOOLS="+strings.Join(opts.MiseTools, ","))
	}

	// Extra mounts from config
	for _, mount := range opts.Config.ExtraMounts {
		dockerArgs = append(dockerArgs, "-v", mount)
	}

	// Extra environment
	for k, v := range opts.Config.Environment {
		dockerArgs = append(dockerArgs, "-e", k+"="+v)
	}
	for k, v := range opts.ExtraEnv {
		dockerArgs = append(dockerArgs, "-e", k+"="+v)
	}

	dockerArgs = append(dockerArgs, imageName)

	// Entrypoint arguments (after image name)
	if opts.ShellMode {
		dockerArgs = append(dockerArgs, "--shell")
	}
	if opts.ResumeID != "" {
		dockerArgs = append(dockerArgs, "--resume", opts.ResumeID)
	}
	if opts.Prompt != "" {
		dockerArgs = append(dockerArgs, "--prompt", opts.Prompt)
	}

	// Shell mode: direct interactive session, blocks until shell exits
	if opts.ShellMode {
		cmd := exec.Command("docker", dockerArgs...)
		cmd.Stdin = os.Stdin
		cmd.Stdout = os.Stdout
		cmd.Stderr = os.Stderr
		return cmd.Run()
	}

	// ── Claude mode: detached container with tmux ─────────────────────
	cmd := exec.Command("docker", dockerArgs...)
	if out, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("starting container: %w\n%s", err, string(out))
	}

	// Stream container logs so the user sees bootstrap output (first run).
	// Killed once tmux is ready and we switch to docker exec.
	logsCmd := exec.Command("docker", "logs", "-f", opts.SessionName)
	logsCmd.Stdout = os.Stderr
	logsCmd.Stderr = os.Stderr
	_ = logsCmd.Start()

	// Poll until the tmux session exists inside the container
	ready := false
	for i := 0; i < 300; i++ {
		check := exec.Command("docker", "exec", "-u", uid, opts.SessionName,
			"tmux", "has-session", "-t", "megaclawd")
		if check.Run() == nil {
			ready = true
			break
		}
		// Make sure container hasn't died during setup
		inspect := exec.Command("docker", "inspect", "-f", "{{.State.Running}}", opts.SessionName)
		iOut, err := inspect.Output()
		if err != nil || strings.TrimSpace(string(iOut)) != "true" {
			break
		}
		time.Sleep(time.Second)
	}

	// Stop log streaming
	if logsCmd.Process != nil {
		logsCmd.Process.Kill()
		logsCmd.Wait()
	}

	if !ready {
		// Dump recent logs for debugging
		dump := exec.Command("docker", "logs", "--tail", "30", opts.SessionName)
		dump.Stdout = os.Stderr
		dump.Stderr = os.Stderr
		dump.Run()
		DestroySession(opts.SessionName)
		return fmt.Errorf("session failed to start — check output above")
	}

	// Clear terminal artifacts from log streaming before switching to tmux
	fmt.Fprint(os.Stderr, "\033[2J\033[H")

	return AttachAndWait(opts.SessionName)
}

// Attach attaches to an existing running session's tmux.
func Attach(sessionName string) error {
	cmd := exec.Command("docker", "inspect", "-f", "{{.State.Running}}", sessionName)
	out, err := cmd.Output()
	if err != nil {
		return fmt.Errorf("session %q not found", sessionName)
	}

	if strings.TrimSpace(string(out)) != "true" {
		return fmt.Errorf("session %q is not running", sessionName)
	}

	// Must exec as the dev user since tmux runs under that UID
	uid, _, _ := getHostUserInfo()

	// Attach to existing tmux session inside the container
	attachCmd := exec.Command("docker", "exec", "-it", "-u", uid, sessionName,
		"bash", "-lc", "tmux attach-session -t megaclawd")
	attachCmd.Stdin = os.Stdin
	attachCmd.Stdout = os.Stdout
	attachCmd.Stderr = os.Stderr

	return attachCmd.Run()
}

// ListSessions returns all megaclawd session containers.
func ListSessions() ([]Session, error) {
	cmd := exec.Command("docker", "ps", "-a",
		"--filter", "label="+SessionLabel,
		"--format", "{{json .}}")
	out, err := cmd.Output()
	if err != nil {
		return nil, fmt.Errorf("listing containers: %w", err)
	}

	var sessions []Session
	for _, line := range strings.Split(strings.TrimSpace(string(out)), "\n") {
		if line == "" {
			continue
		}
		var container struct {
			Names     string `json:"Names"`
			ID        string `json:"ID"`
			State     string `json:"State"`
			Labels    string `json:"Labels"`
			CreatedAt string `json:"CreatedAt"`
		}
		if err := json.Unmarshal([]byte(line), &container); err != nil {
			continue
		}

		projectDir := ""
		for _, label := range strings.Split(container.Labels, ",") {
			if strings.HasPrefix(label, ProjectLabel+"=") {
				projectDir = strings.TrimPrefix(label, ProjectLabel+"=")
				break
			}
		}

		sessions = append(sessions, Session{
			Name:       container.Names,
			ID:         container.ID,
			State:      container.State,
			ProjectDir: projectDir,
			Created:    container.CreatedAt,
		})
	}

	return sessions, nil
}

// FindSessionForProject returns any existing session for the given project dir, or nil.
func FindSessionForProject(projectDir string) *Session {
	sessions, err := ListSessions()
	if err != nil {
		return nil
	}
	for _, s := range sessions {
		if s.ProjectDir == projectDir {
			return &s
		}
	}
	return nil
}

// DestroySession stops and removes a session container.
func DestroySession(sessionName string) error {
	stopCmd := exec.Command("docker", "stop", sessionName)
	stopCmd.Run() // ignore error (may already be stopped/removed)

	rmCmd := exec.Command("docker", "rm", sessionName)
	rmCmd.Run() // ignore error (may already be removed by --rm)

	return nil
}

// DestroyAllSessions stops and removes all megaclawd session containers.
func DestroyAllSessions() (int, error) {
	sessions, err := ListSessions()
	if err != nil {
		return 0, err
	}

	count := 0
	for _, s := range sessions {
		if err := DestroySession(s.Name); err == nil {
			count++
		}
	}
	return count, nil
}

// AttachAndWait attaches to a session's tmux and handles post-detach/exit cleanup.
// After the user detaches or tmux exits, it determines what happened:
//   - Container gone → already cleaned up
//   - Container stopped → show final logs (cost summary), remove container
//   - Container running, tmux dead → wait for container exit, show logs, remove
//   - Container running, tmux alive → user detached, show reattach message
func AttachAndWait(sessionName string) error {
	if err := Attach(sessionName); err != nil {
		// Container doesn't exist or isn't running — nothing to do
		return nil
	}

	// Check if container still exists
	inspectCmd := exec.Command("docker", "inspect", "-f", "{{.State.Running}}", sessionName)
	iOut, err := inspectCmd.Output()
	if err != nil {
		// Container gone (already removed)
		return nil
	}

	running := strings.TrimSpace(string(iOut)) == "true"

	if !running {
		// Container already stopped — show final logs (cost summary) and clean up
		showFinalLogs(sessionName)
		exec.Command("docker", "rm", sessionName).Run()
		return nil
	}

	// Container is still running — check if tmux is alive
	uid, _, _ := getHostUserInfo()
	tmuxCheck := exec.Command("docker", "exec", "-u", uid, sessionName,
		"tmux", "has-session", "-t", "megaclawd")
	if tmuxCheck.Run() == nil {
		// tmux is alive → user detached
		fmt.Fprintf(os.Stderr, "\n  \033[1;35m▸\033[0m tmux detached — session \033[1;36m%s\033[0m still running\n", sessionName)
		fmt.Fprintf(os.Stderr, "  \033[0;37m  Reattach: megaclawd attach\033[0m\n")
		fmt.Fprintf(os.Stderr, "  \033[0;37m  Destroy:  megaclawd destroy\033[0m\n\n")
		return nil
	}

	// tmux is dead but container is still running (entrypoint doing cost summary)
	// Wait for the container to finish, then show logs and clean up
	exec.Command("docker", "wait", sessionName).Run()
	showFinalLogs(sessionName)
	exec.Command("docker", "rm", sessionName).Run()
	return nil
}

// showFinalLogs prints the last few lines of container logs (cost summary).
func showFinalLogs(sessionName string) {
	logsCmd := exec.Command("docker", "logs", "--tail", "30", sessionName)
	logsCmd.Stdout = os.Stderr
	logsCmd.Stderr = os.Stderr
	logsCmd.Run()
}

// GetSessionStats returns memory usage for running session containers.
// Returns a map of container name → memory usage string (e.g. "256MiB").
// Non-critical: returns empty map on error.
func GetSessionStats(sessions []Session) map[string]string {
	stats := make(map[string]string)

	var running []string
	for _, s := range sessions {
		if s.State == "running" {
			running = append(running, s.Name)
		}
	}
	if len(running) == 0 {
		return stats
	}

	args := []string{"stats", "--no-stream", "--format", "{{.Name}}\t{{.MemUsage}}"}
	args = append(args, running...)

	cmd := exec.Command("docker", args...)
	out, err := cmd.Output()
	if err != nil {
		return stats
	}

	for _, line := range strings.Split(strings.TrimSpace(string(out)), "\n") {
		if line == "" {
			continue
		}
		parts := strings.SplitN(line, "\t", 2)
		if len(parts) != 2 {
			continue
		}
		name := parts[0]
		mem := parts[1]
		// Extract just the used portion (before " / ")
		if idx := strings.Index(mem, " / "); idx >= 0 {
			mem = mem[:idx]
		}
		stats[name] = mem
	}
	return stats
}

func getEnvDefault(key, def string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return def
}
