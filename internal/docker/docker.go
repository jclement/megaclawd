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
	ResumeID     string
	ShellMode    bool
	MiseTools    []string
	ExtraEnv     map[string]string
}

// Start creates and starts a new megaclawd session container.
// The container persists until explicitly destroyed.
func Start(opts StartOptions) error {
	imageName := opts.Config.Image + ":" + opts.Config.Tag

	// Use a cross-platform home directory approach:
	// We pass UID/GID as 1000 on non-Linux and let the entrypoint handle user creation.
	// On Linux, we use the actual UID/GID. On Mac/Windows, Docker Desktop maps these.
	uid, gid, username := getHostUserInfo()

	// Create a per-session CLAUDE.md file on the host. This gets bind-mounted over
	// ~/.claude/CLAUDE.md inside the container, so each session gets its own copy
	// while the rest of ~/.claude/ (auth, settings) stays shared via the home volume.
	sessionDir, err := os.MkdirTemp("", "megaclawd-session-*")
	if err != nil {
		return fmt.Errorf("creating session temp dir: %w", err)
	}
	defer os.RemoveAll(sessionDir)

	claudeMdPath := sessionDir + "/CLAUDE.md"
	if opts.SystemPrompt != "" {
		if err := os.WriteFile(claudeMdPath, []byte(opts.SystemPrompt+"\n"), 0644); err != nil {
			return fmt.Errorf("writing session CLAUDE.md: %w", err)
		}
	} else {
		if err := os.WriteFile(claudeMdPath, []byte(""), 0644); err != nil {
			return fmt.Errorf("writing session CLAUDE.md: %w", err)
		}
	}

	homeDir := "/home/" + username
	platform := "linux/" + opts.Arch
	dockerArgs := []string{
		"run", "-it",
		"--platform", platform,
		"--name", opts.SessionName,
		"-v", opts.ProjectDir + ":/workspace",
		"-v", opts.Config.HomeVolume + ":" + homeDir,
		"-v", claudeMdPath + ":" + homeDir + "/.claude/CLAUDE.md",
		"-e", "DEV_UID=" + uid,
		"-e", "DEV_GID=" + gid,
		"-e", "DEV_USER=" + username,
		"-e", "TERM=" + getEnvDefault("TERM", "xterm-256color"),
		"-e", "LANG=en_US.UTF-8",
		"--hostname", "megaclawd",
		"--label", SessionLabel + "=true",
		"--label", ProjectLabel + "=" + opts.ProjectDir,
	}

	if opts.Prompt != "" {
		dockerArgs = append(dockerArgs, "-e", "MEGA_PROMPT="+opts.Prompt)
	}
	if opts.SystemPrompt != "" {
		dockerArgs = append(dockerArgs, "-e", "MEGA_SYSTEM_PROMPT="+opts.SystemPrompt)
	}
	if opts.ResumeID != "" {
		dockerArgs = append(dockerArgs, "-e", "MEGA_RESUME="+opts.ResumeID)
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

	if opts.ShellMode {
		dockerArgs = append(dockerArgs, "--shell")
	}

	cmd := exec.Command("docker", dockerArgs...)
	cmd.Stdin = os.Stdin
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr

	return cmd.Run()
}

// Attach attaches to an existing running session.
func Attach(sessionName string) error {
	// First check if the container is running
	cmd := exec.Command("docker", "inspect", "-f", "{{.State.Running}}", sessionName)
	out, err := cmd.Output()
	if err != nil {
		return fmt.Errorf("session %q not found", sessionName)
	}

	running := strings.TrimSpace(string(out))
	if running != "true" {
		// Container exists but stopped — restart it
		restartCmd := exec.Command("docker", "start", sessionName)
		if err := restartCmd.Run(); err != nil {
			return fmt.Errorf("failed to restart session: %w", err)
		}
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

// FindSessionForProject returns the name of any existing session for the given project dir.
func FindSessionForProject(projectDir string) string {
	sessions, err := ListSessions()
	if err != nil {
		return ""
	}
	for _, s := range sessions {
		if s.ProjectDir == projectDir {
			return s.Name
		}
	}
	return ""
}

// DestroySession stops and removes a session container.
func DestroySession(sessionName string) error {
	// Stop if running
	stopCmd := exec.Command("docker", "stop", sessionName)
	stopCmd.Run() // ignore error (may already be stopped)

	// Remove
	rmCmd := exec.Command("docker", "rm", sessionName)
	return rmCmd.Run()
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

// RunUsage runs the container in usage-report mode (read-only).
func RunUsage(cfg *config.Config) error {
	_, _, username := getHostUserInfo()

	imageName := cfg.Image + ":" + cfg.Tag
	cmd := exec.Command("docker",
		"run", "--rm",
		"-v", cfg.HomeVolume+":/home/"+username+":ro",
		"-e", "DEV_USER="+username,
		imageName,
		"--usage",
	)
	cmd.Stdin = os.Stdin
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	return cmd.Run()
}

func getEnvDefault(key, def string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return def
}
