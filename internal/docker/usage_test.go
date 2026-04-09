package docker

import (
	"archive/tar"
	"bytes"
	"encoding/json"
	"testing"
)

func TestClassifyModel(t *testing.T) {
	tests := []struct {
		model string
		want  string
	}{
		{"claude-opus-4-20250514", "opus"},
		{"claude-haiku-4-20250514", "haiku"},
		{"claude-sonnet-4-20250514", "sonnet"},
		{"claude-3-5-sonnet-20241022", "sonnet"},
		{"claude-3-opus-20240229", "opus"},
		{"unknown-model", "sonnet"},
		{"", "sonnet"},
	}
	for _, tt := range tests {
		got := classifyModel(tt.model)
		if got != tt.want {
			t.Errorf("classifyModel(%q) = %q, want %q", tt.model, got, tt.want)
		}
	}
}

func TestCalculateCost(t *testing.T) {
	tests := []struct {
		name       string
		tier       string
		input      int64
		cacheWrite int64
		cacheRead  int64
		output     int64
		wantCost   float64
	}{
		{
			name:     "1M opus input tokens",
			tier:     "opus",
			input:    1_000_000,
			wantCost: 15.0,
		},
		{
			name:     "1M opus output tokens",
			tier:     "opus",
			output:   1_000_000,
			wantCost: 75.0,
		},
		{
			name:     "1M haiku input tokens",
			tier:     "haiku",
			input:    1_000_000,
			wantCost: 0.80,
		},
		{
			name:     "1M sonnet input tokens",
			tier:     "sonnet",
			input:    1_000_000,
			wantCost: 3.0,
		},
		{
			name:       "mixed opus tokens",
			tier:       "opus",
			input:      500_000,
			cacheWrite: 200_000,
			cacheRead:  100_000,
			output:     50_000,
			wantCost:   (500_000*15.0 + 200_000*18.75 + 100_000*1.50 + 50_000*75.0) / 1_000_000,
		},
		{
			name:     "unknown tier uses sonnet pricing",
			tier:     "unknown",
			input:    1_000_000,
			wantCost: 3.0,
		},
		{
			name:     "zero tokens",
			tier:     "opus",
			wantCost: 0.0,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := calculateCost(tt.tier, tt.input, tt.cacheWrite, tt.cacheRead, tt.output)
			if diff := got - tt.wantCost; diff > 0.001 || diff < -0.001 {
				t.Errorf("calculateCost(%q, %d, %d, %d, %d) = %f, want %f",
					tt.tier, tt.input, tt.cacheWrite, tt.cacheRead, tt.output, got, tt.wantCost)
			}
		})
	}
}

func TestExtractContent_String(t *testing.T) {
	raw := json.RawMessage(`"Hello, this is a test message"`)
	got := extractContent(raw, 80)
	if got != "Hello, this is a test message" {
		t.Errorf("extractContent string = %q, want %q", got, "Hello, this is a test message")
	}
}

func TestExtractContent_Array(t *testing.T) {
	raw := json.RawMessage(`[{"type": "text", "text": "First part"}, {"type": "text", "text": "Second part"}]`)
	got := extractContent(raw, 80)
	if got != "First part Second part" {
		t.Errorf("extractContent array = %q, want %q", got, "First part Second part")
	}
}

func TestExtractContent_Truncation(t *testing.T) {
	raw := json.RawMessage(`"This is a very long message that should be truncated because it exceeds the maximum length limit"`)
	got := extractContent(raw, 30)
	// maxLen=30, so s[:27] + "..." = 30 chars
	want := "This is a very long message..."
	if got != want {
		t.Errorf("extractContent truncated = %q, want %q", got, want)
	}
	if len(got) > 30 {
		t.Errorf("extractContent result length %d exceeds maxLen 30", len(got))
	}
}

func TestExtractContent_Empty(t *testing.T) {
	got := extractContent(nil, 80)
	if got != "" {
		t.Errorf("extractContent nil = %q, want empty", got)
	}

	got = extractContent(json.RawMessage(""), 80)
	if got != "" {
		t.Errorf("extractContent empty = %q, want empty", got)
	}
}

func TestParseSessionFiles(t *testing.T) {
	lines := []string{
		`{"type":"user","timestamp":"2025-01-15T10:30:00Z","message":{"role":"user","content":"Fix the bug in auth"}}`,
		`{"type":"assistant","message":{"role":"assistant","model":"claude-sonnet-4-20250514","content":"I'll fix that","usage":{"input_tokens":1000,"cache_creation_input_tokens":500,"cache_read_input_tokens":200,"output_tokens":300}}}`,
		`{"type":"user","timestamp":"2025-01-15T10:31:00Z","message":{"role":"user","content":"Thanks"}}`,
		`{"type":"assistant","message":{"role":"assistant","model":"claude-sonnet-4-20250514","content":"Done","usage":{"input_tokens":800,"cache_creation_input_tokens":0,"cache_read_input_tokens":600,"output_tokens":200}}}`,
	}
	mainData := []byte(joinLines(lines))

	session := parseSessionFiles(mainData, nil)

	if session.Timestamp != "2025-01-15T10:30:00Z" {
		t.Errorf("Timestamp = %q, want %q", session.Timestamp, "2025-01-15T10:30:00Z")
	}
	if session.FirstMessage != "Fix the bug in auth" {
		t.Errorf("FirstMessage = %q, want %q", session.FirstMessage, "Fix the bug in auth")
	}

	sonnet, ok := session.Models["sonnet"]
	if !ok {
		t.Fatal("expected sonnet model data")
	}
	if sonnet.Input != 1800 {
		t.Errorf("sonnet Input = %d, want 1800", sonnet.Input)
	}
	if sonnet.CacheWrite != 500 {
		t.Errorf("sonnet CacheWrite = %d, want 500", sonnet.CacheWrite)
	}
	if sonnet.CacheRead != 800 {
		t.Errorf("sonnet CacheRead = %d, want 800", sonnet.CacheRead)
	}
	if sonnet.Output != 500 {
		t.Errorf("sonnet Output = %d, want 500", sonnet.Output)
	}

	if session.Input != 1800 || session.Output != 500 {
		t.Errorf("totals wrong: Input=%d Output=%d", session.Input, session.Output)
	}
}

func TestParseSessionFiles_WithSubagents(t *testing.T) {
	mainLines := []string{
		`{"type":"user","timestamp":"2025-01-15T10:30:00Z","message":{"role":"user","content":"Do something"}}`,
		`{"type":"assistant","message":{"role":"assistant","model":"claude-sonnet-4-20250514","content":"OK","usage":{"input_tokens":1000,"cache_creation_input_tokens":0,"cache_read_input_tokens":0,"output_tokens":200}}}`,
	}
	subLines := []string{
		`{"type":"assistant","message":{"role":"assistant","model":"claude-haiku-4-20250514","content":"sub result","usage":{"input_tokens":500,"cache_creation_input_tokens":0,"cache_read_input_tokens":0,"output_tokens":100}}}`,
	}

	mainData := []byte(joinLines(mainLines))
	subData := map[string][]byte{
		"sub1.jsonl": []byte(joinLines(subLines)),
	}

	session := parseSessionFiles(mainData, subData)

	if _, ok := session.Models["sonnet"]; !ok {
		t.Error("expected sonnet model data from main file")
	}
	if _, ok := session.Models["haiku"]; !ok {
		t.Error("expected haiku model data from subagent file")
	}

	if session.Input != 1500 {
		t.Errorf("total Input = %d, want 1500", session.Input)
	}
	if session.Output != 300 {
		t.Errorf("total Output = %d, want 300", session.Output)
	}
}

func TestGroupAndParseSessions(t *testing.T) {
	files := map[string][]byte{
		"projects/abc123/uuid-1111.jsonl": []byte(
			`{"type":"user","timestamp":"2025-01-15T10:30:00Z","message":{"role":"user","content":"Session 1"}}` + "\n" +
				`{"type":"assistant","message":{"role":"assistant","model":"claude-sonnet-4-20250514","content":"OK","usage":{"input_tokens":1000,"cache_creation_input_tokens":0,"cache_read_input_tokens":0,"output_tokens":200}}}`,
		),
		"projects/abc123/uuid-2222.jsonl": []byte(
			`{"type":"user","timestamp":"2025-01-16T10:30:00Z","message":{"role":"user","content":"Session 2"}}` + "\n" +
				`{"type":"assistant","message":{"role":"assistant","model":"claude-opus-4-20250514","content":"Done","usage":{"input_tokens":2000,"cache_creation_input_tokens":0,"cache_read_input_tokens":0,"output_tokens":400}}}`,
		),
		"projects/abc123/uuid-2222/subagents/sub1.jsonl": []byte(
			`{"type":"assistant","message":{"role":"assistant","model":"claude-haiku-4-20250514","content":"sub","usage":{"input_tokens":300,"cache_creation_input_tokens":0,"cache_read_input_tokens":0,"output_tokens":50}}}`,
		),
	}

	sessions := groupAndParseSessions(files)

	if len(sessions) != 2 {
		t.Fatalf("expected 2 sessions, got %d", len(sessions))
	}

	// Find session 2 (with subagent)
	var session2 *UsageSession
	for i := range sessions {
		if sessions[i].FirstMessage == "Session 2" {
			session2 = &sessions[i]
			break
		}
	}
	if session2 == nil {
		t.Fatal("could not find Session 2")
	}

	if _, ok := session2.Models["opus"]; !ok {
		t.Error("Session 2 should have opus model data")
	}
	if _, ok := session2.Models["haiku"]; !ok {
		t.Error("Session 2 should have haiku model data from subagent")
	}
}

func TestReadFilesFromTar(t *testing.T) {
	// Build an in-memory tar archive
	var buf bytes.Buffer
	tw := tar.NewWriter(&buf)

	addFile := func(name string, content []byte) {
		hdr := &tar.Header{
			Name: name,
			Mode: 0644,
			Size: int64(len(content)),
		}
		if err := tw.WriteHeader(hdr); err != nil {
			t.Fatal(err)
		}
		if _, err := tw.Write(content); err != nil {
			t.Fatal(err)
		}
	}

	addFile("projects/abc/session1.jsonl", []byte(`{"type":"user"}`))
	addFile("projects/abc/session1.meta.json", []byte(`{"session":"mc-test","project":"/home/user/myproject"}`))
	addFile("projects/abc/session2.jsonl", []byte(`{"type":"assistant"}`))
	addFile("projects/abc/readme.txt", []byte("not a jsonl file"))
	addFile("projects/abc/session1/subagents/sub.jsonl", []byte(`{"type":"assistant"}`))

	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}

	files, err := readFilesFromTar(&buf)
	if err != nil {
		t.Fatalf("readFilesFromTar error: %v", err)
	}

	// Should have .jsonl files (3) + .meta.json (1) = 4 total, not the .txt
	if len(files) != 4 {
		t.Errorf("expected 4 files, got %d", len(files))
		for k := range files {
			t.Logf("  got: %s", k)
		}
	}

	if _, ok := files["projects/abc/readme.txt"]; ok {
		t.Error("should not include .txt files")
	}
	if _, ok := files["projects/abc/session1.jsonl"]; !ok {
		t.Error("should include session1.jsonl")
	}
	if _, ok := files["projects/abc/session1.meta.json"]; !ok {
		t.Error("should include session1.meta.json")
	}
	if _, ok := files["projects/abc/session1/subagents/sub.jsonl"]; !ok {
		t.Error("should include subagent jsonl")
	}
}

func TestGroupAndParseSessions_WithMeta(t *testing.T) {
	files := map[string][]byte{
		"projects/abc123/uuid-1111.jsonl": []byte(
			`{"type":"user","timestamp":"2025-01-15T10:30:00Z","message":{"role":"user","content":"Session 1"}}` + "\n" +
				`{"type":"assistant","message":{"role":"assistant","model":"claude-sonnet-4-20250514","content":"OK","usage":{"input_tokens":1000,"cache_creation_input_tokens":0,"cache_read_input_tokens":0,"output_tokens":200}}}`,
		),
		"projects/abc123/uuid-1111.meta.json": []byte(
			`{"session":"mc-myproject-bold-wolf","project":"/Users/jsc/Developer/myproject"}`,
		),
	}

	sessions := groupAndParseSessions(files)

	if len(sessions) != 1 {
		t.Fatalf("expected 1 session, got %d", len(sessions))
	}

	s := sessions[0]
	if s.SessionName != "mc-myproject-bold-wolf" {
		t.Errorf("SessionName = %q, want %q", s.SessionName, "mc-myproject-bold-wolf")
	}
	if s.ProjectDir != "/Users/jsc/Developer/myproject" {
		t.Errorf("ProjectDir = %q, want %q", s.ProjectDir, "/Users/jsc/Developer/myproject")
	}
}

func joinLines(lines []string) string {
	return joinStrings(lines, "\n")
}

func joinStrings(ss []string, sep string) string {
	result := ""
	for i, s := range ss {
		if i > 0 {
			result += sep
		}
		result += s
	}
	return result
}
