package client

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/myco-ai/myco/internal/api"
)

// A hub from before the service field refuses unknown fields: the client
// reports the machine again without it, so joining still registers it.
func TestReportMachineWithoutServiceOnOlderHub(t *testing.T) {
	var bodies []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		bodies = append(bodies, string(b))
		if strings.Contains(string(b), `"service"`) {
			w.WriteHeader(http.StatusBadRequest)
			json.NewEncoder(w).Encode(api.Error{Code: "invalid_argument", Message: `invalid JSON body: json: unknown field "service"`})
			return
		}
		w.Write([]byte(`{"machine_id":"mch_1","name":"box"}`))
	}))
	defer srv.Close()
	c, _ := New(srv.URL, "fixture")
	r := api.MachineReport{Fingerprint: strings.Repeat("f", 64), Name: "box", Service: &api.MachineService{Manager: "none", Error: "no bus"}}
	if err := c.ReportMachine(context.Background(), r); err != nil {
		t.Fatal(err)
	}
	if len(bodies) != 2 || strings.Contains(bodies[1], "service") {
		t.Fatalf("bodies %q", bodies)
	}
	// Other refusals are not retried.
	bodies = nil
	r.Fingerprint = "short"
	srv.Config.Handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		bodies = append(bodies, "x")
		w.WriteHeader(http.StatusBadRequest)
		json.NewEncoder(w).Encode(api.Error{Code: "invalid_argument", Message: "machine fingerprint must be 16-128 characters"})
	})
	if err := c.ReportMachine(context.Background(), r); err == nil || len(bodies) != 1 {
		t.Fatalf("err %v after %d calls", err, len(bodies))
	}
}
