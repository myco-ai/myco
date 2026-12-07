package cli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"github.com/myco-ai/myco/internal/api"
	"github.com/myco-ai/myco/internal/client"
	"github.com/myco-ai/myco/internal/config"
	"github.com/myco-ai/myco/internal/osutil"
	"github.com/myco-ai/myco/internal/provider"
)

// Applying and acknowledging share a local lock across concurrent sessions.
// A lost ack is retried without reinstalling an older secret over local edits.
func remoteProviderApplier(path string, c *client.Client) func(context.Context, api.RunSettings) error {
	var mu sync.Mutex
	return func(ctx context.Context, rs api.RunSettings) error {
		mu.Lock()
		defer mu.Unlock()
		cfg, err := config.Load(path)
		if err != nil {
			return err
		}
		if cfg.Runner.ProviderApplied != "" && c != nil {
			if err := providerOwnerCurrent(ctx, c, path, cfg); err != nil {
				return err
			}
		}
		if rs.Provider == nil && rs.ProviderEncrypted == nil && rs.ProviderHub == nil {
			return nil
		}
		if rs.Provider == nil {
			return fmt.Errorf("provider selection missing")
		}
		ref := *rs.Provider
		if ref == "custom" && rs.ProviderHub != nil {
			// Kept by the hub for this agent (i119): fetched, once applied
			// acknowledged, and from then on only here.
			p := rs.ProviderHub
			if cfg.Runner.ProviderApplied != p.ID {
				owner, err := ownerSealed(ctx, c, p.From)
				if err != nil {
					return fmt.Errorf("provider settings refused: %v", err)
				}
				got, err := c.ProviderMaterial(ctx, p.ID, "")
				if err != nil {
					return fmt.Errorf("cannot fetch provider settings: %v", err)
				}
				if got.ID != p.ID || got.From != p.From {
					return fmt.Errorf("provider settings refused: not the ones set")
				}
				m := provider.Manual{BaseURL: got.BaseURL, APIKey: got.APIKey, Model: got.Model, WireAPI: got.WireAPI, SmallModel: got.SmallModel}
				if err := applyManual(path, cfg, m, p.ID, owner); err != nil {
					return err
				}
			}
			return c.AckProvider(ctx, p.ID)
		}
		if ref == "custom" {
			p := rs.ProviderEncrypted
			if p == nil {
				return nil
			} // Already delivered; the settings live only here.
			if cfg.Runner.ProviderApplied != p.ID {
				// From a person's device, the agent's owner's (the hub
				// lets only them set it); never another agent's.
				owner, err := ownerSealed(ctx, c, p.From)
				if err != nil {
					return fmt.Errorf("provider settings refused: %v", err)
				}
				raw, err := c.OpenProvider(ctx, *p)
				if err != nil {
					return fmt.Errorf("cannot decrypt provider settings")
				}
				var m provider.Manual
				if json.Unmarshal(raw, &m) != nil {
					return fmt.Errorf("invalid decrypted provider settings")
				}
				if err := applyManual(path, cfg, m, p.ID, owner); err != nil {
					return err
				}
			}
			return c.AckProvider(ctx, p.ID)
		}
		if ref == "clear" {
			ref = ""
		}
		if ref != "" {
			if _, err := provider.Resolve(provider.Dir(), ref, providerCLIs[profileHarness(cfg)]); err != nil {
				return fmt.Errorf("selected provider is not available on this computer")
			}
		}
		if ref == "" && cfg.Runner.EnvFile != "" {
			if err := provider.WriteEnv(cfg.Runner.EnvFile, cfg.Agent, nil); err != nil {
				return fmt.Errorf("cannot clear private provider settings")
			}
		}
		if cfg.Runner.Provider == ref {
			return nil
		}
		cfg.Runner.Provider = ref
		return config.Save(path, cfg)
	}
}

// applyManual writes a custom provider's settings to the agent's own env
// file (for its user only) and records request id as applied, and owner
// (member id) as whose key it is.
func applyManual(path string, cfg *config.Config, m provider.Manual, id, owner string) error {
	if m.Validate(profileHarness(cfg)) != nil {
		return fmt.Errorf("invalid provider settings")
	}
	file, err := ownEnvFile(path, cfg.Runner.EnvFile)
	if err != nil {
		return fmt.Errorf("cannot save private provider settings")
	}
	if err := provider.WriteEnv(file, cfg.Agent, m.Variables(profileHarness(cfg))); err != nil {
		return fmt.Errorf("cannot save private provider settings")
	}
	cfg.Runner.EnvFile, cfg.Runner.Provider, cfg.Runner.ProviderApplied, cfg.Runner.ProviderOwner = file, "", id, providerOwnerKey(owner)
	if err := config.Save(path, cfg); err != nil {
		return fmt.Errorf("cannot save provider profile")
	}
	return nil
}

// agentEnvFile is the env file that belongs to the agent whose profile is
// at path alone (~/.myco/env/<profile>.env).
func agentEnvFile(path string) string {
	return filepath.Join(filepath.Dir(filepath.Dir(path)), "env", filepath.Base(path)+".env")
}

// ownEnvFile is the agent's own env file, made from current (the env file
// it uses now) when that is another file: a session started on this
// computer reads the machine node's, which its other sessions share, and
// one agent's provider key must not be written there.
func ownEnvFile(path, current string) (string, error) {
	own := agentEnvFile(path)
	if _, ok := osutil.HomeRelative(current); ok {
		home, _ := os.UserHomeDir()
		current = osutil.ExpandHome(current, home)
	}
	if current == "" || filepath.Clean(current) == filepath.Clean(own) {
		return own, nil
	}
	if err := os.MkdirAll(filepath.Dir(own), 0o700); err != nil {
		return "", err
	}
	b, err := os.ReadFile(current)
	if err != nil {
		if os.IsNotExist(err) {
			return own, nil
		}
		return "", err
	}
	return own, os.WriteFile(own, b, 0o600)
}

// providerOwnerCurrent removes a provider written for this agent (its key)
// when the agent's owner is no longer the member it was sealed by or kept
// for (myco agent owner, an administrator's transfer): the new owner sends
// their own. A provider applied before owners were recorded is taken as
// the current owner's. When the hub cannot be asked, nothing changes.
func providerOwnerCurrent(ctx context.Context, c *client.Client, path string, cfg *config.Config) error {
	me, err := c.Me(ctx)
	if err != nil || me == nil {
		return nil
	}
	owner := providerOwnerKey(me.OwnerID)
	if cfg.Runner.ProviderOwner == "" {
		cfg.Runner.ProviderOwner = owner
		return config.Save(path, cfg)
	}
	if owner == cfg.Runner.ProviderOwner {
		return nil
	}
	if cfg.Runner.EnvFile != "" {
		file, err := ownEnvFile(path, cfg.Runner.EnvFile)
		if err == nil {
			err = provider.WriteEnv(file, cfg.Agent, nil)
		}
		if err != nil {
			return fmt.Errorf("cannot remove the previous owner's provider settings")
		}
		cfg.Runner.EnvFile = file
	}
	cfg.Runner.ProviderApplied, cfg.Runner.ProviderOwner = "", ""
	if err := config.Save(path, cfg); err != nil {
		return fmt.Errorf("cannot save provider profile")
	}
	return nil
}

func localProviderOptions(cli string) []api.ProviderOption {
	out := []api.ProviderOption{}
	list, err := provider.List(provider.Dir(), cli)
	if err != nil {
		return out
	}
	for _, p := range list {
		out = append(out, api.ProviderOption{Ref: p.Ref, Name: p.Name, Host: p.Host, Model: orStr(p.Model, p.Env["ANTHROPIC_MODEL"])})
	}
	return out
}

func supportsRemoteProvider(cli string) bool {
	return strings.EqualFold(cli, "claude") || strings.EqualFold(cli, "codex")
}

// noProviderOwner is runner.provider_owner for a provider applied while
// the agent had no owner (member ids never start with "@").
const noProviderOwner = "@none"

// providerOwnerKey is runner.provider_owner for an agent owned by the
// member id owner ("" when it has none).
func providerOwnerKey(owner string) string {
	if owner == "" {
		return noProviderOwner
	}
	return owner
}

// ownerSealed: a custom provider sent to this agent was sealed by its
// owner's device ("@console:<owner>"); with no owner on record, by a
// person's device (the hub let only its owner set it). It returns the
// owner's member id ("" when it has none).
func ownerSealed(ctx context.Context, c *client.Client, sealedBy string) (string, error) {
	who, ok := strings.CutPrefix(sealedBy, "@console:")
	if !ok || who == "" {
		return "", errors.New("not sealed by a person")
	}
	me, err := c.Me(ctx)
	if err != nil {
		return "", errors.New("its owner could not be checked")
	}
	if me.Owner != "" && who != me.Owner {
		return "", errors.New("not sealed by its owner")
	}
	return me.OwnerID, nil
}
