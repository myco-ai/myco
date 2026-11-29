package app

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"log/slog"
	"regexp"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/myco-ai/myco/internal/api"
	"github.com/myco-ai/myco/internal/connectproto"
	"github.com/myco-ai/myco/internal/domain"
)

type ConnectOptions struct {
	Domain                 string
	MaxTunnels, DNSReserve int
	Log                    *slog.Logger
}
type ConnectService struct {
	mu       sync.Mutex
	repo     domain.ConnectRepository
	provider domain.ConnectProvider
	members  domain.MemberRepository
	clock    Clock
	o        ConnectOptions
}

var connectDomain = regexp.MustCompile(`^[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?(?:\.[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?)+$`)

func NewConnectService(repo domain.ConnectRepository, p domain.ConnectProvider, m domain.MemberRepository, clock Clock, o ConnectOptions) (*ConnectService, error) {
	o.Domain = strings.ToLower(strings.TrimSpace(o.Domain))
	if !connectDomain.MatchString(o.Domain) || len(o.Domain) > 190 {
		return nil, domain.Errf(domain.CodeInvalidArgument, "Connect requires a DNS zone name")
	}
	if o.MaxTunnels <= 0 {
		o.MaxTunnels = 980
	}
	if o.MaxTunnels > 980 {
		return nil, domain.Errf(domain.CodeInvalidArgument, "Connect tunnel ceiling cannot exceed 980")
	}
	if o.DNSReserve <= 0 {
		o.DNSReserve = 10
	}
	if o.Log == nil {
		o.Log = slog.Default()
	}
	return &ConnectService{repo: repo, provider: p, members: m, clock: clock, o: o}, nil
}
func (s *ConnectService) Now() time.Time { return s.clock.Now() }
func (s *ConnectService) Domain() string { return s.o.Domain }
func ConnectView(h *domain.ConnectHost) api.ConnectHost {
	return api.ConnectHost{ID: h.ID, Owner: h.Owner, Label: h.Label, URL: "https://" + h.Hostname, State: h.State, Port: h.Port, CreatedAt: h.CreatedAt, LastSeenAt: h.LastSeenAt}
}
func connectPerson(by Actor) error {
	if by.Member == nil || !by.Member.Active() || by.Agent != nil || by.Via != nil {
		return domain.Errf(domain.CodePermissionDenied, "Connect registration requires your personal console login")
	}
	return nil
}
func (s *ConnectService) Host(ctx context.Context, id string) (*domain.ConnectHost, error) {
	return s.repo.Get(ctx, id)
}
func (s *ConnectService) Nonce(ctx context.Context, id, nonce string) error {
	return s.repo.UseNonce(ctx, id, nonce, s.clock.Now())
}
func (s *ConnectService) List(ctx context.Context, by Actor) ([]api.ConnectHost, error) {
	if err := connectPerson(by); err != nil {
		return nil, err
	}
	hs, err := s.repo.List(ctx, by.Member.ID)
	if err != nil {
		return nil, err
	}
	out := []api.ConnectHost{}
	for _, h := range hs {
		out = append(out, ConnectView(h))
	}
	return out, nil
}
func (s *ConnectService) newName(account, label string) (string, error) {
	slug := strings.Trim(regexp.MustCompile(`[^a-z0-9]+`).ReplaceAllString(strings.ToLower(account+"-"+label), "-"), "-")
	if len(slug) > 34 {
		slug = strings.Trim(slug[:34], "-")
	}
	if slug == "" {
		slug = "computer"
	}
	// A mandatory fixed prefix and random suffix keep every host one DNS label
	// beneath the zone and away from website/API/docs names.
	b := make([]byte, 5)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return "c-" + slug + "-" + hex.EncodeToString(b) + "." + s.o.Domain, nil
}
func (s *ConnectService) capacity(ctx context.Context) error {
	c, err := s.provider.Capacity(ctx)
	if err != nil {
		return err
	}
	if c.DNSQuota <= 0 {
		return domain.Errf(domain.CodeInternal, "Connect DNS quota could not be verified").WithSuggestion("ask the account service operator to verify DNS quota access")
	}
	if c.Tunnels >= s.o.MaxTunnels || c.DNSUsed >= c.DNSQuota-s.o.DNSReserve {
		s.o.Log.Warn("Connect capacity limit", "tunnels", c.Tunnels, "dns_used", c.DNSUsed, "dns_quota", c.DNSQuota)
		return domain.Errf(domain.CodeRateLimited, "Connect capacity is nearly full").WithSuggestion("the service operator must increase capacity before new hosts can be added")
	}
	return nil
}
func (s *ConnectService) Register(ctx context.Context, by Actor, in api.ConnectRegister, ip string, dry bool) (api.ConnectHost, error) {
	if err := connectPerson(by); err != nil {
		return api.ConnectHost{}, err
	}
	pub, err := base64.StdEncoding.DecodeString(in.PublicKey)
	if err != nil || len(pub) != ed25519.PublicKeySize || in.PublicKey != base64.StdEncoding.EncodeToString(pub) || in.Port < 1 || in.Port > 65535 || strings.TrimSpace(in.Label) == "" || utf8.RuneCountInString(in.Label) > 48 {
		return api.ConnectHost{}, domain.Errf(domain.CodeInvalidArgument, "Connect requires a host key, a short computer label, and a valid Hub port")
	}
	if dry {
		return api.ConnectHost{ID: connectproto.HostID(pub), Owner: by.Member.ID, Label: in.Label, Port: in.Port, State: "planned"}, nil
	}
	now := s.clock.Now()
	id := connectproto.HostID(pub)
	if err = s.repo.Limit(ctx, "owner:"+by.Member.ID, 12, now); err != nil {
		return api.ConnectHost{}, err
	}
	ipHash := sha256.Sum256([]byte(ip))
	if err = s.repo.Limit(ctx, "ip:"+hex.EncodeToString(ipHash[:]), 60, now); err != nil {
		return api.ConnectHost{}, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	old, err := s.repo.Get(ctx, id)
	if err != nil && !domain.IsCode(err, domain.CodeNotFound) {
		return api.ConnectHost{}, err
	}
	if old != nil && (old.Owner != by.Member.ID || old.PublicKey != in.PublicKey) {
		return api.ConnectHost{}, domain.Errf(domain.CodePermissionDenied, "this host key is bound to a different account")
	}
	if old != nil && old.State == "ready" {
		if old.Port != in.Port {
			return api.ConnectHost{}, domain.Errf(domain.CodeConflict, "disable Connect before changing the Hub port")
		}
		return ConnectView(old), nil
	}
	if old != nil && old.State == "deleting" {
		return api.ConnectHost{}, domain.Errf(domain.CodeConflict, "Connect cleanup is pending; retry after it completes")
	}
	if old == nil || old.State == "inactive" {
		if err = s.capacity(ctx); err != nil {
			return api.ConnectHost{}, err
		}
	}
	h := &domain.ConnectHost{ID: id, Owner: by.Member.ID, PublicKey: in.PublicKey, Label: strings.TrimSpace(in.Label), Port: in.Port, State: "provisioning", CreatedAt: now, LastSeenAt: now}
	if old != nil {
		h.Hostname = old.Hostname
	}
	if h.Hostname == "" {
		for tries := 0; tries < 5; tries++ {
			name, e := s.newName(by.Member.Name, in.Label)
			if e != nil {
				return api.ConnectHost{}, e
			}
			exists, e := s.provider.NameExists(ctx, name)
			if e != nil {
				return api.ConnectHost{}, e
			}
			if !exists {
				h.Hostname = name
				break
			}
		}
		if h.Hostname == "" {
			return api.ConnectHost{}, domain.Errf(domain.CodeConflict, "Connect could not reserve an unused hostname")
		}
	}
	h, err = s.repo.Reserve(ctx, h, 2)
	if err != nil {
		return api.ConnectHost{}, err
	}
	// Each remote resource ID is journaled before the next remote operation.
	// A retry finds an ambiguously-created tunnel/DNS record by its exact
	// server-generated name and target, never by a caller-supplied resource ID.
	if h.TunnelID == "" {
		h.TunnelID, err = s.provider.CreateTunnel(ctx, "myco-connect-"+h.ID)
		if err != nil {
			return api.ConnectHost{}, err
		}
		if err = s.repo.Save(ctx, h); err != nil {
			return api.ConnectHost{}, err
		}
	}
	if err = s.provider.Configure(ctx, h.TunnelID, h.Hostname, h.Port); err != nil {
		return api.ConnectHost{}, err
	}
	if h.DNSID == "" {
		h.DNSID, err = s.provider.CreateDNS(ctx, h.Hostname, h.TunnelID)
		if err != nil {
			return api.ConnectHost{}, err
		}
		if err = s.repo.Save(ctx, h); err != nil {
			return api.ConnectHost{}, err
		}
	}
	h.State = "ready"
	h.Published = true
	h.LastSeenAt = now
	if err = s.repo.Save(ctx, h); err != nil {
		return api.ConnectHost{}, err
	}
	return ConnectView(h), nil
}
func (s *ConnectService) memberActive(ctx context.Context, h *domain.ConnectHost) error {
	m, err := s.members.Get(ctx, h.Owner)
	if err != nil && domain.CodeOf(err) != domain.CodeNotFound {
		return err
	}
	if err != nil || m == nil || !m.Active() {
		return domain.Errf(domain.CodePermissionDenied, "Connect account is not active")
	}
	return nil
}
func (s *ConnectService) Token(ctx context.Context, id string) (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	h, err := s.repo.Get(ctx, id)
	if err != nil {
		return "", err
	}
	if h.State != "ready" {
		return "", domain.Errf(domain.CodeInvalidState, "Connect host is not ready")
	}
	if err = s.memberActive(ctx, h); err != nil {
		return "", err
	}
	return s.provider.Token(ctx, h.TunnelID)
}
func (s *ConnectService) Heartbeat(ctx context.Context, id string) (api.ConnectHost, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	h, err := s.repo.Get(ctx, id)
	if err != nil {
		return api.ConnectHost{}, err
	}
	if h.State != "ready" {
		return api.ConnectHost{}, domain.Errf(domain.CodeInvalidState, "Connect host is not ready")
	}
	if err = s.memberActive(ctx, h); err != nil {
		return api.ConnectHost{}, err
	}
	h.LastSeenAt = s.clock.Now()
	if err = s.repo.Save(ctx, h); err != nil {
		return api.ConnectHost{}, err
	}
	return ConnectView(h), nil
}
func (s *ConnectService) Delete(ctx context.Context, id string, dry bool) (api.ConnectHost, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	h, err := s.repo.Get(ctx, id)
	if err != nil {
		return api.ConnectHost{}, err
	}
	if dry {
		return ConnectView(h), nil
	}
	err = s.remove(ctx, h)
	return ConnectView(h), err
}
func (s *ConnectService) remove(ctx context.Context, h *domain.ConnectHost) error {
	if h.State == "inactive" {
		return nil
	}
	// Reconcile uncertain remote successes before clearing a journal. Lookup is
	// read-only and never adopts DNS pointing at a different tunnel.
	if h.State == "provisioning" {
		if h.TunnelID == "" {
			id, err := s.provider.FindTunnel(ctx, "myco-connect-"+h.ID)
			if err != nil {
				return err
			}
			h.TunnelID = id
		}
		if h.DNSID == "" && h.TunnelID != "" {
			id, err := s.provider.FindDNS(ctx, h.Hostname, h.TunnelID)
			if err != nil && !domain.IsCode(err, domain.CodeConflict) {
				return err
			}
			h.DNSID = id
		}
	}
	h.State = "deleting"
	if err := s.repo.Save(ctx, h); err != nil {
		return err
	}
	if h.DNSID != "" {
		if err := s.provider.DeleteDNS(ctx, h.DNSID); err != nil {
			return err
		}
		h.DNSID = ""
		if err := s.repo.Save(ctx, h); err != nil {
			return err
		}
	}
	if h.TunnelID != "" {
		if err := s.provider.DeleteTunnel(ctx, h.TunnelID); err != nil {
			return err
		}
		h.TunnelID = ""
	}
	h.State = "inactive"
	return s.repo.Save(ctx, h)
}

// Sweep resumes incomplete cleanup and reclaims hosts not seen for 30 days.
// It also retries journaled provisioning; a failed create cannot silently leak
// an untracked remote resource or consume a slot forever.
func (s *ConnectService) Sweep(ctx context.Context) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	hs, err := s.repo.List(ctx, "")
	if err != nil {
		return err
	}
	var first error
	for _, h := range hs {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if h.State == "inactive" {
			continue
		}
		memberErr := s.memberActive(ctx, h)
		if memberErr != nil && domain.CodeOf(memberErr) != domain.CodePermissionDenied {
			if first == nil {
				first = memberErr
			}
			continue
		}
		dead := memberErr != nil
		stale := s.clock.Now().Sub(h.LastSeenAt) > 30*24*time.Hour
		abandoned := h.State == "provisioning" && s.clock.Now().Sub(h.LastSeenAt) > time.Hour
		if h.State == "deleting" || dead || stale || abandoned {
			if err := s.remove(ctx, h); err != nil {
				s.o.Log.Warn("Connect cleanup pending", "host", h.ID, "code", domain.CodeOf(err))
				if first == nil {
					first = err
				}
			}
		}
	}
	return first
}
func (s *ConnectService) Run(ctx context.Context) {
	t := time.NewTicker(time.Hour)
	defer t.Stop()
	for {
		if err := s.Sweep(ctx); err != nil && ctx.Err() == nil {
			s.o.Log.Warn("Connect maintenance failed", "code", domain.CodeOf(err))
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}
