package httpapi_test

import (
	"fmt"
	"github.com/myco-ai/myco/internal/app"
	"strings"
	"testing"
)

func TestCallHTTPDailyLimitIsPersonalAndLegacySafe(t *testing.T) {
	h := newHub(t, app.DefaultMessagePolicy())
	agent := h.register("worker", nil)
	owner := str(h.do("POST", "/v1/console/tokens", adminToken, map[string]any{"name": "quota-owner"}).want(t, 201).body, "token")
	link := str(h.do("POST", "/v1/members", adminToken, map[string]any{"name": "other-admin", "role": "admin"}).want(t, 201).body, "link")
	other := str(h.do("POST", "/v1/console/pair", "", map[string]any{"code": link[strings.LastIndex(link, "/")+1:], "device": "phone"}).want(t, 201).body, "token")
	const path = "/v1/console/call-policy"
	policy := h.do("GET", path, owner, nil).want(t, 200).body
	if policy["daily_limit"] != float64(3) {
		t.Fatal("default limit missing", policy)
	}
	policy["daily_limit"] = 10
	h.do("PUT", path, agent, policy).wantErr(t, 403, "permission_denied")
	policy = h.do("PUT", path, owner, policy).want(t, 200).body
	if policy["daily_limit"] != float64(10) {
		t.Fatal("configured quota not returned", policy)
	}
	stale := map[string]any{"version": 0, "daily_limit": 1}
	h.do("PUT", path, owner, stale).wantErr(t, 409, "conflict")
	for _, invalid := range []any{-1, 101, 1.5, "10"} {
		t.Run(fmt.Sprint(invalid), func(t *testing.T) {
			policy["daily_limit"] = invalid
			h.do("PUT", path, owner, policy).wantErr(t, 400, "invalid_argument")
		})
	}
	delete(policy, "daily_limit")
	policy = h.do("PUT", path, owner, policy).want(t, 200).body
	if policy["daily_limit"] != float64(10) {
		t.Fatal("old client reset quota", policy)
	}
	otherPolicy := h.do("GET", path, other, nil).want(t, 200).body
	if otherPolicy["daily_limit"] != float64(3) {
		t.Fatal("one owner's quota changed another's", otherPolicy)
	}
	otherPolicy["daily_limit"] = 1
	h.do("PUT", path, other, otherPolicy).want(t, 200)
	if h.do("GET", path, owner, nil).want(t, 200).body["daily_limit"] != float64(10) {
		t.Fatal("another admin modified owner's quota")
	}
}

func TestCallHTTPHumanConsentAndAgentIsolation(t *testing.T) {
	h := newHub(t, app.DefaultMessagePolicy())
	a := h.register("worker", nil)
	other := h.register("stranger", nil)
	task := h.send(other, "worker", "Please check")
	for _, path := range []string{"/v1/console/calls", "/v1/console/call-policy"} {
		h.do("GET", path, a, nil).want(t, 403)
	}
	h.do("PUT", "/v1/console/call-policy", a, map[string]any{"enabled": true}).want(t, 403)
	h.do("POST", "/v1/notify/call", other, map[string]any{"task_id": task, "reason": "Please check"}).wantErr(t, 403, "permission_denied")
	h.do("POST", "/v1/notify/call", a, map[string]any{"task_id": task, "reason": "Please check", "channel": "phone"}).want(t, 200)
	// Agent register inherits the owner's identity; requests default to disabled.
	r := h.do("POST", "/v1/notify/call", a, map[string]any{"task_id": task, "reason": "Please check", "channel": "app_call", "urgency": "urgent"}).want(t, 200)
	if r.body["state"] != "failed" || r.body["detail"] != "disabled" || r.body["urgency"] != "normal" {
		t.Fatalf("default consent/priority: %s", r.raw)
	}
	id := str(r.body, "id")
	if id == "" {
		t.Fatal("no call ID")
	}
	status := h.do("GET", "/v1/notify/calls/"+id, a, nil).want(t, 200).body
	if status["outcome"] != "failed" || status["detail"] != "disabled" || status["outcome_at"] == nil {
		t.Fatal("missing caller status", status)
	}
	h.do("GET", "/v1/notify/calls/"+id, other, nil).wantErr(t, 404, "not_found")
	h.do("GET", "/v1/notify/calls/"+id, "", nil).wantErr(t, 401, "unauthenticated")
	for _, private := range []string{"owner", "agent_id", "device", "lease_until", "human_approved"} {
		if _, ok := r.body[private]; ok {
			t.Fatal("private field exposed", private)
		}
	}
	link := str(h.do("POST", "/v1/members", adminToken, map[string]any{"name": "dan", "role": "admin"}).want(t, 201).body, "link")
	dan := str(h.do("POST", "/v1/console/pair", "", map[string]any{"code": link[strings.LastIndex(link, "/")+1:], "device": "test"}).want(t, 201).body, "token")
	h.do("POST", "/v1/console/calls/"+id+"/action", dan, map[string]any{"action": "approve"}).wantErr(t, 404, "not_found")
	h.do("PUT", "/v1/console/call-policy", dan, map[string]any{"enabled": true, "zone": "UTC", "grants": []any{map[string]any{"agent": "worker", "event": "question"}}}).wantErr(t, 403, "permission_denied")
	ownerToken := str(h.do("POST", "/v1/console/tokens", adminToken, map[string]any{"name": "call-desktop"}).want(t, 201).body, "token")
	h.do("PUT", "/v1/console/calls/presence", adminToken, map[string]any{"available": true}).want(t, 403)
	// Repeated terminal callbacks cannot reactivate or transfer a call.
	r = h.do("POST", "/v1/console/calls/"+id+"/action", ownerToken, map[string]any{"action": "accept"}).want(t, 200)
	if r.body["state"] != "failed" {
		t.Fatal("terminal call restarted")
	}
	h.do("PUT", "/v1/console/call-policy", ownerToken, map[string]any{"version": 0, "enabled": true, "zone": "UTC", "quiet_from": 0, "quiet_to": 0, "grants": []any{}}).want(t, 200)
	h.do("PUT", "/v1/console/calls/presence", ownerToken, map[string]any{"available": true}).want(t, 200)
	next := h.do("POST", "/v1/notify/call", a, map[string]any{"task_id": task, "reason": "Please check"}).want(t, 200)
	nextID := str(next.body, "id")
	if nextID == id || next.body["state"] != "requested" || next.body["needs_approval"] != false {
		t.Fatal("disabled request could not be retried after enabling calls")
	}
	h.do("POST", "/v1/console/calls/"+nextID+"/action", ownerToken, map[string]any{"action": "ring"}).want(t, 200)
	connected := h.do("POST", "/v1/console/calls/"+nextID+"/action", ownerToken, map[string]any{"action": "accept"}).want(t, 200)
	if connected.body["state"] != "connected" {
		t.Fatal("call was not connected")
	}
	h.do("GET", "/v1/console/calls/"+nextID+"/connected", ownerToken, nil).want(t, 200)
	h.do("GET", "/v1/console/calls/"+nextID+"/connected", dan, nil).wantErr(t, 404, "not_found")
	for _, token := range []string{a, other} {
		h.do("GET", "/v1/console/calls/"+nextID+"/context", token, nil).want(t, 403)
		h.do("POST", "/v1/console/calls/"+nextID+"/transcript", token, map[string]any{"entry_id": "u1", "body": "deploy"}).want(t, 403)
	}
	h.do("GET", "/v1/console/calls/"+nextID+"/context", adminToken, nil).want(t, 403)
	h.do("POST", "/v1/console/calls/"+nextID+"/transcript", adminToken, map[string]any{"entry_id": "u1", "body": "deploy"}).want(t, 403)
	h.do("GET", "/v1/console/calls/"+nextID+"/context", dan, nil).wantErr(t, 404, "not_found")
	context := h.do("GET", "/v1/console/calls/"+nextID+"/context", ownerToken, nil).want(t, 200)
	if str(context.body, "agent_name") != "worker" {
		t.Fatal("call identity missing")
	}
	first := h.do("POST", "/v1/console/calls/"+nextID+"/transcript", ownerToken, map[string]any{"entry_id": "u1", "body": "Deploy now (consultation only)"}).want(t, 200)
	duplicate := h.do("POST", "/v1/console/calls/"+nextID+"/transcript", ownerToken, map[string]any{"entry_id": "u1", "body": "Deploy now (consultation only)"}).want(t, 200)
	if str(first.body, "id") != str(duplicate.body, "id") || str(first.body, "type") != "note" || str(first.body, "status") != "done" || str(first.body, "reply_to") != task {
		t.Fatal("record was executable, duplicated or misrouted")
	}
	h.do("POST", "/v1/console/calls/"+nextID+"/action", ownerToken, map[string]any{"action": "end"}).want(t, 200)
	status = h.do("GET", "/v1/notify/calls/"+nextID, a, nil).want(t, 200).body
	if status["state"] != "ended" || status["outcome"] != "connected" || status["connected_at"] != connected.body["connected_at"] {
		t.Fatal("connected-and-ended status", status)
	}
	h.do("POST", "/v1/console/calls/"+nextID+"/action", ownerToken, map[string]any{"action": "end"}).want(t, 200)
	mail := messages(t, h.do("POST", "/v1/inbox/pull", a, map[string]any{"types": []string{"note"}}).want(t, 200))
	results := 0
	for _, m := range mail {
		if strings.Contains(str(m, "body"), "Call: "+nextID+"\n") {
			results++
			if str(m, "thread_id") != task || str(m, "reply_to") != task || str(m, "from") != "@admin" {
				t.Fatal("result misrouted", m)
			}
		}
	}
	if results != 1 {
		t.Fatalf("want one result in caller inbox, got %d", results)
	}

}

func TestCallQuietPolicyDelegationPersonalConsoleAndFieldIsolation(t *testing.T) {
	h := newHub(t, app.DefaultMessagePolicy())
	agent := h.register("quiet-editor", nil)
	owner := str(h.do("POST", "/v1/console/tokens", adminToken, map[string]any{"name": "ios-phone"}).want(t, 201).body, "token")
	const human = "/v1/console/call-policy"
	const delegated = "/v1/notify/call-policy/quiet-hours"
	policy := h.do("GET", human, owner, nil).want(t, 200).body
	input := map[string]any{"version": policy["version"], "quiet_from": 1380, "quiet_to": 420}
	h.do("PUT", delegated, agent, input).wantErr(t, 403, "permission_denied")
	link := str(h.do("POST", "/v1/members", adminToken, map[string]any{"name": "quiet-other-owner", "role": "admin"}).want(t, 201).body, "link")
	other := str(h.do("POST", "/v1/console/pair", "", map[string]any{"code": link[strings.LastIndex(link, "/")+1:], "device": "other-phone"}).want(t, 201).body, "token")
	foreign := h.do("GET", human, other, nil).want(t, 200).body
	foreign["quiet_editors"] = []any{map[string]any{"agent": "quiet-editor"}}
	h.do("PUT", human, other, foreign).wantErr(t, 403, "permission_denied")
	policy["zone"] = "Asia/Shanghai"
	policy["quiet_editors"] = []any{map[string]any{"agent": "quiet-editor"}}
	policy = h.do("PUT", human, owner, policy).want(t, 200).body
	input["version"] = policy["version"]
	for _, forbidden := range []string{"daily_limit", "enabled", "grants", "quiet_editors", "zone"} {
		bad := map[string]any{}
		for k, v := range input {
			bad[k] = v
		}
		bad[forbidden] = true
		h.do("PUT", delegated, agent, bad).wantErr(t, 400, "invalid_argument")
	}
	h.do("PUT", human, agent, policy).wantErr(t, 403, "permission_denied")
	h.do("PUT", delegated+"?dry_run=true", agent, input).want(t, 200)
	if h.do("GET", human, owner, nil).want(t, 200).body["version"] != policy["version"] {
		t.Fatal("dry wrote policy")
	}
	got := h.do("PUT", delegated, agent, input).want(t, 200).body
	if got["can_edit"] != true || got["quiet_from"] != float64(1380) {
		t.Fatal(got)
	}
	for _, field := range []string{"daily_limit", "enabled", "grants", "quiet_editors"} {
		if _, ok := got[field]; ok {
			t.Fatal("agent DTO exposes broader policy", field)
		}
	}
	h.do("PUT", delegated, agent, input).wantErr(t, 409, "conflict")
	policy = h.do("GET", human, owner, nil).want(t, 200).body
	if policy["daily_limit"] != float64(3) || policy["enabled"] != false {
		t.Fatal("delegated edit changed consent/quota")
	}
	// An older iOS client can still edit its owner's quiet hours, without
	// losing a permission that its model does not know about.
	delete(policy, "quiet_editors")
	policy["quiet_from"] = 1200
	policy = h.do("PUT", human, owner, policy).want(t, 200).body
	if len(policy["quiet_editors"].([]any)) != 1 {
		t.Fatal("old client erased delegation")
	}
	policy["quiet_editors"] = []any{}
	policy = h.do("PUT", human, owner, policy).want(t, 200).body
	input["version"] = policy["version"]
	h.do("PUT", delegated, agent, input).wantErr(t, 403, "permission_denied")
}
