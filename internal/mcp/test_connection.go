package mcp

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"os/exec"
	"strings"
	"time"
)

var ErrTest = errors.New("MCP connection test failed; check this computer's connection and sign-in")

func rpc(method string, id int, params any) map[string]any {
	v := map[string]any{"jsonrpc": "2.0", "method": method}
	if id > 0 {
		v["id"] = id
	}
	if params != nil {
		v["params"] = params
	}
	return v
}

// Test only initializes and lists tools. It never invokes a tool, nor returns
// tool descriptions, remote errors or other potentially sensitive contents.
func (m *Manager) Test(ctx context.Context, s Server) (int, error) {
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	init := rpc("initialize", 1, map[string]any{"protocolVersion": "2025-06-18", "capabilities": map[string]any{}, "clientInfo": map[string]string{"name": "myco", "version": "1"}})
	var call func(map[string]any) (json.RawMessage, error)
	if s.Definition.Transport == "http" {
		session := ""
		call = func(payload map[string]any) (json.RawMessage, error) {
			b, _ := json.Marshal(payload)
			req, e := http.NewRequestWithContext(ctx, "POST", s.Definition.URL, bytes.NewReader(b))
			if e != nil {
				return nil, ErrTest
			}
			req.Header.Set("Content-Type", "application/json")
			req.Header.Set("Accept", "application/json, text/event-stream")
			req.Header.Set("MCP-Protocol-Version", "2025-06-18")
			for k, v := range s.Headers {
				req.Header.Set(k, v)
			}
			if session != "" {
				req.Header.Set("Mcp-Session-Id", session)
			}
			resp, e := m.HTTP.Do(req)
			if e != nil {
				return nil, ErrTest
			}
			defer resp.Body.Close()
			if resp.StatusCode < 200 || resp.StatusCode >= 300 {
				return nil, ErrTest
			}
			if v := resp.Header.Get("Mcp-Session-Id"); v != "" {
				session = v
			}
			if _, notification := payload["id"]; !notification {
				return nil, nil
			}
			if strings.Contains(resp.Header.Get("Content-Type"), "text/event-stream") {
				sc := bufio.NewScanner(io.LimitReader(resp.Body, 1<<20))
				sc.Buffer(make([]byte, 4096), 1<<20)
				for sc.Scan() {
					if data, ok := strings.CutPrefix(sc.Text(), "data:"); ok {
						if b, e := rpcResult([]byte(strings.TrimSpace(data)), payload["id"]); e == nil {
							return b, nil
						}
					}
				}
				return nil, ErrTest
			}
			b, e = io.ReadAll(io.LimitReader(resp.Body, 1<<20+1))
			if e != nil || len(b) > 1<<20 {
				return nil, ErrTest
			}
			return rpcResult(b, payload["id"])
		}
	} else {
		cmd := exec.CommandContext(ctx, s.Definition.Command, s.Definition.Args...)
		cmd.Env = append([]string{}, os.Environ()...)
		for k, v := range s.Env {
			cmd.Env = append(cmd.Env, k+"="+v)
		}
		cmd.Stderr = io.Discard
		input, e := cmd.StdinPipe()
		if e != nil {
			return 0, ErrTest
		}
		output, e := cmd.StdoutPipe()
		if e != nil {
			return 0, ErrTest
		}
		if cmd.Start() != nil {
			return 0, ErrTest
		}
		defer func() { input.Close(); _ = cmd.Process.Kill(); _ = cmd.Wait() }()
		sc := bufio.NewScanner(output)
		sc.Buffer(make([]byte, 4096), 1<<20)
		call = func(payload map[string]any) (json.RawMessage, error) {
			b, _ := json.Marshal(payload)
			b = append(b, '\n')
			if _, e := input.Write(b); e != nil {
				return nil, ErrTest
			}
			id, ok := payload["id"]
			if !ok {
				return nil, nil
			}
			for n := 0; n < 128 && sc.Scan(); n++ {
				if out, e := rpcResult(sc.Bytes(), id); e == nil {
					return out, nil
				}
			}
			return nil, ErrTest
		}
	}
	if _, e := call(init); e != nil {
		return 0, ErrTest
	}
	if _, e := call(rpc("notifications/initialized", 0, nil)); e != nil {
		return 0, ErrTest
	}
	result, e := call(rpc("tools/list", 2, map[string]any{}))
	if e != nil {
		return 0, ErrTest
	}
	var list struct {
		Tools      []json.RawMessage `json:"tools"`
		NextCursor string            `json:"nextCursor"`
	}
	if json.Unmarshal(result, &list) != nil || list.Tools == nil {
		return 0, ErrTest
	}
	count := len(list.Tools)
	for page := 0; list.NextCursor != ""; page++ {
		if page >= 20 {
			return 0, ErrTest
		}
		result, e = call(rpc("tools/list", page+3, map[string]any{"cursor": list.NextCursor}))
		list = struct {
			Tools      []json.RawMessage `json:"tools"`
			NextCursor string            `json:"nextCursor"`
		}{}
		if e != nil || json.Unmarshal(result, &list) != nil || list.Tools == nil {
			return 0, ErrTest
		}
		count += len(list.Tools)
	}
	return count, nil
}
func rpcResult(raw []byte, id any) (json.RawMessage, error) {
	var v struct {
		ID     json.RawMessage `json:"id"`
		Result json.RawMessage `json:"result"`
		Error  json.RawMessage `json:"error"`
	}
	want, _ := json.Marshal(id)
	if json.Unmarshal(raw, &v) != nil || string(v.ID) != string(want) || len(v.Error) > 0 && string(v.Error) != "null" || len(v.Result) == 0 {
		return nil, ErrTest
	}
	return v.Result, nil
}
