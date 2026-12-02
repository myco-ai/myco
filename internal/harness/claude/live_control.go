package claude

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"io"
	"math"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/myco-ai/myco/internal/harness"
)

// A rejected, malformed or missing response makes the candidate unusable. No
// user input has been sent, so the caller can reap it and start cold safely.
func (p *liveProcess) control(parent context.Context, subtype string, fields map[string]any, timeout time.Duration) (json.RawMessage, error) {
	ctx, cancel := context.WithTimeout(parent, timeout)
	defer cancel()
	request := map[string]any{"subtype": subtype}
	for k, v := range fields {
		request[k] = v
	}
	id := "myco-" + subtype
	if _, err := p.send(ctx, map[string]any{"type": "control_request", "request_id": id, "request": request}); err != nil {
		return nil, err
	}
	for {
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-p.done:
			return nil, errLiveUnavailable
		case line, ok := <-p.lines:
			if !ok {
				return nil, errLiveUnavailable
			}
			var reply struct {
				Type     string `json:"type"`
				Response struct {
					Subtype string          `json:"subtype"`
					ID      string          `json:"request_id"`
					Body    json.RawMessage `json:"response"`
				} `json:"response"`
			}
			if json.Unmarshal(line.data, &reply) != nil || reply.Type != "control_response" || reply.Response.ID != id {
				continue
			}
			if reply.Response.Subtype != "success" {
				return nil, errLiveUnavailable
			}
			return reply.Response.Body, nil
		}
	}
}

func (p *liveProcess) applyTask(ctx context.Context, env map[string]string, timeout time.Duration) error {
	_, err := p.control(ctx, "apply_flag_settings", map[string]any{"settings": map[string]any{"env": env}}, timeout)
	return err
}

func (p *liveProcess) noMCP(ctx context.Context, timeout time.Duration) bool {
	raw, err := p.control(ctx, "mcp_status", nil, timeout)
	if err != nil {
		return false
	}
	var status struct {
		Servers json.RawMessage `json:"mcpServers"`
	}
	if json.Unmarshal(raw, &status) != nil {
		return false
	}
	var servers []json.RawMessage
	return len(status.Servers) > 0 && string(status.Servers) != "null" && json.Unmarshal(status.Servers, &servers) == nil && len(servers) == 0
}

// Usage is per-turn; USD is cumulative (including restored session history).
// Change only the USD field sent to observers, even when earlier turns had no
// observer. An absent/invalid historical baseline leaves USD unreported rather
// than charging the entire old conversation to a new task.
func (p *liveProcess) accountResult(line []byte) []byte {
	var obj map[string]json.RawMessage
	if json.Unmarshal(line, &obj) != nil {
		return line
	}
	var total float64
	raw, present := obj["total_cost_usd"]
	valid := present && string(raw) != "null" && json.Unmarshal(raw, &total) == nil && !math.IsNaN(total) && !math.IsInf(total, 0) && total >= 0
	delete(obj, "total_cost_usd")
	if valid {
		if p.cost != nil && total >= *p.cost {
			obj["total_cost_usd"], _ = json.Marshal(total - *p.cost)
		}
		p.cost = &total
	} else {
		p.cost = nil
	}
	b, err := json.Marshal(obj)
	if err != nil {
		return line
	}
	return b
}

// Modern Claude transcripts persist an explicit cost-state checkpoint. Do not
// infer dollars from token counts, a different session or project-wide counters.
func sessionCost(req harness.Request) *float64 {
	if req.SessionID == "" {
		zero := 0.0
		return &zero
	}
	if req.Fork || strings.ContainsAny(req.SessionID, "/\\*?[]") || req.SessionID == "." || req.SessionID == ".." {
		return nil
	}
	dir := configDir(req.Env)
	paths, _ := filepath.Glob(filepath.Join(dir, "projects", "*", req.SessionID+".jsonl"))
	if len(paths) != 1 {
		return nil
	}
	f, err := os.Open(paths[0])
	if err != nil {
		return nil
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return nil
	}
	// Cost checkpoints sit near the tail; limit I/O independently of history size.
	const limit = 4 << 20
	start := max(int64(0), st.Size()-limit)
	if _, err = f.Seek(start, io.SeekStart); err != nil {
		return nil
	}
	reader := bufio.NewReader(io.LimitReader(f, limit))
	if start > 0 {
		if _, err = reader.ReadBytes('\n'); err != nil {
			return nil
		}
	}
	scan := bufio.NewScanner(reader)
	scan.Buffer(make([]byte, 64<<10), limit)
	var cost *float64
	for scan.Scan() {
		if !bytes.Contains(scan.Bytes(), []byte(`"cost-state"`)) {
			continue
		}
		var state struct {
			Type    string   `json:"type"`
			Session string   `json:"sessionId"`
			Total   *float64 `json:"totalCostUSD"`
		}
		if json.Unmarshal(scan.Bytes(), &state) != nil {
			return nil
		}
		if state.Type != "cost-state" || state.Session != req.SessionID {
			continue
		}
		if state.Total == nil || *state.Total < 0 || math.IsNaN(*state.Total) || math.IsInf(*state.Total, 0) {
			return nil
		}
		cost = state.Total
	}
	if scan.Err() != nil {
		return nil
	}
	return cost
}
