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

}
