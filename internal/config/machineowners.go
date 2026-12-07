package config

import (
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// The owner this computer accepted on each hub it joined: the runner widens
// what the computer exposes (spawn.dirs, its limits, MCP credentials) for a
// hub only while that hub names this owner, confirmed. It is written only
// by a person's action here: joining with myco machine join (the link's
// owner) or myco machine owner confirm. Never from what a hub says, so an
// administrator's transfer on a hub, or a hub this computer was joined to
// remotely, cannot open the computer to someone else. Kept in the runner's
// state directory, not in machine.yaml.

// AcceptedOwner is one hub's entry.
type AcceptedOwner struct {
	OwnerID string    `json:"owner_id"`
	Source  string    `json:"source"` // "join" or "confirm"
	At      time.Time `json:"at"`
}

type acceptedOwners struct {
	Hubs map[string]AcceptedOwner `json:"hubs"`
}

// AcceptedOwnersPath is <config dir>/state/machine-owners.json.
func AcceptedOwnersPath(defaultPath string) string {
	return filepath.Join(Dir(defaultPath), "state", "machine-owners.json")
}

func hubKey(hub string) string {
	return strings.ToLower(strings.TrimRight(strings.TrimSpace(hub), "/"))
}

func readAcceptedOwners(path string) (acceptedOwners, error) {
	var o acceptedOwners
	b, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return acceptedOwners{Hubs: map[string]AcceptedOwner{}}, nil
	}
	if err != nil {
		return o, err
	}
	if err := json.Unmarshal(b, &o); err != nil {
		return o, err
	}
	if o.Hubs == nil {
		o.Hubs = map[string]AcceptedOwner{}
	}
	return o, nil
}

// LoadAcceptedOwner returns the owner this computer accepted on hub.
func LoadAcceptedOwner(defaultPath, hub string) (AcceptedOwner, bool, error) {
	o, err := readAcceptedOwners(AcceptedOwnersPath(defaultPath))
	if err != nil {
		return AcceptedOwner{}, false, err
	}
	a, ok := o.Hubs[hubKey(hub)]
	return a, ok && a.OwnerID != "", nil
}

// SetAcceptedOwner records ownerID as the owner this computer accepted on
// hub; an empty ownerID forgets it.
func SetAcceptedOwner(defaultPath, hub, ownerID, source string) error {
	path := AcceptedOwnersPath(defaultPath)
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	unlock, err := lockFile(path + ".lock")
	if err != nil {
		return err
	}
	defer unlock()
	o, err := readAcceptedOwners(path)
	if err != nil {
		return err
	}
	if ownerID == "" {
		delete(o.Hubs, hubKey(hub))
	} else {
		o.Hubs[hubKey(hub)] = AcceptedOwner{OwnerID: ownerID, Source: source, At: time.Now().UTC()}
	}
	b, err := json.MarshalIndent(o, "", "  ")
	if err != nil {
		return err
	}
	return writePrivate(path, b)
}
