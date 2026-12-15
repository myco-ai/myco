package client

import (
	"testing"
)

func TestPushOldHubRouteIsUnsupported(t *testing.T) {
	e := &Error{Status: 404, Code: "not_found", Message: "no route for POST /v1/console/push-device"}
	out := pushClientError(e)
	got, ok := AsError(out)
	if !ok || got.Code != "unsupported" || got.Retryable {
		t.Fatal("old Hub not recognized", out)
	}
	e = &Error{Status: 404, Code: "not_found", Message: "device missing"}
	out = pushClientError(e)
	got, _ = AsError(out)
	if got.Code != "not_found" {
		t.Fatal("real missing resource hidden")
	}
}
