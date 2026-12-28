package integration_test

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/myco-ai/myco/internal/api"
	"github.com/myco-ai/myco/internal/app"
	"github.com/myco-ai/myco/internal/client"
	"github.com/myco-ai/myco/internal/config"
)

const (
	fakeProjectValue  = "fake-project-value-51c0-not-a-real-key"
	fakeProjectValue2 = "fake-project-value-second-9d-not-a-real-key"
	fakeOwnValue      = "fake-own-value-77aa-not-a-real-key"
)

// secretTeam is a hub with its owner's App, the project "shop", and Bob, a
// member with an agent of his own.
type secretTeam struct {
	t     *testing.T
	c     context.Context
	h     *hub
	home  string
	owner *client.Client
	app   *appDevice
	bob   string // his console token
}

func newSecretTeam(t *testing.T) *secretTeam {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("uses a POSIX shell")
	}
	x := &secretTeam{t: t, c: ctx(t), home: isolatedHome(t)}
	x.h = startHub(t, filepath.Join(t.TempDir(), "hub.db"), app.DefaultMessagePolicy())
	tok, err := x.h.admin().CreateConsoleToken(x.c, "owner-app")
	if err != nil {
		t.Fatal(err)
	}
	x.owner, x.app = x.h.client(tok.Token), newAppDevice(t, x.h.url, tok.Token)
	inv, err := x.h.admin().InviteMember(x.c, api.InviteRequest{Name: "bob", Role: "member"})
	if err != nil {
		t.Fatal(err)
	}
	pair, err := x.h.client("").Pair(x.c, inv.Link[strings.Index(inv.Link, "/c/")+3:], "bob-pc")
	if err != nil {
		t.Fatal(err)
	}
	x.bob = pair.Token
	x.project("shop", "team")
	return x
}

func (x *secretTeam) project(name, visibility string) {
	x.t.Helper()
	if _, err := x.owner.CreateProject(x.c, api.CreateProjectRequest{Name: name, Title: strings.ToUpper(name), Visibility: visibility}); err != nil {
		x.t.Fatal(err)
	}
}

// agent registers an agent with its own computer (profile and store).
func (x *secretTeam) agent(name, token string) *cliEnv {
	x.t.Helper()
	e := newCLI(x.t, x.h, filepath.Join(x.home, name+".yaml"))
	e.env[agentsecretEnv] = "file"
	if token == adminToken {
		e.must(x.c, "agent", "register", "--name", name)
		return e
	}
	enr, err := x.h.client(token).CreateEnrollment(x.c, api.CreateEnrollmentRequest{NamePrefix: name, MaxUses: 1}, false)
	if err != nil {
		x.t.Fatal(err)
	}
	res, err := x.h.client(enr.Token).Enroll(x.c, api.EnrollRequest{Name: name, Binding: api.Binding{Harness: "claude", SessionID: name}}, false)
	if err != nil {
		x.t.Fatal(err)
	}
	if err := config.Save(e.env["MYCO_CONFIG"], &config.Config{Hub: x.h.url, Agent: name, Token: res.Token}); err != nil {
		x.t.Fatal(err)
	}
	return e
}

func (x *secretTeam) join(project, agent string) {
	x.t.Helper()
	if _, err := x.owner.PutProjectMember(x.c, project, agent, api.ProjectMemberRequest{}); err != nil {
		x.t.Fatal(err)
	}
}

// page reads (body nil) or changes the project's secrets as the App's page
// does, and answers them by name.
func (x *secretTeam) page(d *appDevice, method, path string, body any) map[string]map[string]any {
	x.t.Helper()
	code, m, raw := d.do(method, "/app/hubs/"+d.hub+"/projects/"+path, body)
	if code != 200 {
		x.t.Fatalf("%s %s: %d %s", method, path, code, raw)
	}
	for _, v := range []string{fakeProjectValue, fakeProjectValue2, `"sealed"`} {
		if bytes.Contains(raw, []byte(v)) {
			x.t.Fatalf("%s %s: the page was sent a value: %s", method, path, raw)
		}
	}
	out := map[string]map[string]any{}
	for _, s := range m["secrets"].([]any) {
		s := s.(map[string]any)
		out[s["name"].(string)] = s
	}
	return out
}

func copyOf(s map[string]any, agent string) string {
	for _, a := range s["agents"].([]any) {
		if a := a.(map[string]any); a["agent"] == agent {
			return a["state"].(string)
		}
	}
	return ""
}

// uses runs a command with the secret ref and reports whether it got want.
func (x *secretTeam) uses(e *cliEnv, ref, want string) {
	x.t.Helper()
	code, out, errb := e.run(x.c, "secret", "run", "--with", ref+"=TOKEN", "--", "sh", "-c", `echo "got $TOKEN"; test "$TOKEN" = "`+want+`"`)
	if code != 0 {
		x.t.Fatalf("run with %s: exit %d\n%s%s", ref, code, out, errb)
	}
	if strings.Contains(out+errb, want) || !strings.Contains(out, "got [redacted:") {
		x.t.Fatalf("run with %s: not masked: %s%s", ref, out, errb)
	}
}

func (x *secretTeam) refused(e *cliEnv, why string, args ...string) {
	x.t.Helper()
	code, out, errb := e.run(x.c, args...)
	if code == 0 || !strings.Contains(errb, why) {
		x.t.Fatalf("myco %s: exit %d, want a refusal saying %q\n%s%s", strings.Join(args, " "), code, why, out, errb)
	}
}

func (x *secretTeam) stored(agent string) int {
	files, _ := filepath.Glob(filepath.Join(x.home, ".myco", "secrets", "values", "*", agent, "*.json"))
	return len(files)
}

func (x *secretTeam) hubNeverHad(values ...string) {
	x.t.Helper()
	var all []byte
	for _, suffix := range []string{"", "-wal"} {
		b, _ := os.ReadFile(x.h.db + suffix)
		all = append(all, b...)
	}
	for _, v := range values {
		if bytes.Contains(all, []byte(v)) {
			x.t.Fatal("the hub's database holds a value in the clear")
		}
	}
}

var runTrue = []string{"secret", "run", "--with", "API_KEY", "--", "sh", "-c", "true"}

// A project's secret is entered once, on the card of the agent that asked:
// the project's agents use it, one that joins later too; another person's
// agent waits for the owner's word; whoever leaves loses it.
func TestProjectSecretEnteredOnceForEveryAgent(t *testing.T) {
	x := newSecretTeam(t)
	c := x.c
	planner := x.agent("planner", adminToken)
	x.refused(planner, "not found", "secret", "request", "API_KEY", "--project", "nowhere", "--for-command", "sh", "--reason", "r")
	x.refused(planner, "not in project", "secret", "request", "API_KEY", "--project", "shop", "--for-command", "sh", "--reason", "r")
	x.join("shop", "planner")

	ask := []string{"secret", "request", "API_KEY", "--project", "shop", "--for-command", "sh", "--reason", "call the API"}
	if code, _, _ := planner.run(c, append(ask, "--dry-run")...); code != 10 {
		t.Fatalf("dry run exit %d", code)
	}
	var sec api.Secret
	if err := json.Unmarshal([]byte(planner.must(c, ask...)), &sec); err != nil || sec.State != "pending" || sec.Project != "shop" || sec.ApprovalID == "" {
		t.Fatalf("request %+v %v", sec, err)
	}
	ap := pendingApproval(t, c, x.owner, "project_secret_request")
	x.refused(planner, "waiting for the owner of project shop", runTrue...)
	// Approved without a value (an App from before project secrets): still open.
	if _, err := x.owner.DecideApproval(c, ap.ID, true); err == nil {
		t.Fatal("approved without a value")
	}
	enter := func(d *appDevice, body map[string]any) (int, []byte) {
		code, _, raw := d.do("POST", "/app/hubs/"+d.hub+"/secrets/enter", body)
		return code, raw
	}
	if code, raw := enter(x.app, map[string]any{"approval_id": ap.ID, "value": fakeProjectValue + "\n"}); code != 200 {
		t.Fatalf("enter: %d %s", code, raw)
	}
	x.uses(planner, "API_KEY", fakeProjectValue)
	x.hubNeverHad(fakeProjectValue)

	// It joins later, and never had a receiving key: its first try makes
	// one, the App sends it the value.
	builder := x.agent("builder", adminToken)
	x.join("shop", "builder")
	x.refused(builder, "not been sent to builder yet", runTrue...)
	if got := copyOf(x.page(x.app, "GET", "shop/secrets", nil)["API_KEY"], "builder"); got != "waiting" {
		t.Fatalf("builder's copy: %s", got)
	}
	x.uses(builder, "shop/API_KEY", fakeProjectValue)
	if got := copyOf(x.page(x.app, "GET", "shop/secrets", nil)["API_KEY"], "builder"); got != "received" {
		t.Fatalf("builder's copy after use: %s", got)
	}
	// Asking for what the project has bothers nobody.
	for _, args := range [][]string{{"secret", "request", "API_KEY", "--for-command", "sh", "--reason", "r"}, ask} {
		if err := json.Unmarshal([]byte(builder.must(c, args...)), &sec); err != nil || sec.Project != "shop" || sec.State != "active" {
			t.Fatalf("asked for what the project has: %+v %v", sec, err)
		}
	}
	if list, err := x.owner.Approvals(c, "pending"); err != nil || len(list) != 0 {
		t.Fatalf("cards made for a secret the project has: %+v %v", list, err)
	}

	// Bob's agent joins by itself (the team sees the project): it gets
	// nothing until the owner says so.
	guest := x.agent("guest", x.bob)
	if code, out, errb := guest.run(c, "project", "join", "--name", "shop"); code != 0 {
		if _, err := x.h.client(x.bob).PutProjectMember(c, "shop", "guest", api.ProjectMemberRequest{}); err != nil {
			t.Fatalf("join: %s%s %v", out, errb, err)
		}
	}
	x.refused(guest, "has not given guest", runTrue...)
	if got := copyOf(x.page(x.app, "GET", "shop/secrets", nil)["API_KEY"], "guest"); got != "confirm" {
		t.Fatalf("guest's copy: %s", got)
	}
	x.refused(guest, "has not given guest", runTrue...)
	x.page(x.app, "POST", "shop/secrets/API_KEY/send", map[string]any{"agents": []string{"guest"}})
	x.uses(guest, "API_KEY", fakeProjectValue)
	// Nor does Bob manage it, or see it.
	bob := newAppDevice(t, x.h.url, x.bob)
	if code, _, raw := bob.do("GET", "/app/hubs/"+bob.hub+"/projects/shop/secrets", nil); code != 403 {
		t.Fatalf("bob reads the project's secrets: %d %s", code, raw)
	}
	if code, _, raw := bob.do("POST", "/app/hubs/"+bob.hub+"/projects/shop/secrets/enter", map[string]any{"name": "API_KEY", "value": fakeOwnValue, "commands": []string{"sh"}}); code != 403 {
		t.Fatalf("bob entered a value: %d %s", code, raw)
	}
	x.refused(planner, "", "secret", "revoke", "shop/API_KEY")

	// Allowed once: that agent, one time. Always: the whole project.
	env := []string{"secret", "run", "--with", "API_KEY=TOKEN", "--", "env"}
	x.refused(builder, "approval_pending", env...)
	if _, err := x.owner.ApproveWith(c, pendingApproval(t, c, x.owner, "secret_command").ID, api.SecretCommandNarrow{}); err != nil {
		t.Fatal(err)
	}
	x.refused(planner, "approval_pending", env...)
	builder.must(c, env...)
	if _, err := x.owner.ApproveWith(c, pendingApproval(t, c, x.owner, "secret_command").ID, api.SecretCommandNarrow{Remember: true}); err != nil {
		t.Fatal(err)
	}
	for _, e := range []*cliEnv{planner, builder, guest} {
		if out := e.must(c, env...); strings.Contains(out, fakeProjectValue) {
			t.Fatal("env printed the value")
		}
	}
	entries, err := x.owner.Audit(c, client.AuditFilter{})
	if err != nil {
		t.Fatal(err)
	}
	used := map[string]bool{}
	for _, e := range entries {
		if e.Action == "secret.use" && e.Target == "API_KEY" && strings.Contains(e.Detail, "project shop") {
			used[e.Actor] = true
		}
	}
	if !used["planner"] || !used["builder"] || !used["guest"] {
		t.Fatalf("uses in the audit log: %v", used)
	}

	// The guest leaves: refused at once, its computer deletes its copy.
	if x.stored("guest") != 1 {
		t.Fatalf("guest stores %d", x.stored("guest"))
	}
	if _, err := x.owner.RemoveProjectMember(c, "shop", "guest"); err != nil {
		t.Fatal(err)
	}
	x.refused(guest, "not found", runTrue...)
	guest.must(c, "secret", "list")
	if x.stored("guest") != 0 {
		t.Fatal("an agent that left keeps the project's secret")
	}
	// Back again, it waits for the owner's word again.
	x.join("shop", "guest")
	x.refused(guest, "has not given guest", runTrue...)

	// Revoked: every computer deletes it.
	x.page(x.app, "DELETE", "shop/secrets/API_KEY", nil)
	for name, e := range map[string]*cliEnv{"planner": planner, "builder": builder} {
		x.refused(e, "revoked", runTrue...)
		if x.stored(name) != 0 {
			t.Fatalf("%s keeps a revoked secret", name)
		}
	}
}

// Entered on the project's page; a second device of the owner's; a new
// value; the agent's own secret first; two projects; a deleted project.
func TestProjectSecretPageDevicesAndPrecedence(t *testing.T) {
	x := newSecretTeam(t)
	c := x.c
	x.project("lab", "members")
	planner := x.agent("planner", adminToken)
	x.join("shop", "planner")
	secs := x.page(x.app, "POST", "shop/secrets/enter", map[string]any{"name": "API_KEY", "value": fakeProjectValue, "commands": []string{"sh"}, "reason": "the shop's API"})
	if got := copyOf(secs["API_KEY"], "planner"); got != "no_key" {
		t.Fatalf("planner's copy: %s", got)
	}
	planner.must(c, "secret", "list") // makes its key
	x.page(x.app, "GET", "shop/secrets", nil)
	x.uses(planner, "API_KEY", fakeProjectValue)

	// The owner's second device opens it once the first sealed it for it.
	tok, err := x.h.admin().CreateConsoleToken(c, "owner-laptop")
	if err != nil {
		t.Fatal(err)
	}
	laptop := newAppDevice(t, x.h.url, tok.Token)
	if s := x.page(laptop, "GET", "shop/secrets", nil)["API_KEY"]; s["readable"] == true {
		t.Fatal("a device it was not sealed for opened it")
	}
	x.page(x.app, "GET", "shop/secrets", nil)
	if s := x.page(laptop, "GET", "shop/secrets", nil)["API_KEY"]; s["readable"] != true {
		t.Fatalf("not sealed for the new device: %v", s)
	}
	secs = x.page(laptop, "POST", "shop/secrets/enter", map[string]any{"name": "API_KEY", "value": fakeProjectValue2})
	if v := secs["API_KEY"]["version"]; v != float64(2) {
		t.Fatalf("version %v", v)
	}
	x.uses(planner, "API_KEY", fakeProjectValue2)

	// Its own of the same name wins while it is usable.
	if code, _, errb := planner.runIn(c, fakeOwnValue+"\n", "secret", "set", "API_KEY", "--for-command", "sh", "--file", "-"); code != 0 {
		t.Fatalf("set: %s", errb)
	}
	x.uses(planner, "API_KEY", fakeOwnValue)
	x.uses(planner, "shop/API_KEY", fakeProjectValue2)
	// A client from before project secrets sees and gets its own only.
	var old struct {
		Secrets    []api.Secret         `json:"secrets"`
		Deliveries []api.SecretDelivery `json:"deliveries"`
	}
	x.page(x.app, "POST", "shop/secrets/enter", map[string]any{"name": "SECOND", "value": fakeProjectValue, "commands": []string{"sh"}})
	for _, path := range []string{"/v1/me/secrets", "/v1/me/secret-deliveries"} {
		x.asAgent(planner, path, &old)
	}
	if len(old.Secrets) != 1 || old.Secrets[0].Project != "" || len(old.Deliveries) != 0 {
		t.Fatalf("an older client was given project secrets: %+v", old)
	}
	planner.must(c, "secret", "revoke", "API_KEY")
	x.uses(planner, "API_KEY", fakeProjectValue2)

	// Two projects with the name: it must say which.
	x.join("lab", "planner")
	x.page(x.app, "POST", "lab/secrets/enter", map[string]any{"name": "API_KEY", "value": fakeProjectValue, "commands": []string{"sh"}})
	x.refused(planner, "more than one of your projects", runTrue...)
	x.uses(planner, "lab/API_KEY", fakeProjectValue)

	// A deleted project's secrets go with it.
	before := x.stored("planner")
	if err := x.owner.DeleteProject(c, "lab"); err != nil {
		t.Fatal(err)
	}
	x.uses(planner, "API_KEY", fakeProjectValue2)
	planner.must(c, "secret", "list")
	if n := x.stored("planner"); n != before-1 {
		t.Fatalf("stores %d after the project was deleted, %d before", n, before)
	}
	// An archived one's are not usable, and come back with it.
	archived := true
	if _, err := x.owner.UpdateProject(c, "shop", api.UpdateProjectRequest{Archived: &archived}); err != nil {
		t.Fatal(err)
	}
	x.refused(planner, "", "secret", "run", "--with", "shop/API_KEY", "--", "sh", "-c", "true")
	planner.must(c, "secret", "list")
	if x.stored("planner") != 0 {
		t.Fatal("an archived project's secrets stay on the computer")
	}
	archived = false
	if _, err := x.owner.UpdateProject(c, "shop", api.UpdateProjectRequest{Archived: &archived}); err != nil {
		t.Fatal(err)
	}
	x.page(x.app, "GET", "shop/secrets", nil)
	x.uses(planner, "API_KEY", fakeProjectValue2)
	x.hubNeverHad(fakeProjectValue, fakeProjectValue2, fakeOwnValue)
}

// asAgent reads a route as an older client of e's agent would.
func (x *secretTeam) asAgent(e *cliEnv, path string, out any) {
	x.t.Helper()
	b, err := os.ReadFile(e.env["MYCO_CONFIG"])
	if err != nil {
		x.t.Fatal(err)
	}
	tok := ""
	for _, line := range strings.Split(string(b), "\n") {
		if v, ok := strings.CutPrefix(line, "token: "); ok {
			tok = strings.Trim(v, `"' `)
		}
	}
	req, _ := http.NewRequestWithContext(x.c, "GET", x.h.url+path, nil)
	req.Header.Set("Authorization", "Bearer "+tok)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		x.t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 || json.NewDecoder(resp.Body).Decode(out) != nil {
		x.t.Fatalf("GET %s: %d", path, resp.StatusCode)
	}
}

// An agent asks for itself; its owner answers for the project instead.
func TestSecretRequestAnsweredForTheProject(t *testing.T) {
	x := newSecretTeam(t)
	c := x.c
	planner, builder := x.agent("planner", adminToken), x.agent("builder", adminToken)
	x.join("shop", "planner")
	x.join("shop", "builder")
	planner.must(c, "secret", "request", "API_KEY", "--for-command", "sh", "--reason", "call the API")
	builder.must(c, "secret", "list")
	ap := pendingApproval(t, c, x.owner, "secret_request")
	code, m, raw := x.app.do("GET", "/app/hubs/"+x.app.hub+"/secrets/share-options?agent=planner&name=API_KEY", nil)
	if code != 200 || len(m["projects"].([]any)) != 1 {
		t.Fatalf("share options: %d %s", code, raw)
	}
	if code, _, raw := x.app.do("POST", "/app/hubs/"+x.app.hub+"/secrets/enter", map[string]any{"approval_id": ap.ID, "value": fakeProjectValue, "project": "shop"}); code != 200 {
		t.Fatalf("enter: %d %s", code, raw)
	}
	x.uses(planner, "API_KEY", fakeProjectValue)
	x.uses(builder, "API_KEY", fakeProjectValue)
	var list struct {
		Secrets []api.Secret `json:"secrets"`
	}
	if err := json.Unmarshal([]byte(planner.must(c, "secret", "list")), &list); err != nil || len(list.Secrets) != 1 || list.Secrets[0].Project != "shop" {
		t.Fatalf("list %+v %v", list, err)
	}
	// Refused: nobody has it, and asking again makes a new card.
	ask := []string{"secret", "request", "OTHER", "--project", "shop", "--for-command", "sh", "--reason", "r"}
	planner.must(c, ask...)
	ap = pendingApproval(t, c, x.owner, "project_secret_request")
	if _, err := x.owner.DecideApproval(c, ap.ID, false); err != nil {
		t.Fatal(err)
	}
	x.refused(planner, "denied", "secret", "run", "--with", "OTHER", "--", "sh", "-c", "true")
	builder.must(c, ask...)
	if next := pendingApproval(t, c, x.owner, "project_secret_request"); next.ID == ap.ID {
		t.Fatal("no new card after a refusal")
	}
}

// An agent whose receiving key is another one now (set up again, or the hub
// swapped it) is sent nothing until the owner says so. Waiting for messages
// is enough for an agent of a project to have a key.
func TestProjectSecretChangedKeyWaitsForTheOwner(t *testing.T) {
	x := newSecretTeam(t)
	c := x.c
	planner := x.agent("planner", adminToken)
	x.join("shop", "planner")
	if code, out, errb := planner.run(c, "inbox", "wait", "--timeout", "1s"); code != 7 {
		t.Fatalf("inbox wait: exit %d %s%s", code, out, errb)
	}
	secs := x.page(x.app, "POST", "shop/secrets/enter", map[string]any{"name": "API_KEY", "value": fakeProjectValue, "commands": []string{"sh"}})
	if got := copyOf(secs["API_KEY"], "planner"); got != "waiting" {
		t.Fatalf("the copy of an agent that waited for messages: %s", got)
	}
	x.uses(planner, "API_KEY", fakeProjectValue)

	path := planner.env["MYCO_CONFIG"]
	cfg, err := config.Load(path)
	if err != nil {
		t.Fatal(err)
	}
	cfg.SecretKey = ""
	if err := config.Save(path, cfg); err != nil {
		t.Fatal(err)
	}
	planner.must(c, "secret", "list")
	if got := copyOf(x.page(x.app, "GET", "shop/secrets", nil)["API_KEY"], "planner"); got != "confirm" {
		t.Fatalf("the copy of an agent with another key: %s", got)
	}
	x.refused(planner, "has not given planner", runTrue...)
	// A new value does not go to the unknown key either.
	x.page(x.app, "POST", "shop/secrets/enter", map[string]any{"name": "API_KEY", "value": fakeProjectValue2})
	x.refused(planner, "has not given planner", runTrue...)
	x.page(x.app, "POST", "shop/secrets/API_KEY/send", map[string]any{"agents": []string{"planner"}})
	x.uses(planner, "API_KEY", fakeProjectValue2)
}
