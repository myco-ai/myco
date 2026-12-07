package machinenode

import (
	"context"
	"encoding/json"
	"os"

	"github.com/myco-ai/myco/internal/api"
	"github.com/myco-ai/myco/internal/config"
	"github.com/myco-ai/myco/internal/harness"
)

func (n *Node) allowDirs(ctx context.Context, req harness.Request, add []string) api.SpawnResult {
	if req.From != AdminSender {
		return denied("only the computer's owner may allow folders")
	}
	if n.Deps.SetDirs == nil || n.Deps.DirsOwner == nil {
		return denied("this runner does not support allowing folders")
	}
	if len(add) == 0 || len(add) > 20 {
		return api.SpawnResult{CLI: api.DirsCLI, Error: "name between 1 and 20 folders to allow; only add is supported"}
	}
	clean := make([]string, len(add))
	for i, dir := range add {
		d, err := config.CleanSpawnDir(dir)
		if err != nil {
			return api.SpawnResult{CLI: api.DirsCLI, Error: err.Error()}
		}
		st, err := os.Stat(config.ExpandDir(d, n.Policy.Home))
		if err != nil || !st.IsDir() {
			return api.SpawnResult{CLI: api.DirsCLI, Error: "folder " + d + " does not exist on this computer"}
		}
		clean[i] = d
	}
	// The hub checked its owner; this computer checks it is the owner it
	// accepted, so an administrator's transfer on the hub alone cannot
	// widen it.
	if err := n.Deps.DirsOwner(ctx); err != nil {
		return denied("%s", err.Error())
	}
	v, err := n.Deps.SetDirs(clean)
	if err != nil {
		return api.SpawnResult{CLI: api.DirsCLI, Error: "allowing folders failed: " + err.Error()}
	}
	n.Policy.Dirs = append([]string(nil), v.Dirs...)
	v.Via = "node"
	b, _ := json.Marshal(v)
	return api.SpawnResult{CLI: api.DirsCLI, Dirs: &v, Reply: string(b)}
}
