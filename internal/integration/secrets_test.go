package integration_test

import (
	"bytes"
	"context"
	"log/slog"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/myco-ai/myco/internal/api"
	"github.com/myco-ai/myco/internal/app"
	"github.com/myco-ai/myco/internal/client"
	"github.com/myco-ai/myco/internal/e2e"
	"github.com/myco-ai/myco/internal/hubserver"
	"github.com/myco-ai/myco/internal/infra/sqlite"
	"github.com/myco-ai/myco/internal/testutil"
)

// fakeSecretValue is a made-up value: tests never use real keys.
const fakeSecretValue = "fake-value-7f3a9c-not-a-real-key"

type secretHub struct {
	*hub
	logs  *bytes.Buffer
	owner *client.Client
	agent *client.Client
	id    *e2e.Identity // the agent's receiving key
}

func startSecretHub(t *testing.T) *secretHub {
	t.Helper()
	c := ctx(t)
	var logs bytes.Buffer
	dbPath := filepath.Join(t.TempDir(), "hub.db")
	built, err := hubserver.Build(hubserver.Options{DBPath: dbPath, AdminToken: adminToken, Policy: app.DefaultMessagePolicy(), OfficialDir: testutil.OfficialDir(t),
		OnlineWindow: time.Minute, Log: slog.New(slog.NewTextHandler(&logs, &slog.HandlerOptions{Level: slog.LevelDebug}))})
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(built.Handler)
	h := &hub{t: t, db: dbPath, url: srv.URL, srv: srv, h: built}
	t.Cleanup(h.stop)
	console, err := h.admin().CreateConsoleToken(c, "owner-app")
	if err != nil {
		t.Fatal(err)
	}
	agent := h.client(h.register(api.RegisterRequest{Name: "worker", Binding: api.Binding{Harness: "claude", SessionID: "s1"}}))
	id, err := e2e.NewIdentity()
	if err != nil {
		t.Fatal(err)
	}
	pub := id.Public()
	if _, err := agent.PutSecretKey(c, api.SecretKey{Enc: pub.Enc, Sign: pub.Sign}); err != nil {
		t.Fatal(err)
	}
	return &secretHub{hub: h, logs: &logs, owner: h.client(console.Token), agent: agent, id: id}
}

// enter does what the App does: seal the value for the agent's key and
// approve the request with it.
func (x *secretHub) enter(c context.Context, approvalID, secretID string, value string, commands ...string) (*api.Approval, error) {
	x.t.Helper()
	sec, err := x.owner.OwnedSecret(c, secretID)
	if err != nil {
		return nil, err
	}
	if sec.Recipient == nil {
		x.t.Fatal("no recipient key")
	}
	sender, err := e2e.NewIdentity()
	if err != nil {
		x.t.Fatal(err)
	}
	v := sec.Version + 1
	sealed, err := e2e.Seal(sender, e2e.SecretHeader(sec.OwnerID, sec.Agent, sec.ID, v), []byte(value), []string{sec.Recipient.Enc})
	if err != nil {
		x.t.Fatal(err)
	}
	return x.owner.ApproveWith(c, approvalID, api.SecretValue{Sealed: sealed, SignKey: sender.Public().Sign, Version: v, Commands: commands})
}

// fetch does what the agent's computer does: open waiting values, then
// acknowledge them.
func (x *secretHub) fetch(c context.Context) map[string]string {
	x.t.Helper()
	list, err := x.agent.SecretDeliveries(c)
	if err != nil {
		x.t.Fatal(err)
	}
	out := map[string]string{}
	for _, d := range list.Deliveries {
		pt, err := e2e.Open(x.id, e2e.SecretHeader(d.Owner, "worker", d.SecretID, d.Version), d.Sealed, d.SignKey)
		if err != nil {
			x.t.Fatalf("open %s: %v", d.Name, err)
		}
		out[d.Name] = string(pt)
		if err := x.agent.AckSecret(c, d.SecretID, d.Version); err != nil {
			x.t.Fatal(err)
		}
	}
	return out
}

func (x *secretHub) dbBytes() []byte {
	var all []byte
	for _, suffix := range []string{"", "-wal", "-shm", "-journal"} {
		b, err := os.ReadFile(x.db + suffix)
		if err == nil {
			all = append(all, b...)
		}
	}
	return all
}

func pendingApproval(t *testing.T, c context.Context, owner *client.Client, kind string) api.Approval {
	t.Helper()
	list, err := owner.Approvals(c, "pending")
	if err != nil {
		t.Fatal(err)
	}
	for _, a := range list {
		if a.Kind == kind {
			return a
		}
	}
	t.Fatalf("no pending %s approval in %+v", kind, list)
	return api.Approval{}
}

// The whole way of a secret: asked for, entered in the App (sealed),
// waiting while the agent's computer is away, fetched and acknowledged.
// The hub's database and log never hold the value; the sealed copy is
// gone once acknowledged.
func TestSecretSealedDeliveryNeverPlaintextOnHub(t *testing.T) {
	c := ctx(t)
	x := startSecretHub(t)
	if _, err := x.agent.RequestSecret(c, api.SecretRequest{Name: "GITHUB_TOKEN", Reason: "open the pull request"}, false, false); err == nil {
		t.Fatal("a request without commands was accepted")
	}
	sec, err := x.agent.RequestSecret(c, api.SecretRequest{Name: "GITHUB_TOKEN", Reason: "open the pull request", Commands: []string{"gh", "/usr/bin/git"}}, false, false)
	if err != nil {
		t.Fatal(err)
	}
	if sec.State != "pending" || strings.Join(sec.Commands, ",") != "gh,git" || sec.ApprovalID == "" {
		t.Fatalf("requested %+v", sec)
	}
	again, err := x.agent.RequestSecret(c, api.SecretRequest{Name: "GITHUB_TOKEN", Reason: "again", Commands: []string{"gh"}}, false, false)
	if err != nil || again.ApprovalID != sec.ApprovalID {
		t.Fatalf("asking again made a second card: %+v %v", again, err)
	}
	ap := pendingApproval(t, c, x.owner, "secret_request")
	if _, err := x.agent.UseSecrets(c, api.SecretUse{Names: []string{"GITHUB_TOKEN"}, Command: "gh"}); err == nil {
		t.Fatal("a secret nobody entered was usable")
	}
	// Approving without a sealed value, or with a value in the clear, is refused.
	if _, err := x.owner.ApproveWith(c, ap.ID, map[string]any{}); err == nil {
		t.Fatal("approved without a value")
	}
	if _, err := x.owner.ApproveWith(c, ap.ID, map[string]any{"sealed": fakeSecretValue, "sign_key": "x", "version": 1}); err == nil {
		t.Fatal("a value in the clear was accepted")
	}
	// Allowing more than asked is refused.
	if _, err := x.enter(c, ap.ID, sec.ID, fakeSecretValue, "curl"); err == nil {
		t.Fatal("allowed a command that was not asked for")
	}
	if _, err := x.enter(c, ap.ID, sec.ID, fakeSecretValue, "gh"); err != nil {
		t.Fatal(err)
	}
	// The agent's computer was away: the sealed value waits on the hub.
	got, err := x.agent.Secret(c, "GITHUB_TOKEN")
	if err != nil || got.State != "active" || got.Version != 1 || !got.Waiting || strings.Join(got.Commands, ",") != "gh" {
		t.Fatalf("after entering %+v %v", got, err)
	}
	list, err := x.agent.SecretDeliveries(c)
	if err != nil || len(list.Deliveries) != 1 {
		t.Fatalf("deliveries %+v %v", list, err)
	}
	sealed := list.Deliveries[0].Sealed
	if !e2e.IsSealed(sealed) || strings.Contains(sealed, fakeSecretValue) {
		t.Fatal("the delivery is not sealed")
	}
	// Another agent cannot fetch or open it.
	other := x.client(x.register(api.RegisterRequest{Name: "other", Binding: api.Binding{Harness: "claude", SessionID: "s2"}}))
	if l, err := other.SecretDeliveries(c); err != nil || len(l.Deliveries) != 0 {
		t.Fatalf("another agent saw deliveries %+v %v", l, err)
	}
	if err := other.AckSecret(c, sec.ID, 1); err == nil {
		t.Fatal("another agent acknowledged the delivery")
	}
	// It comes back: opens to the value, and the hub drops the sealed copy.
	vals := x.fetch(c)
	if vals["GITHUB_TOKEN"] != fakeSecretValue {
		t.Fatal("the delivered value does not open to what was entered")
	}
	if l, err := x.agent.SecretDeliveries(c); err != nil || len(l.Deliveries) != 0 {
		t.Fatalf("deliveries after ack %+v %v", l, err)
	}
	res, err := x.agent.UseSecrets(c, api.SecretUse{Names: []string{"GITHUB_TOKEN"}, Command: "/opt/bin/GH.exe"})
	if err != nil || !res.Allowed {
		t.Fatalf("use %+v %v", res, err)
	}
	audit, err := x.admin().Audit(c, client.AuditFilter{Limit: 200})
	if err != nil {
		t.Fatal(err)
	}
	var actions []string
	for _, e := range audit {
		if strings.HasPrefix(e.Action, "secret.") {
			actions = append(actions, e.Action)
		}
		if strings.Contains(e.Detail, fakeSecretValue) || strings.Contains(e.Target, fakeSecretValue) {
			t.Fatal("the audit log holds the value")
		}
	}
	for _, want := range []string{"secret.key", "secret.request", "secret.deliver", "secret.receive", "secret.use"} {
		if !strings.Contains(strings.Join(actions, " "), want) {
			t.Fatalf("audit lacks %s: %v", want, actions)
		}
	}
	x.stop()
	db := x.dbBytes()
	if len(db) == 0 {
		t.Fatal("read no database")
	}
	if bytes.Contains(db, []byte(fakeSecretValue)) {
		t.Fatal("the hub's database holds the value in the clear")
	}
	sdb, err := sqlite.Open(x.db)
	if err != nil {
		t.Fatal(err)
	}
	defer sdb.Close()
	var n int
	if err := sdb.QueryRow(`SELECT COUNT(*) FROM secret_deliveries`).Scan(&n); err != nil || n != 0 {
		t.Fatalf("sealed values left on the hub after they were acknowledged: %d %v", n, err)
	}
	if strings.Contains(x.logs.String(), fakeSecretValue) {
		t.Fatal("the hub's log holds the value")
	}
}

// A revoked secret cannot be used, nor fetched; asking for it again starts
// a new request.
func TestSecretRevokedCannotBeUsed(t *testing.T) {
	c := ctx(t)
	x := startSecretHub(t)
	sec, err := x.agent.RequestSecret(c, api.SecretRequest{Name: "API_KEY", Reason: "call the API", Commands: []string{"curl"}}, false, false)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := x.enter(c, sec.ApprovalID, sec.ID, fakeSecretValue); err != nil {
		t.Fatal(err)
	}
	// Revoked from the App before the computer fetched it.
	if _, err := x.owner.RevokeOwnedSecret(c, sec.ID); err != nil {
		t.Fatal(err)
	}
	if l, err := x.agent.SecretDeliveries(c); err != nil || len(l.Deliveries) != 0 {
		t.Fatalf("a revoked secret is still waiting: %+v %v", l, err)
	}
	if _, err := x.agent.UseSecrets(c, api.SecretUse{Names: []string{"API_KEY"}, Command: "curl"}); err == nil || !strings.Contains(err.Error(), "revoked") {
		t.Fatalf("a revoked secret was usable: %v", err)
	}
	got, err := x.agent.Secret(c, "API_KEY")
	if err != nil || got.State != "revoked" {
		t.Fatalf("after revoke %+v %v", got, err)
	}
	// Asked for again and entered again: usable, as a new version.
	sec, err = x.agent.RequestSecret(c, api.SecretRequest{Name: "API_KEY", Reason: "call the API", Commands: []string{"curl"}}, false, false)
	if err != nil || sec.State != "pending" {
		t.Fatalf("asking again %+v %v", sec, err)
	}
	if _, err := x.enter(c, sec.ApprovalID, sec.ID, fakeSecretValue); err != nil {
		t.Fatal(err)
	}
	if res, err := x.agent.UseSecrets(c, api.SecretUse{Names: []string{"API_KEY"}, Command: "curl"}); err != nil || !res.Allowed {
		t.Fatalf("use after entering again %+v %v", res, err)
	}
	// The agent revokes its own.
	if _, err := x.agent.RevokeSecret(c, "API_KEY", false); err != nil {
		t.Fatal(err)
	}
	if _, err := x.agent.UseSecrets(c, api.SecretUse{Names: []string{"API_KEY"}, Command: "curl"}); err == nil {
		t.Fatal("usable after the agent revoked it")
	}
}

// A command the secret was not allowed for is stopped and put to its
// owner: allowed once, it works once; allowed always, it keeps working;
// denied, it stays stopped.
func TestSecretCommandOutsideAllowlistNeedsApproval(t *testing.T) {
	c := ctx(t)
	x := startSecretHub(t)
	sec, err := x.agent.RequestSecret(c, api.SecretRequest{Name: "API_KEY", Reason: "call the API", Commands: []string{"curl"}}, false, false)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := x.enter(c, sec.ApprovalID, sec.ID, fakeSecretValue); err != nil {
		t.Fatal(err)
	}
	use := func(cmd string) *api.SecretUseResult {
		t.Helper()
		res, err := x.agent.UseSecrets(c, api.SecretUse{Names: []string{"API_KEY"}, Command: cmd})
		if err != nil {
			t.Fatal(err)
		}
		return res
	}
	res := use("python3")
	if res.Allowed || res.ApprovalID == "" || strings.Join(res.Missing, ",") != "API_KEY" {
		t.Fatalf("python3 was not stopped: %+v", res)
	}
	if again := use("python3"); again.ApprovalID != res.ApprovalID {
		t.Fatal("asking again made a second card")
	}
	ap := pendingApproval(t, c, x.owner, "secret_command")
	if ap.ID != res.ApprovalID {
		t.Fatalf("card %s, asked %s", ap.ID, res.ApprovalID)
	}
	if _, err := x.owner.ApproveWith(c, ap.ID, api.SecretCommandNarrow{}); err != nil {
		t.Fatal(err)
	}
	if r := use("python3"); !r.Allowed {
		t.Fatalf("not allowed once: %+v", r)
	}
	r := use("python3")
	if r.Allowed || r.ApprovalID == "" || r.ApprovalID == res.ApprovalID {
		t.Fatalf("allowed once worked twice: %+v", r)
	}
	if _, err := x.owner.ApproveWith(c, r.ApprovalID, api.SecretCommandNarrow{Remember: true}); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 2; i++ {
		if r := use("python3"); !r.Allowed {
			t.Fatalf("allowed always stopped: %+v", r)
		}
	}
	r = use("node")
	if r.Allowed {
		t.Fatal("node allowed")
	}
	if _, err := x.owner.DecideApproval(c, r.ApprovalID, false); err != nil {
		t.Fatal(err)
	}
	if r2 := use("node"); r2.Allowed {
		t.Fatal("a denied command was allowed")
	}
	got, err := x.agent.Secret(c, "API_KEY")
	if err != nil || strings.Join(got.Commands, ",") != "curl,python3" || got.LastUsed != "python3" {
		t.Fatalf("after approvals %+v %v", got, err)
	}
	// The agent cannot approve its own card.
	if _, err := x.agent.ApproveWith(c, r.ApprovalID, api.SecretCommandNarrow{Remember: true}); err == nil {
		t.Fatal("the agent approved its own request")
	}
}

// A value entered on the agent's computer is registered without its
// value, and replaces nothing on the hub but the record.
func TestSecretRegisterLocal(t *testing.T) {
	c := ctx(t)
	x := startSecretHub(t)
	sec, err := x.agent.RegisterSecret(c, api.SecretRegister{Name: "LOCAL_TOKEN", Commands: []string{"gh"}, TTLSeconds: 3600}, false)
	if err != nil || sec.State != "active" || !sec.Local || sec.Version != 1 || sec.ExpiresAt == nil {
		t.Fatalf("register %+v %v", sec, err)
	}
	owned, err := x.owner.OwnedSecrets(c)
	if err != nil || len(owned) != 1 || owned[0].Name != "LOCAL_TOKEN" {
		t.Fatalf("owned %+v %v", owned, err)
	}
	if res, err := x.agent.UseSecrets(c, api.SecretUse{Names: []string{"LOCAL_TOKEN"}, Command: "gh"}); err != nil || !res.Allowed {
		t.Fatalf("use %+v %v", res, err)
	}
}

// The App's way: the person types the value into the App's local backend,
// which seals it for the agent; the hub gets the sealed form only, and the
// agent's computer opens it. A secret_command card can be allowed always.
func TestSecretEnteredThroughTheApp(t *testing.T) {
	c := ctx(t)
	x := startSecretHub(t)
	console, err := x.admin().CreateConsoleToken(c, "laptop-app")
	if err != nil {
		t.Fatal(err)
	}
	app := newAppDevice(t, x.url, console.Token)
	sec, err := x.agent.RequestSecret(c, api.SecretRequest{Name: "API_KEY", Reason: "call the API", Commands: []string{"curl", "gh"}}, false, false)
	if err != nil {
		t.Fatal(err)
	}
	if code, _, raw := app.do("POST", "/app/hubs/"+app.hub+"/secrets/enter", map[string]any{"approval_id": sec.ApprovalID, "value": ""}); code != 400 {
		t.Fatalf("empty value: %d %s", code, raw)
	}
	if code, _, raw := app.do("POST", "/app/hubs/"+app.hub+"/secrets/enter", map[string]any{"approval_id": sec.ApprovalID, "value": fakeSecretValue, "commands": []string{"curl"}}); code != 200 {
		t.Fatalf("enter: %d %s", code, raw)
	}
	if vals := x.fetch(c); vals["API_KEY"] != fakeSecretValue {
		t.Fatal("the value entered in the App does not open on the agent's computer")
	}
	got, err := x.agent.Secret(c, "API_KEY")
	if err != nil || strings.Join(got.Commands, ",") != "curl" || got.State != "active" {
		t.Fatalf("after entering %+v %v", got, err)
	}
	res, err := x.agent.UseSecrets(c, api.SecretUse{Names: []string{"API_KEY"}, Command: "gh"})
	if err != nil || res.Allowed {
		t.Fatalf("gh was narrowed away: %+v %v", res, err)
	}
	if code, _, raw := app.do("POST", "/app/hubs/"+app.hub+"/approvals/"+res.ApprovalID+"/approve", map[string]any{"remember": true}); code != 200 {
		t.Fatalf("allow always: %d %s", code, raw)
	}
	for i := 0; i < 2; i++ {
		if r, err := x.agent.UseSecrets(c, api.SecretUse{Names: []string{"API_KEY"}, Command: "gh"}); err != nil || !r.Allowed {
			t.Fatalf("allowed always: %+v %v", r, err)
		}
	}
	code, m, raw := app.do("GET", "/app/hubs/"+app.hub+"/secrets", nil)
	if code != 200 || !strings.Contains(string(raw), `"API_KEY"`) || strings.Contains(string(raw), fakeSecretValue) {
		t.Fatalf("list: %d %s", code, raw)
	}
	_ = m
	if code, _, raw := app.do("DELETE", "/app/hubs/"+app.hub+"/secrets/"+sec.ID, nil); code != 200 {
		t.Fatalf("revoke: %d %s", code, raw)
	}
	if _, err := x.agent.UseSecrets(c, api.SecretUse{Names: []string{"API_KEY"}, Command: "gh"}); err == nil {
		t.Fatal("usable after the App revoked it")
	}
	if strings.Contains(x.logs.String(), fakeSecretValue) {
		t.Fatal("the hub's log holds the value")
	}
}
