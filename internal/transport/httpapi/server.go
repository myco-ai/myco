// Package httpapi exposes the app use cases over HTTP/JSON.
package httpapi

import (
	"context"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/myco-ai/myco/internal/perf"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/myco-ai/myco/internal/api"
	"github.com/myco-ai/myco/internal/app"
	"github.com/myco-ai/myco/internal/domain"
	"github.com/myco-ai/myco/internal/osutil"
	"github.com/myco-ai/myco/internal/release"
	"github.com/myco-ai/myco/internal/remotedesktop"
)

// Server is the hub's HTTP adapter.
type Server struct {
	push           *app.PushService
	calls          *app.CallService
	mcp            *app.MCPService
	secrets        *app.SecretService
	connect        *app.ConnectService
	connectProxies []netip.Prefix
	taskMonitor    *app.TaskMonitorService
	taskWaiting    *app.TaskWaitingService

	asides        *app.AsideService
	forks         *app.ForkService
	databaseStats func() api.DatabasePoolStats
	perf          *perf.Timings
	goals         *app.GoalService
	tracks        *app.TrackService
	watches       *app.WatchService

	projectInvites *app.ProjectInvitationService
	projectAutos   *app.ProjectAutomationService
	usage          *app.UsageService
	runSettingsMu  sync.Mutex
	enroll         *app.EnrollmentService
	agents         *app.AgentService
	messages       *app.MessageService
	adminToken     string
	log            *slog.Logger
	publicURL      atomic.Value // string
	// lan: the hub listens on every interface without a public URL, so
	// links made over localhost use this machine's LAN address instead.
	lan atomic.Bool
	// prefix is this workspace's path under the hub ("/w/<name>"), or ""
	// for the default one: links it makes carry it.
	prefix          string
	e2e             *app.E2EService
	version         string        // this hub's myco build
	latest          func() string // newest known release ("" = unknown)
	upgrade         func(ctx context.Context, version string) (api.HubUpgrade, error)
	backups         Backups
	mux             *http.ServeMux
	ingress         map[string]Ingress
	files           *app.FileService
	coordStats      *app.CoordinationService
	coordUnlocks    *app.CoordinatorUnlockService
	overview        *app.OverviewService
	console         *app.ConsoleService
	machines        *app.MachineService
	members         *app.MemberService
	audit           *app.AuditService
	projects        *app.ProjectService
	projectSkills   *app.ProjectSkillService
	resume          *app.ResumeService
	traces          *app.TraceService
	wakes           *app.WakeService
	automations     *app.AutomationService
	workflows       *app.WorkflowService
	superagents     *app.SuperagentService
	actions         *app.ActionService
	pages           *app.PageService
	pageAttachments *app.PageAttachmentService
	remote          remotedesktop.Broker
	tun             tunnels
	handovers       *app.HandoverService
	hidden          *app.HiddenService
	pins            *app.PinService
	notices         *app.NoticeService
	noticeMessage   func(ctx context.Context, id string) (*domain.Message, error)
	pageData        *app.PageDataService
	readLater       *app.ReadLaterService
	templates       *app.TemplateService
	appSync         func(context.Context) api.AppSync
	appFreshen      func(context.Context)
	voice           *app.VoiceSettingsService
	modelProviders  *app.ModelProviderService
	secretReads     *rateLimit   // reads of keys the hub keeps (i119)
	grants          *spawnGrants // providers machine nodes may fetch once (i119)
	activity        sync.Map     // message id -> time.Time; transient task heartbeat
	aliasesMu       sync.Mutex   // serialize alias permission checks with writes
	namesMu         sync.Mutex
	names           map[string]string // member id -> name (see ownerName)
	namesAt         time.Time
}

// SetMachines enables machine reporting, /v1/machines and machines in the
// admin overview.
func (s *Server) SetMachines(m *app.MachineService) { s.machines = m }

// SetProjects enables /v1/projects (and project coordinators editing their
// members' cards).
func (s *Server) SetProjects(p *app.ProjectService) { s.projects = p }

func (s *Server) SetResume(v *app.ResumeService) { s.resume = v }

// SetConsole enables console tokens (per-device admin credentials) and the
// /v1/console/tokens endpoints.
func (s *Server) SetConsole(c *app.ConsoleService) { s.console = c }

// SetOverview enables GET /v1/overview.
func (s *Server) SetOverview(o *app.OverviewService) {
	s.overview = o
	if o != nil {
		o.SetTaskActivity(s.taskActivityAt)
	}
}

// SetHidden enables /v1/console/hidden (messages a person took out of
// their own view).
func (s *Server) SetHidden(h *app.HiddenService) { s.hidden = h }

// SetVoiceSettings enables /v1/console/voice (a person's voice chat
// settings, shared by their devices).
func (s *Server) SetVoiceSettings(v *app.VoiceSettingsService) { s.voice = v }

// SetFiles enables the file endpoints.
func (s *Server) SetFiles(f *app.FileService) { s.files = f }

// Inbound is a reply arriving from an external system.
type Inbound struct {
	MessageID string
	Body      string
	Source    string
}

// Ingress authenticates and parses callbacks from an external system
// (mounted at POST /v1/ingress/{kind}).
type Ingress interface {
	Kind() string
	Parse(r *http.Request, body []byte) ([]Inbound, error)
}

// New builds the HTTP handler. adminToken guards agent administration.
func New(agents *app.AgentService, messages *app.MessageService, enroll *app.EnrollmentService, adminToken string, log *slog.Logger, ingress ...Ingress) *Server {
	s := &Server{enroll: enroll, agents: agents, messages: messages, adminToken: adminToken, log: log, mux: http.NewServeMux(), ingress: map[string]Ingress{},
		secretReads: newRateLimit(secretReadsPerMinute, time.Minute), grants: newSpawnGrants()}
	for _, in := range ingress {
		s.ingress[in.Kind()] = in
	}
	s.routes()
	return s
}

func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if id := r.Header.Get(api.ApprovalTaskHeader); id != "" {
		r = r.WithContext(app.WithApprovalTask(r.Context(), id))
	}
	if perf.RequestStart(r.Context()).IsZero() {
		r = r.WithContext(perf.WithRoute(r.Context()))
	}
	limit := int64(domain.MaxBodyBytes + 64*1024)
	if r.Method == http.MethodPost && (r.URL.Path == "/v1/files" || r.URL.Path == "/v1/console/files") && s.files != nil {
		limit = s.files.Policy().MaxSize + 1 // FileService reports "too large" itself
	}
	if r.Method == http.MethodPut && strings.HasPrefix(r.URL.Path, "/v1/projects/") && strings.Contains(r.URL.Path, "/files/") {
		limit = domain.MaxProjectFile + 1 // ProjectService reports "too large" itself
	}
	if r.Method == http.MethodPost && (r.URL.Path == "/v1/pages" || r.URL.Path == "/v1/templates" ||
		(strings.HasPrefix(r.URL.Path, "/v1/pages/") && strings.HasSuffix(r.URL.Path, "/versions"))) {
		limit = domain.MaxPageSize + 1 // a page's or a template's zip; their handlers limit it themselves
	}
	// Action payloads have their own bounded contracts. A nested reader in
	// the handler cannot raise this outer request limit.
	if r.Method == http.MethodPost && strings.HasPrefix(r.URL.Path, "/v1/console/action-jobs/") {
		if strings.HasSuffix(r.URL.Path, "/artifacts") {
			limit = 4<<20 + 1
		}
		if strings.HasSuffix(r.URL.Path, "/complete") {
			limit = 300 << 10
		}
	}
	if r.Method == http.MethodPost && r.URL.Path == "/v1/me/usage" {
		limit = 1 << 20
	}
	if r.Method == http.MethodPost && strings.HasPrefix(r.URL.Path, "/v1/pages/") && strings.HasSuffix(r.URL.Path, "/attachments") {
		limit = domain.MaxPageAttachment + 1
	}
	r.Body = http.MaxBytesReader(w, r.Body, limit)
	r = withAuthMemo(r)
	if r = s.superagentGate(w, r); r == nil {
		return // held for its owner's approval
	}
	s.mux.ServeHTTP(w, r)
	perf.SetRoute(r.Context(), routePattern(r))
}

func (s *Server) routes() {
	s.mux.HandleFunc("POST /v1/agents/fork", s.adminOrAgent(s.createAgentFork))
	s.mux.HandleFunc("POST /v1/agents/retire", s.adminOrAgent(s.retireAgentFork))
	s.mux.HandleFunc("GET /v1/agent-forks/{id}", s.adminOrAgent(s.getAgentFork))
	s.mux.HandleFunc("GET /v1/me/agent-forks/{id}", s.agent(s.machineForkPlan))
	s.mux.HandleFunc("POST /v1/me/agent-forks/{id}", s.agent(s.completeAgentFork))
	m := s.mux
	m.HandleFunc("POST /v1/agents/{name}/aside", s.adminOrAgent(s.askAside))
	m.HandleFunc("GET /v1/me/asides", s.agent(s.pullAsides))
	m.HandleFunc("GET /v1/me/asides/{id}", s.agent(s.activeAside))
	m.HandleFunc("POST /v1/me/asides/{id}", s.agent(s.answerAside))
	s.mcpRoutes(m)
	s.secretRoutes(m)
	s.usageRoutes(m)
	s.taskMonitorRoutes(m)
	m.HandleFunc("GET /v1/health", func(w http.ResponseWriter, r *http.Request) {
		h := api.Health{Aside: s.asides != nil && (s.e2e == nil || !s.e2e.Enabled(r.Context())), Connect: s.connect != nil, OK: true, Version: api.Version, PublicURL: s.PublicURL(), ServerVersion: s.version, Workspace: strings.TrimPrefix(s.prefix, "/w/")}
		if h.PublicURL != "" {
			h.PublicURL += s.prefix
		}
		h.IOSPush = s.push != nil
		h.PushConfigured = s.push != nil && s.push.Configured()
		if s.latest != nil {
			h.LatestVersion = s.latest()
			h.UpdateAvailable = release.Newer(h.LatestVersion, s.version)
		}
		writeJSON(w, http.StatusOK, h)
	})

	// Administration (admin token).
	m.HandleFunc("POST /v1/admin/upgrade", s.admin(s.upgradeHub))
	m.HandleFunc("GET /v1/admin/perf", s.admin(s.adminPerf))
	s.routeBackups(m)
	m.HandleFunc("POST /v1/agents", s.admin(s.register))
	m.HandleFunc("DELETE /v1/agents/{name}", s.admin(s.removeAgent))
	m.HandleFunc("POST /v1/agents/cleanup", s.admin(s.cleanupAgents))
	s.routesE2E(m)
	m.HandleFunc("POST /v1/agents/{name}/kick", s.admin(s.kickAgent))
	m.HandleFunc("GET /v1/machines", s.admin(s.listMachines))
	m.HandleFunc("PATCH /v1/machines/{id}", s.admin(s.renameMachine))
	m.HandleFunc("DELETE /v1/machines/{id}", s.admin(s.removeMachine))
	m.HandleFunc("POST /v1/machines/{id}/spawn", s.admin(s.spawnOnMachine))
	m.HandleFunc("POST /v1/machines/{id}/dirs", s.admin(s.allowMachineDirs))
	m.HandleFunc("PUT /v1/me/machine", s.agent(s.reportMachine))
	m.HandleFunc("POST /v1/me/machine/owner/confirm", s.agent(s.confirmMachineOwner))
	m.HandleFunc("PUT /v1/me/runtime", s.agent(s.reportRuntime))
	// Console tokens: only the hub's own admin token manages them, so a
	// leaked console token cannot mint more.
	m.HandleFunc("POST /v1/console/tokens", s.masterAdmin(s.createConsoleToken))
	m.HandleFunc("GET /v1/console/tokens", s.masterAdmin(s.listConsoleTokens))
	// The administrator talking to agents from the console app.
	m.HandleFunc("POST /v1/console/messages", s.admin(s.consoleSend))
	m.HandleFunc("POST /v1/console/files", s.admin(s.consoleUpload))
	m.HandleFunc("GET /v1/console/files/{id}", s.admin(s.consoleDownload))
	m.HandleFunc("POST /v1/console/messages/{id}/steer", s.admin(s.consoleSteer))
	m.HandleFunc("POST /v1/console/messages/{id}/answer", s.admin(s.consoleAnswer))
	m.HandleFunc("POST /v1/console/messages/{id}/stop", s.admin(s.consoleStop))
	m.HandleFunc("POST /v1/console/messages/{id}/withdraw", s.admin(s.consoleWithdraw))
	m.HandleFunc("GET /v1/console/messages/{id}/trace", s.admin(s.consoleTrace))
	m.HandleFunc("POST /v1/console/messages/{id}/dismiss", s.admin(s.consoleDismiss))
	m.HandleFunc("GET /v1/console/conversations", s.admin(s.consoleConversations))
	m.HandleFunc("GET /v1/console/agents/{name}/peers", s.admin(s.consolePeers))
	m.HandleFunc("GET /v1/console/exchanges", s.admin(s.consoleExchanges))
	m.HandleFunc("GET /v1/console/recent", s.admin(s.consoleRecent))
	m.HandleFunc("GET /v1/console/hidden", s.admin(s.consoleHidden))
	m.HandleFunc("POST /v1/console/hidden", s.admin(s.consoleHide))
	m.HandleFunc("GET /v1/console/providers", s.admin(s.listModelProviders))
	m.HandleFunc("POST /v1/console/providers", s.admin(s.createModelProvider))
	m.HandleFunc("PATCH /v1/console/providers/{id}", s.admin(s.updateModelProvider))
	m.HandleFunc("DELETE /v1/console/providers/{id}", s.admin(s.deleteModelProvider))
	m.HandleFunc("GET /v1/console/providers/{id}/key", s.admin(s.modelProviderKey))
	m.HandleFunc("GET /v1/console/voice", s.admin(s.consoleVoice))
	m.HandleFunc("PUT /v1/console/voice", s.admin(s.putConsoleVoice))
	m.HandleFunc("DELETE /v1/console/tokens/{id}", s.masterAdmin(s.revokeConsoleToken))
	// Members (people) and the audit log. Console tokens act as their member;
	// handlers check what that member may do.
	m.HandleFunc("GET /v1/console/me", s.admin(s.whoami))
	// Devices: a one-time link adds a device; each device has its own token.
	m.HandleFunc("POST /v1/console/pair", s.pair)
	m.HandleFunc("POST /v1/console/me/pairings", s.admin(s.createPairing))
	m.HandleFunc("GET /v1/console/me/devices", s.admin(s.myDevices))
	m.HandleFunc("DELETE /v1/console/me/devices/{id}", s.admin(s.removeMyDevice))
	m.HandleFunc("GET /v1/members", s.admin(s.listMembers))
	m.HandleFunc("POST /v1/members", s.admin(s.inviteMember))
	m.HandleFunc("PATCH /v1/members/{member}", s.admin(s.updateMember))
	m.HandleFunc("DELETE /v1/members/{member}", s.admin(s.removeMember))
	m.HandleFunc("PUT /v1/agents/{name}/owner", s.admin(s.setAgentOwner))
	m.HandleFunc("PUT /v1/machines/{id}/owner", s.admin(s.setMachineOwner))
	m.HandleFunc("GET /v1/audit", s.admin(s.listAudit))
	s.routeProjects(m)
	m.HandleFunc("POST /v1/enrollments", s.admin(s.createEnrollment))
	m.HandleFunc("GET /v1/enrollments", s.admin(s.listEnrollments))
	m.HandleFunc("DELETE /v1/enrollments/{id}", s.admin(s.revokeEnrollment))

	// Self-service join with an enrollment token.
	m.HandleFunc("POST /v1/enroll", s.enrollSession)
	// A machine joins with a link; /j/{token} serves the link's script/page.
	m.HandleFunc("POST /v1/join", s.join)
	s.automationRoutes(m)
	s.workflowRoutes(m)
	s.watchRoutes(m)
	s.goalRoutes(m)
	s.trackRoutes(m)
	s.wakeRoutes(m)
	s.connectRoutes(m)
	s.superagentRoutes(m)
	s.actionRoutes(m)
	s.pageRoutes(m)
	s.pinRoutes(m)
	s.noticeRoutes(m)
	s.callRoutes(m)
	s.pushRoutes(m)
	s.pageDataRoutes(m)
	s.liveRoutes(m)
	s.remoteRoutes(m)
	s.handoverRoutes(m)
	m.HandleFunc("GET /j/{token}", s.joinPage)
	m.HandleFunc("GET /j/{token}/{project}", s.joinPage)
	m.HandleFunc("GET /r/{token}", s.resumePage)
	m.HandleFunc("POST /v1/resume", s.useResume)
	m.HandleFunc("POST /v1/agents/{name}/resume", s.admin(s.createAgentResume))
	// The model and effort its runner uses: the agent's owner or a hub
	// manager (not a project coordinator: it spends the owner's quota).
	m.HandleFunc("PUT /v1/agents/{name}/run-settings", s.admin(s.setAgentRunSettings))
	m.HandleFunc("DELETE /v1/agents/{name}/resume", s.admin(s.revokeAgentResume))
	// An app link opened in a browser: say how to use it (never echoes
	// whether the token is valid).
	m.HandleFunc("GET /c/{token}", s.appLinkPage)

	// Discovery (admin or any agent).
	m.HandleFunc("GET /v1/agents", s.adminOrAgent(s.listAgents))
	m.HandleFunc("GET /v1/agents/{name}", s.adminOrAgent(s.getAgent))
	m.HandleFunc("GET /v1/overview", s.handleOverview)
	s.routeCoordinationStats(m)
	// A node's card: its owner and admins (console), or a coordinator agent
	// of the same owner (its own token).
	m.HandleFunc("PUT /v1/agents/{name}/labels", s.cardEditor("edit the labels of", func(w http.ResponseWriter, r *http.Request, by *domain.Agent) {
		s.setLabels(w, r, r.PathValue("name"), by)
	}))
	m.HandleFunc("PUT /v1/agents/{name}/skills", s.cardEditor("edit the skills of", func(w http.ResponseWriter, r *http.Request, by *domain.Agent) {
		s.setSkills(w, r, r.PathValue("name"), by)
	}))
	m.HandleFunc("PUT /v1/agents/{name}/visibility", s.admin(s.setVisibility))
	m.HandleFunc("GET /v1/agents/{name}/history", s.admin(s.agentHistory))
	m.HandleFunc("GET /v1/agents/{name}/avatar", s.adminOrAgent(s.agentAvatar))
	m.HandleFunc("PUT /v1/agents/{name}/profile", s.cardEditor("edit", func(w http.ResponseWriter, r *http.Request, by *domain.Agent) {
		s.updateProfile(w, r, r.PathValue("name"), by)
	}))
	m.HandleFunc("GET /v1/aliases", s.adminOrAgent(s.listAliases))
	m.HandleFunc("PUT /v1/aliases/{alias}", s.adminOrAgent(s.setAlias))
	m.HandleFunc("DELETE /v1/aliases/{alias}", s.adminOrAgent(s.removeAlias))

	// Agent-scoped operations.
	m.HandleFunc("GET /v1/me", s.agent(s.me))
	m.HandleFunc("POST /v1/me/resume", s.agent(s.createMyResume))
	m.HandleFunc("PUT /v1/me/run-settings", s.agent(s.setMyRunSettings))
	m.HandleFunc("PUT /v1/me/session-asking", s.agent(s.setSessionAsking))
	m.HandleFunc("POST /v1/me/provider/ack", s.agent(s.ackMyProvider))
	m.HandleFunc("GET /v1/me/provider-material", s.agent(s.providerMaterial))
	m.HandleFunc("DELETE /v1/me/resume", s.agent(s.revokeMyResume))
	m.HandleFunc("PUT /v1/me/binding", s.agent(s.bind))
	m.HandleFunc("PUT /v1/me/labels", s.agent(s.myLabels))
	m.HandleFunc("PUT /v1/me/skills", s.agent(s.mySkills))
	m.HandleFunc("PUT /v1/me/profile", s.agent(s.myProfile))
	m.HandleFunc("PUT /v1/me/status", s.agent(s.myStatus))
	m.HandleFunc("POST /v1/broadcasts", s.agent(s.broadcast))
	m.HandleFunc("POST /v1/files", s.agent(s.uploadFile))
	m.HandleFunc("GET /v1/files/{id}", s.agent(s.downloadFile))
	m.HandleFunc("GET /v1/files/{id}/meta", s.agent(s.fileMeta))
	m.HandleFunc("GET /v1/broadcasts/{id}", s.agent(s.broadcastStatus))
	m.HandleFunc("GET /v1/inbox/wait", s.agent(s.waitPending))
	m.HandleFunc("POST /v1/ingress/{kind}", s.handleIngress)
	m.HandleFunc("POST /v1/messages", s.agent(s.send))
	m.HandleFunc("GET /v1/messages/{id}", s.agent(s.getMessage))
	s.messageCoordinationRoutes(m)
	m.HandleFunc("GET /v1/messages/{id}/steers", s.agent(s.getSteers))
	m.HandleFunc("POST /v1/messages/{id}/ack", s.agent(s.transition(app.TransitionAck)))
	m.HandleFunc("POST /v1/messages/{id}/hold", s.agent(s.transition(app.TransitionHold)))
	m.HandleFunc("POST /v1/messages/{id}/hold-until", s.agent(s.holdUntil))
	m.HandleFunc("POST /v1/messages/{id}/done", s.agent(s.transition(app.TransitionComplete)))
	m.HandleFunc("POST /v1/messages/{id}/reply", s.agent(s.reply))
	m.HandleFunc("POST /v1/messages/{id}/progress", s.agent(s.followUp("progress")))
	m.HandleFunc("POST /v1/messages/{id}/suggest", s.agent(s.suggest))
	m.HandleFunc("POST /v1/messages/{id}/trace", s.agent(s.postTrace))
	m.HandleFunc("GET /v1/messages/{id}/trace", s.agent(s.agentTrace))
	m.HandleFunc("POST /v1/messages/{id}/steer", s.agent(s.followUp("steer")))
	m.HandleFunc("POST /v1/messages/{id}/stop", s.agent(s.stopBySender))
	m.HandleFunc("POST /v1/messages/{id}/fail", s.agent(s.fail))
	m.HandleFunc("POST /v1/messages/{id}/release", s.agent(s.release))
	m.HandleFunc("GET /v1/messages/{id}/reply", s.agent(s.waitReply))
	m.HandleFunc("POST /v1/inbox/pull", s.agent(s.pull))
	m.HandleFunc("GET /v1/threads/{id}", s.threadAny)

	m.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		writeError(w, domain.Errf(domain.CodeNotFound, "no route for %s %s", r.Method, r.URL.Path).
			WithSuggestion("see the API reference in docs/api.md"))
	})
}

// ---- auth middleware ----

type ctxKey struct{}

func bearer(r *http.Request) string {
	h := r.Header.Get("Authorization")
	if t, ok := strings.CutPrefix(h, "Bearer "); ok {
		return strings.TrimSpace(t)
	}
	return ""
}

// isAdmin accepts the hub's admin token or an active console token.
func (s *Server) isAdmin(r *http.Request) bool {
	if superOf(r) != nil {
		return true // a superagent, acting for its owner on a route it may use
	}
	if s.isMasterAdmin(r) {
		return true
	}
	if s.console == nil {
		return false
	}
	_, ok := s.consoleToken(r)
	return ok
}

// isMasterAdmin accepts only the hub's own admin token.
func (s *Server) isMasterAdmin(r *http.Request) bool {
	t := bearer(r)
	return s.adminToken != "" && t != "" && subtle.ConstantTimeCompare([]byte(t), []byte(s.adminToken)) == 1
}

// masterAdmin allows only the hub's admin token (not console tokens).
func (s *Server) masterAdmin(h http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if s.console == nil {
			writeError(w, domain.Errf(domain.CodeNotFound, "console tokens are not enabled on this hub"))
			return
		}
		if s.isMasterAdmin(r) {
			h(w, r)
			return
		}
		const hint = "run it on the hub machine, where the admin token is read from hub.env"
		if s.isAdmin(r) {
			writeError(w, domain.Errf(domain.CodePermissionDenied, "console tokens are managed with the hub's admin token only").WithSuggestion(hint))
			return
		}
		if t := bearer(r); t != "" {
			if _, err := s.agents.Authenticate(r.Context(), t); err == nil {
				writeError(w, domain.Errf(domain.CodePermissionDenied, "admin token required (an agent token cannot do this)").WithSuggestion(hint))
				return
			}
		}
		writeError(w, domain.Errf(domain.CodeUnauthenticated, "admin token missing or invalid").WithSuggestion(hint))
	}
}

// admin allows only the admin token. A missing or unknown token is 401
// (not authenticated); a valid agent token is 403 (authenticated, but this
// route is admin only).
func (s *Server) admin(h http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if s.isAdmin(r) {
			h(w, r)
			return
		}
		const hint = "set MYCO_ADMIN_TOKEN to the hub's admin token"
		if t := bearer(r); t != "" {
			if _, err := s.agents.Authenticate(r.Context(), t); err == nil {
				writeError(w, domain.Errf(domain.CodePermissionDenied, "admin token required (an agent token cannot do this)").WithSuggestion(hint))
				return
			}
		}
		writeError(w, domain.Errf(domain.CodeUnauthenticated, "admin token missing or invalid").WithSuggestion(hint))
	}
}

func (s *Server) agent(h func(http.ResponseWriter, *http.Request, *domain.Agent)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		a, err := s.agents.Authenticate(r.Context(), bearer(r))
		if err != nil {
			writeError(w, err)
			return
		}
		h(w, r.WithContext(context.WithValue(r.Context(), callerAgentKey{}, a)), a)
	}
}

func (s *Server) adminOrAgent(h http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if s.isAdmin(r) {
			h(w, r)
			return
		}
		s.agent(func(w http.ResponseWriter, r *http.Request, a *domain.Agent) {
			h(w, r.WithContext(context.WithValue(r.Context(), callerAgentKey{}, a)))
		})(w, r)
	}
}

// callerAgentKey: the agent behind an adminOrAgent request (absent for the
// admin and console tokens).
type callerAgentKey struct{}

// viewerOf is who is looking at agents: an agent (its own token), a member
// (the app), or someone who sees everything (the admin token, owners and
// admins, hubs without members).
func (s *Server) viewerOf(r *http.Request) domain.Viewer {
	if a, ok := r.Context().Value(callerAgentKey{}).(*domain.Agent); ok {
		return domain.Viewer{Agent: a}
	}
	actor := s.actorOf(r)
	if actor.Manages() || actor.Member == nil {
		return domain.Viewer{All: true}
	}
	return domain.Viewer{Member: actor.Member.ID}
}

// ---- handlers ----

func (s *Server) register(w http.ResponseWriter, r *http.Request) {
	var req api.RegisterRequest
	if !decode(w, r, &req) {
		return
	}
	if !s.mayManage(w, r, "register agents directly (add nodes through a link instead)") {
		return
	}
	dry := dryRun(r)
	out, err := s.agents.Register(r.Context(), app.RegisterInput{Owner: s.ownerIDFor(r.Context(), s.actorOf(r)),
		Name: req.Name, DisplayName: req.DisplayName, Description: req.Description, Capabilities: req.Capabilities,
		AllowFrom: req.AllowFrom, Labels: req.Labels, Binding: bindingFromAPI(req.Binding), RotateToken: req.RotateToken, DryRun: dry,
		Delivery: domain.Delivery{Mode: req.Delivery.Mode, URL: req.Delivery.URL, Secret: req.Delivery.Secret, Params: req.Delivery.Params},
	})
	if err != nil {
		writeError(w, err)
		return
	}
	status := http.StatusOK
	if out.Created && !dry {
		status = http.StatusCreated
	}
	if !dry {
		action := "agent.register"
		if !out.Created {
			action = "agent.rotate_token"
		}
		s.record(r, action, string(out.Agent.Name), "")
	}
	writeJSON(w, status, api.RegisterResponse{Agent: s.agentDTO(r, out.Agent), Token: out.Token, Created: out.Created, DryRun: dry})
}

func (s *Server) removeAgent(w http.ResponseWriter, r *http.Request) {
	if !s.mayOwnAgent(w, r, r.PathValue("name"), "remove") {
		return
	}
	dry := dryRun(r)
	a, err := s.agents.Remove(r.Context(), r.PathValue("name"), dry)
	if err != nil {
		writeError(w, err)
		return
	}
	if !dry {
		s.record(r, "agent.remove", string(a.Name), "")
	}
	writeJSON(w, http.StatusOK, map[string]any{"agent": s.agentDTO(r, a), "removed": !dry, "dry_run": dry})
}

// cleanupAgents removes the nodes offline for a while that the caller may
// manage (members: their own; owner and admins: all).
func (s *Server) cleanupAgents(w http.ResponseWriter, r *http.Request) {
	var req api.CleanupRequest
	if !decode(w, r, &req) {
		return
	}
	if req.OfflineDays < 1 {
		writeError(w, domain.Errf(domain.CodeInvalidArgument, "offline_days must be at least 1"))
		return
	}
	stale, err := s.agents.Stale(r.Context(), time.Duration(req.OfflineDays)*24*time.Hour)
	if err != nil {
		writeError(w, err)
		return
	}
	actor, dry := s.actorOf(r), dryRun(r)
	out := api.CleanupResponse{Agents: []api.Agent{}, Removed: !dry, DryRun: dry}
	for _, a := range stale {
		if !actor.Owns(a.Owner) {
			continue
		}
		if !dry {
			if _, err := s.agents.Remove(r.Context(), string(a.Name), false); err != nil {
				if domain.IsCode(err, domain.CodeNotFound) {
					continue
				}
				writeError(w, err)
				return
			}
			s.record(r, "agent.remove", string(a.Name), fmt.Sprintf("cleanup: offline %d+ days", req.OfflineDays))
		}
		out.Agents = append(out.Agents, s.agentDTO(r, a))
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) kickAgent(w http.ResponseWriter, r *http.Request) {
	if !s.mayOwnAgent(w, r, r.PathValue("name"), "disconnect") {
		return
	}
	dry := dryRun(r)
	a, err := s.agents.Kick(r.Context(), r.PathValue("name"), dry)
	if err != nil {
		writeError(w, err)
		return
	}
	if !dry {
		s.record(r, "agent.kick", string(a.Name), "")
	}
	writeJSON(w, http.StatusOK, map[string]any{"agent": s.agentDTO(r, a), "kicked": !dry, "dry_run": dry})
}

func (s *Server) createConsoleToken(w http.ResponseWriter, r *http.Request) {
	var in api.CreateConsoleTokenRequest
	if !decode(w, r, &in) {
		return
	}
	t, plain, err := s.console.CreateFor(r.Context(), s.ownerIDFor(r.Context(), s.actorOf(r)), in.Name)
	if err != nil {
		writeError(w, err)
		return
	}
	s.record(r, "console_token.create", t.Name, "")
	writeJSON(w, http.StatusCreated, api.CreateConsoleTokenResponse{ConsoleToken: consoleDTO(t), Token: plain})
}

func (s *Server) listConsoleTokens(w http.ResponseWriter, r *http.Request) {
	list, err := s.console.List(r.Context())
	if err != nil {
		writeError(w, err)
		return
	}
	out := api.ConsoleTokenList{Tokens: make([]api.ConsoleToken, 0, len(list))}
	for _, t := range list {
		out.Tokens = append(out.Tokens, consoleDTO(t))
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) revokeConsoleToken(w http.ResponseWriter, r *http.Request) {
	t, err := s.console.Revoke(r.Context(), r.PathValue("id"))
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, consoleDTO(t))
}

func consoleDTO(t *domain.ConsoleToken) api.ConsoleToken {
	return api.ConsoleToken{ID: t.ID, Name: t.Name, Active: t.Active(), CreatedAt: t.CreatedAt,
		LastUsedAt: optTime(t.LastUsedAt), RevokedAt: optTime(t.RevokedAt)}
}

func optTime(t time.Time) *time.Time {
	if t.IsZero() {
		return nil
	}
	return &t
}

func (s *Server) listAgents(w http.ResponseWriter, r *http.Request) {
	r = s.withQuotaReader(r)
	q := r.URL.Query()
	list, err := s.agents.List(r.Context(), app.AgentFilter{Capability: q.Get("capability"), OnlineOnly: q.Get("online") == "true", Selector: q.Get("selector")})
	if err != nil {
		writeError(w, err)
		return
	}
	out := api.AgentList{Agents: make([]api.Agent, 0, len(list))}
	v := s.viewerOf(r)
	for _, a := range list {
		if v.Sees(a) {
			out.Agents = append(out.Agents, s.agentDTO(r, a))
		}
	}
	ptrs := make([]*api.Agent, len(out.Agents))
	for i := range out.Agents {
		ptrs[i] = &out.Agents[i]
	}
	s.enrich(r.Context(), ptrs...)
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) getAgent(w http.ResponseWriter, r *http.Request) {
	a, err := s.agents.Get(r.Context(), r.PathValue("name"))
	if err == nil && !s.viewerOf(r).Sees(a) {
		err = domain.Errf(domain.CodeNotFound, "agent %s not found", r.PathValue("name")).
			WithSuggestion("list agents with: myco agent list")
	}
	if err != nil {
		writeError(w, err)
		return
	}
	dto := s.agentDTO(r, a)
	s.attachResume(r, a, &dto)
	s.enrich(r.Context(), &dto)
	writeJSON(w, http.StatusOK, dto)
}

func (s *Server) me(w http.ResponseWriter, r *http.Request, a *domain.Agent) {
	dto := s.agentDTO(r, a)
	if s.machines != nil && a.MachineID != "" {
		if machine, err := s.machines.Get(r.Context(), a.MachineID); err == nil {
			dto.MachineOwnerID = &machine.Owner
			dto.MachineOwnerUnconfirmed = machine.OwnerUnconfirmed()
			dto.MachineOwner = s.ownerName(machine.Owner)
		}
	}
	if s.resume != nil {
		if c, err := s.resume.Get(r.Context(), a.Name); err == nil {
			info := s.resumeInfo(c)
			dto.Resume = &info
		}
	}
	s.enrich(r.Context(), &dto)
	writeJSON(w, http.StatusOK, dto)
}

func (s *Server) bind(w http.ResponseWriter, r *http.Request, a *domain.Agent) {
	var req api.BindRequest
	if !decode(w, r, &req) {
		return
	}
	a, err := s.agents.Bind(r.Context(), a, bindingFromAPI(req))
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, s.agentDTO(r, a))
}

func (s *Server) waitPending(w http.ResponseWriter, r *http.Request, a *domain.Agent) {
	msgs, err := s.messages.WaitPending(r.Context(), a, waitParam(r))
	if err != nil {
		if errors.Is(err, context.Canceled) {
			return
		}
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, api.PendingResponse{Pending: s.messageList(msgs).Messages, TimedOut: len(msgs) == 0})
}

func (s *Server) handleIngress(w http.ResponseWriter, r *http.Request) {
	in, ok := s.ingress[r.PathValue("kind")]
	if !ok {
		writeError(w, domain.Errf(domain.CodeNotFound, "no ingress %q on this hub", r.PathValue("kind")))
		return
	}
	body, err := io.ReadAll(r.Body)
	if err != nil {
		writeError(w, domain.Errf(domain.CodeInvalidArgument, "read body: %v", err))
		return
	}
	replies, err := in.Parse(r, body)
	if err != nil {
		writeError(w, err)
		return
	}
	accepted := 0
	for _, rep := range replies {
		if _, err := s.messages.ReplyOnBehalf(r.Context(), rep.MessageID, rep.Body, rep.Source); err != nil {
			s.log.Info("ingress reply ignored", "kind", in.Kind(), "message_id", rep.MessageID, "err", err)
			continue
		}
		accepted++
	}
	writeJSON(w, http.StatusOK, map[string]int{"received": len(replies), "accepted": accepted})
}

func (s *Server) createEnrollment(w http.ResponseWriter, r *http.Request) {
	var req api.CreateEnrollmentRequest
	if !decode(w, r, &req) {
		return
	}
	dry := dryRun(r)
	actor := s.actorOf(r)
	if req.Harness == "exec" && !actor.Manages() {
		writeError(w, domain.Errf(domain.CodePermissionDenied, "only the hub's owner or an admin can create links for exec nodes"))
		return
	}
	owner := s.ownerIDFor(r.Context(), actor)
	if req.Superagent && (actor.Member == nil || actor.Via != nil || owner == "" || req.Harness == "exec") {
		writeError(w, domain.Errf(domain.CodePermissionDenied, "only a person makes a superagent link (their own)"))
		return
	}
	e, tok, err := s.enroll.Create(r.Context(), app.CreateEnrollmentInput{
		Kind: req.Kind, NamePrefix: req.NamePrefix, Harness: req.Harness, AllowFrom: req.AllowFrom, Capabilities: req.Capabilities, Labels: req.Labels,
		Note: req.Note, MaxUses: req.MaxUses, TTL: time.Duration(req.TTLSeconds) * time.Second, DryRun: dry, Owner: owner,
		Superagent: req.Superagent,
	})
	if err != nil {
		writeError(w, err)
		return
	}
	if !dry {
		s.record(r, "link.create", e.ID, strings.TrimSpace(e.Kind+" "+e.Harness+" "+e.Note))
	}
	status := http.StatusCreated
	if dry {
		status = http.StatusOK
	}
	resp := api.CreateEnrollmentResponse{Enrollment: enrollmentDTO(e, s.agents.Now()), Token: tok, DryRun: dry}
	if e.Kind == domain.EnrollmentLink && tok != "" {
		resp.JoinURL = s.publicBase(r) + "/j/" + tok
		resp.AgentGuide = true
	}
	writeJSON(w, status, resp)
}

// join gives a machine its own enrollment through a join link.
func (s *Server) join(w http.ResponseWriter, r *http.Request) {
	var req api.JoinRequest
	if !decode(w, r, &req) {
		return
	}
	dry := dryRun(r)
	out, err := s.enroll.Join(r.Context(), bearer(r), app.JoinInput{Machine: req.Machine, DryRun: dry})
	if err != nil {
		writeError(w, err)
		return
	}
	m := out.Machine
	resp := api.JoinResponse{Machine: m.Machine, Token: out.Token, Created: out.Created, NamePrefix: m.NamePrefix, Harness: m.Harness,
		AllowFrom: make([]string, 0, len(m.AllowFrom)), Labels: nonNil(m.Labels), DryRun: dry}
	// The link's owner: whoever joins with it accepts that person.
	if out.Link != nil {
		resp.OwnerID, resp.Owner = out.Link.Owner, s.ownerName(out.Link.Owner)
	}
	for _, n := range m.AllowFrom {
		resp.AllowFrom = append(resp.AllowFrom, string(n))
	}
	status := http.StatusOK
	if out.Created && !dry {
		status = http.StatusCreated
	}
	writeJSON(w, status, resp)
}

// publicBase is the hub URL as clients see it: --public-url, else derived
// from the request (behind a TLS proxy, X-Forwarded-Proto says https).
func (s *Server) publicBase(r *http.Request) string {
	return s.hostBase(r) + s.prefix
}

// SetPathPrefix makes this the workspace served under prefix ("/w/<name>")
// of a hub that serves several. Call before serving.
func (s *Server) SetPathPrefix(prefix string) { s.prefix = strings.TrimRight(prefix, "/") }

// OwnsHub says the request comes from this hub's owner: its admin token or
// a console token of its owner.
func (s *Server) OwnsHub(r *http.Request) bool { return s.actorOf(r).IsOwner() }

// RootURL is the hub's own address (without a workspace prefix).
func (s *Server) RootURL(r *http.Request) string { return s.hostBase(r) }

// hostBase is the hub's root URL: --public-url, else derived from the
// request.
func (s *Server) hostBase(r *http.Request) string {
	if u, _ := s.publicURL.Load().(string); u != "" {
		return strings.TrimRight(u, "/")
	}
	scheme := "http"
	if r.TLS != nil || r.Header.Get("X-Forwarded-Proto") == "https" {
		scheme = "https"
	}
	host := r.Host
	if s.lan.Load() && isLoopbackHost(host) {
		// Asked from this machine (the app, the CLI): a link for others must
		// name this machine's LAN address, not 127.0.0.1.
		if ip := osutil.LANAddr(); ip != "" {
			if _, port, err := net.SplitHostPort(host); err == nil {
				host = net.JoinHostPort(ip, port)
			} else {
				host = ip
			}
		}
	}
	return scheme + "://" + host
}

// isLoopbackHost reports whether a Host header names this machine only.
func isLoopbackHost(host string) bool {
	h := host
	if hh, _, err := net.SplitHostPort(host); err == nil {
		h = hh
	}
	h = strings.Trim(h, "[]")
	if strings.EqualFold(h, "localhost") {
		return true
	}
	ip := net.ParseIP(h)
	return ip != nil && ip.IsLoopback()
}

// SetLAN says the hub is reachable on the local network (it listens on every
// interface and has no public URL): links made from this machine then carry
// its LAN address.
func (s *Server) SetLAN(on bool) { s.lan.Store(on) }

// SetPublicURL sets the hub URL used in join links.
// It is safe to call while serving (a tunnel may change it).
func (s *Server) SetPublicURL(u string) { s.publicURL.Store(u) }

// SetVersion records the hub's build and where to read the newest known
// release from (a background checker; nil = never checked).
func (s *Server) SetVersion(version string, latest func() string) {
	s.version, s.latest = version, latest
}

// SetUpgrade lets the hub's owner upgrade its myco from the App (nil:
// not offered here, e.g. a hub run by hand).
func (s *Server) SetUpgrade(f func(ctx context.Context, version string) (api.HubUpgrade, error)) {
	s.upgrade = f
}

func (s *Server) upgradeHub(w http.ResponseWriter, r *http.Request) {
	if !s.mayManage(w, r, "upgrade the hub") {
		return
	}
	if s.upgrade == nil {
		writeError(w, domain.Errf(domain.CodeInvalidState, "this hub cannot upgrade itself").
			WithSuggestion("run sudo myco upgrade on the server"))
		return
	}
	var in struct {
		Version string `json:"version"`
	}
	if r.ContentLength != 0 && !decode(w, r, &in) {
		return
	}
	up, err := s.upgrade(r.Context(), strings.TrimSpace(in.Version))
	if err != nil {
		writeError(w, err)
		return
	}
	s.record(r, "hub.upgrade", up.To, up.From+" -> "+up.To+" ("+up.Via+")")
	writeJSON(w, http.StatusAccepted, up)
}

// PublicURL is the configured public URL ("" if unknown).
func (s *Server) PublicURL() string { u, _ := s.publicURL.Load().(string); return u }

func (s *Server) listEnrollments(w http.ResponseWriter, r *http.Request) {
	list, err := s.enroll.List(r.Context())
	if err != nil {
		writeError(w, err)
		return
	}
	actor := s.actorOf(r)
	out := api.EnrollmentList{Enrollments: make([]api.Enrollment, 0, len(list))}
	for _, e := range list {
		if !actor.Owns(e.Owner) { // members see their own links
			continue
		}
		out.Enrollments = append(out.Enrollments, enrollmentDTO(e, s.agents.Now()))
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) revokeEnrollment(w http.ResponseWriter, r *http.Request) {
	cur, err := s.enroll.Get(r.Context(), r.PathValue("id"))
	if err != nil {
		writeError(w, err)
		return
	}
	if !s.mayOwn(w, r, cur.Owner, "revoke links of") {
		return
	}
	dry := dryRun(r)
	e, err := s.enroll.Revoke(r.Context(), r.PathValue("id"), dry)
	if err != nil {
		writeError(w, err)
		return
	}
	if !dry {
		s.record(r, "link.revoke", e.ID, e.Note)
	}
	writeJSON(w, http.StatusOK, map[string]any{"enrollment": enrollmentDTO(e, s.agents.Now()), "revoked": !dry, "dry_run": dry})
}

func (s *Server) enrollSession(w http.ResponseWriter, r *http.Request) {
	var req api.EnrollRequest
	if !decode(w, r, &req) {
		return
	}
	dry := dryRun(r)
	out, err := s.enroll.Enroll(r.Context(), bearer(r), app.EnrollInput{
		Name: req.Name, DisplayName: req.DisplayName, Description: req.Description, Capabilities: req.Capabilities, Labels: req.Labels,
		Binding: bindingFromAPI(req.Binding), DryRun: dry,
	})
	if err != nil {
		writeError(w, err)
		return
	}
	status := http.StatusOK
	if out.Created && !dry {
		status = http.StatusCreated
	}
	writeJSON(w, status, api.RegisterResponse{Agent: s.agentDTO(r, out.Agent), Token: out.Token, Created: out.Created, DryRun: dry})
}

// by is the agent changing itself (nil: a person); see recordEdit.
func (s *Server) setLabels(w http.ResponseWriter, r *http.Request, name string, by *domain.Agent) {
	var req api.LabelsRequest
	if !decode(w, r, &req) {
		return
	}
	was, ok := s.cardBefore(w, r, name)
	if !ok {
		return
	}
	a, err := s.agents.SetLabels(r.Context(), name, req.Add, req.Remove)
	if err != nil {
		writeError(w, err)
		return
	}
	s.recordEdit(r, by, was, a)
	writeJSON(w, http.StatusOK, s.agentDTO(r, a))
}

func (s *Server) setSkills(w http.ResponseWriter, r *http.Request, name string, by *domain.Agent) {
	var req api.SkillsRequest
	if !decode(w, r, &req) {
		return
	}
	was, ok := s.cardBefore(w, r, name)
	if !ok {
		return
	}
	a, err := s.agents.SetSkills(r.Context(), name, skillsFromAPI(req.Skills))
	if err != nil {
		writeError(w, err)
		return
	}
	s.recordEdit(r, by, was, a)
	dto := s.agentDTO(r, a)
	s.enrich(r.Context(), &dto)
	writeJSON(w, http.StatusOK, dto)
}

// setVisibility: only people (the node's owner or the hub's admins) decide
// who can find and use a node; there is no /v1/me form.
func (s *Server) setVisibility(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("name")
	if !s.mayOwnAgent(w, r, name, "change who can see") {
		return
	}
	var req api.VisibilityRequest
	if !decode(w, r, &req) {
		return
	}
	a, err := s.agents.SetVisibility(r.Context(), name, req.Visibility)
	if err != nil {
		writeError(w, err)
		return
	}
	s.record(r, "agent.visibility", string(a.Name), string(a.Visibility))
	dto := s.agentDTO(r, a)
	s.enrich(r.Context(), &dto)
	writeJSON(w, http.StatusOK, dto)
}

func (s *Server) mySkills(w http.ResponseWriter, r *http.Request, a *domain.Agent) {
	s.setSkills(w, r, string(a.Name), a)
}

func (s *Server) myLabels(w http.ResponseWriter, r *http.Request, a *domain.Agent) {
	s.setLabels(w, r, string(a.Name), a)
}

// by is the agent changing itself (nil: a person, who may also change
// allow_from).
func (s *Server) updateProfile(w http.ResponseWriter, r *http.Request, name string, by *domain.Agent) {
	admin := by == nil
	var req api.ProfileRequest
	if !decode(w, r, &req) {
		return
	}
	edit := domain.AllowFromEdit{Replace: req.AllowFrom, Add: req.AllowAdd, Remove: req.AllowRemove}
	if edit.Present() && !admin {
		writeError(w, domain.Errf(domain.CodePermissionDenied, "only the hub admin can change allow_from").
			WithSuggestion("ask the admin to run: myco agent update --name %s --allow-add <agents>", name))
		return
	}
	was, ok := s.cardBefore(w, r, name)
	if !ok {
		return
	}
	av, err := avatarOf(req.Avatar)
	if err != nil {
		writeError(w, err)
		return
	}
	var audit *domain.AuditEntry
	if edit.Present() {
		audit = s.audit.Entry(s.actorOf(r), "agent.update", name)
	}
	a, diff, err := s.agents.ChangeProfile(r.Context(), name, req.DisplayName, req.Description, edit, req.AcceptExecRisk, av, audit)
	if err != nil {
		writeError(w, err)
		return
	}
	s.recordEdit(r, by, was, a)
	dto := s.agentDTO(r, a)
	s.enrich(r.Context(), &dto)
	out := api.ProfileResponse{Agent: dto}
	if diff != nil {
		out.AllowFromChange = &api.AllowFromChange{Added: diff.Added, Removed: diff.Removed, Unchanged: diff.Unchanged}
	}
	writeJSON(w, http.StatusOK, out)
}

// avatarOf reads a profile's avatar: a drawn face's word, or a picture sent
// as a data: URL (its type is read from the bytes later, not from the URL).
func avatarOf(v *string) (*app.Avatar, error) {
	if v == nil {
		return nil, nil
	}
	rest, ok := strings.CutPrefix(*v, "data:")
	if !ok {
		return &app.Avatar{Look: *v}, nil
	}
	meta, body, ok := strings.Cut(rest, ",")
	if !ok || !strings.HasSuffix(meta, ";base64") || base64.StdEncoding.DecodedLen(len(body)) > domain.MaxAvatarPicture+3 {
		return nil, domain.Errf(domain.CodeInvalidArgument, "avatar picture must be a base64 data: URL of at most %d bytes", domain.MaxAvatarPicture)
	}
	data, err := base64.StdEncoding.DecodeString(body)
	if err != nil {
		return nil, domain.Errf(domain.CodeInvalidArgument, "avatar picture is not valid base64")
	}
	if data == nil {
		data = []byte{}
	}
	return &app.Avatar{Picture: data}, nil
}

// agentAvatar serves the picture an agent uses as its face, to whoever may
// see the agent.
func (s *Server) agentAvatar(w http.ResponseWriter, r *http.Request) {
	a, err := s.agents.Get(r.Context(), r.PathValue("name"))
	if err == nil && !s.viewerOf(r).Sees(a) {
		err = domain.Errf(domain.CodeNotFound, "agent %s not found", r.PathValue("name"))
	}
	var ct string
	var data []byte
	if err == nil {
		ct, data, err = s.agents.AvatarPicture(r.Context(), a)
	}
	if err != nil {
		writeError(w, err)
		return
	}
	w.Header().Set("Content-Type", ct)
	w.Header().Set("Content-Length", strconv.Itoa(len(data)))
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Content-Security-Policy", "default-src 'none'; sandbox")
	w.Header().Set("Cache-Control", "private, max-age=300")
	w.Header().Set("ETag", `"`+a.Avatar+`"`)
	_, _ = w.Write(data)
}

func (s *Server) myStatus(w http.ResponseWriter, r *http.Request, a *domain.Agent) {
	var req api.StatusRequest
	if !decode(w, r, &req) {
		return
	}
	got, err := s.agents.SetStatus(r.Context(), string(a.Name), req.Text)
	if err != nil {
		writeError(w, err)
		return
	}
	dto := s.agentDTO(r, got)
	s.enrich(r.Context(), &dto)
	writeJSON(w, http.StatusOK, dto)
}

func (s *Server) myProfile(w http.ResponseWriter, r *http.Request, a *domain.Agent) {
	s.updateProfile(w, r, string(a.Name), a)
}

func (s *Server) listAliases(w http.ResponseWriter, r *http.Request) {
	list, err := s.agents.ListAliases(r.Context())
	if err != nil {
		writeError(w, err)
		return
	}
	out := api.AliasList{Aliases: make([]api.Alias, 0, len(list))}
	for _, a := range list {
		out.Aliases = append(out.Aliases, aliasDTO(a))
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) setAlias(w http.ResponseWriter, r *http.Request) {
	s.aliasesMu.Lock()
	defer s.aliasesMu.Unlock()
	var req api.AliasRequest
	if !decode(w, r, &req) {
		return
	}
	if !s.maySetAlias(w, r, r.PathValue("alias"), req.Target) {
		return
	}
	dry := dryRun(r)
	a, err := s.agents.SetAlias(r.Context(), r.PathValue("alias"), req.Target, dry)
	if err != nil {
		writeError(w, err)
		return
	}
	if !dry {
		s.record(r, "alias.set", r.PathValue("alias"), "→ "+req.Target)
	}
	writeJSON(w, http.StatusOK, map[string]any{"alias": aliasDTO(a), "dry_run": dry})
}

func (s *Server) removeAlias(w http.ResponseWriter, r *http.Request) {
	s.aliasesMu.Lock()
	defer s.aliasesMu.Unlock()
	if !s.mayRemoveAlias(w, r, r.PathValue("alias")) {
		return
	}
	dry := dryRun(r)
	a, err := s.agents.RemoveAlias(r.Context(), r.PathValue("alias"), dry)
	if err != nil {
		writeError(w, err)
		return
	}
	if !dry {
		s.record(r, "alias.remove", r.PathValue("alias"), "")
	}
	writeJSON(w, http.StatusOK, map[string]any{"alias": aliasDTO(a), "removed": !dry, "dry_run": dry})
}

func (s *Server) broadcast(w http.ResponseWriter, r *http.Request, a *domain.Agent) {
	var req api.BroadcastRequest
	if !decode(w, r, &req) {
		return
	}
	dry := dryRun(r)
	out, err := s.messages.Broadcast(r.Context(), a, app.BroadcastInput{ParentID: req.ParentID, Selector: req.Selector, Type: req.Type, Body: req.Body,
		IdempotencyKey: req.IdempotencyKey, IncludeSelf: req.IncludeSelf, Attachments: req.Attachments, DryRun: dry})
	if err != nil {
		writeError(w, err)
		return
	}
	resp := api.BroadcastResponse{BroadcastID: out.ID, Messages: s.messageList(out.Messages).Messages,
		Skipped: []api.BroadcastSkip{}, Duplicate: out.Duplicate, DryRun: dry}
	for _, sk := range out.Skipped {
		resp.Skipped = append(resp.Skipped, api.BroadcastSkip{Agent: string(sk.Agent), Reason: sk.Reason})
	}
	status := http.StatusCreated
	if dry || out.Duplicate {
		status = http.StatusOK
	}
	writeJSON(w, status, resp)
}

func (s *Server) broadcastStatus(w http.ResponseWriter, r *http.Request, a *domain.Agent) {
	consume, _ := strconv.ParseBool(r.URL.Query().Get("consume"))
	ds, err := s.messages.BroadcastStatus(r.Context(), a, r.PathValue("id"), consume)
	if err != nil {
		writeError(w, err)
		return
	}
	out := api.BroadcastStatus{BroadcastID: r.PathValue("id"), Total: len(ds), Deliveries: make([]api.BroadcastDelivery, 0, len(ds))}
	for _, d := range ds {
		bd := api.BroadcastDelivery{Message: s.messageDTO(d.Message)}
		if d.Reply != nil {
			rep := s.messageDTO(d.Reply)
			bd.Reply = &rep
			out.Answered++
		}
		out.Deliveries = append(out.Deliveries, bd)
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) handleOverview(w http.ResponseWriter, r *http.Request) {
	r = s.withQuotaReader(r)
	if s.overview == nil {
		writeError(w, domain.Errf(domain.CodeNotFound, "overview not enabled on this hub"))
		return
	}
	var viewer *domain.Agent
	v := api.Viewer{Kind: "admin"}
	if !s.isAdmin(r) {
		a, err := s.agents.Authenticate(r.Context(), bearer(r))
		if err != nil {
			writeError(w, err)
			return
		}
		viewer, v = a, api.Viewer{Kind: "agent", Name: string(a.Name)}
		// This route authenticates directly rather than through withAgent;
		// DTO privacy must receive the same caller identity as detail/list.
		r = r.WithContext(context.WithValue(r.Context(), callerAgentKey{}, a))
	}
	limit, _ := strconv.Atoi(r.URL.Query().Get("recent"))
	if limit <= 0 || limit > 500 {
		limit = 100
	}
	// current=preview: the start of each open message, which is what a
	// dashboard shows. Whole bodies made the App's refresh, every few
	// seconds, carry megabytes for agents with long results waiting.
	preview := r.URL.Query().Get("current") == "preview"
	ov, err := s.overview.Snapshot(r.Context(), viewer, limit)
	if err != nil {
		writeError(w, err)
		return
	}
	out := api.Overview{GeneratedAt: ov.GeneratedAt, Viewer: v, OnlineWindowSeconds: int(s.agents.OnlineWindow().Seconds()),
		Agents: make([]api.AgentStatus, 0, len(ov.Agents))}
	// Reuse this request's fleet snapshot for scope and machine views. Runtime
	// inventories can be large; neither view needs a second full fleet read.
	agents := make([]*domain.Agent, 0, len(ov.Agents))
	for _, a := range ov.Agents {
		agents = append(agents, a.Agent)
	}
	// Snapshot orders by live state; machine grouping historically consumes
	// repository name order (including ties between machine health samples).
	sort.Slice(agents, func(i, j int) bool { return agents[i].Name < agents[j].Name })
	// A member sees the hub's nodes, but only messages they may read.
	sc := app.Scope{All: true}
	if viewer == nil {
		sc = s.scopeWithAgents(r, agents)
	}
	out.Recent = s.messageList(readable(sc, ov.Recent)).Messages
	aliasMap, _ := s.agents.AliasMap(r.Context())
	var where map[domain.AgentName]string
	if viewer == nil && s.machines != nil { // admin view
		if views, w, err := s.machines.ListWithAgents(r.Context(), agents); err == nil {
			where = w
			out.Machines = make([]api.Machine, 0, len(views))
			for _, v := range views {
				out.Machines = append(out.Machines, s.machineDTOFor(r, v))
			}
		}
	}
	see := domain.Viewer{Agent: viewer}
	if viewer == nil {
		see = s.viewerOf(r)
	}
	for _, a := range ov.Agents {
		if !see.Sees(a.Agent) {
			continue
		}
		st := api.AgentStatus{Agent: s.agentDTO(r, a.Agent), State: string(a.State), Queued: a.Queued, InProgress: a.InProgress, Held: a.Held, Watching: a.Watching, Asking: a.Asking,
			Stale: a.Stale, StaleTasks: a.StaleIDs}
		st.Agent.Watching = a.Watching
		st.Goal = goalBrief(a.Goal)
		st.Agent.Goal = st.Goal
		if viewer != nil {
			if viewer.Name == a.Agent.Name && s.resume != nil {
				if c, err := s.resume.Get(r.Context(), a.Agent.Name); err == nil {
					info := s.resumeInfo(c)
					st.Agent.Resume = &info
				}
			}
		} else {
			s.attachResume(r, a.Agent, &st.Agent)
		}
		st.Receiving, st.SessionInUse = s.messages.Presence().State(a.Agent.Name, s.agents.OnlineWindow())
		if a.Agent.Binding.Harness == "inbox" {
			st.Receiving, st.SessionInUse = app.ReceivingSession, false
		}
		if open, at, known := s.messages.Presence().Wait(a.Agent.Name); known {
			st.InboxWait, st.InboxWaitAt = "closed", &at
			if open {
				st.InboxWait = "open"
			}
		}
		if tool, since, ok := s.messages.Presence().Asking(a.Agent.Name); ok {
			st.SessionAsking, st.SessionAskingAt = tool, &since
		}
		st.Agent.Aliases = aliasMap[a.Agent.Name]
		if id, ok := where[a.Agent.Name]; ok {
			st.Agent.MachineID = id
		}
		if cur := readable(sc, a.Current); len(cur) > 0 {
			st.Current = s.messageList(cur).Messages
			if preview {
				for i := range st.Current {
					st.Current[i].Body = previewBody(st.Current[i].Body)
				}
			}
		}
		out.Agents = append(out.Agents, st)
		out.Totals.Agents++
		switch a.State {
		case app.StateWorking:
			out.Totals.Working++
		case app.StatePending:
			out.Totals.Pending++
		case app.StateIdle:
			out.Totals.Idle++
		default:
			out.Totals.Offline++
		}
	}
	writeJSONGzip(w, r, http.StatusOK, out)
}

// previewRunes: how much of an open message's body the overview's
// current=preview keeps.
const previewRunes = 500

// previewBody cuts body to previewRunes characters and an ellipsis. An
// end-to-end encrypted body stays whole: only the reader can open it, and
// a part of it cannot be opened.
func previewBody(body string) string {
	if len(body) <= previewRunes || domain.IsSealed(body) {
		return body
	}
	n := 0
	for i := range body {
		if n == previewRunes {
			return body[:i] + "…"
		}
		n++
	}
	return body
}

func (s *Server) filesEnabled(w http.ResponseWriter) bool {
	if s.files == nil {
		writeError(w, domain.Errf(domain.CodeNotFound, "this hub does not store files"))
		return false
	}
	return true
}

func (s *Server) uploadFile(w http.ResponseWriter, r *http.Request, a *domain.Agent) {
	if !s.filesEnabled(w) {
		return
	}
	f, err := s.files.Upload(r.Context(), a, r.URL.Query().Get("name"), r.Header.Get("Content-Type"), r.Body)
	if err != nil {
		var mbe *http.MaxBytesError
		if errors.As(err, &mbe) {
			err = domain.Errf(domain.CodeInvalidArgument, "file larger than %d bytes", s.files.Policy().MaxSize)
		}
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, fileDTO(f))
}

func (s *Server) fileMeta(w http.ResponseWriter, r *http.Request, a *domain.Agent) {
	if !s.filesEnabled(w) {
		return
	}
	f, err := s.files.Meta(r.Context(), a, r.PathValue("id"))
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, fileDTO(f))
}

func (s *Server) downloadFile(w http.ResponseWriter, r *http.Request, a *domain.Agent) {
	if !s.filesEnabled(w) {
		return
	}
	f, rc, err := s.files.Open(r.Context(), a, r.PathValue("id"))
	if err != nil {
		writeError(w, err)
		return
	}
	defer rc.Close()
	ct := f.ContentType
	if ct == "" {
		ct = "application/octet-stream"
	}
	w.Header().Set("Content-Type", ct)
	w.Header().Set("Content-Length", strconv.FormatInt(f.Size, 10))
	w.Header().Set("Content-Disposition", "attachment; filename*=UTF-8''"+url.PathEscape(f.Name))
	w.Header().Set("X-Myco-SHA256", f.SHA256)
	w.Header().Set("X-Myco-File-Name", url.PathEscape(f.Name))
	w.Header().Set("X-Content-Type-Options", "nosniff")
	_, _ = io.Copy(w, rc)
}

func bindingFromAPI(b api.Binding) domain.Binding {
	return domain.Binding{Harness: b.Harness, SessionID: b.SessionID, Environment: b.Environment, Workdir: b.Workdir}
}

func (s *Server) send(w http.ResponseWriter, r *http.Request, a *domain.Agent) {
	received := perf.RequestStart(r.Context())
	if received.IsZero() {
		received = time.Now()
	}
	var req api.SendRequest
	if !decode(w, r, &req) {
		return
	}
	dry := dryRun(r)
	req.ForceReason = strings.TrimSpace(req.ForceReason)
	if req.Force && req.ForceReason == "" {
		writeError(w, domain.Errf(domain.CodeInvalidArgument, "force needs a reason").WithSuggestion(`add --reason "<why this recipient>"`))
		return
	}
	if len(req.ForceReason) > 500 {
		writeError(w, domain.Errf(domain.CodeInvalidArgument, "reason is longer than 500 characters"))
		return
	}
	if req.ExpectSec != 0 && (req.ExpectSec < 60 || req.ExpectSec > 30*24*3600) {
		writeError(w, domain.Errf(domain.CodeInvalidArgument, "expect_sec must be from 60 to 2592000").WithSuggestion("use --expect with a duration from 1m to 720h, such as 2h"))
		return
	}
	if req.ExpectSec != 0 && req.Type != "" && req.Type != string(domain.TypeTask) {
		writeError(w, domain.Errf(domain.CodeInvalidArgument, "expect_sec is for tasks only").WithSuggestion("drop --expect, or send a task"))
		return
	}
	// A project coordinator's task passes the dispatch checks first
	// (docs/task-board.md); --force sends it anyway and is recorded.
	held := s.checkDispatch(r, a, req)
	if held != nil && !req.Force {
		writeJSON(w, http.StatusConflict, dispatchError(held))
		return
	}
	out, err := s.messages.Send(r.Context(), a, app.SendInput{
		To: req.To, Type: req.Type, Body: req.Body, ThreadID: req.ThreadID, After: req.After, IdempotencyKey: req.IdempotencyKey,
		Attachments: req.Attachments, Project: req.Project, ParentID: req.ParentID, DryRun: dry,
	})
	if err != nil {
		writeError(w, err)
		return
	}
	if held != nil && !dry && !out.Duplicate {
		s.recordOverride(r.Context(), a, out.Message, held, req.ForceReason)
	}
	status := http.StatusCreated
	if out.Duplicate || dry {
		status = http.StatusOK
	}
	if !out.EnqueuedAt.IsZero() {
		s.log.Info("message latency", "message_id", out.Message.ID, "received_at_ms", received.UnixMilli(), "enqueued_at_ms", out.EnqueuedAt.UnixMilli(), "service_ms", time.Since(received).Milliseconds())
	}
	resp := api.SendResponse{Message: s.messageDTO(out.Message), Duplicate: out.Duplicate, DryRun: dry, ViaAlias: string(out.ViaAlias)}
	if req.ExpectSec > 0 && out.Message.Type == domain.TypeTask && !out.Duplicate {
		resp.ExpectAt = s.recordExpectation(r.Context(), out.Message, req.ExpectSec, dry)
	}
	writeJSON(w, status, resp)
}

func (s *Server) getMessage(w http.ResponseWriter, r *http.Request, a *domain.Agent) {
	m, err := s.messages.Get(r.Context(), a, r.PathValue("id"))
	if err != nil {
		writeError(w, err)
		return
	}
	if a.Name == m.To && m.Type == domain.TypeTask && (m.Status == domain.StatusAcked || m.Status == domain.StatusHeld) {
		s.touchTask(m.ID)
	}
	writeJSON(w, http.StatusOK, s.messageDTO(m))
}

func (s *Server) getSteers(w http.ResponseWriter, r *http.Request, a *domain.Agent) {
	id := r.PathValue("id")
	steers, err := s.messages.Steers(r.Context(), a, id, r.URL.Query().Get("consume") == "true")
	if err != nil {
		writeError(w, err)
		return
	}
	if len(steers) > 0 {
		s.touchTask(id)
	}
	out := api.SteersResponse{Steers: make([]api.Message, 0, len(steers))}
	for _, steer := range steers {
		out.Steers = append(out.Steers, s.messageDTO(steer))
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) transition(t app.Transition) func(http.ResponseWriter, *http.Request, *domain.Agent) {
	return func(w http.ResponseWriter, r *http.Request, a *domain.Agent) {
		dry := dryRun(r)
		var m *domain.Message
		var err error
		if t == app.TransitionHold && r.URL.Query().Get("manual") == "1" {
			m, err = s.messages.HoldUntil(r.Context(), a, r.PathValue("id"), "", dry)
		} else {
			m, err = s.messages.Transition(r.Context(), a, r.PathValue("id"), t, dry)
		}
		if err != nil {
			writeError(w, err)
			return
		}
		writeJSON(w, http.StatusOK, api.MessageResult{Message: s.messageDTO(m), DryRun: dry})
	}
}

func (s *Server) holdUntil(w http.ResponseWriter, r *http.Request, a *domain.Agent) {
	var req api.HoldUntilRequest
	if !decode(w, r, &req) {
		return
	}
	if req.Until == "" {
		writeError(w, domain.Errf(domain.CodeInvalidArgument, "until is required"))
		return
	}
	dry := dryRun(r)
	m, err := s.messages.HoldUntil(r.Context(), a, r.PathValue("id"), req.Until, dry)
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, api.MessageResult{Message: s.messageDTO(m), DryRun: dry})
}

func (s *Server) reply(w http.ResponseWriter, r *http.Request, a *domain.Agent) {
	var req api.ReplyRequest
	if !decode(w, r, &req) {
		return
	}
	dry := dryRun(r)
	m, err := s.messages.ReplyResult(r.Context(), a, r.PathValue("id"), req.Body, string(req.Result), req.Attachments, dry)
	if err != nil {
		writeError(w, err)
		return
	}
	status := http.StatusCreated
	if dry {
		status = http.StatusOK
	}
	writeJSON(w, status, api.MessageResult{Message: s.messageDTO(m), DryRun: dry})
}

func (s *Server) fail(w http.ResponseWriter, r *http.Request, a *domain.Agent) {
	var req api.FailRequest
	if !decode(w, r, &req) {
		return
	}
	dry := dryRun(r)
	m, err := s.messages.Fail(r.Context(), a, r.PathValue("id"), req.Reason, dry)
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, api.MessageResult{Message: s.messageDTO(m), DryRun: dry})
}

func (s *Server) release(w http.ResponseWriter, r *http.Request, a *domain.Agent) {
	var req api.ReleaseRequest
	if r.ContentLength != 0 && !decode(w, r, &req) {
		return
	}
	dry := dryRun(r)
	m, err := s.messages.Release(r.Context(), a, r.PathValue("id"), time.Duration(req.DelaySeconds)*time.Second, dry)
	if err != nil {
		writeError(w, err)
		return
	}
	if req.Reason == "in_use" && !dry {
		if p := s.messages.Presence(); p != nil {
			p.SessionInUse(a.Name)
		}
	}
	writeJSON(w, http.StatusOK, api.MessageResult{Message: s.messageDTO(m), DryRun: dry})
}

func (s *Server) waitReply(w http.ResponseWriter, r *http.Request, a *domain.Agent) {
	// With progress_since (RFC 3339; "0" = from the start) the wait also
	// returns as soon as there are newer progress updates.
	if ps := r.URL.Query().Get("progress_since"); ps != "" {
		var since time.Time
		if ps != "0" {
			t, err := time.Parse(time.RFC3339Nano, ps)
			if err != nil {
				writeError(w, domain.Errf(domain.CodeInvalidArgument, "progress_since must be RFC 3339 or 0"))
				return
			}
			since = t
		}
		m, progress, err := s.messages.WaitUpdate(r.Context(), a, r.PathValue("id"), waitParam(r), since)
		if err != nil {
			writeError(w, err)
			return
		}
		resp := api.WaitResponse{TimedOut: m == nil && len(progress) == 0, Progress: s.messageList(progress).Messages}
		if m != nil {
			dto := s.messageDTO(m)
			resp.Reply = &dto
		}
		writeJSON(w, http.StatusOK, resp)
		return
	}
	m, err := s.messages.WaitReply(r.Context(), a, r.PathValue("id"), waitParam(r))
	if err != nil {
		writeError(w, err)
		return
	}
	if m == nil {
		writeJSON(w, http.StatusOK, api.WaitResponse{TimedOut: true})
		return
	}
	dto := s.messageDTO(m)
	writeJSON(w, http.StatusOK, api.WaitResponse{Reply: &dto})
}

// progress and steer create a follow-up on task {id}: an update from its
// recipient, or a correction from its sender.
func (s *Server) followUp(kind string) func(http.ResponseWriter, *http.Request, *domain.Agent) {
	return func(w http.ResponseWriter, r *http.Request, a *domain.Agent) {
		var req api.ReplyRequest
		if !decode(w, r, &req) {
			return
		}
		dry := dryRun(r)
		if (req.AskRunning && (!req.Ask || req.CancelAsk != "" || kind != "progress")) || (req.CancelAsk != "" && (req.Ask || kind != "progress")) {
			writeError(w, domain.Errf(domain.CodeInvalidArgument, "ask_running requires ask on progress; cancel_ask is separate"))
			return
		}
		var m *domain.Message
		var err error
		if kind == "steer" {
			m, err = s.messages.SteerWith(r.Context(), a, r.PathValue("id"), req.Body, req.Attachments, dry)
		} else {
			progress := s.messages.ProgressWith
			if req.Ask {
				progress = s.messages.Ask
			}
			if req.AskRunning {
				progress = s.messages.AskRunning
			}
			if req.CancelAsk != "" {
				m, err = s.messages.CancelAsk(r.Context(), a, r.PathValue("id"), req.Body, req.CancelAsk, dry)
			} else {
				m, err = progress(r.Context(), a, r.PathValue("id"), req.Body, req.Attachments, dry)
			}
		}
		if err != nil {
			writeError(w, err)
			return
		}
		if !dry {
			s.touchTask(r.PathValue("id"))
		}
		status := http.StatusCreated
		if dry {
			status = http.StatusOK
		}
		writeJSON(w, status, api.MessageResult{Message: s.messageDTO(m), DryRun: dry, AskRunning: req.AskRunning})
	}
}

// suggest: what a task's recipient thinks its sender may want to say next.
func (s *Server) suggest(w http.ResponseWriter, r *http.Request, a *domain.Agent) {
	var req api.SuggestRequest
	if !decode(w, r, &req) {
		return
	}
	dry := dryRun(r)
	m, err := s.messages.Suggest(r.Context(), a, r.PathValue("id"), req.Text, dry)
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, api.MessageResult{Message: s.messageDTO(m), DryRun: dry})
}

func (s *Server) pull(w http.ResponseWriter, r *http.Request, a *domain.Agent) {
	var req api.PullRequest
	if r.ContentLength != 0 && !decode(w, r, &req) {
		return
	}
	types := make([]domain.MessageType, 0, len(req.Types))
	for _, t := range req.Types {
		types = append(types, domain.MessageType(t))
	}
	pull := s.messages.Pull
	if req.Via == "runner" {
		pull = s.messages.PullForRunner
		if r.URL.Query().Get("wake_held") == "1" {
			pull = s.messages.PullWakingHeld
		}
	}
	if req.WaitSeconds > 0 {
		perf.MarkWaiting(r.Context())
	}
	msgs, err := pull(r.Context(), a, req.Limit, time.Duration(req.WaitSeconds)*time.Second, types...)
	if err != nil {
		if errors.Is(err, context.Canceled) {
			return // client went away
		}
		writeError(w, err)
		return
	}
	out := s.messageList(msgs)
	// The sender's display name, so the agent can tell the person what the
	// app calls it.
	names := map[string]string{}
	for i := range out.Messages {
		if req.Via == "runner" && r.URL.Query().Get("wake_held") == "1" {
			out.Messages[i].HoldWake = msgs[i].HoldWake
		}
		from := out.Messages[i].From
		if strings.HasPrefix(from, "@") {
			continue
		}
		dn, ok := names[from]
		if !ok {
			if ag, err := s.agents.Get(r.Context(), from); err == nil {
				dn = ag.DisplayName
			}
			names[from] = dn
		}
		out.Messages[i].FromDisplay = dn
	}
	writeJSON(w, http.StatusOK, out)
}

// threadAny serves participants (agent token) and the admin (any thread).
func (s *Server) threadAny(w http.ResponseWriter, r *http.Request) {
	if s.isAdmin(r) {
		msgs, err := s.messages.ThreadAll(r.Context(), r.PathValue("id"))
		if err != nil {
			writeError(w, err)
			return
		}
		sc, _, err := s.scopeOf(r)
		if err != nil {
			writeError(w, err)
			return
		}
		if !sc.Readable(msgs) {
			writeError(w, domain.Errf(domain.CodeNotFound, "thread %s not found", r.PathValue("id")))
			return
		}
		out := s.messageList(msgs)
		if since, _ := strconv.ParseInt(r.URL.Query().Get("updated_since"), 10, 64); since > 0 {
			// Only what changed after since (the whole thread is still read
			// here: the hub is local; the App's link may not be).
			changed := out.Messages[:0]
			for _, m := range out.Messages {
				// (an open task its worker touched since: the work goes on)
				if m.UpdatedAt.UnixMilli() > since || (m.ActiveAt != nil && m.ActiveAt.UnixMilli() > since) {
					changed = append(changed, m)
				}
			}
			out.Messages, out.Since = changed, since
		}
		writeJSON(w, http.StatusOK, out)
		return
	}
	s.agent(s.thread)(w, r)
}

func (s *Server) thread(w http.ResponseWriter, r *http.Request, a *domain.Agent) {
	msgs, err := s.messages.Thread(r.Context(), a, r.PathValue("id"))
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, s.messageList(msgs))
}

// ---- helpers ----

func dryRun(r *http.Request) bool {
	v, _ := strconv.ParseBool(r.URL.Query().Get("dry_run"))
	return v
}

func waitParam(r *http.Request) time.Duration {
	n, _ := strconv.Atoi(r.URL.Query().Get("wait_seconds"))
	return time.Duration(n) * time.Second
}

func decode(w http.ResponseWriter, r *http.Request, v any) bool {
	dec := json.NewDecoder(r.Body)
	dec.DisallowUnknownFields()
	if err := dec.Decode(v); err != nil {
		writeError(w, domain.Errf(domain.CodeInvalidArgument, "invalid JSON body: %v", err))
		return false
	}
	return true
}

func (s *Server) machinesEnabled(w http.ResponseWriter) bool {
	if s.machines == nil {
		writeError(w, domain.Errf(domain.CodeNotFound, "machines are not enabled on this hub"))
		return false
	}
	return true
}

func (s *Server) listMachines(w http.ResponseWriter, r *http.Request) {
	if !s.machinesEnabled(w) {
		return
	}
	views, _, err := s.machines.List(r.Context())
	if err != nil {
		writeError(w, err)
		return
	}
	out := api.MachineList{Machines: make([]api.Machine, 0, len(views))}
	for _, v := range views {
		out.Machines = append(out.Machines, s.machineDTOFor(r, v))
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) renameMachine(w http.ResponseWriter, r *http.Request) {
	if !s.machinesEnabled(w) {
		return
	}
	var in api.RenameMachineRequest
	if !decode(w, r, &in) {
		return
	}
	if !s.mayOwnMachine(w, r, r.PathValue("id"), "rename") {
		return
	}
	m, err := s.machines.Rename(r.Context(), r.PathValue("id"), in.Name)
	if err != nil {
		writeError(w, err)
		return
	}
	s.record(r, "machine.rename", m.ID, "→ "+m.Name)
	writeJSON(w, http.StatusOK, map[string]string{"id": m.ID, "name": m.Name})
}

func (s *Server) removeMachine(w http.ResponseWriter, r *http.Request) {
	if !s.machinesEnabled(w) || !s.mayOwnMachine(w, r, r.PathValue("id"), "remove") {
		return
	}
	dry := dryRun(r)
	m, names, err := s.machines.Remove(r.Context(), r.PathValue("id"), dry)
	if err != nil {
		writeError(w, err)
		return
	}
	if !dry {
		s.record(r, "machine.remove", m.ID, strings.Join(names, ", "))
	}
	writeJSON(w, http.StatusOK, api.MachineRemoveResult{Machine: api.Machine{ID: m.ID, Name: m.Name, Hostname: m.Hostname, OS: m.OS, Arch: m.Arch, MycoVersion: m.MycoVersion, LastSeenAt: timePtr(m.LastSeenAt), OwnerID: m.Owner, Owner: s.ownerName(m.Owner), Agents: names}, Removed: names, DryRun: dry})
}

// spawnOnMachine starts a session on a machine for an administrator and
// returns the machine's answer (api.SpawnResult).
func (s *Server) spawnOnMachine(w http.ResponseWriter, r *http.Request) {
	if !s.machinesEnabled(w) {
		return
	}
	var in api.SpawnRequest
	if !decode(w, r, &in) {
		return
	}
	if strings.TrimSpace(in.CLI) == api.ProjectSkillConsentCLI || in.SkillConsent != nil {
		writeError(w, domain.Errf(domain.CodeInvalidArgument, "use the project skill computer approval endpoint"))
		return
	}
	if in.CLI == api.MCPCLI || in.MCP != nil {
		writeError(w, domain.Errf(domain.CodeInvalidArgument, "use /v1/machines/{id}/mcp for MCP operations"))
		return
	}
	in.EnrollToken, in.ProviderGrant = "", ""
	if !s.mayOwnMachine(w, r, r.PathValue("id"), "start sessions on") {
		return
	}
	if strings.TrimSpace(in.CLI) == api.InfoCLI {
		// Asking the machine about itself: nothing else goes with it.
		in = api.SpawnRequest{CLI: api.InfoCLI}
	}
	if strings.TrimSpace(in.CLI) == api.UpgradeCLI {
		// Upgrading its myco: the release, nothing else.
		in = api.SpawnRequest{CLI: api.UpgradeCLI, Version: strings.TrimSpace(in.Version)}
	}
	if strings.TrimSpace(in.CLI) == api.ConcurrencyCLI {
		// How many agent CLIs run at once there: the number, nothing else.
		// Seeing it is for whoever may use the machine; changing it is its
		// owner's call only.
		in = api.SpawnRequest{CLI: api.ConcurrencyCLI, MaxConcurrent: in.MaxConcurrent}
		if in.MaxConcurrent < 0 || in.MaxConcurrent > 64 {
			writeError(w, domain.Errf(domain.CodeInvalidArgument, "the limit must be between 1 and 64"))
			return
		}
		if in.MaxConcurrent != 0 && !s.isMachineOwner(w, r, r.PathValue("id"), "change how many agent CLIs run at once on it") {
			return
		}
	}
	if strings.TrimSpace(in.CLI) == api.DirsCLI {
		in = api.SpawnRequest{CLI: api.DirsCLI, DirsAdd: in.DirsAdd}
		if len(in.DirsAdd) == 0 || len(in.DirsAdd) > 20 {
			writeError(w, domain.Errf(domain.CodeInvalidArgument, "name between 1 and 20 folders to allow"))
			return
		}
		if !s.isMachineOwner(w, r, r.PathValue("id"), "allow folders on it") {
			return
		}
	}
	if c := strings.TrimSpace(in.CLI); c == api.AIInstallCLI || c == api.AIInstallStatusCLI {
		// Installing an AI there: which one, nothing else (the computer
		// picks the command); its owner's call only.
		in = api.SpawnRequest{CLI: c, Target: strings.TrimSpace(in.Target)}
		if !validInstallTarget(in.Target) {
			writeError(w, domain.Errf(domain.CodeInvalidArgument, "name the AI to install (its CLI, such as codex)"))
			return
		}
		if !s.isMachineOwner(w, r, r.PathValue("id"), "install AIs on it") {
			return
		}
	}
	if c := strings.TrimSpace(in.CLI); c == api.FilesCLI || c == api.FileReadCLI || c == api.FileThumbsCLI {
		// Looking at its files: where, nothing else; its owner's call only.
		in = api.SpawnRequest{CLI: c, Dir: strings.TrimSpace(in.Dir)}
		if len(in.Dir) > 4096 {
			writeError(w, domain.Errf(domain.CodeInvalidArgument, "the path is too long"))
			return
		}
		if !s.isMachineOwner(w, r, r.PathValue("id"), "look at its files") {
			return
		}
	}
	if strings.TrimSpace(in.CLI) == api.LogCLI {
		// Reading its runner log: nothing else; its owner's call only.
		in = api.SpawnRequest{CLI: api.LogCLI}
		if !s.isMachineOwner(w, r, r.PathValue("id"), "read its runner log") {
			return
		}
	}
	if strings.TrimSpace(in.CLI) == api.StopProcessCLI {
		if in.ProcessRef == "" || len(in.ProcessRef) > 128 {
			writeError(w, domain.Errf(domain.CodeInvalidArgument, "a current process reference is required"))
			return
		}
		in = api.SpawnRequest{CLI: api.StopProcessCLI, ProcessRef: in.ProcessRef}
	}
	if in.JoinLink != "" {
		// Joining another workspace, nothing else: a machine whose myco
		// predates join_link then refuses (no directory) instead of
		// starting a session.
		in = api.SpawnRequest{JoinLink: strings.TrimSpace(in.JoinLink)}
	}
	if in.ProviderEncrypted != nil || in.ProviderRef != nil || in.ProviderHub {
		if !s.checkSpawnProvider(w, r, &in) {
			return
		}
	}
	if in.ProviderHub {
		// The node fetches the provider the hub keeps, once, for this
		// request only (i119).
		grant, ok := s.spawnGrant(w, r, &in)
		if !ok {
			return
		}
		defer s.grants.remove(grant)
	}
	if in.CLI == "exec" {
		// A shell node: the machine joins it with a one-use exec enrollment
		// made here, by the admin, carrying who may send it commands.
		if len(in.AllowFrom) == 0 {
			writeError(w, domain.Errf(domain.CodeInvalidArgument, "a shell node needs at least one agent allowed to send it commands"))
			return
		}
		node, err := s.machines.SpawnNode(r.Context(), r.PathValue("id"))
		if err != nil {
			writeError(w, err)
			return
		}
		_, tok, err := s.enroll.Create(r.Context(), app.CreateEnrollmentInput{
			NamePrefix: strings.TrimSuffix(string(node), "machine"), Harness: "exec", AllowFrom: in.AllowFrom,
			Note: "shell node added from the console", MaxUses: 1, TTL: 10 * time.Minute, Owner: s.ownerIDFor(r.Context(), s.actorOf(r)),
		})
		if err != nil {
			writeError(w, err)
			return
		}
		in.EnrollToken = tok
	}
	body, _ := json.Marshal(in)
	wait := waitParam(r)
	if wait <= 0 {
		wait = 5 * time.Minute
	}
	since := time.Now().Add(-time.Second)
	reply, err := s.machines.Spawn(r.Context(), r.PathValue("id"), body, wait)
	if err != nil {
		writeError(w, err)
		return
	}
	if reply == nil {
		writeError(w, domain.Errf(domain.CodeInvalidState, "the machine did not answer in time").
			WithSuggestion("the session may still be starting; check the node list in a minute"))
		return
	}
	var res api.SpawnResult
	if err := json.Unmarshal([]byte(reply.Body), &res); err != nil {
		// A failure reply (the runner could not run the machine node).
		writeError(w, domain.Errf(domain.CodeInvalidState, "the machine could not start the session: %s", strings.TrimSpace(reply.Body)))
		return
	}
	switch {
	case res.Denied:
		writeError(w, domain.Errf(domain.CodePermissionDenied, "%s", res.Error))
	case res.Error != "":
		writeError(w, domain.Errf(domain.CodeInvalidState, "%s", res.Error))
	case in.CLI == api.StopProcessCLI:
		if res.StoppedProcess == nil {
			writeError(w, domain.Errf(domain.CodeInvalidState, "runner did not confirm process identity"))
			return
		}
		p := res.StoppedProcess
		// Audit detail is intentionally limited to name, PID and creation identity;
		// plus the verified owning agent; the standard actor identifies the requester.
		detail, _ := json.Marshal(struct {
			Name    string `json:"name"`
			PID     int    `json:"pid"`
			Created string `json:"created"`
			Agent   string `json:"agent"`
		}{p.Name, p.PID, p.Created, p.Agent})
		s.record(r, "machine.process.stop", r.PathValue("id"), string(detail))
		writeJSON(w, http.StatusOK, res)
	case in.CLI == api.InfoCLI:
		// Only looking: nothing to record.
		writeJSON(w, http.StatusOK, res)
	case in.CLI == api.FilesCLI || in.CLI == api.FileThumbsCLI:
		// Only looking at a folder (or its pictures' thumbnails): nothing to record.
		writeJSON(w, http.StatusOK, res)
	case in.CLI == api.AIInstallCLI:
		if res.AIInstall != nil {
			s.record(r, "machine.ai.install", r.PathValue("id"), in.Target)
		}
		writeJSON(w, http.StatusOK, res)
	case in.CLI == api.AIInstallStatusCLI:
		// Only looking: nothing to record.
		writeJSON(w, http.StatusOK, res)
	case in.CLI == api.LogCLI:
		if res.Log != nil {
			s.record(r, "machine.log.read", r.PathValue("id"), res.Log.Path)
		}
		writeJSON(w, http.StatusOK, res)
	case in.CLI == api.FileReadCLI:
		if res.Files != nil {
			s.record(r, "machine.file.read", r.PathValue("id"), res.Files.Path)
		}
		writeJSON(w, http.StatusOK, res)
	case in.CLI == api.ConcurrencyCLI:
		if in.MaxConcurrent != 0 && res.Concurrency != nil {
			s.record(r, "machine.concurrency", r.PathValue("id"), strconv.Itoa(res.Concurrency.Limit)+" at once")
		}
		writeJSON(w, http.StatusOK, res)
	case in.CLI == api.DirsCLI:
		if res.Dirs != nil {
			s.record(r, "machine.dirs", r.PathValue("id"), strings.Join(in.DirsAdd, ", "))
		}
		writeJSON(w, http.StatusOK, res)
	case in.CLI == api.UpgradeCLI:
		if res.Upgrade != nil {
			s.record(r, "machine.upgrade", r.PathValue("id"), res.Upgrade.From+" -> "+orNone(res.Upgrade.To))
		}
		writeJSON(w, http.StatusOK, res)
	default:
		kind := orNone(res.CLI)
		if res.CLI == "exec" {
			kind = "shell node, commands from " + strings.Join(in.AllowFrom, ", ")
		}
		if in.ForkFrom != "" {
			kind += " copy of session " + in.ForkFrom
		}
		s.record(r, "machine.spawn", res.Agent, kind+" in "+res.Workdir+" ("+r.PathValue("id")+")")
		if (in.ProviderEncrypted != nil || in.ProviderGrant != "") && res.Agent != "" {
			// The new agent's provider was written on its computer: it is
			// a custom one, from the member's model provider.
			s.markSpawnedProvider(r, domain.AgentName(res.Agent), in.ProviderRef, res, since)
		}
		writeJSON(w, http.StatusOK, res)
	}
}

func (s *Server) reportMachine(w http.ResponseWriter, r *http.Request, a *domain.Agent) {
	if !s.machinesEnabled(w) {
		return
	}
	var in api.MachineReport
	if !decode(w, r, &in) {
		return
	}
	rep := domain.MachineReport{Fingerprint: in.Fingerprint, Name: in.Name,
		Hostname: in.Hostname, OS: in.OS, Arch: in.Arch, MycoVersion: in.MycoVersion}
	if in.Service != nil {
		rep.Service = &domain.MachineService{Manager: in.Service.Manager, Error: in.Service.Error}
	}
	m, err := s.machines.Report(r.Context(), a, rep)
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"machine_id": m.ID, "name": m.Name})
}

// confirmMachineOwner: the computer itself (its machine node's credential,
// used by myco machine owner confirm there) accepts the owner an
// administrator gave it on the hub.
func (s *Server) confirmMachineOwner(w http.ResponseWriter, r *http.Request, a *domain.Agent) {
	if !s.machinesEnabled(w) {
		return
	}
	var in api.MachineOwnerConfirm
	if !decode(w, r, &in) {
		return
	}
	m, err := s.machines.ConfirmOwner(r.Context(), a, in.OwnerID)
	if err != nil {
		writeError(w, err)
		return
	}
	s.record(r, "machine.owner.confirm", m.Name, "confirmed on the computer: owned by "+s.ownerName(m.Owner))
	writeJSON(w, http.StatusOK, map[string]any{"id": m.ID, "name": m.Name, "owner": s.ownerName(m.Owner), "owner_id": m.Owner, "owner_unconfirmed": m.OwnerUnconfirmed})
}

func encodeProviderOptions(p *[]api.ProviderOption) string {
	if p == nil {
		return ""
	}
	b, _ := json.Marshal(*p)
	return string(b)
}

func (s *Server) reportRuntime(w http.ResponseWriter, r *http.Request, a *domain.Agent) {
	if !s.machinesEnabled(w) {
		return
	}
	var in api.Runtime
	if !decode(w, r, &in) {
		return
	}
	toolJSON, _ := json.Marshal(struct {
		MCP      []api.MCPServer  `json:"mcp,omitempty"`
		Skills   []api.ToolSkill  `json:"skills,omitempty"`
		Plugins  []api.ToolPlugin `json:"plugins,omitempty"`
		Warnings []string         `json:"tool_warnings,omitempty"`
	}{in.MCP, in.Skills, in.Plugins, in.ToolWarnings})
	health := ""
	if in.MachineHealth != nil {
		if err := in.MachineHealth.Validate(); err != nil {
			writeError(w, err)
			return
		}
		b, _ := json.Marshal(in.MachineHealth)
		health = string(b)
	}
	slots := ""
	if in.RunnerSlots != nil {
		v := in.RunnerSlots
		if v.MaxConcurrent < 1 || v.InUse < 0 || v.InUse > v.MaxConcurrent || v.Limit < 0 || v.Limit > v.MaxConcurrent || v.Waiting < 0 || len(v.Queue) > 256 || v.At.IsZero() {
			writeError(w, domain.Errf(domain.CodeInvalidArgument, "invalid runner slot counts"))
			return
		}
		for _, q := range v.Queue {
			if q.MessageID == "" || len(q.MessageID) > 128 || q.Position < 1 || q.Position > v.Waiting {
				writeError(w, domain.Errf(domain.CodeInvalidArgument, "invalid runner queue position"))
				return
			}
		}
		b, _ := json.Marshal(v)
		slots = string(b)
	}
	if err := s.machines.SetRuntime(r.Context(), a, domain.Runtime{MachineHealth: health, Account: in.Account, AccountIDHash: in.AccountIDHash, RunnerInstance: in.RunnerInstance, RestartingUntil: in.RestartingUntil, RunnerSlots: slots, CLI: in.CLI, CLIVersion: in.CLIVersion, Model: in.Model,
		ModelSource: in.ModelSource, Access: in.Access, Provider: in.Provider, ProviderSource: in.ProviderSource, ProviderHost: in.ProviderHost, Providers: encodeProviderOptions(in.Providers),
		ProviderVendor: domain.NormalizeVendor(in.ProviderVendor), CLIProviders: domain.EncodeCLIProviders(cliProvidersFromAPI(in.CLIProviders)),
		Effort: in.Effort, EffortSource: in.EffortSource, MaxAccess: in.MaxAccess, Quota: quotaFromAPI(in.Quota),
		Features: domain.JoinFeatures(in.Features), Away: in.Away, Env: in.Env, Models: domain.EncodeModels(modelsFromAPI(in.Models)), ModelsFrom: modelsFrom(in.ModelsFrom, in.Models), ModelsAt: modelsAt(in.ModelsAt, in.Models), Tools: string(toolJSON)}); err != nil {
		writeError(w, err)
		return
	}
	in.RunnerInstance, in.RestartingUntil, in.Away = a.Runtime.RunnerInstance, a.Runtime.RestartingUntil, a.Runtime.Away
	in.AccountIDHash = ""
	in.Account = s.visibleAccount(r, a)
	in.Quota = s.visibleQuota(r, a)
	writeJSON(w, http.StatusOK, in)
}

// consoleDevice names the caller for console messages: the console token's
// device, or "admin" for the hub's own admin token.
func (s *Server) consoleDevice(r *http.Request) string {
	if c := superOf(r); c != nil {
		return "superagent " + string(c.agent.Name)
	}
	if s.console != nil && !s.isMasterAdmin(r) {
		if t, ok := s.consoleToken(r); ok {
			return t.Name
		}
	}
	return "admin"
}

func (s *Server) consoleSend(w http.ResponseWriter, r *http.Request) {
	received := perf.RequestStart(r.Context())
	if received.IsZero() {
		received = time.Now()
	}
	var req api.SendRequest
	if !decode(w, r, &req) {
		return
	}
	name, memberID := s.consoleIdentity(r)
	if req.Project != "" && req.ThreadID == "" {
		if err := s.seesProject(r, req.Project); err != nil {
			writeError(w, err)
			return
		}
	}
	out, err := s.messages.SendFromMember(r.Context(), name, memberID, app.SendInput{
		To: req.To, Type: req.Type, Body: req.Body, ThreadID: req.ThreadID, After: req.After, IdempotencyKey: req.IdempotencyKey,
		Attachments: req.Attachments, Project: req.Project,
	})
	if err != nil {
		writeError(w, err)
		return
	}
	status := http.StatusCreated
	if out.Duplicate {
		status = http.StatusOK
	}
	if !out.EnqueuedAt.IsZero() {
		s.log.Info("message latency", "message_id", out.Message.ID, "received_at_ms", received.UnixMilli(), "enqueued_at_ms", out.EnqueuedAt.UnixMilli(), "service_ms", time.Since(received).Milliseconds())
	}
	if !out.Duplicate {
		s.record(r, "message."+string(out.Message.Type), string(out.Message.To), out.Message.ID)
	}
	writeJSON(w, status, api.SendResponse{Message: s.messageDTO(out.Message), Duplicate: out.Duplicate, ViaAlias: string(out.ViaAlias)})
}

// consoleUpload stores a file the console attaches to what it sends next:
// owned by its sender (@console:<member>), as an agent owns what it uploads,
// so only that sender may attach it and the recipient may then read it.
func (s *Server) consoleUpload(w http.ResponseWriter, r *http.Request) {
	if !s.filesEnabled(w) {
		return
	}
	name, memberID := s.consoleIdentity(r)
	sender := &domain.Agent{Name: app.ConsoleSender(name), Owner: memberID}
	f, err := s.files.Upload(r.Context(), sender, r.URL.Query().Get("name"), r.Header.Get("Content-Type"), r.Body)
	if err != nil {
		var mbe *http.MaxBytesError
		if errors.As(err, &mbe) {
			err = domain.Errf(domain.CodeInvalidArgument, "file larger than %d bytes", s.files.Policy().MaxSize)
		}
		writeError(w, err)
		return
	}
	s.record(r, "file.upload", f.ID, f.Name)
	writeJSON(w, http.StatusCreated, fileDTO(f))
}

// consoleDownload gives the console a file attached to a message it may
// read (the same scope as its conversations).
func (s *Server) consoleDownload(w http.ResponseWriter, r *http.Request) {
	if !s.filesEnabled(w) {
		return
	}
	sc, _, err := s.scopeOf(r)
	if err != nil {
		writeError(w, err)
		return
	}
	f, rc, err := s.files.OpenScoped(r.Context(), sc, r.PathValue("id"))
	if err != nil {
		writeError(w, err)
		return
	}
	defer rc.Close()
	ct := f.ContentType
	if ct == "" {
		ct = "application/octet-stream"
	}
	w.Header().Set("Content-Type", ct)
	w.Header().Set("Content-Length", strconv.FormatInt(f.Size, 10))
	w.Header().Set("Content-Disposition", "attachment; filename*=UTF-8''"+url.PathEscape(f.Name))
	w.Header().Set("X-Myco-SHA256", f.SHA256)
	w.Header().Set("X-Myco-File-Name", url.PathEscape(f.Name))
	w.Header().Set("X-Content-Type-Options", "nosniff")
	_, _ = io.Copy(w, rc)
}

// consoleIdentity is the sender name and member id for what a console
// sends: the member, or the owner for the hub's admin token.
func (s *Server) consoleIdentity(r *http.Request) (string, string) {
	a := s.actorOf(r)
	if a.Member != nil {
		return a.Member.Name, a.Member.ID
	}
	if s.members != nil {
		if o, err := s.members.Owner(r.Context()); err == nil {
			return o.Name, o.ID
		}
	}
	return s.consoleDevice(r), ""
}

func (s *Server) consoleAnswer(w http.ResponseWriter, r *http.Request) {
	var req api.QuestionAnswerRequest
	if !decode(w, r, &req) {
		return
	}
	if strings.TrimSpace(req.QuestionID) == "" {
		writeError(w, domain.Errf(domain.CodeInvalidArgument, "question_id is required"))
		return
	}
	name, _ := s.consoleIdentity(r)
	m, err := s.messages.AnswerFromConsole(r.Context(), name, s.actorOf(r).Manages(), r.PathValue("id"), app.ConsoleAnswer{
		Body: req.Body, Attachments: req.Attachments, Answers: req.QuestionID, IdempotencyKey: req.IdempotencyKey})
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, s.messageDTO(m))
}

func (s *Server) consoleSteer(w http.ResponseWriter, r *http.Request) {
	var req api.SteerRequest
	if !decode(w, r, &req) {
		return
	}
	name, _ := s.consoleIdentity(r)
	var m *domain.Message
	var err error
	if req.Answers != "" || req.IdempotencyKey != "" {
		m, err = s.messages.AnswerFromConsole(r.Context(), name, s.actorOf(r).Manages(), r.PathValue("id"), app.ConsoleAnswer{
			Body: req.Body, Attachments: req.Attachments, Answers: req.Answers, IdempotencyKey: req.IdempotencyKey})
	} else {
		m, err = s.messages.SteerFromConsoleWith(r.Context(), name, s.actorOf(r).Manages(), r.PathValue("id"), req.Body, req.Attachments)
	}
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, s.messageDTO(m))
}

// consoleStop stops a running task: one sent from the console (by its
// sender or a hub manager), or one another agent sent to a node the caller
// owns or manages.
func (s *Server) consoleStop(w http.ResponseWriter, r *http.Request) {
	name, _ := s.consoleIdentity(r)
	m, err := s.messages.StopFromConsole(r.Context(), name, s.actorOf(r).Manages(), r.PathValue("id"), s.mayCloseFor(r, "stop"))
	if err != nil {
		writeError(w, err)
		return
	}
	if !app.IsConsoleSender(m.From) {
		s.record(r, "message.stop", string(m.To), m.ID+" from "+string(m.From))
	}
	writeJSON(w, http.StatusOK, s.messageDTO(m))
}

func (s *Server) consoleWithdraw(w http.ResponseWriter, r *http.Request) {
	name, _ := s.consoleIdentity(r)
	m, err := s.messages.WithdrawFromConsole(r.Context(), name, r.PathValue("id"))
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, s.messageDTO(m))
}

func (s *Server) stopBySender(w http.ResponseWriter, r *http.Request, a *domain.Agent) {
	dry := dryRun(r)
	m, err := s.messages.StopBySender(r.Context(), a, r.PathValue("id"), dry)
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, api.MessageResult{Message: s.messageDTO(m), DryRun: dry})
}

// mayCloseFor allows closing a node's messages from the console: the node's
// owner, or someone who manages the hub.
func (s *Server) mayCloseFor(r *http.Request, verb string) func(to domain.AgentName) error {
	actor := s.actorOf(r)
	return func(to domain.AgentName) error {
		if actor.Manages() {
			return nil
		}
		a, err := s.agents.Get(r.Context(), string(to))
		if err != nil {
			return err
		}
		if !actor.Owns(a.Owner) {
			return domain.Errf(domain.CodePermissionDenied, "you can only %s messages of your own nodes", verb).
				WithSuggestion("ask the node's owner or a hub admin")
		}
		return nil
	}
}

// consoleDismiss closes an open message for its recipient (owner of the
// recipient node, or someone who manages the hub), without a reply.
func (s *Server) consoleDismiss(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	m, err := s.messages.DismissFromConsole(r.Context(), id, s.mayCloseFor(r, "dismiss"))
	if err != nil {
		writeError(w, err)
		return
	}
	s.record(r, "message.dismiss", string(m.To), id+" from "+string(m.From))
	writeJSON(w, http.StatusOK, s.messageDTO(m))
}

func (s *Server) consolePeers(w http.ResponseWriter, r *http.Request) {
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	sc, _, err := s.scopeOf(r)
	if err != nil {
		writeError(w, err)
		return
	}
	ps, err := s.messages.Peers(r.Context(), sc, domain.AgentName(r.PathValue("name")), limit)
	if err != nil {
		writeError(w, err)
		return
	}
	out := api.PeerList{Peers: make([]api.Peer, 0, len(ps))}
	for _, p := range ps {
		pe := api.Peer{Agent: string(p.Agent), Messages: p.Messages}
		if p.Last != nil {
			m := s.messageDTO(p.Last)
			pe.Last = &m
		}
		out.Peers = append(out.Peers, pe)
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) consoleExchanges(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	before, _ := strconv.ParseInt(q.Get("before"), 10, 64)
	limit, _ := strconv.Atoi(q.Get("limit"))
	if limit <= 0 || limit > app.MaxExchangePage {
		limit = 50
	}
	sc, agents, err := s.scopeOf(r)
	if err != nil {
		writeError(w, err)
		return
	}
	a, b := domain.AgentName(q.Get("a")), domain.AgentName(q.Get("b"))
	// Whose wakes this chat shows, resolved once from the agents just read.
	wakes := s.messages.WakeChats(agents).Of(r.Context(), a, b)
	if since, _ := strconv.ParseInt(q.Get("updated_since"), 10, 64); since > 0 {
		// Only what changed: oldest change first; more means ask again.
		const most = 500
		position, err := readExchangeCursor(q.Get("cursor"), string(a), string(b), since, s.messages.ExchangeChangesUntil())
		if err != nil {
			writeError(w, err)
			return
		}
		ms, err := s.messages.BetweenChanges(r.Context(), sc, a, b, wakes, domain.ExchangeChangesPage{Since: since, Until: position.Until, AfterTime: position.At, AfterID: position.ID}, most+1)
		if err != nil {
			writeError(w, err)
			return
		}
		out := api.Exchange{Messages: make([]api.Message, 0, len(ms)), Since: since, CursorVersion: 1}
		if len(ms) > most {
			ms, out.More = ms[:most], true
			out.NextCursor = position.next(ms[len(ms)-1])
		}
		for _, m := range ms {
			out.Messages = append(out.Messages, s.messageDTO(m))
		}
		out.DeferredWakes = s.deferredWakes(r, wakes)
		out.SkippedAutomations = s.skippedAutomations(r, q.Get("a"), q.Get("b"))
		writeJSON(w, http.StatusOK, out)
		return
	}
	if q.Get("cursor") != "" {
		writeError(w, domain.Errf(domain.CodeInvalidArgument, "cursor requires positive updated_since"))
		return
	}
	ms, err := s.messages.Between(r.Context(), sc, a, b, wakes, before, limit+1)
	if err != nil {
		writeError(w, err)
		return
	}
	out := api.Exchange{Messages: make([]api.Message, 0, len(ms))}
	if len(ms) > limit {
		ms, out.More = ms[:limit], true
	}
	for _, m := range ms {
		out.Messages = append(out.Messages, s.messageDTO(m))
	}
	out.DeferredWakes = s.deferredWakes(r, wakes)
	out.SkippedAutomations = s.skippedAutomations(r, q.Get("a"), q.Get("b"))
	writeJSON(w, http.StatusOK, out)
}

// skippedAutomations is what the chat between a person's console and an
// agent says of that person's automations to it skipped as busy: derived
// from their runs on each read, one line each, gone once one is sent.
func (s *Server) skippedAutomations(r *http.Request, a, b string) []api.SkippedAutomation {
	if s.automations == nil {
		return nil
	}
	from, to := domain.AgentName(a), domain.AgentName(b)
	if app.IsConsoleSender(to) {
		from, to = to, from
	}
	var out []api.SkippedAutomation
	for _, k := range s.automations.BusySkips(r.Context(), from, to) {
		out = append(out, api.SkippedAutomation{ID: k.Automation.ID, Name: k.Automation.Name, At: k.Run.At, Reason: k.Run.Error})
	}
	return out
}

// deferredWakes is what the chat between a and b says of the agent's wakes
// waiting for it to be free: only in the chats that show those wakes, its
// owner's and, for the wakes they set, the setter's (MessageService.WakesOf). The state, not an event: one line per wake
// while it waits, gone once it is delivered.
func (s *Server) deferredWakes(r *http.Request, v app.WakeView) []api.DeferredWake {
	if s.wakes == nil || v.Agent == "" {
		return nil
	}
	ws, err := s.wakes.Deferred(r.Context(), v.Agent, v.Only)
	if err != nil {
		return nil
	}
	var out []api.DeferredWake
	for _, w := range ws {
		out = append(out, api.DeferredWake{ID: w.ID, Name: w.Name, Since: w.StartsAt, Until: w.StartsAt.Add(app.MaxWakeBusyDelay)})
	}
	return out
}

// scopeOf is what the request may read from the console: the whole hub for
// the admin token, owners and admins; for a member, what their console name
// or the nodes they own take part in. Names are the reader's own (nil on
// hubs without members, where everything is theirs). It also returns the
// hub's agents.
func (s *Server) scopeOf(r *http.Request) (app.Scope, []*domain.Agent, error) {
	agents, err := s.agents.List(r.Context(), app.AgentFilter{})
	if err != nil {
		return app.Scope{}, nil, err
	}
	return s.scopeWithAgents(r, agents), agents, nil
}

func (s *Server) scopeWithAgents(r *http.Request, agents []*domain.Agent) app.Scope {
	a := s.actorOf(r)
	sc := app.Scope{All: a.Manages()}
	name, memberID := s.consoleIdentity(r)
	if memberID == "" {
		if !sc.All {
			sc.Names = []domain.AgentName{}
		}
		return sc
	}
	sc.Names = []domain.AgentName{app.ConsoleSender(name)}
	for _, ag := range agents {
		if ag.Owner == memberID {
			sc.Names = append(sc.Names, ag.Name)
		}
	}
	return sc
}

func (s *Server) consoleRecent(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	before, _ := strconv.ParseInt(q.Get("before"), 10, 64)
	limit, _ := strconv.Atoi(q.Get("limit"))
	sc, agents, err := s.scopeOf(r)
	if err != nil {
		writeError(w, err)
		return
	}
	if p := q.Get("project"); p != "" {
		if err := s.seesProject(r, p); err != nil {
			writeError(w, err)
			return
		}
	}
	me, _ := s.consoleIdentity(r)
	items, more, err := s.messages.Recent(r.Context(), agents, app.RecentInput{Scope: sc, Mine: q.Get("scope") == "mine",
		Label: q.Get("label"), Query: q.Get("q"), Project: q.Get("project"), ByPair: q.Get("group") == "pair",
		Me: app.ConsoleSender(me), Side: q.Get("side"), Before: before, Limit: limit})
	if err != nil {
		writeError(w, err)
		return
	}
	out := api.RecentList{Items: make([]api.RecentItem, 0, len(items)), More: more}
	for _, it := range items {
		ri := api.RecentItem{Kind: it.Kind, ThreadID: it.ThreadID, Other: string(it.Other), Node: string(it.Node), UpdatedAt: it.UpdatedAt,
			Messages: it.Messages, First: s.messageDTO(it.First), Last: s.messageDTO(it.Last), State: it.State, Participants: make([]string, 0, len(it.Participants)),
			Project: it.First.Project}
		for _, p := range it.Participants {
			ri.Participants = append(ri.Participants, string(p))
		}
		if it.Task != nil {
			m := s.messageDTO(it.Task)
			ri.Task = &m
		}
		if it.Answer != nil {
			m := s.messageDTO(it.Answer)
			ri.Answer = &m
		}
		if it.Open != nil {
			m := s.messageDTO(it.Open)
			ri.Open = &m
		}
		if it.Match != nil {
			m := s.messageDTO(it.Match)
			ri.Match = &m
		}
		out.Items = append(out.Items, ri)
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) consoleConversations(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	before, _ := strconv.ParseInt(q.Get("before"), 10, 64)
	limit, _ := strconv.Atoi(q.Get("limit"))
	sc, _, err := s.scopeOf(r)
	if err != nil {
		writeError(w, err)
		return
	}
	cs, err := s.messages.Conversations(r.Context(), sc, q.Get("agent"), q.Get("q"), before, limit)
	if err != nil {
		writeError(w, err)
		return
	}
	out := api.ConversationList{Conversations: make([]api.Conversation, 0, len(cs))}
	for _, c := range cs {
		out.Conversations = append(out.Conversations, api.Conversation{ThreadID: c.ThreadID, Agent: string(c.Agent), UpdatedAt: c.UpdatedAt,
			First: s.messageDTO(c.First), Last: s.messageDTO(c.Last), Messages: c.Messages})
	}
	writeJSON(w, http.StatusOK, out)
}

// readable keeps the messages the scope may read.
func readable(sc app.Scope, ms []*domain.Message) []*domain.Message {
	if sc.All {
		return ms
	}
	var out []*domain.Message
	for _, m := range ms {
		if sc.Allows(m.From, m.To) {
			out = append(out, m)
		}
	}
	return out
}

// hiddenViewer is whose hidden messages these are: the person (by member
// id), else the console device on a hub without members.
func (s *Server) hiddenViewer(r *http.Request) string {
	name, memberID := s.consoleIdentity(r)
	if memberID != "" {
		return "m:" + memberID
	}
	return "d:" + name
}

func (s *Server) consoleHidden(w http.ResponseWriter, r *http.Request) {
	if s.hidden == nil {
		writeError(w, domain.Errf(domain.CodeNotFound, "this hub does not keep hidden messages"))
		return
	}
	ids, err := s.hidden.Hidden(r.Context(), s.hiddenViewer(r))
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, api.HiddenList{IDs: ids})
}

// A person's voice chat settings (keys included): their own devices
// only, by the same identity as their hidden messages. Never logged.
func (s *Server) consoleVoice(w http.ResponseWriter, r *http.Request) {
	if s.voice == nil {
		writeError(w, domain.Errf(domain.CodeNotFound, "this hub does not keep voice settings"))
		return
	}
	out, err := s.voice.Get(r.Context(), s.hiddenViewer(r))
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) putConsoleVoice(w http.ResponseWriter, r *http.Request) {
	if s.voice == nil {
		writeError(w, domain.Errf(domain.CodeNotFound, "this hub does not keep voice settings"))
		return
	}
	var in api.VoiceSettings
	if !decode(w, r, &in) {
		return
	}
	out, err := s.voice.Put(r.Context(), s.hiddenViewer(r), in)
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) consoleHide(w http.ResponseWriter, r *http.Request) {
	if s.hidden == nil {
		writeError(w, domain.Errf(domain.CodeNotFound, "this hub does not keep hidden messages"))
		return
	}
	var in api.HiddenUpdate
	if !decode(w, r, &in) {
		return
	}
	ids, err := s.hidden.Update(r.Context(), s.hiddenViewer(r), in.Hide, in.Show)
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, api.HiddenList{IDs: ids})
}

// validInstallTarget: an agent CLI's name, as myco knows them ("codex").
func validInstallTarget(t string) bool {
	if t == "" || len(t) > 32 {
		return false
	}
	for _, c := range t {
		if !(c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || c == '-') {
			return false
		}
	}
	return true
}
