// Package t3code reads frozen copies of T3 Code's conversation metadata.
// Schemas: pingdotgg/t3code migrations 004, 005 and 055 (05bd8e5c),
// and orchestrationV2 ProviderThread.nativeThreadRef (46f558a4).
package t3code

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/myco-ai/myco/internal/sessionimport/source"
)

var nativeID = regexp.MustCompile(`^[A-Za-z0-9_-]{1,128}$`)

func Discover(home string) []source.Store {
	var out []source.Store
	for _, name := range []string{"statev2.sqlite", "state.sqlite"} {
		p := filepath.Join(home, ".t3", "userdata", name)
		if st, e := os.Stat(p); e == nil && st.Mode().IsRegular() {
			out = append(out, source.Store{Source: "t3code", Path: p})
		}
	}
	return out
}

func Read(ctx context.Context, path string) ([]source.Conversation, error) {
	db, clean, err := source.Snapshot(ctx, path)
	if err != nil {
		return nil, err
	}
	defer clean()
	var rows *sql.Rows
	v2 := source.Columns(ctx, db, "orchestration_v2_projection_threads")
	if v2 {
		if !source.Columns(ctx, db, "orchestration_v2_projection_threads", "thread_id", "title", "project_id", "payload_json", "active_provider_thread_id", "updated_at", "deleted_at") || !source.Columns(ctx, db, "orchestration_v2_projection_provider_threads", "provider_thread_id", "provider_session_id", "provider", "payload_json") || !source.Columns(ctx, db, "orchestration_v2_projection_provider_sessions", "provider_session_id", "payload_json") || !source.Columns(ctx, db, "projection_projects", "project_id", "workspace_root") {
			return nil, unknown()
		}
		rows, err = db.QueryContext(ctx, `SELECT t.thread_id,t.title,COALESCE(p.provider,''),COALESCE(p.payload_json,'{}'),COALESCE(s.payload_json,'{}'),COALESCE(j.workspace_root,''),t.payload_json,t.updated_at FROM orchestration_v2_projection_threads t LEFT JOIN orchestration_v2_projection_provider_threads p ON p.provider_thread_id=t.active_provider_thread_id LEFT JOIN orchestration_v2_projection_provider_sessions s ON s.provider_session_id=p.provider_session_id LEFT JOIN projection_projects j ON j.project_id=t.project_id WHERE t.deleted_at IS NULL ORDER BY t.updated_at DESC LIMIT 2000`)
	} else {
		if !source.Columns(ctx, db, "projection_threads", "thread_id", "title", "project_id", "worktree_path", "updated_at", "deleted_at") || !source.Columns(ctx, db, "projection_projects", "project_id", "workspace_root") || !source.Columns(ctx, db, "provider_session_runtime", "thread_id", "provider_name", "resume_cursor_json", "runtime_payload_json", "last_seen_at") {
			return nil, unknown()
		}
		rows, err = db.QueryContext(ctx, `SELECT t.thread_id,t.title,COALESCE(r.provider_name,''),COALESCE(r.resume_cursor_json,'{}'),COALESCE(r.runtime_payload_json,'{}'),COALESCE(NULLIF(t.worktree_path,''),j.workspace_root,''),'{}',MAX(t.updated_at,COALESCE(r.last_seen_at,'')) FROM projection_threads t LEFT JOIN provider_session_runtime r ON r.thread_id=t.thread_id LEFT JOIN projection_projects j ON j.project_id=t.project_id WHERE t.deleted_at IS NULL ORDER BY t.updated_at DESC LIMIT 2000`)
	}
	if err != nil {
		return nil, unknown()
	}
	defer rows.Close()
	out := []source.Conversation{}
	for rows.Next() {
		var id, title, provider, ref, runtime, cwd, thread, at string
		if rows.Scan(&id, &title, &provider, &ref, &runtime, &cwd, &thread, &at) != nil {
			return nil, unknown()
		}
		c := source.Conversation{ID: filepath.Base(path) + ":" + id, Source: "t3code", Title: strings.Join(strings.Fields(title), " "), Provider: provider, Workdir: cwd}
		var payload struct {
			Cwd    string `json:"cwd"`
			Driver string `json:"driver"`
		}
		var ptr struct {
			Driver          string `json:"driver"`
			SessionID       string `json:"sessionId"`
			ThreadID        string `json:"threadId"`
			NativeThreadRef *struct {
				Driver   string `json:"driver"`
				NativeID string `json:"nativeId"`
				Strength string `json:"strength"`
			} `json:"nativeThreadRef"`
		}
		var th struct {
			WorktreePath string `json:"worktreePath"`
		}
		malformed := json.Unmarshal([]byte(ref), &ptr) != nil || json.Unmarshal([]byte(runtime), &payload) != nil || json.Unmarshal([]byte(thread), &th) != nil
		if v2 {
			if ptr.Driver != "" {
				provider = ptr.Driver
			}
			if ptr.NativeThreadRef != nil && ptr.NativeThreadRef.Strength == "strong" && ptr.NativeThreadRef.Driver == provider {
				c.SessionID = ptr.NativeThreadRef.NativeID
			}
			if payload.Cwd != "" {
				c.Workdir = payload.Cwd
			} else if th.WorktreePath != "" {
				c.Workdir = th.WorktreePath
			}
		} else {
			if provider == "codex" {
				c.SessionID = ptr.ThreadID
			} else if provider == "claude" || provider == "claude-code" || provider == "claudeAgent" {
				c.SessionID = ptr.SessionID
			}
		}
		c.ID += ":" + c.SessionID
		c.Provider = provider
		switch provider {
		case "codex":
			c.Harness = "codex"
		case "claude", "claude-code", "claudeAgent":
			c.Harness = "claude"
		default:
			c.Unsupported = "This provider does not have a verified myco session importer."
		}
		if c.Unsupported == "" && (malformed || c.SessionID == "" || !nativeID.MatchString(c.SessionID) || strings.HasPrefix(c.SessionID, "-")) {
			c.Unsupported = "No verified native CLI session ID; this may be a migrated transcript or an unknown runtime layout."
		}
		if c.Unsupported == "" && (!filepath.IsAbs(c.Workdir) || strings.ContainsAny(c.Workdir, "\x00\r\n")) {
			c.Unsupported = "No local absolute working folder."
		}
		if c.Unsupported == "" {
			if st, e := os.Stat(c.Workdir); e != nil || !st.IsDir() {
				c.Unsupported = "The conversation's working folder is not available on this computer."
			}
		}
		c.LastActive, err = time.Parse(time.RFC3339Nano, at)
		if err != nil && c.Unsupported == "" {
			c.Unsupported = "Unrecognized last activity timestamp."
		}
		c.Forkable = c.Unsupported == "" && (c.Harness == "codex" || c.Harness == "claude")
		out = append(out, c)
	}
	return out, rows.Err()
}
func unknown() error {
	return fmt.Errorf("unknown t3code database layout; no source data was changed (supported: projection_threads/runtime and orchestration_v2 native thread references)")
}
