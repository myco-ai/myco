package testutil

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/myco-ai/myco/internal/infra/connectcf"
)

const ConnectAccountSecret = "fixture-account-secret-not-a-run-token"

type cfDNS struct {
	ID      string `json:"id"`
	Type    string `json:"type"`
	Name    string `json:"name"`
	Content string `json:"content"`
	Proxied bool   `json:"proxied"`
}

// ConnectCloudflare is an offline HTTP contract fixture, never a real account.
type ConnectCloudflare struct {
	OmitCount, NullZoneQuota                 bool
	mu                                       sync.Mutex
	Server                                   *httptest.Server
	Tunnels                                  map[string]string
	DNS                                      map[string]cfDNS
	Origins                                  []string
	Next                                     int
	Quota, Usage, BaseTunnels, NameConflicts int
	Fail                                     string
	Calls                                    int
}

func NewConnectCloudflare(t *testing.T) *ConnectCloudflare {
	t.Helper()
	f := &ConnectCloudflare{Tunnels: map[string]string{}, DNS: map[string]cfDNS{}, Quota: 200}
	f.Server = httptest.NewServer(http.HandlerFunc(f.serve))
	t.Cleanup(f.Server.Close)
	return f
}

type cfRewrite struct {
	base      *url.URL
	transport http.RoundTripper
}

func (t cfRewrite) RoundTrip(r *http.Request) (*http.Response, error) {
	c := r.Clone(r.Context())
	u := *r.URL
	u.Scheme = t.base.Scheme
	u.Host = t.base.Host
	c.URL = &u
	return t.transport.RoundTrip(c)
}
func (f *ConnectCloudflare) Provider(t *testing.T) *connectcf.Provider {
	t.Helper()
	u, _ := url.Parse(f.Server.URL)
	p, err := connectcf.NewWithClient(strings.Repeat("a", 32), strings.Repeat("b", 32), ConnectAccountSecret, &http.Client{Transport: cfRewrite{u, http.DefaultTransport}})
	if err != nil {
		t.Fatal(err)
	}
	return p
}
func (f *ConnectCloudflare) Counts() (int, int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.Tunnels), len(f.DNS)
}
func (f *ConnectCloudflare) SetFailure(stage string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.Fail = stage
}
func (f *ConnectCloudflare) Snapshot() (int, []string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.Calls, append([]string(nil), f.Origins...)
}
func (f *ConnectCloudflare) serve(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.Calls++
	if r.Header.Get("Authorization") != "Bearer "+ConnectAccountSecret {
		http.Error(w, "invalid fixture authorization", 401)
		return
	}
	path := strings.TrimPrefix(r.URL.Path, "/client/v4")
	reply := func(v any) { json.NewEncoder(w).Encode(map[string]any{"success": true, "result": v}) }
	fail := func() { http.Error(w, ConnectAccountSecret+" must be redacted", 503) }
	if strings.HasSuffix(path, "/dns_records/usage") {
		if f.Fail == "quota" {
			fail()
			return
		}
		if f.NullZoneQuota && strings.HasPrefix(path, "/zones/") {
			reply(map[string]any{"record_quota": nil, "record_usage": 0})
			return
		}
		reply(map[string]any{"record_quota": f.Quota, "record_usage": f.Usage + len(f.DNS)})
		return
	}
	if strings.HasSuffix(path, "/cfd_tunnel") {
		if r.Method == "GET" {
			rows := []map[string]string{}
			for name, id := range f.Tunnels {
				if q := r.URL.Query().Get("name"); q == "" || name == q {
					rows = append(rows, map[string]string{"id": id, "name": name})
				}
			}
			if r.URL.Query().Get("name") == "" {
				for i := 0; i < f.BaseTunnels; i++ {
					rows = append(rows, map[string]string{"id": fmt.Sprint("existing-", i)})
				}
			}
			if r.URL.Query().Get("name") == "" {
				total := len(rows)
				page, _ := strconv.Atoi(r.URL.Query().Get("page"))
				if page < 1 {
					page = 1
				}
				start := min((page-1)*100, total)
				end := min(start+100, total)
				if f.OmitCount {
					reply(rows[start:end])
				} else {
					json.NewEncoder(w).Encode(map[string]any{"success": true, "result": rows[start:end], "result_info": map[string]int{"total_count": total}})
				}
			} else {
				reply(rows)
			}
			return
		}
		if f.Fail == "tunnel" {
			fail()
			return
		}
		var in struct {
			Name      string `json:"name"`
			ConfigSrc string `json:"config_src"`
		}
		if json.NewDecoder(r.Body).Decode(&in) != nil || in.Name == "" || in.ConfigSrc != "cloudflare" {
			http.Error(w, "bad tunnel", 400)
			return
		}
		f.Next++
		id := fmt.Sprintf("tunnel-%d", f.Next)
		f.Tunnels[in.Name] = id
		if f.Fail == "tunnel-response" {
			fail()
			return
		}
		reply(map[string]string{"id": id})
		return
	}
	if strings.Contains(path, "/cfd_tunnel/") {
		parts := strings.Split(path, "/")
		id := parts[4]
		if strings.HasSuffix(path, "/configurations") {
			if f.Fail == "configure" {
				fail()
				return
			}
			var in struct {
				Config struct {
					Ingress []struct{ Hostname, Service string }
				}
			}
			json.NewDecoder(r.Body).Decode(&in)
			if len(in.Config.Ingress) != 2 || in.Config.Ingress[1].Service != "http_status:404" {
				http.Error(w, "missing catchall", 400)
				return
			}
			f.Origins = append(f.Origins, in.Config.Ingress[0].Service)
			reply(map[string]any{})
			return
		}
		if strings.HasSuffix(path, "/token") {
			reply("fixture-run-token-" + id)
			return
		}
		if strings.HasSuffix(path, "/connections") {
			reply(map[string]any{})
			return
		}
		if r.Method == "DELETE" {
			if f.Fail == "delete-tunnel" {
				fail()
				return
			}
			for name, v := range f.Tunnels {
				if v == id {
					delete(f.Tunnels, name)
				}
			}
			reply(map[string]string{"id": id})
			return
		}
	}
	if strings.HasSuffix(path, "/dns_records") {
		if r.Method == "GET" {
			rows := []cfDNS{}
			if f.NameConflicts > 0 && r.URL.Query().Get("per_page") == "1" {
				f.NameConflicts--
				record := cfDNS{ID: "unrelated", Name: r.URL.Query().Get("name"), Type: "A", Content: "192.0.2.10"}
				f.DNS[record.ID] = record
				rows = append(rows, record)
			} else {
				for _, v := range f.DNS {
					if q := r.URL.Query().Get("name"); q == "" || v.Name == q {
						rows = append(rows, v)
					}
				}
			}
			reply(rows)
			return
		}
		if f.Fail == "dns" {
			fail()
			return
		}
		var in cfDNS
		json.NewDecoder(r.Body).Decode(&in)
		if in.Type != "CNAME" || !in.Proxied || !strings.HasSuffix(in.Content, ".cfargotunnel.com") {
			http.Error(w, "invalid DNS", 400)
			return
		}
		f.Next++
		in.ID = fmt.Sprintf("dns-%d", f.Next)
		f.DNS[in.ID] = in
		if f.Fail == "dns-response" {
			fail()
			return
		}
		reply(in)
		return
	}
	if strings.Contains(path, "/dns_records/") && r.Method == "DELETE" {
		if f.Fail == "delete-dns" {
			fail()
			return
		}
		id := path[strings.LastIndex(path, "/")+1:]
		delete(f.DNS, id)
		reply(map[string]string{"id": id})
		return
	}
	http.Error(w, "unexpected fake Cloudflare route", 404)
}
