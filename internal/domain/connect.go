package domain

import (
	"context"
	"time"
)

// ConnectHost binds a reserved hostname to an immutable member and host key.
// Resource identifiers and the public key stay on the control plane; run tokens
// are fetched on demand and are never persisted in this record.
type ConnectHost struct {
	ID         string
	Owner      string
	PublicKey  string
	Label      string
	Hostname   string
	Port       int
	State      string
	TunnelID   string
	DNSID      string
	Published  bool
	CreatedAt  time.Time
	LastSeenAt time.Time
}
type ConnectCapacity struct{ Tunnels, DNSUsed, DNSQuota int }
type ConnectProvider interface {
	Capacity(context.Context) (ConnectCapacity, error)
	NameExists(context.Context, string) (bool, error)
	FindTunnel(context.Context, string) (string, error)
	FindDNS(context.Context, string, string) (string, error)
	CreateTunnel(context.Context, string) (string, error)
	Configure(context.Context, string, string, int) error
	CreateDNS(context.Context, string, string) (string, error)
	DeleteDNS(context.Context, string) error
	DeleteTunnel(context.Context, string) error
	Token(context.Context, string) (string, error)
}
type ConnectRepository interface {
	// Reserve checks owner quota and immutable key ownership in one transaction.
	Reserve(context.Context, *ConnectHost, int) (*ConnectHost, error)
	Save(context.Context, *ConnectHost) error
	Get(context.Context, string) (*ConnectHost, error)
	List(context.Context, string) ([]*ConnectHost, error)
	UseNonce(context.Context, string, string, time.Time) error
	Limit(context.Context, string, int, time.Time) error
}
