package console

import (
	"encoding/json"
	"net/http"

	"github.com/myco-ai/myco/internal/api"
	"github.com/myco-ai/myco/internal/client"
	"github.com/myco-ai/myco/internal/e2e"
)

// secretEntry is what the App sends when its person enters a secret an
// agent asked for. The value stays in this process: it is sealed here for
// the agent's receiving key, and only the sealed form goes to the hub.
type secretEntry struct {
	ApprovalID string   `json:"approval_id"`
	Value      string   `json:"value"`
	Commands   []string `json:"commands,omitempty"`
	// Project answers an agent's request for a secret of its own with one
	// for all of this project's agents.
	Project string `json:"project,omitempty"`
}

func (secretEntry) String() string { return "[secret entry]" }

type secretRequestPayload struct {
	SecretID    string `json:"secret_id"`
	Fingerprint string `json:"fingerprint"`
}

// secretRoutes: entering a secret (sealed here), and the secrets a person
// owns (records only).
func (b *Backend) secretRoutes(m *http.ServeMux) {
	m.HandleFunc("POST /app/hubs/{id}/secrets/enter", b.withHub(func(w http.ResponseWriter, r *http.Request, c *client.Client) {
		var in secretEntry
		dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10))
		dec.DisallowUnknownFields()
		if dec.Decode(&in) != nil || in.ApprovalID == "" {
			writeErr(w, &client.Error{Status: http.StatusBadRequest, Code: "invalid_argument", Message: "invalid secret entry"})
			return
		}
		value, err := secretValue(in.Value)
		if err != nil {
			writeErr(w, err)
			return
		}
		ap, err := pendingApproval(r.Context(), c, in.ApprovalID)
		if err != nil {
			writeErr(w, err)
			return
		}
		var out *api.Approval
		if ap.Kind == "project_secret_request" || (ap.Kind == "secret_request" && in.Project != "") {
			out, err = b.enterProjectSecret(r.Context(), c, r.PathValue("id"), ap, in.Project, value, in.Commands)
		} else {
			out, err = enterSecret(r, c, ap, value, in.Commands)
		}
		if err != nil {
			writeErr(w, err)
			return
		}
		writeJSON(w, http.StatusOK, out)
	}))
	b.projectSecretRoutes(m)
	m.HandleFunc("GET /app/hubs/{id}/secrets/share-options", b.withHubTimeout(projectWriteTimeout, func(w http.ResponseWriter, r *http.Request, c *client.Client) {
		out, err := b.shareOptions(r.Context(), c, r.URL.Query().Get("agent"), r.URL.Query().Get("name"))
		if err != nil {
			writeErr(w, err)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"projects": out})
	}))
	m.HandleFunc("GET /app/hubs/{id}/secrets", b.withHub(func(w http.ResponseWriter, r *http.Request, c *client.Client) {
		list, err := c.OwnedSecrets(r.Context())
		if err != nil {
			writeErr(w, err)
			return
		}
		if list == nil {
			list = []api.Secret{}
		}
		writeJSON(w, http.StatusOK, api.SecretList{Secrets: list})
	}))
	m.HandleFunc("DELETE /app/hubs/{id}/secrets/{sid}", b.withHub(func(w http.ResponseWriter, r *http.Request, c *client.Client) {
		out, err := c.RevokeOwnedSecret(r.Context(), r.PathValue("sid"))
		if err != nil {
			writeErr(w, err)
			return
		}
		writeJSON(w, http.StatusOK, out)
	}))
}

// enterSecret seals value for the agent that asked (ap) and approves
// the request with the sealed form.
func enterSecret(r *http.Request, c *client.Client, ap *api.Approval, value []byte, commands []string) (*api.Approval, error) {
	ctx := r.Context()
	if ap.Kind != "secret_request" {
		return nil, errRequestGone
	}
	var p secretRequestPayload
	if json.Unmarshal(ap.Payload, &p) != nil || p.SecretID == "" {
		return nil, &client.Error{Status: http.StatusBadRequest, Code: "invalid_argument", Message: "this request names no secret"}
	}
	sec, err := c.OwnedSecret(ctx, p.SecretID)
	if err != nil {
		return nil, err
	}
	if sec.Recipient == nil || sec.Agent != ap.Agent {
		return nil, &client.Error{Status: http.StatusConflict, Code: "invalid_state", Message: sec.Agent + " has no secret receiving key"}
	}
	pub := e2e.PublicKeys{Enc: sec.Recipient.Enc, Sign: sec.Recipient.Sign}
	if !pub.Valid() {
		return nil, &client.Error{Status: http.StatusConflict, Code: "invalid_state", Message: "the agent's receiving key is not valid"}
	}
	// The key must be the one the agent had when it asked (shown on the card).
	if p.Fingerprint != "" && e2e.Fingerprint(pub) != p.Fingerprint {
		return nil, &client.Error{Status: http.StatusConflict, Code: "invalid_state",
			Message: "the agent's receiving key changed after it asked; deny this and let it ask again"}
	}
	sender, err := e2e.NewIdentity()
	if err != nil {
		return nil, err
	}
	v := sec.Version + 1
	sealed, err := e2e.Seal(sender, e2e.SecretHeader(sec.OwnerID, sec.Agent, sec.ID, v), value, []string{pub.Enc})
	if err != nil {
		return nil, err
	}
	return c.ApproveWith(ctx, ap.ID, api.SecretValue{Sealed: sealed, SignKey: sender.Public().Sign, Version: v, Commands: commands})
}
