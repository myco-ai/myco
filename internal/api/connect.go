package api

import "time"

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
