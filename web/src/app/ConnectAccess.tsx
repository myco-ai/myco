import { useCallback, useEffect, useRef, useState } from "react";
import { Copy, QrCode } from "lucide-react";
import { appApi, errorMessage } from "@/appapi";
import { L } from "@/lib/i18n";
import { cn } from "@/lib/utils";

/** Account secrets stay in the native backend. QR contains only the public URL:
 *  new visitors still need the workspace's ordinary pairing/approval. */
export function ConnectAccess({ name = "", onChanged, onBusyChange, onStateChange, externalBusy = false }: { name?: string; onChanged: () => void; onBusyChange?: (busy: boolean) => void; onStateChange?: (enabled: boolean) => void; externalBusy?: boolean }) {
  const [accounts, setAccounts] = useState<{ id: string; name: string }[]>([]);
  const [account, setAccount] = useState("");
  const [state, setState] = useState<{ enabled: boolean; host?: { url: string; state: string }; cleanup_pending?: boolean }>({ enabled: false });
  const [loading, setLoading] = useState(true);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  const [qr, setQR] = useState("");
  const active = useRef(true), currentName = useRef(name), epoch = useRef(0), previousBusy = useRef(externalBusy);
  if (currentName.current !== name) { currentName.current = name; epoch.current++; }
  useEffect(() => { active.current = true; return () => { active.current = false; }; }, []);

  const load = useCallback(async () => {
    const readEpoch = epoch.current;
    const s = await appApi.localConnect(name);
    if (active.current && currentName.current === name && epoch.current === readEpoch) {
      setState(s); onStateChange?.(s.enabled);
    }
  }, [name, onStateChange]);
  useEffect(() => {
    const ended = previousBusy.current && !externalBusy;
    previousBusy.current = externalBusy;
    if (!ended) return;
    const readEpoch = epoch.current;
    void load().catch((e) => { if (active.current && epoch.current === readEpoch && currentName.current === name) setError(errorMessage(e)); });
  }, [externalBusy, name, load]);
  useEffect(() => {
    let live = true;
    setBusy(false); setState({ enabled: false });
    setLoading(true); setError(""); setQR("");
    Promise.all([appApi.connectAccounts(), appApi.localConnect(name)]).then(([a, s]) => {
      if (!live) return;
      setAccounts(a.accounts); setAccount(a.accounts[0]?.id || ""); setState(s); onStateChange?.(s.enabled);
    }).catch((e) => { if (live) setError(errorMessage(e)); }).finally(() => { if (live) setLoading(false); });
    return () => { live = false; };
  }, [name]);
  const toggleQR = async () => {
    if (qr) { setQR(""); return; }
    const readEpoch = epoch.current;
    const current = () => active.current && currentName.current === name && epoch.current === readEpoch;
    try { const r = await appApi.connectQR(name); if (current()) setQR(r.image); }
    catch (e) { if (current()) setError(errorMessage(e)); }
  };
  const toggle = async () => {
    const actionEpoch = ++epoch.current;
    const current = () => active.current && currentName.current === name && epoch.current === actionEpoch;
    setBusy(true); onBusyChange?.(true); setError(""); setQR("");
    try {
      // Reuse the ordinary Hub lifecycle; cancellation never silently discards
      // a registered host key or pretends remote cleanup completed.
      await appApi.startLocalHub({ tunnel: "none", ...(name ? { name } : {}) });
      if (state.enabled || state.cleanup_pending) {
        await appApi.disableConnect(name);
      } else {
        await appApi.enableConnect(account, name);
        await appApi.startLocalHub({ tunnel: "connect", ...(name ? { name } : {}) });
      }
      if (current()) { await load(); if (current()) onChanged(); }
    } catch (e) { if (current()) { setError(errorMessage(e)); await load().catch(() => {}); } }
    finally { if (current()) setBusy(false); onBusyChange?.(false); }
  };
  return <section data-testid="connect-access" className="app-field">
    <div className="app-kv">
      <span className="app-kv-label">{L("myco Connect（推荐）", "myco Connect (recommended)")}</span>
      <button type="button" role="switch" className={cn("app-switch", state.enabled && "is-on")} aria-checked={state.enabled}
        aria-label="myco Connect" disabled={loading || busy || externalBusy || (!state.enabled && !state.cleanup_pending && !account)} onClick={() => void toggle()}>
        <span className="app-switch-knob" />
      </button>
    </div>
    <p className="app-small-note">{L("稳定的公网地址，无需注册 Cloudflare。", "A stable public address without a Cloudflare account.")}</p>
    {loading ? <p className="app-small-note">{L("正在检查已登录的工作区…", "Checking signed-in workspaces…")}</p>
      : !accounts.length && !state.enabled && <p className="app-small-note">{L("先连接一个支持 Connect 的账号工作区。", "First connect to an account workspace that supports Connect.")}</p>}
    {!state.enabled && accounts.length > 1 && <select className="app-input" aria-label={L("账号工作区", "Account workspace")} value={account} disabled={busy || externalBusy} onChange={(e) => setAccount(e.target.value)}>
      {accounts.map((a) => <option key={a.id} value={a.id}>{a.name || a.id}</option>)}
    </select>}
    {(busy || externalBusy) && <p className="app-small-note" role="status">{L("正在更新公网访问…", "Updating public access…")}</p>}
    {state.enabled && state.host?.url && <div className="pub-link">
      <code title={state.host.url}>{state.host.url}</code>
      <button type="button" className="app-icon-btn" aria-label={L("复制公网地址", "Copy public address")} onClick={() => void navigator.clipboard.writeText(state.host!.url)}><Copy /></button>
      <button type="button" className="app-icon-btn" aria-label={L("显示二维码", "Show QR code")} onClick={() => void toggleQR()}><QrCode /></button>
    </div>}
    {state.enabled && qr && <div><img src={qr} width={224} height={224} alt={L("公网地址二维码", "Public address QR code")} /><p className="app-small-note">{L("新设备仍需配对或批准。", "New devices still need pairing or approval.")}</p></div>}
    {state.cleanup_pending && <p className="app-small-note">{L("云端清理尚未完成，请重试关闭。", "Cloud cleanup is pending. Retry turning Connect off.")}</p>}
    {error && <p className="app-error-text">{error}</p>}
  </section>;
}
