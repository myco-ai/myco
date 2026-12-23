package console

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"net/http"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/myco-ai/myco/internal/api"
	"github.com/myco-ai/myco/internal/client"
	"github.com/myco-ai/myco/internal/e2e"
)

// Project secrets, for the person who owns the project. A value is typed
// into this App once and sealed here: for their own devices, and for each
// agent's receiving key. When an agent joins later, whichever of their
// devices has the App open opens their own copy and seals it for that agent
// (sendProjectSecrets, every minute). The page never gets a value back.

// secretSends keeps what the background sending knows.
type secretSends struct {
	loop sync.Once
	mu   sync.Mutex
	off  map[string]time.Time // hubs without project secrets: when to ask again
	pins *e2e.Known
}

// secretPins are the agents' receiving keys this App has sealed for: a key
// that changes is sent nothing until its person says so.
func (b *Backend) secretPins() *e2e.Known {
	b.secretSends.mu.Lock()
	defer b.secretSends.mu.Unlock()
	if b.secretSends.pins == nil {
		b.secretSends.pins = &e2e.Known{}
		if b.Store != nil && b.Store.path != "" {
			b.secretSends.pins.Path = filepath.Join(filepath.Dir(b.Store.path), "secret-keys.json")
		}
	}
	return b.secretSends.pins
}

func recipientKeys(m api.ProjectSecretMember) (e2e.PublicKeys, bool) {
	if m.Recipient == nil {
		return e2e.PublicKeys{}, false
	}
	pub := e2e.PublicKeys{Enc: m.Recipient.Enc, Sign: m.Recipient.Sign}
	return pub, pub.Valid()
}

func pinName(hubID, agent string) string { return hubID + "/" + agent }

// pinOK reports whether m's receiving key is the one sealed for before (or
// the first one seen).
func (b *Backend) pinOK(hubID string, m api.ProjectSecretMember) bool {
	pub, ok := recipientKeys(m)
	if !ok {
		return false
	}
	old, known := b.secretPins().Pinned(pinName(hubID, m.Agent))
	return !known || old == pub
}

// sealCopies seals value for members. said are the agents their person
// named just now: a changed key of theirs is taken; anyone else's is not.
func (b *Backend) sealCopies(c *client.Client, hubID, owner, secretID string, version int, value []byte, members []api.ProjectSecretMember, said []string) ([]api.ProjectSecretCopy, error) {
	out := []api.ProjectSecretCopy{}
	for _, m := range members {
		pub, ok := recipientKeys(m)
		if !ok {
			continue
		}
		if slices.Contains(said, m.Agent) {
			if old, known := b.secretPins().Pinned(pinName(hubID, m.Agent)); known && old != pub {
				if err := b.secretPins().Trust(pinName(hubID, m.Agent)); err != nil {
					return nil, err
				}
			}
		}
		if err := b.secretPins().Check(pinName(hubID, m.Agent), pub); err != nil {
			continue
		}
		sealed, err := e2e.Seal(c.Sealer.ID, e2e.SecretHeader(owner, m.Agent, secretID, version), value, []string{pub.Enc})
		if err != nil {
			return nil, err
		}
		out = append(out, api.ProjectSecretCopy{Agent: m.Agent, EncKey: pub.Enc, Sealed: sealed})
	}
	return out, nil
}

func needsDevice(c *client.Client) error {
	if c.Sealer == nil || c.Sealer.ID == nil || !c.Sealer.Device {
		return &client.Error{Status: http.StatusConflict, Code: "invalid_state", Message: "this App has no keys of its own in this workspace yet; sign in as a member and try again in a minute"}
	}
	return nil
}

// sealProjectValue seals a value typed here as the next version of the
// project's secret name: for this person's devices, their own agents, the
// agents that have it already, and those named in said.
func (b *Backend) sealProjectValue(ctx context.Context, c *client.Client, hubID string, list *api.ProjectSecretList, name string, value []byte, said []string) (*api.ProjectSecretValue, error) {
	if err := needsDevice(c); err != nil {
		return nil, err
	}
	if !list.CanManage {
		return nil, &client.Error{Status: http.StatusForbidden, Code: "permission_denied", Message: "only the project's owner enters its secrets"}
	}
	id, version := "psec_"+strings.ToLower(rand.Text())[:16], 1
	has := map[string]bool{}
	for _, s := range list.Secrets {
		if s.Name != name {
			continue
		}
		id, version = s.ID, s.Version+1
		for _, a := range s.Agents {
			has[a.Agent] = a.State != api.SecretCopyConfirm
		}
	}
	var to []api.ProjectSecretMember
	for _, m := range list.Members {
		if slices.Contains(said, m.Agent) || has[m.Agent] || (m.Mine && !denied(list, name, m.Agent)) {
			to = append(to, m)
		}
	}
	sealed, err := c.SealProjectSecret(ctx, list.OwnerID, list.ProjectID, id, version, value)
	if err != nil {
		return nil, err
	}
	copies, err := b.sealCopies(c, hubID, list.OwnerID, id, version, value, to, said)
	if err != nil {
		return nil, err
	}
	return &api.ProjectSecretValue{ID: id, Version: version, Sealed: sealed, SignKey: c.Sealer.ID.Public().Sign, Copies: copies}, nil
}

// denied reports whether agent's copy of name waits for its person's word.
func denied(list *api.ProjectSecretList, name, agent string) bool {
	for _, s := range list.Secrets {
		if s.Name == name {
			return slices.ContainsFunc(s.Agents, func(a api.ProjectSecretAgent) bool { return a.Agent == agent && a.State == api.SecretCopyConfirm })
		}
	}
	return false
}

// secretsUnsupported: a hub from before project secrets.
func secretsUnsupported(err error) bool {
	ce, ok := client.AsError(err)
	return ok && (ce.Status == http.StatusNotFound || ce.Code == "unsupported")
}

// sendProjectSecrets seals this person's project secrets for the agents
// that have no copy of the current value yet, and for their own devices
// when one was added or removed. What this device cannot open it leaves to
// another one. sent says whether the hub took any.
func (b *Backend) sendProjectSecrets(ctx context.Context, c *client.Client, hubID string) (sent bool, err error) {
	if err := needsDevice(c); err != nil {
		return false, err
	}
	sends, err := c.ProjectSecretSends(ctx)
	if err != nil {
		return false, err
	}
	var failed error
	for _, s := range sends {
		value, err := c.OpenProjectSecret(ctx, s.Secret)
		if err != nil {
			continue
		}
		in := api.ProjectSecretCopies{Version: s.Secret.Version, SignKey: c.Sealer.ID.Public().Sign}
		if in.Copies, err = b.sealCopies(c, hubID, s.Secret.OwnerID, s.Secret.ID, s.Secret.Version, value, s.Members, nil); err == nil && s.Rewrap {
			in.Sealed, err = c.SealProjectSecret(ctx, s.Secret.OwnerID, s.Secret.ProjectID, s.Secret.ID, s.Secret.Version, value)
		}
		clear(value)
		if err == nil && (len(in.Copies) > 0 || in.Sealed != "") {
			if _, err = c.SendProjectSecret(ctx, s.Secret.ProjectID, s.Secret.Name, in); err == nil {
				sent = true
			}
		}
		if err != nil {
			failed = err
		}
	}
	return sent, failed
}

func (b *Backend) secretSendLoop() {
	time.Sleep(15 * time.Second) // after the App has started up
	for {
		b.sendAllProjectSecrets(context.Background())
		time.Sleep(time.Minute)
	}
}

func (b *Backend) sendAllProjectSecrets(ctx context.Context) {
	if b.Store == nil || b.Secrets == nil {
		return
	}
	hubs, err := b.Store.List()
	if err != nil {
		return
	}
	each(hubs, func(_ int, h Hub) {
		b.secretSends.mu.Lock()
		off := time.Now().Before(b.secretSends.off[h.ID])
		b.secretSends.mu.Unlock()
		if off {
			return
		}
		c, err := b.client(h)
		if err != nil {
			return
		}
		ctx, cancel := context.WithTimeout(ctx, b.timeout())
		defer cancel()
		b.withSealer(ctx, h.ID, c)
		if needsDevice(c) != nil {
			return
		}
		if _, err := b.sendProjectSecrets(ctx, c, h.ID); secretsUnsupported(err) {
			b.secretSends.mu.Lock()
			if b.secretSends.off == nil {
				b.secretSends.off = map[string]time.Time{}
			}
			b.secretSends.off[h.ID] = time.Now().Add(30 * time.Minute)
			b.secretSends.mu.Unlock()
		}
	})
}

// projectSecretView is a project secret as the App shows it: nothing
// sealed, and whether this device could send it to another agent.
type projectSecretView struct {
	api.ProjectSecret
	// Readable: this device can open the owner's copy. NeedsValue: nobody's
	// can any more (the project has another owner): enter it again.
	Readable   bool `json:"readable"`
	NeedsValue bool `json:"needs_value,omitempty"`
}

type projectSecretsView struct {
	Supported bool                      `json:"supported"`
	OwnerID   string                    `json:"owner_id,omitempty"`
	Owner     string                    `json:"owner,omitempty"`
	CanManage bool                      `json:"can_manage"`
	Secrets   []projectSecretView       `json:"secrets"`
	Members   []api.ProjectSecretMember `json:"members"`
}

func (b *Backend) viewProjectSecrets(ctx context.Context, c *client.Client, hubID string, list *api.ProjectSecretList) projectSecretsView {
	out := projectSecretsView{Supported: true, OwnerID: list.OwnerID, Owner: list.Owner, CanManage: list.CanManage, Secrets: []projectSecretView{}, Members: list.Members}
	changed := map[string]bool{}
	for _, m := range list.Members {
		if m.Recipient != nil && !b.pinOK(hubID, m) {
			changed[m.Agent] = true
		}
	}
	for _, s := range list.Secrets {
		v := projectSecretView{ProjectSecret: s}
		if s.State == "active" && list.CanManage {
			v.NeedsValue = s.OwnerID != list.OwnerID
			if !v.NeedsValue && needsDevice(c) == nil {
				value, err := c.OpenProjectSecret(ctx, s)
				v.Readable = err == nil
				clear(value)
			}
		}
		for i, a := range v.Agents {
			if changed[a.Agent] && a.State != api.SecretCopyNoKey {
				v.Agents[i].State, v.Agents[i].KeyChanged = api.SecretCopyConfirm, true
			}
		}
		v.Sealed, v.SignKey = "", ""
		out.Secrets = append(out.Secrets, v)
	}
	return out
}

// projectSecretEntry is what the App sends when its person enters a
// project's secret.
type projectSecretEntry struct {
	Name       string   `json:"name"`
	Value      string   `json:"value"`
	Commands   []string `json:"commands,omitempty"`
	Reason     string   `json:"reason,omitempty"`
	TTLSeconds int64    `json:"ttl_seconds,omitempty"`
	// Agents are other people's agents (or ones whose key changed) to give
	// it to; the person's own get it anyway.
	Agents []string `json:"agents,omitempty"`
}

func (projectSecretEntry) String() string { return "[secret entry]" }

func secretValue(s string) ([]byte, error) {
	value := strings.TrimRight(s, "\r\n")
	if value == "" || len(value) > 32<<10 {
		return nil, &client.Error{Status: http.StatusBadRequest, Code: "invalid_argument", Message: "enter the value (at most 32 KiB)"}
	}
	return []byte(value), nil
}

func (b *Backend) projectSecretRoutes(m *http.ServeMux) {
	const base = "/app/hubs/{id}/projects/{name}/secrets"
	list := func(w http.ResponseWriter, r *http.Request, c *client.Client) {
		hubID, project := r.PathValue("id"), r.PathValue("name")
		l, err := c.ProjectSecrets(r.Context(), project)
		if err == nil && l.CanManage && slices.ContainsFunc(l.Secrets, func(s api.ProjectSecret) bool { return s.State == "active" }) {
			// (looked at just after an agent joined: not a minute later)
			if sent, _ := b.sendProjectSecrets(r.Context(), c, hubID); sent {
				l, err = c.ProjectSecrets(r.Context(), project)
			}
		}
		if secretsUnsupported(err) {
			writeJSON(w, http.StatusOK, projectSecretsView{Secrets: []projectSecretView{}, Members: []api.ProjectSecretMember{}})
			return
		}
		if err != nil {
			writeErr(w, err)
			return
		}
		writeJSON(w, http.StatusOK, b.viewProjectSecrets(r.Context(), c, hubID, l))
	}
	m.HandleFunc("GET "+base, b.withHub(list))
	m.HandleFunc("POST "+base+"/enter", b.withHub(func(w http.ResponseWriter, r *http.Request, c *client.Client) {
		var in projectSecretEntry
		dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10))
		dec.DisallowUnknownFields()
		if dec.Decode(&in) != nil || in.Name == "" {
			writeErr(w, &client.Error{Status: http.StatusBadRequest, Code: "invalid_argument", Message: "invalid secret entry"})
			return
		}
		value, err := secretValue(in.Value)
		if err != nil {
			writeErr(w, err)
			return
		}
		project := r.PathValue("name")
		l, err := c.ProjectSecrets(r.Context(), project)
		if err != nil {
			writeErr(w, err)
			return
		}
		v, err := b.sealProjectValue(r.Context(), c, r.PathValue("id"), l, in.Name, value, in.Agents)
		if err != nil {
			writeErr(w, err)
			return
		}
		v.Commands, v.Reason, v.TTLSeconds = in.Commands, in.Reason, in.TTLSeconds
		if _, err := c.PutProjectSecret(r.Context(), project, in.Name, *v); err != nil {
			writeErr(w, err)
			return
		}
		list(w, r, c)
	}))
	m.HandleFunc("PATCH "+base+"/{secret}", b.withHub(func(w http.ResponseWriter, r *http.Request, c *client.Client) {
		var in api.ProjectSecretEdit
		if !decode(w, r, &in) {
			return
		}
		if _, err := c.EditProjectSecret(r.Context(), r.PathValue("name"), r.PathValue("secret"), in); err != nil {
			writeErr(w, err)
			return
		}
		list(w, r, c)
	}))
	m.HandleFunc("DELETE "+base+"/{secret}", b.withHub(func(w http.ResponseWriter, r *http.Request, c *client.Client) {
		if _, err := c.RevokeProjectSecret(r.Context(), r.PathValue("name"), r.PathValue("secret")); err != nil {
			writeErr(w, err)
			return
		}
		list(w, r, c)
	}))
	// Give it to agents that wait for the person's word.
	m.HandleFunc("POST "+base+"/{secret}/send", b.withHub(func(w http.ResponseWriter, r *http.Request, c *client.Client) {
		var in struct {
			Agents []string `json:"agents"`
		}
		if !decode(w, r, &in) {
			return
		}
		project, name := r.PathValue("name"), r.PathValue("secret")
		l, err := c.ProjectSecrets(r.Context(), project)
		if err == nil {
			err = b.giveProjectSecret(r.Context(), c, r.PathValue("id"), l, name, in.Agents)
		}
		if err != nil {
			writeErr(w, err)
			return
		}
		list(w, r, c)
	}))
	b.secretSends.loop.Do(func() { go b.secretSendLoop() })
}

func (b *Backend) giveProjectSecret(ctx context.Context, c *client.Client, hubID string, l *api.ProjectSecretList, name string, agents []string) error {
	if err := needsDevice(c); err != nil {
		return err
	}
	i := slices.IndexFunc(l.Secrets, func(s api.ProjectSecret) bool { return s.Name == name })
	if i < 0 {
		return &client.Error{Status: http.StatusNotFound, Code: "not_found", Message: "the project has no secret " + name}
	}
	s := l.Secrets[i]
	value, err := c.OpenProjectSecret(ctx, s)
	if err != nil {
		return &client.Error{Status: http.StatusConflict, Code: "secret_unreadable", Message: "this device cannot open " + name,
			Suggestion: "do this on a device that could before, or enter the value again"}
	}
	defer clear(value)
	var to []api.ProjectSecretMember
	for _, m := range l.Members {
		if slices.Contains(agents, m.Agent) {
			to = append(to, m)
		}
	}
	copies, err := b.sealCopies(c, hubID, s.OwnerID, s.ID, s.Version, value, to, agents)
	if err != nil {
		return err
	}
	if len(copies) == 0 {
		return &client.Error{Status: http.StatusConflict, Code: "invalid_state", Message: "the agent has not made a receiving key yet"}
	}
	_, err = c.SendProjectSecret(ctx, l.ProjectID, name, api.ProjectSecretCopies{Version: s.Version, SignKey: c.Sealer.ID.Public().Sign, Copies: copies})
	return err
}

// secretShare is a project an agent's own request can be answered for.
type secretShare struct {
	Name  string `json:"name"`
	Title string `json:"title"`
}

// shareOptions are the projects of this person's that agent is in and that
// have no secret name yet: its request can be answered for all of them.
func (b *Backend) shareOptions(ctx context.Context, c *client.Client, agent, name string) ([]secretShare, error) {
	out := []secretShare{}
	list, err := c.ListProjects(ctx, false)
	if err != nil {
		return nil, err
	}
	for _, p := range list {
		if p.Archived || !p.CanManage || !slices.ContainsFunc(p.Members, func(m api.ProjectMember) bool { return m.Name == agent }) {
			continue
		}
		l, err := c.ProjectSecrets(ctx, p.Name)
		if secretsUnsupported(err) {
			return out, nil
		}
		if err != nil || !l.CanManage || slices.ContainsFunc(l.Secrets, func(s api.ProjectSecret) bool { return s.Name == name && s.State == "active" }) {
			continue
		}
		out = append(out, secretShare{Name: p.Name, Title: p.Title})
	}
	return out, nil
}

type projectRequestPayload struct {
	SecretID    string `json:"secret_id"`
	ProjectName string `json:"project_name"`
	Name        string `json:"name"`
}

// enterProjectSecret answers an agent's request with a value for its whole
// project: a project_secret_request, or (project) a request for a secret of
// the agent's own that its person chose to share.
func (b *Backend) enterProjectSecret(ctx context.Context, c *client.Client, hubID string, ap *api.Approval, project string, value []byte, commands []string) (*api.Approval, error) {
	var p projectRequestPayload
	if json.Unmarshal(ap.Payload, &p) != nil || p.Name == "" {
		return nil, &client.Error{Status: http.StatusBadRequest, Code: "invalid_argument", Message: "this request names no secret"}
	}
	own := ap.Kind == "secret_request"
	if !own {
		project = p.ProjectName
	}
	l, err := c.ProjectSecrets(ctx, project)
	if err != nil {
		return nil, err
	}
	// Typing it for the agent that asked is saying it may have it.
	v, err := b.sealProjectValue(ctx, c, hubID, l, p.Name, value, []string{ap.Agent})
	if err != nil {
		return nil, err
	}
	if !own && v.ID != p.SecretID {
		return nil, &client.Error{Status: http.StatusConflict, Code: "invalid_state", Message: "this request was replaced; deny it and let the agent ask again"}
	}
	v.Commands = commands
	if own {
		return c.ApproveWith(ctx, ap.ID, api.SecretValue{Project: v, ProjectName: project})
	}
	return c.ApproveWith(ctx, ap.ID, v)
}

var errRequestGone = &client.Error{Status: http.StatusNotFound, Code: "not_found", Message: "this request is no longer waiting"}

func pendingApproval(ctx context.Context, c *client.Client, id string) (*api.Approval, error) {
	list, err := c.Approvals(ctx, "pending")
	if err != nil {
		return nil, err
	}
	for i := range list {
		if list[i].ID == id {
			return &list[i], nil
		}
	}
	return nil, errRequestGone
}
