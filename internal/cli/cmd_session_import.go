package cli

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	. "github.com/myco-ai/myco/internal/cli/cmdkit"
	"github.com/myco-ai/myco/internal/sessionimport"
)

func sessionCommands() *Command {
	imp := &Command{Name: "import", Summary: "List or import local coding-app conversations through myco join", Mutating: true,
		Examples: []string{"myco session import --from t3code --list", "myco session import --from t3code --ids statev2.sqlite:thread-1:native-id --fork --dry-run"},
		Flags:    []Flag{{Name: "from", Kind: Enum, Values: []string{"t3code", "orca"}, Required: true, Help: "App to read without changing it"}, {Name: "list", Kind: Bool, Help: "Only list conversations; no hub or account settings are changed"}, {Name: "ids", Kind: List, Help: "Conversation IDs from --list (comma-separated)"}, {Name: "fork", Kind: Bool, Help: "Join copies using the existing Claude Code/Codex fork path"}, {Name: "path", Kind: String, Help: "Explicit source SQLite database for a custom data directory"}},
		Run:      handler(importConversations),
	}
	return (&Command{Name: "session", Summary: "Local coding conversations"}).Add(imp)
}

func importConversations(e *env) error {
	from := e.in.String("from")
	home := e.in.Getenv("HOME")
	if home == "" {
		home, _ = os.UserHomeDir()
	}
	var stores []sessionimport.Store
	if path := e.in.String("path"); path != "" {
		abs, err := filepath.Abs(path)
		if err != nil {
			return err
		}
		stores = []sessionimport.Store{{Source: from, Path: abs}}
	} else {
		for _, s := range sessionimport.Discover(home) {
			if s.Source == from {
				stores = append(stores, s)
			}
		}
	}
	if from == "orca" {
		_, err := sessionimport.Read(e.in.Ctx, from, "")
		return errorf("unsupported_source", ExitUsage, "use local session discovery for Claude Code or Codex instead", "%v", err)
	}
	conversations := []sessionimport.Conversation{}
	for _, s := range stores {
		rows, err := sessionimport.Read(e.in.Ctx, from, s.Path)
		if err != nil {
			return errorf("source_unavailable", ExitUsage, "close the source app and retry; use --path for a custom database", "%v", err)
		}
		for i := range rows {
			sessionimport.CheckLocal(&rows[i], home, e.in.Getenv)
		}
		conversations = append(conversations, rows...)
	}
	ids := e.in.List("ids")
	if e.in.Bool("list") || len(ids) == 0 && e.in.Bool("dry-run") {
		return e.p.Print(map[string]any{"source": from, "conversations": conversations}, nil)
	}
	if len(ids) == 0 {
		return errorf("invalid_argument", ExitUsage, "run --list, then pass --ids with the conversations to import", "no conversations selected")
	}
	selected := []sessionimport.Conversation{}
	seen := map[string]bool{}
	for _, id := range ids {
		if seen[id] {
			continue
		}
		seen[id] = true
		found := false
		for _, c := range conversations {
			if c.ID != id {
				continue
			}
			found = true
			if c.Unsupported != "" {
				return errorf("unsupported_session", ExitUsage, "choose a supported local conversation from --list", "cannot import %s: %s", id, c.Unsupported)
			}
			selected = append(selected, c)
			break
		}
		if !found {
			return errorf("not_found", ExitNotFound, "run --list again and use its current IDs", "conversation %s was not found", id)
		}
	}
	// Validate the complete selection before any enrollment. Dry-run never opens
	// a CLI, forks transcripts, writes profiles, or contacts a hub.
	if e.in.Bool("dry-run") {
		return e.dryRun(map[string]any{"action": "session_import", "source": from, "fork": e.in.Bool("fork"), "conversations": selected, "warning": "Close these conversations in the source app before resuming, or use --fork."})
	}
	if !e.in.Bool("fork") {
		fmt.Fprintln(e.in.Stderr, "Close the selected conversations in the source app before resuming them in myco, or use --fork.")
	}
	results := []map[string]any{}
	for _, c := range selected {
		values := map[string][]string{"harness": {c.Harness}, "session-id": {c.SessionID}, "workdir": {c.Workdir}, "display-name": {sessionimport.DisplayName(c.Title)}, "no-memory": {"true"}, "format": {"json"}}
		if e.in.Bool("fork") {
			values["fork"] = []string{"true"}
		}
		if e.in.String("hub") != "" {
			values["hub"] = []string{e.in.String("hub")}
		}
		// Agent profiles belong to the imported session, never the invoking agent.
		getenv := func(k string) string {
			switch k {
			case "MYCO_CONFIG", "MYCO_AGENT", "MYCO_TOKEN", "MYCO_MESSAGE_ID", "MYCO_SESSION_ID", "MYCO_ENROLL_TOKEN", "CLAUDE_CODE_SESSION_ID", "CLAUDE_CODE_REMOTE_SESSION_ID", "CODEX_THREAD_ID", "CLAUDECODE":
				return ""
			}
			return e.in.Getenv(k)
		}
		var out bytes.Buffer
		cmd := joinCommand()
		in := NewInvocation(e.in.Ctx, cmd, values, nil, strings.NewReader(""), &out, e.in.Stderr, getenv)
		err := cmd.Run(in)
		result := map[string]any{"id": c.ID}
		if err != nil {
			result["error"] = toError(err, "myco join")
			results = append(results, result)
			_ = e.p.Print(map[string]any{"results": results, "partial": true}, nil)
			return err
		}
		var joined struct {
			Agent struct {
				Name string `json:"name"`
			} `json:"agent"`
			Created bool `json:"created"`
		}
		if json.Unmarshal(out.Bytes(), &joined) != nil || joined.Agent.Name == "" {
			return fmt.Errorf("unexpected join result for %s", c.ID)
		}
		result["agent"], result["created"] = joined.Agent.Name, joined.Created
		results = append(results, result)
	}
	return e.p.Print(map[string]any{"results": results}, func(w io.Writer) {
		for _, r := range results {
			fmt.Fprintf(w, "Imported %s as %s\n", r["id"], r["agent"])
		}
	})
}
