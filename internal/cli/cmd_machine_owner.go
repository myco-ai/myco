package cli

import (
	"fmt"
	"io"
	"strings"

	"github.com/myco-ai/myco/internal/api"
	. "github.com/myco-ai/myco/internal/cli/cmdkit"
	"github.com/myco-ai/myco/internal/client"
	"github.com/myco-ai/myco/internal/config"
	"github.com/myco-ai/myco/internal/domain"
	"github.com/myco-ai/myco/internal/harness/machinenode"
)

// machineOwnerCommand shows and confirms who owns this computer on each hub
// it joined. An administrator can hand a computer to someone else on the
// hub, but that person gets the owner-only controls (allowing more folders,
// changing its limits) only once this computer confirms them: run here,
// with the computer's own credentials, by whoever uses it.
func machineOwnerCommand() *Command {
	show := &Command{Name: "show", Summary: "Show who owns this computer on each hub, and whether this computer confirmed it",
		Long: `For each hub (workspace) this computer joined: the owner the hub names, whether that owner came from
an administrator's transfer this computer has not confirmed yet, and the owner this computer accepted
(owner_id in ~/.myco/machine.yaml).`,
		Examples: []string{"myco machine owner show"},
		Flags:    []Flag{{Name: "hub", Kind: String, Help: "Only this hub (its URL)"}},
		Run: handler(func(e *env) error {
			rows, err := e.machineOwners(e.in.String("hub"))
			if err != nil {
				return err
			}
			return e.p.Print(map[string]any{"hubs": rows}, func(w io.Writer) { printMachineOwners(w, rows) })
		}),
	}
	confirm := &Command{Name: "confirm", Summary: "Accept, on this computer, the owner the hub names for it", Mutating: true,
		Long: `When an administrator gives this computer to someone on the hub, the new owner cannot allow more
folders on it (spawn.dirs), change its limit or sign its MCP servers in until this computer agrees.
The same goes for a hub this computer joined at another hub's request. Run this here, as the person
who uses this computer, naming the owner you accept by member id, as myco machine owner show
prints it next to their name. This computer remembers them (~/.myco/state/machine-owners.json), then
tells the hub. Without --hub it applies to every hub that names that owner.`,
		Examples: []string{"myco machine owner confirm --owner mem_abc123", "myco machine owner confirm --owner mem_abc123 --hub https://hub.example.com --dry-run"},
		Flags: []Flag{
			{Name: "owner", Kind: String, Required: true, Help: "The owner you accept: their member id (see myco machine owner show)"},
			{Name: "hub", Kind: String, Help: "Only this hub (its URL)"},
		},
		Run: handler(func(e *env) error {
			want := e.in.String("owner")
			if want == "" {
				return errorf("invalid_argument", ExitUsage, "name the owner you accept by member id: --owner <id> (see myco machine owner show)", "--owner is required")
			}
			rows, err := e.machineOwners(e.in.String("hub"))
			if err != nil {
				return err
			}
			var match []machineOwnerRow
			for _, r := range rows {
				if r.OwnerID != "" && r.OwnerID == want {
					match = append(match, r)
				}
			}
			if len(match) == 0 {
				return noOwnerMatch(rows, want)
			}
			if e.in.Bool("dry-run") {
				return e.dryRun(map[string]any{"action": "machine_owner_confirm", "hubs": match})
			}
			for i, r := range match {
				// This computer's own record first: it is what the runner
				// trusts, whatever the hub does next.
				if err := config.SetAcceptedOwner(e.defaultPath, r.Hub, r.OwnerID, "confirm"); err != nil {
					return err
				}
				match[i].Accepted = r.OwnerID
				c, err := machineNodeClient(e.defaultPath, r.Hub)
				if err != nil {
					return err
				}
				if err := c.ConfirmMachineOwner(e.in.Ctx, r.OwnerID); err != nil {
					if ae, ok := client.AsError(err); ok && ae.Status == 404 {
						match[i].Error = "the hub is too old to record the confirmation; this computer accepts them all the same"
						continue
					}
					return err
				}
				match[i].Unconfirmed = false
			}
			return e.p.Print(map[string]any{"confirmed": match}, func(w io.Writer) {
				for _, r := range match {
					fmt.Fprintf(w, "%s: this computer now accepts %s as its owner (已确认)\n", r.Hub, ownerLabel(r))
					if r.Error != "" {
						fmt.Fprintf(w, "  %s\n", r.Error)
					}
				}
			})
		}),
	}
	return (&Command{Name: "owner", Summary: "Who owns this computer on each hub, and confirming a new owner here"}).Add(show, confirm)
}

type machineOwnerRow struct {
	Hub         string `json:"hub"`
	Machine     string `json:"machine"`
	Owner       string `json:"owner,omitempty"`
	OwnerID     string `json:"owner_id,omitempty"`
	Unconfirmed bool   `json:"owner_unconfirmed,omitempty"`
	// Accepted is the owner this computer accepted on that hub ("" = none
	// yet), from ~/.myco/state/machine-owners.json.
	Accepted string `json:"accepted_owner_id,omitempty"`
	Error    string `json:"error,omitempty"`
	// noNode: this computer has no machine node there (a hub it joined
	// but never ran a runner for), so the hub was not asked.
	noNode bool
}

// noOwnerMatch is confirm's refusal when no hub names want: what each hub
// it could ask said instead, and why the others could not be asked, so a
// hub that failed is not taken for one naming someone else.
func noOwnerMatch(rows []machineOwnerRow, want string) *Error {
	var said []string
	failed := false
	for _, r := range rows {
		switch {
		case r.noNode:
		case r.Error != "":
			failed = true
			said = append(said, r.Hub+": "+r.Error)
		case r.OwnerID == "":
			said = append(said, r.Hub+": no owner")
		default:
			said = append(said, r.Hub+": names "+ownerLabel(r))
		}
	}
	msg := fmt.Sprintf("no hub names %s as this computer's owner", want)
	if len(said) > 0 {
		msg += " (" + strings.Join(said, "; ") + ")"
	}
	hint := "check the owner's member id with: myco machine owner show"
	if failed {
		hint = "a hub could not be asked: check this computer's runner (myco runner status), then try again"
	}
	return errorf("not_found", ExitNotFound, hint, "%s", msg)
}

func ownerLabel(r machineOwnerRow) string {
	if r.Owner != "" {
		return r.Owner + " (" + r.OwnerID + ")"
	}
	return r.OwnerID
}

func printMachineOwners(w io.Writer, rows []machineOwnerRow) {
	for _, r := range rows {
		switch {
		case r.Error != "":
			fmt.Fprintf(w, "%s: %s\n", r.Hub, r.Error)
		case r.OwnerID == "":
			fmt.Fprintf(w, "%s: no owner\n", r.Hub)
		case r.Unconfirmed || r.Accepted != r.OwnerID:
			fmt.Fprintf(w, "%s: %s, not confirmed on this computer (未确认); to accept them: myco machine owner confirm --owner %s\n", r.Hub, ownerLabel(r), r.OwnerID)
		default:
			fmt.Fprintf(w, "%s: %s\n", r.Hub, ownerLabel(r))
		}
	}
}

// machineOwners asks each hub this computer joined (or only hub) who owns it.
func (e *env) machineOwners(hub string) ([]machineOwnerRow, error) {
	m, err := config.LoadMachine(e.defaultPath)
	if err != nil {
		return nil, err
	}
	if m == nil {
		return nil, errorf("not_configured", ExitUsage, "join this computer with a link first: curl -fsSL <link> | bash",
			"this computer has not joined a hub as a machine yet")
	}
	var rows []machineOwnerRow
	for _, h := range m.Hubs() {
		if hub != "" && !config.SameHub(h.Hub, hub) {
			continue
		}
		row := machineOwnerRow{Hub: h.Hub, Machine: h.Machine}
		if a, ok, err := config.LoadAcceptedOwner(e.defaultPath, h.Hub); err == nil && ok {
			row.Accepted = a.OwnerID
		}
		c, err := machineNodeClient(e.defaultPath, h.Hub)
		row.noNode = err != nil && machineNodeConfig(e.defaultPath, h) == nil
		if err == nil {
			var me *api.Agent
			if me, err = c.Me(e.in.Ctx); err == nil {
				if me.MachineOwnerID == nil {
					row.Error = "the hub does not say who owns this computer (its myco may be too old)"
				} else {
					row.OwnerID, row.Owner, row.Unconfirmed = *me.MachineOwnerID, me.MachineOwner, me.MachineOwnerUnconfirmed
				}
			}
		}
		if err != nil {
			row.Error = err.Error()
		}
		rows = append(rows, row)
	}
	if len(rows) == 0 && hub != "" {
		return nil, errorf("not_found", ExitNotFound, "list them with: myco machine owner show", "this computer has not joined %s", hub)
	}
	return rows, nil
}

// machineNodeClient is a client with this computer's machine node
// credential on hub (its runner profile).
func machineNodeClient(defaultPath, hub string) (*client.Client, error) {
	m, err := config.LoadMachine(defaultPath)
	if err != nil || m == nil {
		return nil, errorf("not_configured", ExitUsage, "join this computer with a link first", "this computer has not joined a hub as a machine yet")
	}
	h, ok := m.For(hub)
	if !ok {
		return nil, errorf("not_found", ExitNotFound, "list them with: myco machine owner show", "this computer has not joined %s", hub)
	}
	cfg := machineNodeConfig(defaultPath, h)
	if cfg == nil {
		return nil, errorf("not_configured", ExitUsage, "start the runner once (myco runner start --all) so this computer's machine node exists",
			"this computer has no machine node on %s yet", hub)
	}
	return client.New(h.Hub, cfg.Token)
}

// machineNodeConfig is this computer's machine node profile on h (nil:
// none): the one named for h's prefix when it is that hub's, else any
// machine node profile of that hub. The names in machine.yaml and the
// profiles the runner serves can drift apart (joining several workspaces
// of one host again renumbers their prefixes), and the name alone would
// then hand one workspace's credential to another.
func machineNodeConfig(defaultPath string, h config.MachineHub) *config.Config {
	name := domain.MachineNodeName(h.NamePrefix)
	for _, p := range []string{config.ProfilePath(defaultPath, name), config.ProfilePath(defaultPath, name+"@"+hubSlug(h.Hub))} {
		// A profile without a hub is an old one of the default hub's.
		if c, err := config.Load(p); err == nil && c.Token != "" && (config.SameHub(c.Hub, h.Hub) || c.Hub == "") {
			return c
		}
	}
	profiles, err := config.ListProfiles(config.ProfilesDir(defaultPath))
	if err != nil {
		return nil
	}
	for _, p := range profiles {
		c := p.Config
		if c != nil && c.Token != "" && config.SameHub(c.Hub, h.Hub) && (c.Harness == machinenode.Name || c.Runner.Harness == machinenode.Name) {
			return c
		}
	}
	return nil
}
