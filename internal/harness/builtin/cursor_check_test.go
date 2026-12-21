package builtin

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/myco-ai/myco/internal/harness"
	"github.com/myco-ai/myco/internal/testutil"
)

func TestCursorCheckRejectsGrokAlias(t *testing.T) {
	testutil.NeedsPOSIXShell(t)
	for _, version := range []string{
		"grok 2.0.25 (d45bc0d81417, public 1.0.112) [unified]",
		"Grok 2.0.21 (87734434fd21, public 1.0.112) [unified]",
		"Cursor Agent 1.2.3",
		"2026.12.01-abcdef",
	} {
		t.Run(version, func(t *testing.T) {
			testutil.SetHome(t, t.TempDir())
			bin := t.TempDir()
			t.Setenv("PATH", bin)
			for _, name := range []string{"cursor-agent", "grok"} {
				out := version
				if name == "grok" {
					out = "grok 2.0.25 (d45bc0d81417, public 1.0.112) [unified]"
				}
				if err := os.WriteFile(filepath.Join(bin, name), []byte("#!/bin/sh\nprintf '%s\\n' '"+out+"'\n"), 0o755); err != nil {
					t.Fatal(err)
				}
			}
			for _, legacy := range []bool{false, true} {
				opts := harness.Options{}
				if legacy {
					opts.Template = &harness.TemplateSpec{}
					// The legacy template retains its configured binary.
					opts.Binary = filepath.Join(bin, "cursor-agent")
				}
				h, err := Registry().New("cursor", opts)
				if err != nil {
					t.Fatal(err)
				}
				c := h.(harness.Checker).Check(t.Context())
				grokAlias := strings.HasPrefix(strings.ToLower(version), "grok ")
				if (c.Error != "") != grokAlias || c.Version != version || c.Path != filepath.Join(bin, "cursor-agent") {
					t.Fatalf("legacy=%t: cursor check = %+v", legacy, c)
				}
				if grokAlias && !strings.Contains(c.Error, "Grok, not Cursor") {
					t.Fatalf("missing identity explanation: %+v", c)
				}
			}
			h, err := Registry().New("grok", harness.Options{})
			if err != nil {
				t.Fatal(err)
			}
			if c := h.(harness.Checker).Check(t.Context()); c.Error != "" || !strings.HasPrefix(c.Version, "grok 2.0.25") {
				t.Fatalf("Grok detection changed: %+v", c)
			}
		})
	}
}
