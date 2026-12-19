import { useEffect, useState } from "react";
import { Copy, Globe, QrCode, RotateCcw } from "lucide-react";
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
  if (reason === "cloudflare_public_unreachable" || reason === "connect_public_not_ready") return L("Cloudflare 隧道已连通，但公网地址验证失败。请检查公网地址的 DNS，以及本机代理是否能访问该地址。", "The Cloudflare tunnel is connected, but the public address check failed. Check public DNS and whether this computer's proxy can reach the address.");
  if (reason === "unknown" || reason === "cloudflare_unknown") return L("Cloudflare 公网连接尚未就绪，失败阶段还未确认。请查看本机 connect-cloudflared.log；若使用代理，先检查 argotunnel.com 的 SRV 解析，再检查 TCP/UDP 7844 是否可用。", "Cloudflare public access is not ready and the failure stage is unconfirmed. Check connect-cloudflared.log. If using a proxy, check argotunnel.com SRV resolution first, then TCP/UDP port 7844.");
  return L("无法连到 Cloudflare（TCP/UDP 端口 7844），可能被代理（TUN/增强模式）或防火墙拦截。请让 argotunnel.com、cftunnel.com 走允许 7844（TCP 和 UDP）的节点或直连。", "Cannot connect to Cloudflare on TCP/UDP port 7844. A TUN/enhanced-mode proxy or firewall may be blocking it. Route argotunnel.com and cftunnel.com through a node allowing port 7844 over both TCP and UDP, or connect directly.");
}
const isConnectError = (error: string) => ["connect_not_ready", "connect_fake_ip", "connect_dns_error", "connect_public_not_ready", "cloudflare_unknown"].includes(error);
function ConnectionDetails({ name = "" }: { name?: string }) {
  const { status, qr, busy, phase, error } = useConnectAccess(name);
  const connected = status.readiness?.state === "connected";
  const disconnected = status.readiness?.state === "disconnected";
  return <>
    {busy && <div className="connect-progress" role="status"><span className="app-spinner" /><span>{connectPhaseLabel(phase)}</span></div>}
    {status.enabled && <div className="connect-status" role="status">
      <span className={cn("dot", connected ? "working" : disconnected ? "failed" : "pending")} />
      <b>{connected ? L("已连通", "Connected") : disconnected ? L("未连通", "Not connected") : L("正在确认连通状态…", "Checking connectivity…")}</b>
    </div>}
    {status.enabled && disconnected && !error && <p className="app-small-note connect-warning">{connectWarning(status.readiness?.diagnostic)}</p>}
    {status.enabled && !disconnected && status.readiness?.stage === "dns" && <p className="app-small-note">{L("正在处理 DNS 解析失败…", "Recovering from a DNS resolution failure…")}</p>}
    {status.enabled && status.readiness?.dns_fallback === "resolving" && <p className="app-small-note">{L("正在用备用 DNS 解析重试，仅影响此隧道…", "Retrying with fallback DNS for this tunnel only…")}</p>}
    {status.enabled && !busy && (!status.readiness || status.readiness.state === "unknown") && <p className="app-small-note">{L("连通状态尚未确认，请重试连接。", "Connectivity is unconfirmed. Retry the connection.")}</p>}
    {status.enabled && status.host?.url && <div className="pub-link connect-link">
      <code title={status.host.url}>{status.host.url}</code>
      <button type="button" className="app-icon-btn" aria-label={L("复制公网地址", "Copy public address")} onClick={() => void navigator.clipboard.writeText(status.host!.url)}><Copy /></button>
      <button type="button" disabled={busy} className="app-icon-btn" aria-label={L("显示二维码", "Show QR code")} onClick={() => void connectQR(name)}><QrCode /></button>
    </div>}
    {status.enabled && qr && <div className="connect-qr"><img src={qr} width={192} height={192} alt={L("公网地址二维码", "Public address QR code")} /><p className="app-small-note">{L("新设备仍需配对或批准。", "New devices still need pairing or approval.")}</p></div>}
  </>;
}
/** Settings keeps the same workspace-owned status even after the dialog closes. */
export function ConnectSummary({ name = "", installed }: { name?: string; installed: boolean }) {
  const { status, busy, phase, error, intent } = useConnectAccess(name);
  if (!status.enabled && !busy && !status.cleanup_pending) return phase === "done" && intent === "disable" ? <p className="app-small-note" role="status">{L("公网访问已关闭，本机工作区仍可用。", "Public access is closed. The local workspace remains available.")}</p> : null;
  return <div className="connect-summary" data-testid="connect-summary">
    <div className="connect-summary-head"><span>{status.readiness?.state === "connected" && phase !== "failed" ? L("已开放", "Open to the internet") : "myco Connect"}</span>
      <button className="app-btn app-btn-small" disabled={busy} onClick={() => void changeConnect(name, false, "", installed)}>{busy && phase === "closing" ? <><span className="app-spinner" />{L("正在关闭…", "Closing…")}</> : L("关闭公网访问", "Close public access")}</button>
    </div>
    <ConnectionDetails name={name} />
    {error && <p className="app-error-text" role="alert">{isConnectError(error) ? connectWarning(error === "connect_not_ready" ? status.readiness?.diagnostic : error) : error}</p>}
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
  const { status, loading, busy, phase, error, intent } = useConnectAccess(name);
  const [accounts, setAccounts] = useState<{ id: string; name: string }[]>([]), [account, setAccount] = useState(""), [accountError, setAccountError] = useState("");
  useEffect(() => { let live = true; appApi.connectAccounts().then(a => { if (live) { setAccounts(a.accounts); setAccount(a.accounts[0]?.id || ""); } }).catch(e => { if (live) setAccountError(errorMessage(e)); }); return () => { live = false; }; }, [name]);
  useEffect(() => { onBusyChange?.(busy); }, [busy, onBusyChange]);
  useEffect(() => { onStateChange?.(status.enabled); }, [status.enabled, onStateChange]);
  useEffect(() => { if (phase === "done") onChanged(); }, [phase]);
  const off = loading || busy || externalBusy || (!status.enabled && !status.cleanup_pending && !account);
  return <section data-testid="connect-access" className="connect-card">
    <div className="connect-card-head"><span className="connect-icon"><Globe /></span><div><h3>myco Connect</h3><p className="app-small-note">{L("稳定的公网地址，无需注册 Cloudflare。", "A stable public address without a Cloudflare account.")}</p></div></div>
    <ConnectionDetails name={name} />
    {loading && <p className="app-small-note" role="status">{L("正在检查…", "Checking…")}</p>}
    {!loading && !accounts.length && !status.enabled && <p className="app-small-note">{L("先连接一个支持 Connect 的账号工作区。", "First connect to an account workspace that supports Connect.")}</p>}
    {!status.enabled && accounts.length > 1 && <label className="app-field"><span className="app-field-label">{L("账号工作区", "Account workspace")}</span><select className="app-input" aria-label={L("账号工作区", "Account workspace")} value={account} disabled={busy || externalBusy} onChange={e => setAccount(e.target.value)}>{accounts.map(a => <option key={a.id} value={a.id}>{a.name || a.id}</option>)}</select></label>}
    {status.cleanup_pending && <p className="app-small-note">{L("云端清理尚未完成，请重试关闭。", "Cloud cleanup is pending. Retry turning Connect off.")}</p>}
    {(error || accountError) && <p className="app-error-text" role="alert">{isConnectError(error) ? connectWarning(error === "connect_not_ready" ? status.readiness?.diagnostic : error) : error || accountError}</p>}
    {phase === "done" && intent === "disable" && !status.enabled && <p className="app-small-note" role="status">{L("公网访问已关闭，本机工作区仍可用。", "Public access is closed. The local workspace remains available.")}</p>}
    <div className="connect-actions">
      {error && intent === "disable" && <button className="app-btn" disabled={busy || externalBusy} onClick={() => void changeConnect(name, false, account, installed)}><RotateCcw />{L("重试关闭", "Retry closing")}</button>}
      {!(error && intent === "disable") && status.enabled && (error || !status.readiness || ["disconnected", "unknown"].includes(status.readiness.state)) && <button className="app-btn" disabled={busy || externalBusy} onClick={() => void changeConnect(name, true, account, installed)}><RotateCcw />{L("重试连接", "Retry connection")}</button>}
      <button type="button" role="switch" aria-checked={status.enabled} aria-label="myco Connect" className={cn("app-btn", !status.enabled && "app-btn-primary")} disabled={off} onClick={() => void changeConnect(name, !(status.enabled || status.cleanup_pending), account, installed)}>
        {busy && <span className="app-spinner" />}{busy ? connectPhaseLabel(phase) : status.enabled || status.cleanup_pending ? L("关闭公网访问", "Close public access") : error ? L("重试开启", "Try again") : L("开启 Connect", "Enable Connect")}
      </button>
    </div>
  </section>;
}
