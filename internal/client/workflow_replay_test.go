package client

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/myco-ai/myco/internal/api"
)

func TestWorkflowMutationsDoNotReplayFromLAN(t *testing.T) {
	for _, action := range []string{"start", "retry-run", "cancel-step", "retry-step"} {
		t.Run(action, func(t *testing.T) {
			var local atomic.Int32
			direct := 0
			hub := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				local.Add(1)
				io.WriteString(w, `{}`)
			}))
			defer hub.Close()
			port := hub.URL[strings.LastIndex(hub.URL, ":")+1:]
			c, err := New("http://192.168.50.25:"+port, "fixture")
			if err != nil {
				t.Fatal(err)
			}
			c.http.Transport.(withRequestID).base.(*lanHub).base = rtFunc(func(r *http.Request) (*http.Response, error) {
				direct++ // applied; the response alone was lost
				io.Copy(io.Discard, r.Body)
				r.Body.Close()
				return &http.Response{StatusCode: 503, Body: io.NopCloser(strings.NewReader("unknown result")), Request: r}, nil
			})
			switch action {
			case "start":
				_, _, err = c.StartWorkflow(t.Context(), "demo", nil, false)
			case "retry-run":
				_, err = c.RetryWorkflowRun(t.Context(), "run", "failed")
			case "cancel-step":
				_, err = c.WorkflowStepAction(t.Context(), "run", "rs_current", api.WorkflowStepCancel)
			case "retry-step":
				_, err = c.WorkflowStepAction(t.Context(), "run", "rs_current", api.WorkflowStepRetry)
			}
			if err == nil || direct != 1 || local.Load() != 0 {
				t.Fatalf("workflow mutation replayed: %v direct=%d local=%d", err, direct, local.Load())
			}
		})
	}
}
