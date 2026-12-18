package console

import (
	"os"
	"path/filepath"
	"slices"
	"testing"
)

func TestClaudeModelsListAliasesAndSettings(t *testing.T) {
	home := t.TempDir()
	dir := filepath.Join(home, ".claude")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	settings := `{"env":{"ANTHROPIC_DEFAULT_OPUS_MODEL":"glm-4.6","ANTHROPIC_MODEL":"opus"}}`
	if err := os.WriteFile(filepath.Join(dir, "settings.json"), []byte(settings), 0o600); err != nil {
		t.Fatal(err)
	}
	ms := claudeModels(home, map[string]string{"ANTHROPIC_SMALL_FAST_MODEL": "glm-4.5-air"})
	var ids []string
	for _, m := range ms {
		ids = append(ids, m.ID)
		if !slices.Contains(m.Efforts, "high") {
			t.Fatalf("%s has no efforts: %v", m.ID, m.Efforts)
		}
	}
	want := []string{"fable", "opus", "sonnet", "haiku", "opusplan", "glm-4.6", "glm-4.5-air"}
	if !slices.Equal(ids, want) {
		t.Fatalf("models = %v, want %v", ids, want)
	}
}

func TestParseOpenCodeModels(t *testing.T) {
	out := "Loading providers...\nanthropic/claude-sonnet-4-5\nopenai/gpt-5\n\nanthropic/claude-sonnet-4-5\nsome warning text here\n"
	ms := parseOpenCodeModels(out)
	if len(ms) != 2 || ms[0].ID != "anthropic/claude-sonnet-4-5" || ms[1].ID != "openai/gpt-5" {
		t.Fatalf("models = %+v", ms)
	}
}
