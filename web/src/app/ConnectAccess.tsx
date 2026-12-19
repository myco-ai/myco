import { useEffect, useState } from "react";
import { Check, ChevronDown, Copy, ExternalLink, Globe, QrCode, RotateCcw } from "lucide-react";
import { appApi, errorMessage } from "@/appapi";
import { L } from "@/lib/i18n";
import { cn } from "@/lib/utils";
import { changeConnect, connectQR, useConnectAccess, type ConnectPhase } from "./connectAccessState";

export function connectPhaseLabel(phase: ConnectPhase) {
  switch (phase) {
    case "preparing": return L("准备本机工作区…", "Preparing the local workspace…");
    case "registering": return L("申请地址…", "Requesting an address…");
    case "installing": return L("安装 cloudflared 并建立隧道…", "Installing cloudflared and starting the tunnel…");
    case "starting": return L("建立隧道…", "Starting the tunnel…");
    case "waiting": return L("等待连通…", "Waiting for a connection…");
    case "closing": return L("正在关闭公网访问…", "Closing public access…");
    default: return L("正在更新公网访问…", "Updating public access…");
  }
}
export function connectWarning(reason?: string) {
  if (reason === "dns_error" || reason === "cloudflare_dns_error" || reason === "connect_dns_error") return L("失败阶段：DNS 解析。代理的 DNS 无法解析 argotunnel.com 的 SRV 记录，尚未测试 7844 端口。请在代理的 DNS 规则里让 argotunnel.com 使用直连 DNS，再重试。", "Failed during DNS resolution. The proxy DNS cannot resolve argotunnel.com's SRV records; port 7844 has not been tested. Let argotunnel.com use direct DNS in your proxy's DNS rules, then retry.");
  if (reason === "fake_ip" || reason === "cloudflare_fake_ip" || reason === "connect_fake_ip") return L("检测到 Cloudflare 边缘地址被解析到 TUN/fake-IP（198.18.0.0/15），隧道尚未连通。请让 argotunnel.com、cftunnel.com 走允许 7844（TCP 和 UDP）的节点或直连。", "Cloudflare edge DNS resolves to the TUN/fake-IP range (198.18.0.0/15), and the tunnel is not connected. Route argotunnel.com and cftunnel.com through a node allowing port 7844 over both TCP and UDP, or connect directly.");
  if (reason === "http2_unreachable" || reason === "cloudflare_http2_unreachable" || reason === "connect_http2_unreachable") return L("QUIC（UDP 7844）不通后已改用 HTTP/2，但 TCP 7844 也连不上 Cloudflare。请让 argotunnel.com、cftunnel.com 直连，或走允许 7844（TCP 和 UDP）的节点。", "QUIC (UDP 7844) failed and the tunnel switched to HTTP/2, but TCP port 7844 cannot reach Cloudflare either. Route argotunnel.com and cftunnel.com directly, or through a node allowing port 7844 over both TCP and UDP.");
  if (reason === "cloudflare_public_unreachable" || reason === "connect_public_not_ready") return L("Cloudflare 隧道已连通，但公网地址验证失败。请检查公网地址的 DNS，以及本机代理是否能访问该地址。", "The Cloudflare tunnel is connected, but the public address check failed. Check public DNS and whether this computer's proxy can reach the address.");
  if (reason === "unknown" || reason === "cloudflare_unknown") return L("Cloudflare 公网连接尚未就绪，失败阶段还未确认。请查看本机 connect-cloudflared.log；若使用代理，先检查 argotunnel.com 的 SRV 解析，再检查 TCP/UDP 7844 是否可用。", "Cloudflare public access is not ready and the failure stage is unconfirmed. Check connect-cloudflared.log. If using a proxy, check argotunnel.com SRV resolution first, then TCP/UDP port 7844.");
  return L("无法连到 Cloudflare（TCP/UDP 端口 7844），可能被代理（TUN/增强模式）或防火墙拦截。请让 argotunnel.com、cftunnel.com 走允许 7844（TCP 和 UDP）的节点或直连。", "Cannot connect to Cloudflare on TCP/UDP port 7844. A TUN/enhanced-mode proxy or firewall may be blocking it. Route argotunnel.com and cftunnel.com through a node allowing port 7844 over both TCP and UDP, or connect directly.");
}
const isConnectError = (error: string) => ["connect_not_ready", "connect_fake_ip", "connect_dns_error", "connect_public_not_ready", "connect_http2_unreachable", "cloudflare_unknown"].includes(error);

/** Where a connection failed, from the readiness diagnostic and stage or a
 *  failed attempt's code: dns, fake_ip, edge (port 7844), public (the
 *  address check) or unknown (not determined yet). */
export type ConnectFailure = "dns" | "fake_ip" | "edge" | "http2" | "public" | "unknown";
export function connectFailure(code?: string, stage?: string): ConnectFailure {
  if (code === "dns_error" || code === "cloudflare_dns_error" || code === "connect_dns_error") return "dns";
  if (code === "fake_ip" || code === "cloudflare_fake_ip" || code === "connect_fake_ip") return "fake_ip";
  if (code === "http2_unreachable" || code === "cloudflare_http2_unreachable" || code === "connect_http2_unreachable") return "http2";
  if (code === "edge_unreachable" || code === "cloudflare_edge_unreachable") return "edge";
  if (code === "cloudflare_public_unreachable" || code === "connect_public_not_ready") return "public";
  if (stage === "dns") return "dns";
  if (stage === "edge") return "edge";
  return "unknown";
}
const failureCode: Record<ConnectFailure, string> = { dns: "dns_error", fake_ip: "fake_ip", edge: "edge_unreachable", http2: "http2_unreachable", public: "connect_public_not_ready", unknown: "unknown" };
const directDomains = "argotunnel.com\ncftunnel.com";

/** One state at a time: what the card says about the connection. */
type ConnectView =
  | { kind: "working"; label: string; note?: string }
  | { kind: "connected"; http2?: boolean }
  | { kind: "failed"; failure: ConnectFailure; message?: string }
  | { kind: "unknown" };
function connectView(v: ReturnType<typeof useConnectAccess>): ConnectView | null {
  const { status, busy, phase, error, intent } = v;
  const r = status.readiness;
  // QUIC was blocked and the tunnel is moving to HTTP/2: still connecting,
  // even while the edge count reads disconnected (it is recovering).
  const switching = !!r && r.state !== "connected" && r.stage === "switching_protocol" && r.diagnostic !== "http2_unreachable";
  const switchingLabel = L("UDP 7844 连接失败，正在改用 HTTP/2（TCP）…", "UDP port 7844 is unavailable. Switching to HTTP/2 over TCP…");
  // A failed check while waiting is the answer: no spinner beside it.
  if (busy && !(phase === "waiting" && r?.state === "disconnected" && !switching)) return { kind: "working", label: phase === "waiting" && switching ? switchingLabel : connectPhaseLabel(phase), note: dnsNote(v) };
  if (!status.enabled) return null;
  if (switching && (!error || error === "connect_not_ready")) return { kind: "working", label: switchingLabel };
  if (error && intent === "enable") {
    if (isConnectError(error)) return { kind: "failed", failure: error === "connect_not_ready" ? connectFailure(r?.diagnostic, r?.stage) : connectFailure(error) };
    return { kind: "failed", failure: "unknown", message: error };
  }
  if (r?.state === "connected") return { kind: "connected", http2: r.protocol === "http2" };
  if (r?.state === "disconnected") return { kind: "failed", failure: connectFailure(r.diagnostic, r.stage) };
  if (r?.state === "connecting") return { kind: "working", label: L("正在检查连接…", "Checking the connection…"), note: dnsNote(v) };
  return { kind: "unknown" };
}
function dnsNote({ status }: ReturnType<typeof useConnectAccess>) {
  if (status.readiness?.dns_fallback === "resolving") return L("正在换一个 DNS 再试，只影响这条隧道。", "Trying another DNS server for this tunnel only.");
  if (status.readiness?.stage === "dns") return L("DNS 解析失败，正在重试。", "DNS lookup failed; retrying.");
  return undefined;
}
/** Whether to offer "Retry connection": only when not connected and idle. */
function canRetry(view: ConnectView | null) { return view?.kind === "failed" || view?.kind === "unknown"; }

const viaHTTP2 = () => L("经 HTTP/2（TCP）连接：UDP 7844 不通。", "Connected over HTTP/2 (TCP): UDP port 7844 is blocked.");
function FailureHelp({ failure, message, url, http2 }: { failure: ConnectFailure; message?: string; url?: string; http2?: boolean }) {
  const [copied, setCopied] = useState(false);
  const copy = () => void navigator.clipboard.writeText(directDomains).then(() => { setCopied(true); setTimeout(() => setCopied(false), 1500); });
  const what = message ? null
    : failure === "dns" ? L("代理的 DNS 查不到 Cloudflare 的地址，隧道还没开始连。", "Your proxy's DNS can't find Cloudflare's address, so the tunnel hasn't started.")
    : failure === "fake_ip" ? L("代理把 Cloudflare 的地址换成了假 IP（fake-IP），隧道连不上。", "Your proxy swaps Cloudflare's address for a fake IP, so the tunnel can't connect.")
    : failure === "http2" ? L("通过 HTTP/2（TCP 7844）也无法连接 Cloudflare。", "Cloudflare can't be reached over HTTP/2 (TCP port 7844) either.")
    : failure === "edge" ? L("连不上 Cloudflare 的 7844 端口，多半是代理的 TUN（增强）模式或防火墙拦住了。", "Can't reach Cloudflare on port 7844. A proxy in TUN (enhanced) mode or a firewall is probably blocking it.")
    : failure === "public" ? L("隧道已连上，但从公网还打不开这个地址。", "The tunnel is up, but the address doesn't open from the internet yet.")
    : L("正在检查连接…还没查出是哪一步出了问题。", "Checking the connection… which step fails isn't known yet.");
  const next = message ? null
    : failure === "dns" ? L("在代理的 DNS 规则里让这两个域名走直连 DNS，再重试连接。", "In your proxy's DNS rules, let these two domains use direct DNS, then retry.")
    : failure === "fake_ip" || failure === "edge" || failure === "http2" ? L("让这两个域名直连，或走允许 7844 端口（TCP 和 UDP）的节点，再重试连接。", "Route these two domains directly, or through a node that allows port 7844 (TCP and UDP), then retry.")
    : failure === "public" ? L("稍等一会儿再重试；一直打不开的话，看看本机代理能不能打开它。", "Wait a moment and retry; if it still won't open, check whether this computer's proxy can open it.")
    : L("稍等片刻；一直这样的话，重试连接。", "Give it a moment; if it stays like this, retry the connection.");
  return <div className="connect-help">
    {message ? <p className="connect-help-what" role="alert">{message}</p> : <p className="connect-help-what">{what}</p>}
    {next && <p className="app-small-note">{next}</p>}
    {(failure === "dns" || failure === "fake_ip" || failure === "edge" || failure === "http2") && !message && <div className="connect-help-actions">
      <code>argotunnel.com · cftunnel.com</code>
      <button type="button" className="app-group-action" onClick={copy}>{copied ? <Check /> : <Copy />}{copied ? L("已复制", "Copied") : L("复制域名", "Copy domains")}</button>
    </div>}
    {failure === "public" && url && !message && <div className="connect-help-actions">
      <button type="button" className="app-group-action" onClick={() => void appApi.openUrl(url).catch(() => window.open(url, "_blank", "noopener"))}><ExternalLink />{L("在浏览器里打开", "Open in the browser")}</button>
    </div>}
    {!message && <details className="connect-more">
      <summary><ChevronDown />{L("详细信息", "Details")}</summary>
      <p>{connectWarning(failureCode[failure])}</p>
      {http2 && failure !== "http2" && <p>{viaHTTP2()}</p>}
      <p>{L("诊断日志：~/.myco/hub/connect-cloudflared.log（命名的工作区在它自己的目录里）", "Diagnostic log: ~/.myco/hub/connect-cloudflared.log (a named workspace keeps it in its own folder)")}</p>
    </details>}
  </div>;
}

function ConnectionDetails({ name = "", view }: { name?: string; view: ConnectView | null }) {
  const { status, qr, busy } = useConnectAccess(name);
  const url = status.host?.url;
  const http2 = status.readiness?.protocol === "http2";
  return <>
    {view && <div className="connect-state">
      <div className="connect-status" role="status">
        {view.kind === "working" ? <span className="app-spinner" /> : <span className={cn("dot", view.kind === "connected" ? "working" : view.kind === "failed" ? "failed" : "idle")} />}
        <b>{view.kind === "working" ? view.label : view.kind === "connected" ? L("已连通", "Connected") : view.kind === "failed" ? L("未连通", "Not connected") : L("还不知道是否连通", "Connectivity unknown")}</b>
      </div>
      {view.kind === "working" && view.note && <p className="app-small-note">{view.note}</p>}
      {view.kind === "failed" && <FailureHelp failure={view.failure} message={view.message} url={url} http2={http2} />}
      {view.kind === "connected" && view.http2 && <details className="connect-more connect-help">
        <summary><ChevronDown />{L("详细信息", "Details")}</summary>
        <p>{viaHTTP2()}</p>
      </details>}
      {view.kind === "unknown" && <p className="app-small-note">{L("这个工作区还没报告连通状态，可以重试连接。", "This workspace hasn't reported its connectivity yet. You can retry the connection.")}</p>}
    </div>}
    {status.enabled && url && <div className="pub-link connect-link">
      <code title={url}>{url}</code>
      <button type="button" className="app-btn app-btn-plain" title={L("复制公网地址", "Copy public address")} aria-label={L("复制公网地址", "Copy public address")} onClick={() => void navigator.clipboard.writeText(url)}><Copy /></button>
      <button type="button" disabled={busy} className="app-btn app-btn-plain" title={L("显示二维码", "Show QR code")} aria-label={L("显示二维码", "Show QR code")} aria-pressed={!!qr} onClick={() => void connectQR(name)}><QrCode /></button>
    </div>}
    {status.enabled && qr && <div className="connect-qr"><img src={qr} width={192} height={192} alt={L("公网地址二维码", "Public address QR code")} /><p className="app-small-note">{L("新设备仍需配对或批准。", "New devices still need pairing or approval.")}</p></div>}
  </>;
}
/** Settings keeps the same workspace-owned status even after the dialog closes. */
export function ConnectSummary({ name = "", installed }: { name?: string; installed: boolean }) {
  const v = useConnectAccess(name);
  const { status, busy, phase, error, intent } = v;
  if (!status.enabled && !busy && !status.cleanup_pending) return phase === "done" && intent === "disable" ? <p className="app-small-note" role="status">{L("公网访问已关闭，本机工作区仍可用。", "Public access is closed. The local workspace remains available.")}</p> : null;
  const view = connectView(v);
  return <div className="connect-summary" data-testid="connect-summary">
    <div className="connect-summary-head"><span>{view?.kind === "connected" ? L("已开放", "Open to the internet") : "myco Connect"}</span>
      <button className="app-btn app-btn-small" disabled={busy} onClick={() => void changeConnect(name, false, "", installed)}>{L("关闭公网访问", "Close public access")}</button>
    </div>
    <ConnectionDetails name={name} view={view} />
    {error && (intent !== "enable" || !status.enabled) && <p className="app-error-text" role="alert">{isConnectError(error) ? connectWarning(error === "connect_not_ready" ? status.readiness?.diagnostic : error) : error}</p>}
  </div>;
}

export function ConnectEntry({ name = "", publicURL, disabled, onClick }: { name?: string; publicURL?: string; disabled: boolean; onClick: () => void }) {
  const { status, busy, phase } = useConnectAccess(name);
  return <button type="button" className="app-btn" disabled={disabled} onClick={onClick} data-testid="connect-entry">
    {busy ? <span className="app-spinner" /> : <Globe />}
    {busy ? connectPhaseLabel(phase) : status.enabled || publicURL ? L("管理公网访问", "Manage public access") : L("开放到公网", "Open to the internet")}
  </button>;
}

export function ConnectAccess({ name = "", installed = false, onChanged, onBusyChange, onStateChange, externalBusy = false }: { name?: string; installed?: boolean; onChanged: () => void; onBusyChange?: (busy: boolean) => void; onStateChange?: (enabled: boolean) => void; externalBusy?: boolean }) {
  const v = useConnectAccess(name);
  const { status, loading, busy, phase, error, intent } = v;
  const [accounts, setAccounts] = useState<{ id: string; name: string }[]>([]), [account, setAccount] = useState(""), [accountError, setAccountError] = useState("");
  useEffect(() => { let live = true; appApi.connectAccounts().then(a => { if (live) { setAccounts(a.accounts); setAccount(a.accounts[0]?.id || ""); } }).catch(e => { if (live) setAccountError(errorMessage(e)); }); return () => { live = false; }; }, [name]);
  useEffect(() => { onBusyChange?.(busy); }, [busy, onBusyChange]);
  useEffect(() => { onStateChange?.(status.enabled); }, [status.enabled, onStateChange]);
  useEffect(() => { if (phase === "done") onChanged(); }, [phase]);
  const view = connectView(v);
  const off = loading || busy || externalBusy || (!status.enabled && !status.cleanup_pending && !account);
  // A failed attempt to connect is told in the status above; other errors
  // (an account, closing) stay a line of their own.
  const shownError = error && !(intent === "enable" && status.enabled) ? (isConnectError(error) ? connectWarning(error === "connect_not_ready" ? status.readiness?.diagnostic : error) : error) : accountError;
  return <section data-testid="connect-access" className="connect-card">
    <div className="connect-card-head"><span className="connect-icon"><Globe /></span><div><h3>myco Connect</h3><p className="app-small-note">{L("稳定的公网地址，无需注册 Cloudflare。", "A stable public address without a Cloudflare account.")}</p></div></div>
    <ConnectionDetails name={name} view={view} />
    {loading && !view && <div className="connect-status" role="status"><span className="app-spinner" /><b>{L("正在检查…", "Checking…")}</b></div>}
    {!loading && !accounts.length && !status.enabled && <p className="app-small-note">{L("先连接一个支持 Connect 的账号工作区。", "First connect to an account workspace that supports Connect.")}</p>}
    {!status.enabled && accounts.length > 1 && <label className="app-field"><span className="app-field-label">{L("账号工作区", "Account workspace")}</span><select className="app-input" aria-label={L("账号工作区", "Account workspace")} value={account} disabled={busy || externalBusy} onChange={e => setAccount(e.target.value)}>{accounts.map(a => <option key={a.id} value={a.id}>{a.name || a.id}</option>)}</select></label>}
    {status.cleanup_pending && <p className="app-small-note">{L("云端清理尚未完成，请重试关闭。", "Cloud cleanup is pending. Retry turning Connect off.")}</p>}
    {shownError && <p className="app-error-text" role="alert">{shownError}</p>}
    {phase === "done" && intent === "disable" && !status.enabled && <p className="app-small-note" role="status">{L("公网访问已关闭，本机工作区仍可用。", "Public access is closed. The local workspace remains available.")}</p>}
    <div className="connect-actions">
      {error && intent === "disable" && <button className="app-btn" disabled={busy || externalBusy} onClick={() => void changeConnect(name, false, account, installed)}><RotateCcw />{L("重试关闭", "Retry closing")}</button>}
      {!(error && intent === "disable") && !busy && status.enabled && canRetry(view) && <button className="app-btn" disabled={externalBusy} onClick={() => void changeConnect(name, true, account, installed)}><RotateCcw />{L("重试连接", "Retry connection")}</button>}
      <button type="button" role="switch" aria-checked={status.enabled} aria-label="myco Connect" className={cn("app-btn", !status.enabled && !busy && "app-btn-primary")} disabled={off} onClick={() => void changeConnect(name, !(status.enabled || status.cleanup_pending), account, installed)}>
        {busy ? (intent === "disable" ? L("关闭公网访问", "Close public access") : L("开启 Connect", "Enable Connect")) : status.enabled || status.cleanup_pending ? L("关闭公网访问", "Close public access") : error ? L("重试开启", "Try again") : L("开启 Connect", "Enable Connect")}
      </button>
    </div>
  </section>;
}
