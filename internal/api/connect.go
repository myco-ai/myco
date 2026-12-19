package api

import "time"

// ConnectReadiness is a local observation, not the account's provisioning state.
type ConnectReadiness struct {
	State            string    `json:"state"` // unknown, connecting, connected, disconnected
	ReadyConnections int       `json:"ready_connections"`
	CheckedAt        time.Time `json:"checked_at"`
	Since            time.Time `json:"since,omitempty"`
	Diagnostic       string    `json:"diagnostic,omitempty"`   // dns_error, fake_ip or edge_unreachable
	Stage            string    `json:"stage,omitempty"`        // starting, dns, edge, connected
	DNSFallback      string    `json:"dns_fallback,omitempty"` // resolving, ready, active, unavailable, unsupported
}

// ConnectHost intentionally excludes host secrets, Cloudflare resource IDs, and
// run tokens. Account authentication never grants access to another host's token.
type ConnectHost struct {
	ID         string    `json:"id"`
	Owner      string    `json:"owner"`
	Label      string    `json:"label"`
	URL        string    `json:"url"`
	State      string    `json:"state"`
	Port       int       `json:"port"`
	CreatedAt  time.Time `json:"created_at"`
	LastSeenAt time.Time `json:"last_seen_at"`
}
type ConnectRegister struct {
	PublicKey string `json:"public_key"`
	Label     string `json:"label"`
	Port      int    `json:"port"`
}
type ConnectHosts struct {
	Hosts []ConnectHost `json:"hosts"`
}
type ConnectToken struct {
	Token string `json:"token"`
}
