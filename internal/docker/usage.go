package docker

import (
	"archive/tar"
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/jclement/megaclawd/internal/config"
)

// UsageModelData holds per-model token and cost breakdown.
type UsageModelData struct {
	Input      int64   `json:"input"`
	CacheWrite int64   `json:"cache_write"`
	CacheRead  int64   `json:"cache_read"`
	Output     int64   `json:"output"`
	Cost       float64 `json:"cost"`
}

// UsageSession holds usage data for a single Claude session.
type UsageSession struct {
	Timestamp    string                    `json:"timestamp"`
	FirstMessage string                    `json:"first_message"`
	Cost         float64                   `json:"cost"`
	Input        int64                     `json:"input"`
	CacheWrite   int64                     `json:"cache_write"`
	CacheRead    int64                     `json:"cache_read"`
	Output       int64                     `json:"output"`
	Models       map[string]UsageModelData `json:"models"`
	SessionName  string                    `json:"session_name,omitempty"`
	ProjectDir   string                    `json:"project_dir,omitempty"`
}

// sessionMeta is the JSON structure written by entrypoint.sh as .meta.json sidecars.
type sessionMeta struct {
	Session string `json:"session"`
	Project string `json:"project"`
}

// modelPricing holds per-million-token pricing for a model tier.
type modelPricing struct {
	Input      float64
	CacheWrite float64
	CacheRead  float64
	Output     float64
}

var pricing = map[string]modelPricing{
	"opus":   {15, 18.75, 1.50, 75},
	"haiku":  {0.80, 1.00, 0.08, 4},
	"sonnet": {3, 3.75, 0.30, 15},
}

// jsonlEntry represents a single line in a Claude JSONL session file.
type jsonlEntry struct {
	Type    string       `json:"type"`
	Message *jsonlMessage `json:"message,omitempty"`
	Timestamp string     `json:"timestamp,omitempty"`
}

// jsonlMessage is the message field inside a JSONL entry.
type jsonlMessage struct {
	Role    string          `json:"role,omitempty"`
	Model   string          `json:"model,omitempty"`
	Content json.RawMessage `json:"content,omitempty"`
	Usage   *jsonlUsage     `json:"usage,omitempty"`
}

// jsonlUsage holds token counts from an assistant message.
type jsonlUsage struct {
	InputTokens                int64 `json:"input_tokens"`
	CacheCreationInputTokens   int64 `json:"cache_creation_input_tokens"`
	CacheReadInputTokens       int64 `json:"cache_read_input_tokens"`
	OutputTokens               int64 `json:"output_tokens"`
}

// classifyModel returns "opus", "haiku", or "sonnet" based on the model string.
func classifyModel(model string) string {
	m := strings.ToLower(model)
	if strings.Contains(m, "opus") {
		return "opus"
	}
	if strings.Contains(m, "haiku") {
		return "haiku"
	}
	return "sonnet"
}

// calculateCost computes the dollar cost for a set of tokens at the given tier.
func calculateCost(tier string, input, cacheWrite, cacheRead, output int64) float64 {
	p, ok := pricing[tier]
	if !ok {
		p = pricing["sonnet"]
	}
	return (float64(input)*p.Input +
		float64(cacheWrite)*p.CacheWrite +
		float64(cacheRead)*p.CacheRead +
		float64(output)*p.Output) / 1_000_000
}

// extractContent normalizes the JSONL content field (string or array) and truncates to maxLen.
func extractContent(raw json.RawMessage, maxLen int) string {
	if len(raw) == 0 {
		return ""
	}

	// Try string first
	var s string
	if json.Unmarshal(raw, &s) == nil {
		return truncate(s, maxLen)
	}

	// Try array of content blocks
	var blocks []json.RawMessage
	if json.Unmarshal(raw, &blocks) != nil {
		return ""
	}

	var parts []string
	for _, block := range blocks {
		// Try as plain string
		var str string
		if json.Unmarshal(block, &str) == nil {
			parts = append(parts, str)
			continue
		}
		// Try as content block object with .text or .type=="text"
		var obj struct {
			Type string `json:"type"`
			Text string `json:"text"`
		}
		if json.Unmarshal(block, &obj) == nil && obj.Text != "" {
			parts = append(parts, obj.Text)
		}
	}

	return truncate(strings.Join(parts, " "), maxLen)
}

func truncate(s string, maxLen int) string {
	// Clean up whitespace
	s = strings.ReplaceAll(s, "\n", " ")
	s = strings.Join(strings.Fields(s), " ")
	if maxLen > 0 && len(s) > maxLen {
		return s[:maxLen-3] + "..."
	}
	return s
}

// parseSessionFiles parses a main JSONL session file and its subagent files into a UsageSession.
func parseSessionFiles(mainData []byte, subagentFiles map[string][]byte) UsageSession {
	session := UsageSession{
		Models: make(map[string]UsageModelData),
	}

	// Parse all files (main + subagents) for usage data
	allData := [][]byte{mainData}
	for _, data := range subagentFiles {
		allData = append(allData, data)
	}

	for _, data := range allData {
		for _, line := range bytes.Split(data, []byte("\n")) {
			line = bytes.TrimSpace(line)
			if len(line) == 0 {
				continue
			}
			var entry jsonlEntry
			if json.Unmarshal(line, &entry) != nil {
				continue
			}

			if entry.Type == "assistant" && entry.Message != nil && entry.Message.Usage != nil {
				tier := classifyModel(entry.Message.Model)
				u := entry.Message.Usage
				cost := calculateCost(tier, u.InputTokens, u.CacheCreationInputTokens, u.CacheReadInputTokens, u.OutputTokens)

				m := session.Models[tier]
				m.Input += u.InputTokens
				m.CacheWrite += u.CacheCreationInputTokens
				m.CacheRead += u.CacheReadInputTokens
				m.Output += u.OutputTokens
				m.Cost += cost
				session.Models[tier] = m
			}
		}
	}

	// Extract timestamp and first message from main file only
	for _, line := range bytes.Split(mainData, []byte("\n")) {
		line = bytes.TrimSpace(line)
		if len(line) == 0 {
			continue
		}
		var entry jsonlEntry
		if json.Unmarshal(line, &entry) != nil {
			continue
		}

		if entry.Type == "user" {
			if session.Timestamp == "" && entry.Timestamp != "" {
				session.Timestamp = entry.Timestamp
			}
			if session.FirstMessage == "" && entry.Message != nil && entry.Message.Role == "user" {
				session.FirstMessage = extractContent(entry.Message.Content, 80)
			}
		}

		if session.Timestamp != "" && session.FirstMessage != "" {
			break
		}
	}

	// Compute totals
	for _, m := range session.Models {
		session.Input += m.Input
		session.CacheWrite += m.CacheWrite
		session.CacheRead += m.CacheRead
		session.Output += m.Output
		session.Cost += m.Cost
	}

	return session
}

// readFilesFromTar reads a tar stream and extracts .jsonl and .meta.json files.
// Returns a map of relative path -> file contents.
func readFilesFromTar(r io.Reader) (map[string][]byte, error) {
	files := make(map[string][]byte)
	tr := tar.NewReader(r)

	for {
		hdr, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return files, fmt.Errorf("reading tar: %w", err)
		}

		if hdr.Typeflag != tar.TypeReg {
			continue
		}
		if !strings.HasSuffix(hdr.Name, ".jsonl") && !strings.HasSuffix(hdr.Name, ".meta.json") {
			continue
		}

		data, err := io.ReadAll(tr)
		if err != nil {
			return files, fmt.Errorf("reading %s from tar: %w", hdr.Name, err)
		}
		files[hdr.Name] = data
	}

	return files, nil
}

// groupAndParseSessions groups flat JSONL files by session UUID and parses each into a UsageSession.
// File layout: projects/<hash>/<uuid>.jsonl with optional projects/<hash>/<uuid>/subagents/<id>.jsonl
// Also reads <uuid>.meta.json sidecars for session name and project directory.
func groupAndParseSessions(files map[string][]byte) []UsageSession {
	type sessionGroup struct {
		mainPath  string
		mainData  []byte
		metaData  []byte
		subagents map[string][]byte
	}

	groups := make(map[string]*sessionGroup) // key: "projects/<hash>/<uuid>"

	for path, data := range files {
		// Normalize tar path (may have leading ./ or projects/ prefix)
		clean := strings.TrimPrefix(path, "./")

		parts := strings.Split(clean, "/")
		// Expected: projects/<hash>/<uuid>.jsonl       (3 parts)
		//           projects/<hash>/<uuid>.meta.json   (3 parts)
		// Or:       projects/<hash>/<uuid>/subagents/<id>.jsonl  (5 parts)

		if len(parts) >= 3 && strings.HasSuffix(parts[2], ".meta.json") {
			// Meta sidecar file
			uuid := strings.TrimSuffix(parts[2], ".meta.json")
			key := strings.Join(parts[:2], "/") + "/" + uuid
			g, ok := groups[key]
			if !ok {
				g = &sessionGroup{subagents: make(map[string][]byte)}
				groups[key] = g
			}
			g.metaData = data
		} else if len(parts) >= 3 && strings.HasSuffix(parts[2], ".jsonl") {
			// Main session file
			uuid := strings.TrimSuffix(parts[2], ".jsonl")
			key := strings.Join(parts[:2], "/") + "/" + uuid
			g, ok := groups[key]
			if !ok {
				g = &sessionGroup{subagents: make(map[string][]byte)}
				groups[key] = g
			}
			g.mainPath = path
			g.mainData = data
		} else if len(parts) >= 5 && parts[3] == "subagents" && strings.HasSuffix(parts[4], ".jsonl") {
			// Subagent file
			uuid := parts[2]
			key := strings.Join(parts[:2], "/") + "/" + uuid
			g, ok := groups[key]
			if !ok {
				g = &sessionGroup{subagents: make(map[string][]byte)}
				groups[key] = g
			}
			g.subagents[path] = data
		}
	}

	var sessions []UsageSession
	for _, g := range groups {
		if g.mainData == nil {
			continue
		}
		s := parseSessionFiles(g.mainData, g.subagents)
		if g.metaData != nil {
			var meta sessionMeta
			if json.Unmarshal(g.metaData, &meta) == nil {
				s.SessionName = meta.Session
				s.ProjectDir = meta.Project
			}
		}
		if s.Cost > 0 || s.FirstMessage != "" {
			sessions = append(sessions, s)
		}
	}

	return sessions
}

// ExtractUsageFromVolume extracts JSONL session files from the Docker home volume
// using a lightweight busybox container and parses them into UsageSessions.
func ExtractUsageFromVolume(cfg *config.Config) ([]UsageSession, error) {
	_, _, username := getHostUserInfo()
	homeDir := "/home/" + username

	// Use busybox to tar up the projects directory from the volume.
	// -C into .claude so tar paths start with "projects/<hash>/<uuid>.jsonl"
	cmd := exec.Command("docker", "run", "--rm",
		"-v", cfg.HomeVolume+":"+homeDir+":ro",
		"busybox",
		"tar", "-cf", "-", "-C", filepath.Join(homeDir, ".claude"), "projects",
	)

	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr

	if err := cmd.Run(); err != nil {
		// If the directory doesn't exist, tar will fail — that's OK, no sessions
		if strings.Contains(stderr.String(), "No such file") || strings.Contains(stderr.String(), "not found") {
			return nil, nil
		}
		return nil, fmt.Errorf("extracting session data: %w\n%s", err, stderr.String())
	}

	files, err := readFilesFromTar(&stdout)
	if err != nil {
		return nil, fmt.Errorf("parsing tar output: %w", err)
	}

	return groupAndParseSessions(files), nil
}
