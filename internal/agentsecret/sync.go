package agentsecret

import (
	"context"
	"fmt"
	"regexp"
	"strings"

	"github.com/myco-ai/myco/internal/api"
	"github.com/myco-ai/myco/internal/e2e"
)

// Hub is what fetching values needs of the hub.
type Hub interface {
	SecretDeliveries(ctx context.Context) (*api.SecretDeliveryList, error)
	AckSecret(ctx context.Context, secretID string, version int) error
}

// LocalName is the name a secret's value is stored under: an agent's own
// under its name, a project's under its id, so the two never meet.
func LocalName(s api.Secret) string {
	if s.Project != "" {
		return s.ID
	}
	return s.Name
}

// Label is how a secret is shown: "NAME", or "project/NAME".
func Label(project, name string) string {
	if project != "" {
		return project + "/" + name
	}
	return name
}

// NeedsKey reports whether the agent must publish id's public half (or make
// a key: id nil) before its project's secrets can reach this computer.
func NeedsKey(list *api.SecretDeliveryList, id *e2e.Identity) bool {
	return list.WantKey && (id == nil || list.Key != e2e.Fingerprint(id.Public()))
}

// Sync fetches the values waiting for this agent, opens them with its
// receiving key, stores them and acknowledges each (the hub then deletes
// its sealed copy). It returns the names stored; a value it cannot open
// (sealed for another key, tampered) is left unacknowledged and reported
// in problems, by name only. Project secrets the agent may no longer use are
// deleted here first.
func Sync(ctx context.Context, h Hub, st Store, hubURL, agent string, id *e2e.Identity) (stored, problems []string, err error) {
	list, err := h.SecretDeliveries(ctx)
	if err != nil {
		return nil, nil, err
	}
	stored, problems = Take(ctx, h, st, hubURL, agent, id, list)
	return stored, problems, nil
}

// Take is Sync for a list already fetched.
func Take(ctx context.Context, h Hub, st Store, hubURL, agent string, id *e2e.Identity, list *api.SecretDeliveryList) (stored, problems []string) {
	for _, sid := range list.Forget {
		if err := st.Delete(hubURL, agent, sid); err != nil {
			problems = append(problems, "a project's secret could not be deleted from this computer")
			continue
		}
		_ = h.AckSecret(ctx, sid, 0) // (not told: it is asked to delete it again)
	}
	for _, d := range list.Deliveries {
		label, local := Label(d.Project, d.Name), LocalName(api.Secret{ID: d.SecretID, Name: d.Name, Project: d.Project})
		pt, err := e2e.Open(id, e2e.SecretHeader(d.Owner, agent, d.SecretID, d.Version), d.Sealed, d.SignKey)
		if err != nil {
			problems = append(problems, fmt.Sprintf("%s: the value could not be opened on this computer (sealed for another key?)", label))
			continue
		}
		if err := st.Set(hubURL, agent, local, Entry{SecretID: d.SecretID, Version: d.Version, Value: pt}); err != nil {
			problems = append(problems, fmt.Sprintf("%s: could not be stored on this computer", label))
			continue
		}
		if err := h.AckSecret(ctx, d.SecretID, d.Version); err != nil {
			problems = append(problems, fmt.Sprintf("%s: stored, but the hub was not told (it will be fetched again)", label))
			continue
		}
		stored = append(stored, label)
	}
	return stored, problems
}

var envName = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]{0,127}$`)

// EnvName is the environment variable a secret is given in by default:
// its name in upper case, other characters as "_".
func EnvName(secret string) string {
	var b strings.Builder
	for _, r := range strings.ToUpper(secret) {
		if (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '_' {
			b.WriteRune(r)
		} else {
			b.WriteByte('_')
		}
	}
	return b.String()
}

// CheckEnvName refuses names that are not variables, or that would change
// how programs are found and loaded.
func CheckEnvName(name string) error {
	if !envName.MatchString(name) {
		return fmt.Errorf("%q is not an environment variable name", name)
	}
	u := strings.ToUpper(name)
	switch {
	case u == "PATH" || u == "PATHEXT" || u == "HOME" || u == "USERPROFILE" || u == "SHELL" || u == "COMSPEC" || u == "SYSTEMROOT",
		strings.HasPrefix(u, "LD_"), strings.HasPrefix(u, "DYLD_"), strings.HasPrefix(u, "MYCO_"):
		return fmt.Errorf("%s cannot carry a secret: it changes how programs run", name)
	}
	return nil
}

// Environ returns base with each of vars set (replacing any value it had;
// names compare case-insensitively on Windows, as there).
func Environ(base []string, vars map[string]string, foldCase bool) []string {
	same := func(a, b string) bool {
		if foldCase {
			return strings.EqualFold(a, b)
		}
		return a == b
	}
	out := make([]string, 0, len(base)+len(vars))
	for _, kv := range base {
		k, _, _ := strings.Cut(kv, "=")
		drop := false
		for name := range vars {
			if same(k, name) {
				drop = true
				break
			}
		}
		if !drop {
			out = append(out, kv)
		}
	}
	for k, v := range vars {
		out = append(out, k+"="+v)
	}
	return out
}
