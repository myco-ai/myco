import { AgentCallSettings } from "@/app/AgentCalls";
import { ManagedMcp } from "@/app/ManagedMcp";
import { ConversationImportSetting } from "@/app/ConversationImport";
import { voiceModelPresets, voicePresetForURL, applyVoicePreset } from "@/lib/voice-presets";
import { ConnectAccess, ConnectSummary, ConnectEntry, connectWarning } from "@/app/ConnectAccess";
import { LanguageSelect } from "@/app/LanguageSelect";
import { localPreferences, saveWorkspaceAppearance } from "@/lib/localPreferences";
import { clearAll, forgetHub, recall, remember } from "@/lib/memo";
import { RunnerUpdateNotice } from "@/app/RunnerUpdateNotice";
import { openHelp } from "@/app/Help";
import { CopyButton } from "@/app/copy";
import { TailscaleSetup } from "@/app/TailscaleSetup";
import { IntroCard, introOf, noteDone } from "@/app/Onboard";
import { useCallback, useEffect, useRef, useState } from "react";
import {
  AlertTriangle, ArrowUpRight, AudioLines, BookOpen, Bot, Check, Cloud, Globe, Info, Keyboard, Languages, Palette, Pencil, Plus, RotateCcw, ScrollText, Search, Server, ShieldCheck, Terminal, Users, KeyRound, HardDrive, Plug,
} from "lucide-react";
import {
  appApi, ApiError, markHubRemoved, type AppInfo, type CacheStats, type AppUpdate, type Hub, type HubOverview, type LocalState,
  type LocalTunnel, type StartLocalHubResult, type VoiceInfo, type VoiceTTSProvider, type TTSVoice, type ProxySetting, type ProxyInput, type OsGrantRow,
} from "@/appapi";
import { ver } from "@/app/nodes";
import { useHubLooks, type HubLook } from "@/app/hubLooks";
import { colorIndex, HubFace } from "@/app/HubSwitcher";
import { PictureButton } from "@/app/AvatarPicker";
import { ErrorText, Modal, ConfirmDialog } from "@/app/dialogs";
import { updateFailure } from "@/app/UpdateNotice";
import { accessLabel, localWorkspaceOf, localWorkspaces, type LocalWorkspace } from "@/app/localHubs";
import { AuditSection, MembersSection, MyDevices } from "@/app/MembersSection";
import { ModelProvidersSection } from "@/app/ModelProviders";
import { osWant } from "@/app/pages";
import { LocalAgentsSection } from "@/app/LocalAgents";
import { setSimpleMode, useSimpleMode } from "@/app/simpleMode";
import { useUiStyle } from "@/lib/uiStyle";
import { PalettePicker } from "@/app/PalettePicker";
import { NAV_ENTRIES, navEntryLabel, useNavHidden } from "@/lib/navHidden";
import type { TextSize, ThemeMode } from "@/lib/theme";
import { setReportsOnly, useReportsOnly } from "@/app/quietRuns";
import { appTo, setAutoTranslate, setTranslateReady, useAutoTranslate, useTranslateReady } from "@/app/translate";
import type { TranslateConfig } from "@/appapi";
import { L, lang, type LangChoice, E } from "@/lib/i18n";
import { bytes, cn } from "@/lib/utils";
import { ChatBgDialog } from "@/app/ChatBgDialog";
import { ShortcutsSection } from "@/app/Shortcuts";
import { HubUpgrade, useLatestRelease } from "@/app/MycoUpgrade";
import { ProjectStorageSettings } from "@/app/ProjectStorageSettings";
import { BackupRow } from "@/app/Backups";

type Section = "hubs" | "agents" | "members" | "providers" | "storage" | "mcp" | "audit" | "appearance" | "translate" | "voice" | "network" | "apps" | "shortcuts" | "about";

type UpdateState =
  | { step: "checking" }
  | { step: "checked"; u: AppUpdate }
  | { step: "installing"; latest: string }
  | { step: "relaunching"; latest: string }
  | { step: "failed"; error: unknown; u?: AppUpdate };

// AboutSection shows the app's and the CLI's versions and updates the app.
function AboutSection({ info, local }: { info: AppInfo | null; local: LocalState | null }) {
  const [st, setSt] = useState<UpdateState>({ step: "checking" });
  const check = useCallback(async () => {
    setSt({ step: "checking" });
    try {
      setSt({ step: "checked", u: await appApi.update() });
    } catch (e) {
      setSt({ step: "failed", error: e });
    }
  }, []);
  useEffect(() => { void check(); }, [check]);

  const install = async (u: AppUpdate) => {
    setSt({ step: "installing", latest: u.latest || "" });
    try {
      const r = await appApi.installUpdate();
      setSt({ step: "relaunching", latest: r.installed });
    } catch (e) {
      setSt({ step: "failed", error: e, u });
    }
  };

  let status: React.ReactNode = null;
  let action: React.ReactNode = null;
  switch (st.step) {
    case "checking":
      status = <span className="app-about-status"><span className="app-spinner" />{L("正在检查…", "Checking…")}</span>;
      break;
    case "installing":
      status = <span className="app-about-status"><span className="app-spinner" />{L(E`正在下载 ${st.latest}…`, E`Downloading ${st.latest}…`)}</span>;
      break;
    case "relaunching":
      status = <span className="app-about-status ok">{L(E`已安装 ${st.latest}，正在重新打开…`, E`Installed ${st.latest}, reopening…`)}</span>;
      break;
    case "failed":
      status = <span className="app-about-status bad">{st.u ? L("更新失败", "Update failed") : L("检查失败", "Check failed")}</span>;
      action = <button type="button" className="app-btn" onClick={() => void check()}>{L("重试", "Retry")}</button>;
      break;
    case "checked": {
      const u = st.u;
      if (u.error) {
        status = <span className="app-about-status bad">{L("连不上 GitHub 或 Gitee", "Can’t reach GitHub or Gitee")}</span>;
        action = <button type="button" className="app-btn" onClick={() => void check()}>{L("重试", "Retry")}</button>;
      } else if (u.available && u.can_install) {
        status = <span className="app-about-status new">{L(E`有新版本 ${u.latest}`, E`New version ${u.latest}`)}</span>;
        action = <button type="button" className="app-btn app-btn-primary" onClick={() => void install(u)}>{L("更新并重新打开", "Update and reopen")}</button>;
      } else if (u.available) {
        status = <span className="app-about-status new">{L(E`有新版本 ${u.latest}，请到 GitHub 或 Gitee 下载`, E`New version ${u.latest} — download it from GitHub or Gitee`)}</span>;
      } else if (u.unconfirmed) {
        // Only the mirror answered: whether this is the newest is not known.
        status = <span className="app-about-status" title={u.latest ? L(E`镜像上最新的是 ${u.latest}`, E`The mirror's latest is ${u.latest}`) : undefined}>{L("没能确认官方最新版（只连上了镜像）", "Couldn’t confirm the official latest version (only the mirror answered)")}</span>;
        action = <button type="button" className="app-btn" onClick={() => void check()}>{L("再检查一次", "Check again")}</button>;
      } else {
        status = <span className="app-about-status ok"><Check />{L("已是最新", "Up to date")}</span>;
        action = <button type="button" className="app-btn" onClick={() => void check()}>{L("再检查一次", "Check again")}</button>;
      }
    }
  }
  const failure = st.step === "failed" ? st.error : null;
  const isWindows = /Windows/i.test(navigator.userAgent);
  const cli = local?.myco;

  return (
    <>
      <p className="app-summary">{L("myco App 把多个工作区上的 agent 放进一个窗口。", "The myco app brings the nodes of several Hubs into one window.")}</p>
      <div className="app-list">
        <div className="app-kv"><span className="app-kv-label">{L("App 版本", "App version")}</span><span className="app-kv-value mono">{info?.version || "—"}</span></div>
        <div className="app-kv">
          <span className="app-kv-label">{L("命令行工具", "Command-line tool")}</span>
          <span className="app-kv-value">
            {cli ? <><span className="mono">{ver(cli.version)}</span><span className="app-about-path mono">{cli.path}</span></> : L("未安装", "Not installed")}
          </span>
        </div>
        <div className="app-kv app-about-update">
          <span className="app-kv-label">{L("更新", "Updates")}</span>
          <span className="app-kv-value">{status}{action}</span>
        </div>
        <RunnerUpdateNotice />
        <CacheRow />
        <div className="app-kv app-about-update" data-setting="prepare">
          <span className="app-kv-label">{L("上手引导", "Getting started")}</span>
          <span className="app-kv-value">
            <span className="app-about-status">{L("看看这台电脑上的 agent，把已有的会话加进来", "The agents on this computer, and sessions to bring in")}</span>
            <button type="button" className="app-btn app-btn-quiet" onClick={() => window.dispatchEvent(new CustomEvent("myco-prepare"))}>{L("重新打开", "Open")}</button>
          </span>
        </div>
        <div className="app-kv app-about-update" data-setting="guide">
          <span className="app-kv-label">{L("使用文档", "User guide")}</span>
          <span className="app-kv-value">
            <span className="app-about-status">{L("项目、自动化、工作流、应用……都怎么用", "How projects, automations, workflows and apps work")}</span>
            <button type="button" className="app-btn app-btn-quiet" onClick={() => openHelp()} data-testid="settings-guide">{L("打开", "Open")}</button>
          </span>
        </div>
      </div>
      <ErrorText error={failure} summary={st.step === "failed" && st.u ? updateFailure(failure) : null} />
      <p className="app-about-note">
        {isWindows
          ? L("更新会从 GitHub 和 Gitee 里较快的一个下载最新 App，校验 SHA256 后替换正在运行的这个 exe，再自动重新打开；这台电脑上的 myco 命令行工具也会一起升级。", "Updating downloads the latest app release from GitHub or Gitee, whichever answers faster, verifies its SHA256, replaces this exe and reopens it; the myco command-line tool on this computer is upgraded along with it.")
          : L("更新会从 GitHub 和 Gitee 里较快的一个下载最新 App，校验 SHA256 后替换「应用程序」里的 myco，再自动重新打开。命令行工具也会一起升级，runner 等任务完成后重启；升级失败可在上方重试。", "Updating downloads the latest app release from GitHub or Gitee, whichever answers faster, verifies its SHA256, replaces myco in Applications and reopens it. The command-line tool updates too; the runner restarts after tasks finish. Failed updates can be retried above.")}
      </p>
      <p className="app-about-note">{L("agent、任务和对话都由工作区提供，App 只负责显示和转发。", "Nodes, tasks and conversations come from the Hub; the app only displays and relays them.")}</p>
    </>
  );
}

/** The saved page data (app-cache.db): its size, and a way to empty it. */
function CacheRow() {
  const [stats, setStats] = useState<CacheStats | null>(null);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<unknown>(null);
  const load = useCallback(() => { appApi.cacheStats().then(setStats).catch(() => setStats(null)); }, []);
  useEffect(load, [load]);
  if (!stats?.enabled) return null;
  const clear = async () => {
    setBusy(true);
    setError(null);
    try {
      await clearAll();
      load();
    } catch (e) {
      setError(e);
    } finally {
      setBusy(false);
    }
  };
  return (
    <div className="app-kv app-about-update">
      <span className="app-kv-label">{L("本机缓存", "Local cache")}</span>
      <span className="app-kv-value">
        <span className="app-about-status">{stats.entries ? bytes(stats.bytes) : L("空", "Empty")}</span>
        <button type="button" className="app-btn" disabled={busy || !stats.entries} onClick={() => void clear()}
          title={L("页面上次显示的内容（加密存在这台电脑上），App 重开时先显示它", "What pages showed last (stored encrypted on this computer), shown first when the app reopens")}>
          {L("清除", "Clear")}
        </button>
        <ErrorText error={error} />
      </span>
    </div>
  );
}

const SECTIONS: { key: Section; label: string; icon: typeof Server }[] = [
  { key: "hubs", get label() { return L("工作区", "Workspaces"); }, icon: Server },
  { key: "agents", get label() { return L("本机 agent", "Agents"); }, icon: Bot },
  { key: "members", get label() { return L("成员", "People"); }, icon: Users },
  { key: "providers", get label() { return L("模型供应商", "Model providers"); }, icon: KeyRound },
  { key: "mcp", get label() { return L("工具（MCP）", "Tools (MCP)"); }, icon: Plug },
  { key: "storage", get label() { return L("项目文件", "Project files"); }, icon: HardDrive },
  { key: "audit", get label() { return L("审计", "Audit"); }, icon: ScrollText },
  { key: "appearance", get label() { return L("外观", "Appearance"); }, icon: Palette },
  { key: "translate", get label() { return L("翻译", "Translation"); }, icon: Languages },
  { key: "voice", get label() { return L("语音", "Voice"); }, icon: AudioLines },
  { key: "network", get label() { return L("代理", "Proxy"); }, icon: Globe },
  { key: "apps", get label() { return L("应用权限", "App permissions"); }, icon: ShieldCheck },
  { key: "shortcuts", get label() { return L("快捷键", "Shortcuts"); }, icon: Keyboard },
  { key: "about", get label() { return L("关于", "About"); }, icon: Info },
];

/** The nav in groups: what is about this computer, what is about the
 *  workspace (shared with the others in it), and About. */
const GROUPS: { title: () => string; keys: Section[] }[] = [
  { title: () => L("这台电脑", "This computer"), keys: ["appearance", "voice", "translate", "network", "apps", "agents"] },
  { title: () => L("工作区", "Workspace"), keys: ["hubs", "members", "providers", "mcp", "storage", "audit"] },
  { title: () => "", keys: ["shortcuts", "about"] },
];

/** Each section's one line, under its title. */
const SECTION_ABOUT: Record<Section, () => string> = {
  hubs: () => L("工作区是你的 agent 碰头的地方，跑在某一台电脑或服务器上。所有页面只显示左下角选中的那个。", "A workspace is where your agents meet; it runs on a computer or a server. Every page shows the one picked at the bottom left."),
  agents: () => L("这台电脑上装了哪些 AI 命令行，能不能用，怎么装、怎么登录。", "The AI command lines on this computer: whether they work, and how to install or sign in."),
  members: () => L("谁在这个工作区里、能做什么；邀请新的人。", "Who is in this workspace and what they may do; invite someone."),
  providers: () => L("你用 API key 接的模型供应商：存在工作区里，在哪台电脑上新增 agent 都能直接选。", "The model vendors you use with an API key: kept in the workspace, to pick when you add an agent on any computer."),
  mcp: () => L("为工作区添加 MCP 服务，在每台电脑上登录或填写密钥。", "Add MCP servers for this workspace, then sign in or enter a key on each computer."),
  storage: () => L("每个项目最多能放多少文件、占多大空间。只有工作区的所有者和管理员能改。", "How many files each project may keep, and how much space. Only a workspace's owner and admins can change it."),
  audit: () => L("工作区里谁在什么时候做了什么。", "Who did what in this workspace, and when."),
  appearance: () => L("主题、文字大小、语言，以及对话怎么显示。", "Theme, text size, language, and how chats look."),
  translate: () => L("把 agent 说的话翻译成你的语言。", "Translate what agents say into your language."),
  voice: () => L("和 agent 语音聊天，以及语音输入。", "Voice chat with agents, and dictation."),
  network: () => L("这台电脑连外网时走的代理。", "The proxy this computer uses to reach the internet."),
  apps: () => L("你允许了哪些应用用这台电脑：读写文件、录音、运行命令、联网……可以随时收回。", "What you let apps do on this computer (files, recording, commands, the network…); take any of it back."),
  shortcuts: () => L("App 里能用的键盘快捷键。", "The keyboard shortcuts in this app."),
  about: () => L("版本、更新和这个 App。", "Version, updates and this app."),
};

/** What Settings can find (search at the top of its nav): a row of a
 *  section (data-setting on it), its words in both languages. */
const FINDABLE: { section: Section; key?: string; title: () => string; words: string }[] = [
  { section: "appearance", key: "theme", title: () => L("外观（浅色 / 深色）", "Appearance (light / dark)"), words: "外观 主题 浅色 深色 跟随系统 theme dark light appearance" },
  { section: "appearance", key: "palette", title: () => L("配色与自定义主题", "Colour theme and custom themes"), words: "配色 主题 颜色 自定义 css 皮肤 nord solarized 高对比 palette colour color theme custom css skin contrast" },
  { section: "appearance", key: "simple-mode", title: () => L("简单模式", "Simple mode"), words: "简单模式 完整 simple mode" },
  { section: "appearance", key: "ui-style", title: () => L("界面风格（标准 / 清爽）", "Style (standard / clean)"), words: "界面风格 清爽 简洁 干净 头像 装饰 标准 style clean minimal avatars decoration" },
  { section: "appearance", key: "nav-entries", title: () => L("侧栏显示", "Sidebar entries"), words: "侧栏 导航 隐藏 显示 自动化 工作流 应用 电脑 项目 会话 终端 sidebar navigation hide show automations workflows apps computers projects conversations terminals" },
  { section: "appearance", key: "text-size", title: () => L("文字大小", "Text size"), words: "文字大小 字号 缩放 放大 text size zoom font" },
  { section: "appearance", key: "steps", title: () => L("对话里的过程（只看进度）", "Steps in chats"), words: "对话里的过程 只看进度 思考 命令 steps progress" },
  { section: "appearance", key: "chat-bg", title: () => L("聊天背景", "Chat background"), words: "聊天背景 壁纸 背景图 chat background wallpaper" },
  { section: "appearance", key: "island", title: () => L("灵动岛", "Notch island"), words: "灵动岛 刘海 island notch" },
  { section: "appearance", key: "language", title: () => L("语言", "Language"), words: "语言 中文 英文 language english chinese" },
  { section: "voice", key: "voice-chat", title: () => L("和 agent 语音聊天", "Voice chat with an agent"), words: "语音 聊天 麦克风 朗读 voice chat microphone speech tts" },
  { section: "voice", key: "voice-keep", title: () => L("把语音设置存到工作区", "Keep voice settings on the workspaces"), words: "语音 设置 存到工作区 同步 voice sync" },
  { section: "translate", key: "translate", title: () => L("自动翻译", "Translate automatically"), words: "翻译 自动翻译 密钥 api key translate deepl" },
  { section: "network", key: "proxy", title: () => L("代理", "Proxy"), words: "代理 网络 http socks proxy network" },
  { section: "apps", key: "app-permissions", title: () => L("应用权限", "App permissions"), words: "应用权限 授权 允许 收回 文件 麦克风 录音 命令 联网 app permissions allow revoke files microphone commands network" },
  { section: "agents", key: "local-agents", title: () => L("这台电脑上的 agent", "Agents on this computer"), words: "本机 agent claude code codex gemini 安装 登录 cli install sign in" },
  { section: "agents", key: "conversation-import", title: () => L("导入已有会话", "Import existing conversations"), words: "导入 会话 迁移 t3code orca import conversations migration" },
  { section: "hubs", title: () => L("工作区", "Workspaces"), words: "工作区 服务器 连接 加入 新建 停止 公网 cloudflare tailscale workspace hub server" },
  { section: "members", title: () => L("成员", "People"), words: "成员 邀请 角色 管理员 权限 people invite role admin member" },
  { section: "mcp", title: () => L("工具（MCP）", "Tools (MCP)"), words: "工具 登录 密钥 tools mcp OAuth" },
  { section: "storage", title: () => L("项目文件", "Project files"), words: "项目文件 额度 文件数 空间 容量 上下文文档 附件 project files quota storage space capacity attachments" },
  { section: "providers", title: () => L("模型供应商", "Model providers"), words: "模型供应商 服务商 供应商 密钥 key minimax deepseek kimi opencode 智谱 通义 豆包 openrouter model provider api key" },
  { section: "audit", title: () => L("审计", "Audit"), words: "审计 日志 记录 操作 audit log" },
  { section: "shortcuts", title: () => L("快捷键", "Keyboard shortcuts"), words: "快捷键 键盘 按键 热键 shortcuts keyboard hotkeys keys" },
  { section: "about", title: () => L("关于", "About"), words: "关于 版本 更新 升级 about version update upgrade" },
  { section: "about", key: "guide", title: () => L("使用文档", "User guide"), words: "使用文档 文档 帮助 说明 教程 怎么用 help guide docs manual documentation" },
  { section: "about", key: "prepare", title: () => L("上手引导", "Getting started"), words: "上手 引导 新手 准备这台电脑 onboarding getting started setup guide" },
];

/** What 简单模式 leaves out of Settings. */
// (工作区 stays: even with only the one on this computer, opening it to the
// internet, its name and stopping it are there)
const SIMPLE_HIDDEN: Section[] = ["members", "audit"];
function simpleModeNow(): boolean {
  try { return localPreferences.getItem("myco-simple-mode") === "1"; } catch { return false; }
}

const SIZES: { size: TextSize; label: string }[] = [
  { size: "small", get label() { return L("小", "Small"); } },
  { size: "standard", get label() { return L("标准", "Standard"); } },
  { size: "large", get label() { return L("大", "Large"); } },
];

const THEMES: { mode: ThemeMode; label: string }[] = [
  { mode: "system", get label() { return L("跟随系统", "System"); } },
  { mode: "light", get label() { return L("浅色", "Light"); } },
  { mode: "dark", get label() { return L("深色", "Dark"); } },
];

/** A section another page asks Settings to open on (say, voice from the
 *  call button); taken once. */
let nextSettingsSection: Section | null = null;
export function openSettingsSection(s: "voice" | "about" | "agents" | "hubs" | "shortcuts" | "appearance") { nextSettingsSection = s; }
/** (read as the page starts; cleared once it is up, so a second run of
 *  its first render, as React's strict mode does, reads the same) */
function takeSettingsSection(): Section | null {
  return nextSettingsSection;
}

/** The section to come back to when a language change remounts the page. */
let langSwitchSection: Section | null = null;

function stripSlash(u: string) {
  return u.replace(/\/+$/, "");
}

function host(url: string) {
  try { return new URL(url).host || url; } catch { return url; }
}

const TUNNELS: { key: LocalTunnel; title: string; desc: string; needsDomain?: boolean; missing?: string }[] = [
  {
    key: "cloudflare",
    get title() { return L("一键开放", "One click"); },
    get desc() { return L("不用账号，也不用装别的：一个 Cloudflare 临时地址。这台电脑重启后地址会变，到时再点一次就行。", "No account, nothing to install: a temporary Cloudflare address. It changes when this computer restarts; click again then."); },
    get missing() { return L("不用账号：第一次会自动下载 Cloudflare 的小工具（cloudflared，约 20 MB）。这台电脑重启后地址会变。", "No account: the first time, Cloudflare's small tool (cloudflared, about 20 MB) is downloaded for you. The address changes when this computer restarts."); },
  },
  {
    key: "cloudflare",
    get title() { return L("Cloudflare 自己的域名", "Cloudflare with your own domain"); },
    get desc() { return L("需要 Cloudflare 账号和托管在 Cloudflare 的域名，地址固定。", "Needs a Cloudflare account and a domain hosted on Cloudflare. The address stays the same."); },
    needsDomain: true,
    get missing() { return L("需要先安装 cloudflared。", "Install cloudflared first."); },
  },
  {
    key: "tailscale",
    title: "Tailscale Funnel",
    get desc() { return L("地址固定（xxx.ts.net），需要 Tailscale 账号并为这台设备开启 Funnel。", "Fixed address (xxx.ts.net). Needs a Tailscale account with Funnel turned on for this device."); },
    get missing() { return L("需要先安装 Tailscale。", "Install Tailscale first."); },
  },
];

type TunnelChoice = 0 | 1 | 2;

/** Settings: hubs (including the local one), appearance and about. */
export function SettingsPage({ hubs, hubsOv, activeHubId, info, theme, onTheme, textSize, onTextSize, langChoice, onLangChoice, refreshKey, sectionRequest, onRefresh, onRemoved, onAddHub, titleId }: {
  hubs: Hub[];
  hubsOv?: HubOverview[];
  activeHubId?: string;
  info: AppInfo | null;
  theme: ThemeMode;
  onTheme: (mode: ThemeMode) => void;
  textSize: TextSize;
  onTextSize: (size: TextSize) => void;
  langChoice: LangChoice;
  onLangChoice: (c: LangChoice) => void | Promise<void>;
  /** Bumped by the App poll so the local hub state stays current. */
  refreshKey: number;
  /** Bumped when the Hub switcher asks for the Hub section. */
  sectionRequest?: number;
  onRefresh: () => Promise<void>;
  /** a workspace was removed: the App drops it at once (and refreshes behind) */
  onRemoved?: (id: string) => void;
  onAddHub: () => void;
  /** in a dialog: the title at the top of the nav (labels the dialog) */
  titleId?: string;
}) {
  const simple = useSimpleMode();
  const [uiStyle, setUiStyle] = useUiStyle();
  const [navHidden, setNavHidden] = useNavHidden();
  const [section, setSection] = useState<Section>(() => takeSettingsSection() ?? langSwitchSection ?? (simpleModeNow() ? "agents" : "hubs"));
  const askedFor = useRef<Section | null>(takeSettingsSection());
  useEffect(() => { nextSettingsSection = null; }, []);
  // Asked for a section while already here (the 上手清单, a chat's voice
  // button): go to it.
  useEffect(() => {
    const on = (e: Event) => {
      const s = (e as CustomEvent<{ section?: string }>).detail?.section;
      if (s && SECTIONS.some((x) => x.key === s)) { askedFor.current = s as Section; setSection(s as Section); }
    };
    window.addEventListener("myco-open-settings", on);
    return () => window.removeEventListener("myco-open-settings", on);
  }, []);
  // Being on 工作区 is the 上手清单's 认识你的工作区.
  useEffect(() => { if (section === "hubs") noteDone("workspaces"); }, [section]);
  // Simple mode hides the workspace, people and audit sections.
  // (简单模式 hides some; one asked for by name, as the 上手清单 does, shows while on it)
  const sections = SECTIONS.filter((s) => !simple || !SIMPLE_HIDDEN.includes(s.key) || s.key === section);
  // Search: rows of any section, by their words (each word typed must be
  // there); picking one opens its section and points the row out.
  const [query, setQuery] = useState("");
  const searchRef = useRef<HTMLInputElement>(null);
  const bodyRef = useRef<HTMLDivElement>(null);
  const [pointAt, setPointAt] = useState<{ key: string; n: number } | null>(null);
  const words = query.trim().toLowerCase().split(/\s+/).filter(Boolean);
  const found = FINDABLE.filter((f) => sections.some((x) => x.key === f.section)
    && words.every((w) => `${f.title()} ${f.words} ${SECTIONS.find((x) => x.key === f.section)?.label || ""}`.toLowerCase().includes(w)));
  const goTo = (f: (typeof FINDABLE)[number]) => {
    setSection(f.section);
    setQuery("");
    if (f.key) setPointAt((p) => ({ key: f.key!, n: (p?.n || 0) + 1 }));
    else bodyRef.current?.scrollTo({ top: 0 });
  };
  useEffect(() => {
    if (!pointAt) return;
    // (its section may still be drawing: a few tries)
    let tries = 0;
    const t = window.setInterval(() => {
      const el = bodyRef.current?.querySelector<HTMLElement>(`[data-setting="${pointAt.key}"]`);
      if (el || ++tries > 20) {
        window.clearInterval(t);
        if (!el) return;
        el.scrollIntoView({ block: "center", behavior: "smooth" });
        el.classList.remove("is-found");
        void el.offsetWidth;
        el.classList.add("is-found");
        window.setTimeout(() => el.classList.remove("is-found"), 1800);
      }
    }, 60);
    return () => window.clearInterval(t);
  }, [pointAt]);
  // ⌘F (Ctrl+F) on Settings: its search.
  useEffect(() => {
    const on = (e: KeyboardEvent) => {
      if ((e.metaKey || e.ctrlKey) && !e.shiftKey && !e.altKey && (e.key === "f" || e.key === "F")) {
        e.preventDefault();
        searchRef.current?.focus();
        searchRef.current?.select();
      }
    };
    window.addEventListener("keydown", on);
    return () => window.removeEventListener("keydown", on);
  }, []);
  // (one asked for by name stays: the 上手清单 opens 工作区 in 简单模式 too)
  useEffect(() => { if (simple && SIMPLE_HIDDEN.includes(section) && section !== askedFor.current) setSection("agents"); }, [simple, section]);
  // After a language remount, the request that was already handled must not
  // pull the page back to the Hub section.
  const handledRequest = useRef(langSwitchSection !== null ? sectionRequest : undefined);
  useEffect(() => { langSwitchSection = null; }, []);
  const [local, setLocalState] = useState<LocalState | null>(() => recall<LocalState | null>("local") ?? null);
  const setLocal = (d: LocalState | null) => { if (d) remember("local", d); setLocalState(d); };
  const [localError, setLocalError] = useState<unknown>(null);
  // Which local workspace is starting or stopping ("start:<name>").
  const [busy, setBusy] = useState<string | null>(null);
  const [actionError, setActionError] = useState<unknown>(null);
  const [renameTarget, setRenameTarget] = useState<Hub | null>(null);
  const hubLooks = useHubLooks();
  const [renameLook, setRenameLook] = useState<HubLook>({});
  const [lookError, setLookError] = useState<unknown>(null);
  const [renameValue, setRenameValue] = useState("");
  const [removeTarget, setRemoveTarget] = useState<Hub | null>(null);
  const [stopTarget, setStopTarget] = useState<LocalWorkspace | null>(null);
  const [publicTarget, setPublicTarget] = useState<LocalWorkspace | null>(null);
  const latest = useLatestRelease();

  // "Hub 设置" in the switcher should land on the Hub list, even when this
  // page was last left on another section.
  useEffect(() => {
    if (sectionRequest && sectionRequest !== handledRequest.current) setSection("hubs");
  }, [sectionRequest]);

  const reloadLocal = useCallback(async () => {
    try {
      const d = await appApi.local();
      setLocal(d);
      setLocalError(null);
    } catch (e) {
      setLocalError(e);
    }
  }, []);

  useEffect(() => {
    const changed = () => { void reloadLocal(); void onRefresh(); };
    window.addEventListener("myco-connect-change", changed);
    return () => window.removeEventListener("myco-connect-change", changed);
  }, [reloadLocal, onRefresh]);

  useEffect(() => {
    let cancelled = false;
    appApi.local()
      .then((d) => { if (!cancelled) { setLocal(d); setLocalError(null); } })
      .catch((e) => { if (!cancelled) setLocalError(e); });
    return () => { cancelled = true; };
  }, [refreshKey, reloadLocal]);

  const isLocalHub = (h: Hub) => !!localWorkspaceOf(local, h.url);

  const [renameSaving, setRenameSaving] = useState(false);
  const saveRename = async () => {
    if (!renameTarget || renameSaving) return;
    setRenameSaving(true); setLookError(null);
    try { await saveWorkspaceAppearance(renameTarget.id, renameValue, renameLook); setRenameTarget(null); }
    catch { setLookError(new Error(L("未能保存名字和头像，请重试；原来的设置仍然保留。", "Could not save the name and picture. Please try again; your previous settings are preserved."))); }
    finally { setRenameSaving(false); }
  };
  const openRename = (h: Hub) => {
    setRenameTarget(h);
    setRenameValue(h.name);
    setRenameLook(hubLooks[h.id] || {});
    setLookError(null);
  };

  const startLocal = async (name?: string) => {
    setBusy(`start:${name || ""}`);
    setActionError(null);
    try {
      await appApi.startLocalHub({ tunnel: "none", name: name || undefined, ...(name ? {} : { display: L("我的工作区", "My workspace") }) });
      await reloadLocal();
      await onRefresh();
    } catch (e) {
      setActionError(e);
    } finally {
      setBusy(null);
    }
  };

  const stopLocal = async () => {
    if (!stopTarget) return;
    const name = stopTarget.name;
    setBusy(`stop:${name}`);
    setActionError(null);
    try {
      await appApi.stopLocalHub(name || undefined);
      setStopTarget(null);
      await reloadLocal();
      await onRefresh();
    } catch (e) {
      setActionError(e);
    } finally {
      setBusy(null);
    }
  };

  // Removing only touches this App (its list and the saved token), so it
  // is quick: the dialog closes as soon as that is done and the workspace
  // leaves every page at once, without waiting on any workspace's answer.
  const [removing, setRemoving] = useState(false);
  const removeHub = async () => {
    if (!removeTarget || removing) return;
    const id = removeTarget.id;
    setActionError(null);
    setRemoving(true);
    try {
      await appApi.removeHub(id);
    } catch (e) {
      // Already gone (removed in another window): as good as done.
      if ((e as { status?: number })?.status !== 404) { setActionError(e); setRemoving(false); return; }
    }
    forgetHub(id);
    // (anything still about to ask it stops here, before it goes out)
    markHubRemoved(id);
    setRemoveTarget(null);
    setRemoving(false);
    if (onRemoved) onRemoved(id); else void onRefresh();
  };

  const localWs = localWorkspaces(local);
  const otherHubs = hubs.filter((h) => !isLocalHub(h));

  return (
    <div className="app-page app-settings">
      <div className="app-settings-nav" role="tablist" aria-label={L("设置", "Settings")}>
        {titleId && <h2 id={titleId} className="app-settings-title">{L("设置", "Settings")}</h2>}
        <label className="app-settings-search">
          <Search />
          <input ref={searchRef} value={query} onChange={(e) => setQuery(e.target.value)} placeholder={L("搜索设置", "Search settings")}
            aria-label={L("搜索设置", "Search settings")}
            onKeyDown={(e) => {
              // (a search to clear takes Esc; an empty one leaves it to close Settings)
              if (e.key === "Escape") { if (query) { e.preventDefault(); setQuery(""); } return; }
              if (e.key === "Enter" && found[0]) { e.preventDefault(); goTo(found[0]); }
            }} />
        </label>
        {query.trim() ? (
          found.length ? found.map((f) => (
            <button key={`${f.section}/${f.key || ""}`} type="button" className="app-settings-result" onClick={() => goTo(f)}>
              <span>{f.title()}</span>
              <small>{SECTIONS.find((x) => x.key === f.section)?.label}</small>
            </button>
          )) : <div className="app-settings-none">{L("没有找到", "Nothing found")}</div>
        ) : GROUPS.map((g, gi) => {
          const items = g.keys.map((k) => sections.find((x) => x.key === k)).filter((x): x is (typeof sections)[number] => !!x);
          if (!items.length) return null;
          return (
            <div key={gi} className="app-settings-group">
              {g.title() && <div className="app-settings-group-title">{g.title()}</div>}
              {items.map((s) => (
                <button
                  key={s.key}
                  type="button"
                  role="tab"
                  aria-selected={section === s.key}
                  className={cn("app-settings-tab", section === s.key && "active")}
                  onClick={() => setSection(s.key)}
                >
                  <s.icon strokeWidth={1.75} />
                  <span>{s.label}</span>
                </button>
              ))}
              {/* The user guide, last: not a section here; it opens the
                  guide's own page (and closes Settings). */}
              {gi === GROUPS.length - 1 && (
                <button type="button" className="app-settings-tab app-settings-link" onClick={() => openHelp()} data-testid="settings-nav-guide">
                  <BookOpen strokeWidth={1.75} />
                  <span>{L("使用文档", "User guide")}</span>
                  <ArrowUpRight className="app-settings-link-arrow" strokeWidth={1.75} aria-hidden />
                </button>
              )}
            </div>
          );
        })}
      </div>

      <div className="app-settings-body" ref={bodyRef}>
        <header className="app-settings-head">
          <h2>{SECTIONS.find((x) => x.key === section)?.label}</h2>
          <p>{SECTION_ABOUT[section]()}</p>
        </header>
        {section === "hubs" && (
          <>
            <IntroCard id="workspaces" {...introOf("workspaces")} />
            <ErrorText error={localError} />
            <ErrorText error={actionError} />

            {/* The workspaces this computer runs: one row each, with what they
                are reachable at and how they are opened. */}
            {localWs.length > 0 && (
              <h4 className="app-setting-group">{L("这台电脑上的工作区", "Workspaces on this computer")}</h4>
            )}
            {localWs.map((w) => {
              const urls = [w.local_url, w.public_url].filter(Boolean).map((u) => stripSlash(u!));
              const linked = hubs.find((h) => urls.includes(stripSlash(h.url)));
              const name = linked?.name || w.name || L("默认工作区", "Default workspace");
              const starting = busy === `start:${w.name}`;
              const stopping = busy === `stop:${w.name}`;
              return (
                <section className="app-setting-card" key={`local:${w.name}`} data-local-ws={w.name || "default"}>
                  <div className="app-setting-head">
                    <HubFace name={name} id={linked?.id || `local:${w.name}`} size={32} />
                    <div className="titles">
                      <h3>{name}</h3>
                      <p className="mono">{w.local_url}</p>
                    </div>
                    <span className="app-setting-tag">{L("这台电脑", "This computer")}</span>
                    {linked && (
                      <button
                        type="button"
                        className="app-btn app-btn-plain"
                        onClick={() => openRename(linked)}
                        aria-label={L("改名字和头像", "Name and face")}
                        title={L("改名字和头像", "Name and face")}
                      >
                        <Pencil />
                      </button>
                    )}
                  </div>

                  <div className="app-setting-rows">
                    <div className="app-kv"><span className="app-kv-label">{L("地址", "Address")}</span><span className="app-kv-value mono clip" title={w.local_url}>{w.local_url}</span></div>
                    <div className="app-kv"><span className="app-kv-label">{L("版本", "Version")}</span><span className="app-kv-value">{(w.version || linked?.hub_version) ? ver(w.version || linked?.hub_version) : "—"}</span></div>
                    <div className="app-kv">
                      <span className="app-kv-label">{L("状态", "Status")}</span>
                      <span className="app-kv-value">
                        <span className={cn("app-status-text", !w.running && "is-bad")}>
                          <span className={cn("dot", w.running ? "working" : "offline")} />
                          {w.running ? L("运行中", "Running") : L("已停止", "Stopped")}
                        </span>
                      </span>
                    </div>
                    <div className="app-kv">
                      <span className="app-kv-label">{L("访问", "Access")}</span>
                      <span className="app-kv-value">
                        {accessLabel(w)}
                        {w.running && w.public_url && (
                          <span className="app-kv-sub mono" title={w.public_url}>{w.public_url}</span>
                        )}
                      </span>
                    </div>
                    {linked && <E2ERow hubId={linked.id} ov={hubsOv?.find((o) => o.id === linked.id)} onChanged={onRefresh} />}
                    {linked && w.running && <BackupRow hubId={linked.id} me={hubsOv?.find((o) => o.id === linked.id)?.me} />}
                  </div>
                  {w.running && <HubUpgrade version={w.version || linked?.hub_version} local manages latest={latest} onDone={() => { void reloadLocal(); onRefresh(); }} />}
                  {!w.running && (
                    <div className="app-small-note" style={{ marginTop: 8 }}>{L("这个工作区已停止，点「启动」重新运行。", "This workspace is stopped. Start it again to bring it back.")}</div>
                  )}

                  <ConnectSummary name={w.name} installed={!!local?.tools?.cloudflared} />
                  <div className="app-setting-actions">
                    <ConnectEntry name={w.name} publicURL={w.public_url} onClick={() => setPublicTarget(w)} disabled={busy !== null} />
                    {w.running ? (
                      <button type="button" className="app-btn app-btn-quiet-danger" onClick={() => setStopTarget(w)} disabled={busy !== null}>
                        {stopping ? <><span className="app-spinner" />{L("正在停止…", "Stopping…")}</> : L("停止", "Stop")}
                      </button>
                    ) : (
                      <button type="button" className="app-btn app-btn-primary" onClick={() => void startLocal(w.name)} disabled={busy !== null}>
                        {starting ? <><span className="app-spinner" />{L("正在启动…", "Starting…")}</> : L("启动", "Start")}
                      </button>
                    )}
                  </div>
                </section>
              );
            })}

            {otherHubs.map((h) => (
              <section className="app-setting-card" key={h.id}>
                <div className="app-setting-head">
                  <HubFace name={h.name} id={h.id} size={32} />
                  <div className="titles">
                    <h3>{h.name}</h3>
                    <p className="mono">{host(h.url)}</p>
                  </div>
                  <button
                    type="button"
                    className="app-btn app-btn-plain"
                    onClick={() => openRename(h)}
                    aria-label={L("改名字和头像", "Name and face")}
                    title={L("改名字和头像", "Name and face")}
                  >
                    <Pencil />
                  </button>
                </div>

                <div className="app-setting-rows">
                  <div className="app-kv"><span className="app-kv-label">{L("地址", "Address")}</span><span className="app-kv-value mono clip" title={h.url}>{h.url}</span></div>
                  <div className="app-kv"><span className="app-kv-label">{L("版本", "Version")}</span><span className="app-kv-value">{h.hub_version ? ver(h.hub_version) : "—"}</span></div>
                  <div className="app-kv">
                    <span className="app-kv-label">{L("状态", "Status")}</span>
                    <span className="app-kv-value">
                      <span className={cn("app-status-text", !h.ok && "is-bad")}>
                        <span className={cn("dot", h.ok ? "working" : "offline")} />
                        {h.ok ? L("已连接", "Connected") : L("连不上", "Unreachable")}
                      </span>
                    </span>
                  </div>
                  <E2ERow hubId={h.id} ov={hubsOv?.find((o) => o.id === h.id)} onChanged={onRefresh} />
                  {h.ok && <BackupRow hubId={h.id} me={hubsOv?.find((o) => o.id === h.id)?.me} />}
                </div>
                {h.ok && <HubUpgrade hubId={h.id} version={h.hub_version} local={false} manages={!!hubsOv?.find((o) => o.id === h.id)?.me?.can_manage} latest={latest} onDone={onRefresh} />}

                <div className="app-setting-actions">
                  <button type="button" className="app-btn app-btn-quiet-danger" onClick={() => { setActionError(null); setRemoveTarget(h); }}>
                    {L("移除", "Remove")}
                  </button>
                </div>
              </section>
            ))}

            {hubs.length === 0 && localWs.length === 0 && (
              <div className="app-empty-note" style={{ marginTop: 8 }}>{L("还没有工作区。先连接一个，或者在这台电脑上启动一个。", "No workspaces yet. Connect one, or start one on this computer.")}</div>
            )}

            <div className="app-setting-add">
              <button type="button" className="app-setting-add-row" onClick={onAddHub}>
                <Plus />{L("添加工作区", "Add workspace")}
              </button>
              {localWs.length === 0 && (
                <button
                  type="button"
                  className="app-setting-add-row"
                  onClick={() => void startLocal()}
                  disabled={busy !== null}
                >
                  {busy === "start:" ? <><span className="app-spinner" />{L("正在启动…", "Starting…")}</> : <><Terminal />{L("在这台电脑上启动工作区", "Start a workspace on this computer")}</>}
                </button>
              )}
            </div>
            <div className="app-hint">
              {L("名称只在这个 App 里显示，不会改到工作区上。地址和令牌保存在这台电脑上。", "Names show only in this app and don’t change the workspace. Addresses and tokens are saved on this computer.")}
            </div>
          </>
        )}

        {section === "shortcuts" && <ShortcutsSection />}
        {section === "appearance" && (
          <>
            <section className="app-setting-card app-setting-lines">
              <div data-setting="theme" className="app-setting-line">
                <div className="app-setting-line-text">
                  <b>{L("外观", "Appearance")}</b>
                  <span>{L("跟随系统时，App 会随 macOS 的浅色/深色切换。", "With System, the app follows macOS light and dark mode.")}</span>
                </div>
                <div className="seg" role="tablist" aria-label={L("外观", "Appearance")}>
                  {THEMES.map((t) => (
                    <button
                      key={t.mode}
                      type="button"
                      role="tab"
                      aria-selected={theme === t.mode}
                      className={cn("seg-btn", theme === t.mode && "active")}
                      onClick={() => onTheme(t.mode)}
                    >
                      {t.label}
                    </button>
                  ))}
                </div>
              </div>
              <div data-setting="palette" className="app-setting-line app-setting-wrap">
                <div className="app-setting-line-text">
                  <b>{L("配色", "Colour theme")}</b>
                  <span>{L("每套配色都有浅色和深色，跟上面的外观一起用。也可以用 CSS 写自己的主题，像 VS Code 那样。",
                    "Each palette has a light and a dark side and works with Appearance above. You can also write your own theme in CSS, as in VS Code.")}</span>
                </div>
                <PalettePicker />
              </div>
              <div data-setting="ui-style" className="app-setting-line">
                <div className="app-setting-line-text">
                  <b>{L("界面风格", "Style")}</b>
                  <span>{L("清爽：列表和标题里不显示头像，没有聊天背景和走路的小蘑菇，界面更干净；功能都还在。马上生效，整个 App 都用这一种。",
                    "Clean: no faces in the lists and titles, no chat backgrounds or walking mushroom, a quieter window; everything still works. Applies at once, to the whole App.")}</span>
                </div>
                <div className="seg" role="tablist" aria-label={L("界面风格", "Style")}>
                  {([["standard", L("标准", "Standard")], ["clean", L("清爽", "Clean")]] as const).map(([v, label]) => (
                    <button key={v} type="button" role="tab" aria-selected={uiStyle === v}
                      className={cn("seg-btn", uiStyle === v && "active")} onClick={() => setUiStyle(v)}>
                      {label}
                    </button>
                  ))}
                </div>
              </div>
              <div data-setting="nav-entries" className="app-setting-line app-setting-wrap">
                <div className="app-setting-line-text">
                  <b>{L("侧栏显示", "Sidebar entries")}</b>
                  <span>{L("点一下隐藏或显示；藏起来的页面还在，搜索和链接照样能到。也可以在侧栏上右键某一项隐藏它。",
                    "Click to hide or show one; a hidden page is still there, reachable by search and links. You can also right-click an entry in the sidebar to hide it.")}</span>
                </div>
                <div className="nav-show-chips" role="group" aria-label={L("侧栏显示", "Sidebar entries")}>
                  {NAV_ENTRIES.map((e) => {
                    const on = !navHidden.has(e);
                    return (
                      <button key={e} type="button" className={cn("nav-show-chip", on && "is-on")} aria-pressed={on} onClick={() => setNavHidden(e, on)}>
                        {on ? <Check aria-hidden /> : null}{navEntryLabel(e)}
                      </button>
                    );
                  })}
                </div>
              </div>
              <div className="app-setting-line" data-setting="simple-mode">
                <div className="app-setting-line-text">
                  <b>{L("简单模式", "Simple mode")}</b>
                  <span>{L("一个人在这台电脑上用：只显示对话和 agent，工作区、成员、其他电脑这些先藏起来。关掉就是完整模式，什么都不会删。",
                    "One person on this computer: only conversations and agents show; workspaces, people and other computers are hidden. Turn it off for everything; nothing is removed.")}</span>
                </div>
                <button type="button" role="switch" aria-checked={simple} aria-label={simple ? L("关掉简单模式", "Turn simple mode off") : L("打开简单模式", "Turn simple mode on")}
                  title={simple ? L("关掉简单模式", "Turn simple mode off") : L("打开简单模式", "Turn simple mode on")}
                  className={cn("app-switch", simple && "is-on")} onClick={() => setSimpleMode(!simple)}><span className="app-switch-knob" /></button>
              </div>
              <div data-setting="text-size" className="app-setting-line">
                <div className="app-setting-line-text">
                  <b>{L("文字大小", "Text size")}</b>
                  <span>{L("整个窗口一起放大或缩小。", "Scales the whole window up or down.")}</span>
                </div>
                <div className="seg" role="tablist" aria-label={L("文字大小", "Text size")}>
                  {SIZES.map((t) => (
                    <button
                      key={t.size}
                      type="button"
                      role="tab"
                      aria-selected={textSize === t.size}
                      className={cn("seg-btn", textSize === t.size && "active")}
                      onClick={() => onTextSize(t.size)}
                    >
                      {t.label}
                    </button>
                  ))}
                </div>
              </div>
              <ReportsOnlyLine />
              <ChatBgLine />
              {info?.shell === "mac" && <IslandLine />}
              <div data-setting="language" className="app-setting-line">
                <div className="app-setting-line-text">
                  <b>{L("语言", "Language")} / Language</b>
                  <span>{L("跟随系统时，App 使用这台设备的语言偏好。", "With System, the app follows this device’s language preferences.")}</span>
                </div>
                <LanguageSelect value={langChoice} onChange={(choice) => { langSwitchSection = section; return onLangChoice(choice); }} />
              </div>
            </section>
          </>
        )}

        {section === "translate" && <TranslateSection />}
        {section === "agents" && <><ConversationImportSetting hubId={activeHubId || ""} onAdded={onRefresh} /><LocalAgentsSection /></>}
        {section === "voice" && <><VoiceSection />{(hubsOv || []).filter(h => h.ok && h.me).map(h => <AgentCallSettings key={h.id} hub={h} />)}</>}
        {section === "network" && <ProxySection hubsOv={hubsOv} />}
        {section === "apps" && <AppPermissionsSection hubs={hubs} />}
        {section === "about" && <AboutSection info={info} local={local} />}
        {section === "hubs" && simple && <MyDevices hubsOv={hubsOv} />}
        {section === "members" && <MembersSection hubsOv={hubsOv} onRefresh={onRefresh} />}
        {section === "audit" && <AuditSection hubsOv={hubsOv} />}
        {section === "storage" && (() => {
          const managed = hubs.filter((h) => h.ok && hubsOv?.find((o) => o.id === h.id)?.me?.can_manage);
          return managed.length
            ? managed.map((h) => <ProjectStorageSettings key={h.id} hub={h} />)
            : <div className="app-empty-note">{L("你不是任何工作区的所有者或管理员，这里没有能改的。", "You don't own or administer a workspace, so there is nothing to change here.")}</div>;
        })()}
        {section === "mcp" && (() => {
          const selected = activeHubId ? hubsOv?.find((hub) => hub.id === activeHubId) : hubsOv?.[0];
          return selected ? <ManagedMcp key={selected.id} hub={selected} localNodes={local?.machine_nodes} /> :
            <div className="app-empty-note">{L("请先连接工作区。", "Connect to a workspace first.")}</div>;
        })()}
        {section === "providers" && <ModelProvidersSection hubsOv={hubsOv} onRefresh={onRefresh} onOpenWorkspaces={() => setSection("hubs")} />}
      </div>

      <Modal
        open={!!renameTarget}
        onOpenChange={(o) => { if (!o && !renameSaving) setRenameTarget(null); }}
        title={L("工作区的名字和头像", "The workspace's name and face")}
        description={L("只在这台电脑的 App 里显示，升级后也会保留，不会改到工作区上。", "Saved on this computer across App upgrades; the shared workspace stays the same.")}
      >
        <div className="av-top">
          <HubFace name={renameValue || renameTarget?.name} id={renameTarget?.id} look={renameLook} size={56} />
          <div className="av-top-actions">
            <PictureButton onPicture={(pic) => setRenameLook({ ...renameLook, pic })} onError={setLookError} />
            {(renameLook.pic || renameLook.color !== undefined) && (
              <button type="button" className="app-btn app-btn-quiet" onClick={() => setRenameLook({})}>
                <RotateCcw />{L("用回原来的", "Back to the original")}
              </button>
            )}
          </div>
        </div>
        <div className="av-colors is-hub" role="radiogroup" aria-label={L("颜色", "Colour")}>
          {Array.from({ length: 8 }, (_, i) => {
            const on = !renameLook.pic && (renameLook.color ?? colorIndex(renameTarget?.id || "")) === i;
            return (
              <button key={i} type="button" role="radio" aria-checked={on} className={cn("av-color app-hub-avatar", `c${i}`, on && "is-on")}
                aria-label={L(E`颜色 ${i + 1}`, E`Colour ${i + 1}`)} onClick={() => setRenameLook({ color: i })}>
                {on && <Check />}
              </button>
            );
          })}
        </div>
        <ErrorText error={lookError} />
        <label className="app-field">
          <span className="app-field-label">{L("名称", "Name")}</span>
          <input
            className="app-input"
            value={renameValue}
            onChange={(e) => setRenameValue(e.target.value)}
            autoFocus
            placeholder={renameTarget?.name}
          />
        </label>
        <div className="app-modal-actions">
          <button type="button" className="app-btn" disabled={renameSaving} onClick={() => setRenameTarget(null)}>{L("取消", "Cancel")}</button>
          <button type="button" className="app-btn app-btn-primary" disabled={renameSaving} onClick={() => void saveRename()}>{renameSaving ? L("保存中…", "Saving…") : L("保存", "Save")}</button>
        </div>
      </Modal>

      <PublicAccessDialog
        open={!!publicTarget}
        onOpenChange={(o) => !o && setPublicTarget(null)}
        local={local}
        name={publicTarget?.name}
        // (stays open on its result: the address to copy; 完成 closes it)
        onDone={() => { void reloadLocal(); void onRefresh(); }}
      />

      <ConfirmDialog
        open={!!stopTarget}
        onOpenChange={(o) => !o && setStopTarget(null)}
        title={L("停止这个工作区？", "Stop this workspace?")}
        description={L("它会在这台电脑上停止运行。", "It will stop running on this computer.")}
        consequences={<p>{L("其他电脑会连不上它。数据和令牌都保留，重新开启即可恢复。", "Other machines won’t be able to reach it. Data and tokens are kept; start it again to bring it back.")}</p>}
        confirmLabel={L("停止", "Stop")}
        busy={busy === `stop:${stopTarget?.name || ""}`}
        error={actionError ? <ErrorText error={actionError} /> : undefined}
        onConfirm={() => void stopLocal()}
      />

      <ConfirmDialog
        open={!!removeTarget}
        onOpenChange={(o) => !o && setRemoveTarget(null)}
        title={removeTarget ? L(E`移除 ${removeTarget.name}？`, E`Remove ${removeTarget.name}?`) : L("移除工作区", "Remove Hub")}
        description={L("只会从这个 App 里移除。工作区本身和它上面的 agent 都不受影响，仍在照常运行。", "Removes it from this app only. The Hub and its agents aren’t affected and keep running.")}
        consequences={<p>{L("你将看不到这个工作区的 agent，之后只能凭 App 连接链接重新添加。", "You won’t see this Hub’s nodes. To add it back later, you’ll need its app link.")}</p>}
        confirmLabel={L("移除工作区", "Remove Hub")}
        busy={removing}
        error={actionError ? <ErrorText error={actionError} /> : undefined}
        onConfirm={() => void removeHub()}
      />
    </div>
  );
}

/** Reconfigure the local hub behind a public tunnel. */
export function PublicAccessDialog({ open, onOpenChange, local, name, onDone }: {
  open: boolean;
  onOpenChange: (open: boolean) => void;
  local: LocalState | null;
  /** which hub on this computer ("") for the default one */
  name?: string;
  onDone: () => void;
}) {
  const [choice, setChoice] = useState<TunnelChoice>(0);
  const [hostname, setHostname] = useState("");
  const [busy, setBusy] = useState(false);
  const [connectBusy, setConnectBusy] = useState(false);
  const [connectEnabled, setConnectEnabled] = useState(false);
  const [error, setError] = useState<unknown>(null);
  const [result, setResult] = useState<StartLocalHubResult | null>(null);

  const cf = !!local?.tools?.cloudflared;
  const [detectedTS, setDetectedTS] = useState<boolean | null>(null);
  const ts = detectedTS ?? !!local?.tools?.tailscale;

  useEffect(() => {
    if (!open) return;
    setChoice(0);
    setDetectedTS(null);
    setHostname("");
    setBusy(false);
    setError(null);
    setResult(null);
  // Installing the tool refreshes cf/ts after success; that refresh must not
  // reset the result panel while this same dialog is open.
  }, [open]);

  // The one-click way gets cloudflared itself; the others need their tool.
  const disabled = (i: TunnelChoice) =>
    i === 1 ? !cf : false;

  // Opening can take a minute or two (Funnel's certificate, a tunnel's
  // DNS): say how long, and let it be cancelled.
  const abort = useRef<AbortController | null>(null);
  const [since, setSince] = useState(0);
  const [, tick] = useState(0);
  useEffect(() => {
    if (!busy) return;
    const t = setInterval(() => tick((n) => n + 1), 1000);
    return () => clearInterval(t);
  }, [busy]);
  useEffect(() => () => abort.current?.abort(), []);
  const cancel = () => {
    abort.current?.abort();
    abort.current = null;
    setBusy(false);
  };

  const submit = async () => {
    setBusy(true);
    setError(null);
    setSince(Date.now());
    const ctl = new AbortController();
    abort.current = ctl;
    const which = name ? { name } : {};
    const input = choice === 1
      ? { tunnel: "cloudflare" as const, hostname: hostname.trim(), ...which }
      : choice === 2
        ? { tunnel: "tailscale" as const, ...which }
        : { tunnel: "cloudflare" as const, ...which };
    try {
      const response = await appApi.startLocalHub(input, ctl.signal);
      if (ctl.signal.aborted || abort.current !== ctl) return;
      const publicURL = typeof response.public_url === "string" ? response.public_url.trim() : "";
      let valid = false;
      try { const u = new URL(publicURL); valid = ["https:", "http:"].includes(u.protocol) && !!u.hostname && !u.username && !u.password && !u.hash; } catch { /* older backend can return an empty address */ }
      if (!valid) throw new Error(L("尚未拿到有效的公网地址。本机工作区仍在运行，请稍后重试。", "No valid public address was returned. The local workspace is still running; try again shortly."));
      setResult({ ...response, public_url: publicURL });
      onDone();
    } catch (e) {
      if (!ctl.signal.aborted) setError(e instanceof ApiError && e.code === "tunnel_not_ready"
        ? new Error(choice !== 2 ? connectWarning(e.reason) : L("公网连接尚未就绪，本机工作区仍在运行。请稍后重试；如果持续失败，可查看本机工作区日志。", "Public access is not ready. The workspace is still running on this computer. Try again shortly; if it keeps failing, check the local Hub log.")) : e);
    } finally {
      if (abort.current === ctl) {
        abort.current = null;
        setBusy(false);
      }
    }
  };

  const close = () => { cancel(); onOpenChange(false); };
  const waited = busy && since ? Math.floor((Date.now() - since) / 1000) : 0;

  return (
    <Modal
      open={open}
      onOpenChange={(o) => { if (!o) close(); }}
      title={L("开放到公网", "Open to the internet")}
      description={L("让不在同一局域网的电脑也能连上这台电脑上的工作区。", "Let machines outside your local network reach the Hub on this computer.")}
      className="pub-modal"
    >
      <ConnectAccess name={name} installed={cf} onChanged={onDone} onBusyChange={setConnectBusy} externalBusy={busy} onStateChange={setConnectEnabled} />
      {connectEnabled && <div className="app-modal-actions"><button className="app-btn" onClick={close}>{L("关闭", "Close")}</button></div>}
      {!connectEnabled && <details className="connect-alternatives">
      <summary>{L("其他方式", "Other ways")}</summary>
      <fieldset disabled={connectBusy} className="contents">
      {result ? (
        <>
          <div className="pub-done" data-testid="opened">
            <span className="pub-done-icon"><Check /></span>
            <span><b>{L("已开放到公网", "Open to the internet")}</b>
              <small>{L("别的电脑和同事现在可以用下面的地址连上这个工作区。", "Other computers and people can now reach this workspace at the address below.")}</small></span>
          </div>
          <div className="pub-links">
            <div className="pub-link"><span className="pub-link-label">{L("公网地址", "Public address")}</span>
              <code title={result.public_url}>{result.public_url}</code><CopyButton value={result.public_url} /></div>
            {result.join_url && (
              <div className="pub-link"><span className="pub-link-label">{L("入网链接", "Join link")}</span>
                <code title={result.join_url}>{result.join_url}</code><CopyButton value={result.join_url} /></div>
            )}
          </div>
          {(result.warnings || []).map((w) => (
            <div className="app-notice" key={w}>
              <AlertTriangle />
              <span>{w}</span>
            </div>
          ))}
          <div className="app-modal-actions">
            <button type="button" className="app-btn app-btn-primary" onClick={close}>{L("完成", "Done")}</button>
          </div>
        </>
      ) : (
        <>
          {busy ? (
            <div className="pub-progress" data-testid="opening">
              <div className="pub-progress-head">
                <span className="app-spinner" />
                <b>{choice === 2 ? L("正在用 Tailscale Funnel 开放…", "Opening with Tailscale Funnel…") : L("正在用 Cloudflare 开放…", "Opening with Cloudflare…")}</b>
                <span className="pub-progress-time">{L(E`${waited} 秒`, E`${waited}s`)}</span>
              </div>
              <div className="pub-bar" aria-hidden><i /></div>
              <ol className="pub-steps">
                {(choice === 2
                  ? [L("让 Tailscale 为这台电脑打开 Funnel", "Turn on Funnel for this computer"), L("第一次会申请 HTTPS 证书（可能要一两分钟）", "The first time, get an HTTPS certificate (a minute or two)"), L("拿到 xxx.ts.net 的公网地址", "Get the xxx.ts.net address")]
                  : [!cf ? L("下载 Cloudflare 的小工具 cloudflared（约 20 MB，只有第一次）", "Download Cloudflare's cloudflared (about 20 MB, only the first time)") : L("启动 cloudflared", "Start cloudflared"),
                    L("打通到 Cloudflare 的隧道", "Open the tunnel to Cloudflare"), L("拿到公网地址，并确认外面能连上", "Get the public address and check it is reachable")]
                ).map((t) => <li key={t}>{t}</li>)}
              </ol>
              <p className="app-small-note" data-testid="opening-wait">{choice === 2
                ? L("通常一两分钟。不想等可以「取消」，工作区照常在本机和局域网里能用。", "Usually a minute or two. Cancel if you would rather not wait: the workspace keeps working on this computer and its network.")
                : L("通常 10–60 秒。不想等可以「取消」，工作区照常在本机和局域网里能用。", "Usually 10–60 seconds. Cancel if you would rather not wait: the workspace keeps working on this computer and its network.")}</p>
            </div>
          ) : (
            <div className="pub-options" role="radiogroup" aria-label={L("怎么开放", "How")}>
              {TUNNELS.map((t, i) => {
                const off = disabled(i as TunnelChoice);
                const on = choice === i;
                return (
                  <label key={t.title} className={cn("app-choice pub-option", on && "is-on", off && "disabled")}>
                    <input type="radio" name="tunnel" className="app-sr-only" checked={on} disabled={off}
                      onChange={() => setChoice(i as TunnelChoice)} />
                    <span className="pub-option-text">
                      <span className="t">{t.title}<em className="pub-badge">{i === 0 ? L("临时地址", "Temporary address") : L("地址固定", "Fixed address")}</em></span>
                      <span className="d">{off || (i === 0 && !cf) || (i === 2 && !ts) ? t.missing : t.desc}</span>
                      {i === 1 && on && (
                        <input className="app-input mono pub-domain" value={hostname} onChange={(e) => setHostname(e.target.value)}
                          placeholder="hub.example.com" aria-label={L("域名", "Domain")} autoFocus />
                      )}
                    </span>
                    <span className="pub-check" aria-hidden>{on && <Check />}</span>
                  </label>
                );
              })}
            </div>
          )}
          {!busy && choice === 2 && (!ts || !!error) && <TailscaleSetup installed={ts} name={name}
            localURL={(local?.hubs || (local?.hub ? [local.hub] : [])).find(h => (h.name || "") === (name || ""))?.local_url}
            onError={setError}
            onCheck={async () => {
              const fresh = await appApi.local();
              const found = !!fresh.tools?.tailscale;
              setDetectedTS(found);
              setError(found ? null : new Error(L("还没找到 Tailscale。请完成安装后重试；如果刚安装完成，重新打开 myco 再检测。", "Tailscale was not found yet. Finish installation and try again; if just installed, reopen myco and check again.")));
            }} />}
          {error && choice === 2 && <div className="app-small-note">{L("Tailscale 这一步没成功，原因和办法在下面（来自 Tailscale）。常见的是：这台电脑上的 Tailscale 没启动或没登录、还没在 Tailscale 后台为这台设备打开 Funnel。", "Tailscale's step failed; why and what to do are below (from Tailscale). Usually: Tailscale is not running and signed in on this computer, or Funnel is not on for this device in the Tailscale admin console.")}</div>}
          <ErrorText error={error} />
          <div className="app-modal-actions">
            <button type="button" className="app-btn" onClick={busy ? cancel : close}>{L("取消", "Cancel")}</button>
            <button
              type="button"
              className="app-btn app-btn-primary"
              onClick={() => void submit()}
              disabled={busy || disabled(choice) || (choice === 2 && !ts) || (choice === 1 && !hostname.trim())}
            >
              {busy ? <><span className="app-spinner" />{L("正在开放…", "Opening…")}</> : <><Cloud />{L("开放", "Open")}</>}
            </button>
          </div>
        </>
      )}
      </fieldset></details>}
      {!connectEnabled && <div className="app-modal-actions"><button className="app-btn" onClick={close}>{L("关闭", "Close")}</button></div>}
    </Modal>
  );
}

/** The hub's end-to-end encryption: shown to everyone, changed by its owner. */
function E2ERow({ hubId, ov, onChanged }: { hubId: string; ov?: HubOverview; onChanged: () => Promise<void> }) {
  const [busy, setBusy] = useState(false);
  const [confirm, setConfirm] = useState<boolean | null>(null);
  const [error, setError] = useState<unknown>(null);
  if (!ov?.ok || !ov.me?.member) return null;
  const on = !!ov.e2e;
  const owner = ov.me.member.role === "owner";
  const apply = async (next: boolean) => {
    setBusy(true);
    setError(null);
    try {
      await appApi.setHubSettings(hubId, { e2e: next });
      setConfirm(null);
      await onChanged();
    } catch (e) {
      setError(e);
    } finally {
      setBusy(false);
    }
  };
  return (
    <>
      <div className="app-kv">
        <span className="app-kv-label">{L("端到端加密", "End-to-end encryption")}</span>
        <span className="app-kv-value">
          <span className="app-status-text">{on ? L("已开启", "On") : L("未开启", "Off")}</span>
          {owner && (
            <button type="button" className="app-link-btn" disabled={busy} onClick={() => setConfirm(!on)}>
              {on ? L("关闭", "Turn off") : L("开启", "Turn on")}
            </button>
          )}
        </span>
      </div>
      <Modal open={confirm !== null} onOpenChange={(o) => !busy && !o && setConfirm(null)}
        title={confirm ? L("开启端到端加密", "Turn on end-to-end encryption") : L("关闭端到端加密", "Turn off end-to-end encryption")}>
        <p className="app-modal-note">
          {confirm
            ? L("开启后，新消息和附件只有收发双方、以及双方 agent 的主人能读；工作区、管理员和其他成员都读不到。适合几个人共用的工作区。还没升级的 agent 会继续收发明文，并标为「未加密」。开启前的消息不会被加密。",
              "New messages and attachments can then be read only by the two sides and the people who own them; the Hub, its admins and other members cannot. Meant for Hubs shared by several people. Nodes that are not upgraded yet keep sending plain messages, marked “Unencrypted”. Earlier messages stay as they are.")
            : L("关闭后，新消息以明文保存在工作区上；已经加密的消息仍然只有当事人能读。",
              "New messages are then stored in plain text on the Hub; messages already encrypted stay readable only by the people involved.")}
        </p>
        <ErrorText error={error} />
        <div className="app-modal-actions">
          <button type="button" className="app-btn" onClick={() => setConfirm(null)} disabled={busy}>{L("取消", "Cancel")}</button>
          <button type="button" className="app-btn app-btn-primary" onClick={() => void apply(!!confirm)} disabled={busy}>
            {busy ? L("处理中…", "Working…") : confirm ? L("开启", "Turn on") : L("关闭", "Turn off")}
          </button>
        </div>
      </Modal>
    </>
  );
}

/** The notch's island (Mac app): on unless turned off here. */
function IslandLine() {
  const [on, setOn] = useState(() => { try { return localPreferences.getItem("myco-island") !== "off"; } catch { return true; } });
  const set = (v: boolean) => {
    setOn(v);
    try { localPreferences.setItem("myco-island", v ? "on" : "off"); } catch { /* not kept */ }
  };
  return (
    <div data-setting="island" className="app-setting-line">
      <div className="app-setting-line-text">
        <b>{L("灵动岛", "Notch island")}</b>
        <span>{L("有会话在跑时，屏幕顶部的刘海会长出一小截：小蘑菇在走，旁边是几个在跑；指上去看是谁在做什么。不喜欢可以关掉。", "While conversations run, the notch at the top of the screen grows a little: a walking mushroom and how many are at work; point at it to see who is doing what. Turn it off if you'd rather not.")}</span>
      </div>
      <div className="seg" role="tablist" aria-label={L("灵动岛", "Notch island")}>
        <button type="button" role="tab" aria-selected={on} className={cn("seg-btn", on && "active")} onClick={() => set(true)}>{L("开", "On")}</button>
        <button type="button" role="tab" aria-selected={!on} className={cn("seg-btn", !on && "active")} onClick={() => set(false)}>{L("关", "Off")}</button>
      </div>
    </div>
  );
}

/** 过程只看进度: runs in chats show only what agents reported. */
function ReportsOnlyLine() {
  const only = useReportsOnly();
  const opts: { on: boolean; label: string }[] = [
    { on: false, label: L("全部", "Everything") },
    { on: true, label: L("只看进度", "Progress only") },
  ];
  return (
    <div data-setting="steps" className="app-setting-line">
      <div className="app-setting-line-text">
        <b>{L("对话里的过程", "Steps in chats")}</b>
        <span>{L("只看进度时，只显示 agent 自己报的进度和计划，不显示它的思考和跑的命令；在不在干活照样看得到。",
          "With progress only, chats show what agents report and their plans, not their thinking or commands; whether they are at work still shows.")}</span>
      </div>
      <div className="seg" role="tablist" aria-label={L("对话里的过程", "Steps in chats")}>
        {opts.map((t) => (
          <button key={String(t.on)} type="button" role="tab" aria-selected={only === t.on}
            className={cn("seg-btn", only === t.on && "active")} onClick={() => setReportsOnly(t.on)}>
            {t.label}
          </button>
        ))}
      </div>
    </div>
  );
}

const SERVICES: { key: TranslateConfig["provider"]; label: string; note: string }[] = [
  { key: "deepl", label: "DeepL", get note() { return L("在 DeepL 官网申请 API 密钥，免费版每月 50 万字（密钥以 :fx 结尾）。", "An API key from DeepL; the free plan has 500,000 characters a month (its key ends in :fx)."); } },
  { key: "google", get label() { return L("Google 翻译", "Google Translate"); }, get note() { return L("Google Cloud 的 Translation API 密钥，按字数收费。", "A Google Cloud Translation API key, paid by the character."); } },
  { key: "openai", get label() { return L("OpenAI 兼容", "OpenAI-compatible"); }, get note() { return L("OpenAI、DeepSeek、OpenRouter 等兼容 OpenAI 接口的服务：填地址、模型和密钥。", "OpenAI, DeepSeek, OpenRouter and others with an OpenAI-style API: an address, a model and a key."); } },
];

/** Translating what agents write: on or off, and with which service. Keys
 *  go to the system keychain through the console and never come back. */
function TranslateSection() {
  const autoOn = useAutoTranslate();
  const [cfg, setCfg] = useState<TranslateConfig | null>(null);
  const [provider, setProvider] = useState<TranslateConfig["provider"]>("deepl");
  const isReady = useTranslateReady();
  const [baseUrl, setBaseUrl] = useState("");
  const [model, setModel] = useState("");
  const [key, setKey] = useState("");
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<unknown>(null);
  const [tried, setTried] = useState("");
  useEffect(() => {
    appApi.translateConfig().then((c) => {
      setCfg(c); setProvider(c.provider); setBaseUrl(c.base_url || ""); setModel(c.model || "");
    }, setError);
  }, []);
  const save = async (extra: { key?: string; clear_key?: boolean } = {}) => {
    setBusy(true); setError(null); setTried("");
    try {
      const c = await appApi.putTranslateConfig({ provider, base_url: provider === "openai" ? baseUrl.trim() : undefined, model: provider === "openai" ? model.trim() : undefined, ...extra });
      setCfg(c);
      setKey("");
      setTranslateReady(!!c.keys?.[c.provider]);
    } catch (e) { setError(e); } finally { setBusy(false); }
  };
  const tryIt = async () => {
    setBusy(true); setError(null); setTried("");
    try {
      const to = appTo();
      const r = await appApi.translate(to === "zh" ? "The tests pass and the release notes are ready." : "测试都过了，发布说明也写好了。", to);
      setTried(r.text);
    } catch (e) { setError(e); } finally { setBusy(false); }
  };
  const svc = SERVICES.find((x) => x.key === provider)!;
  const needsKey = true;
  const hasKey = !!cfg?.keys?.[provider];
  const dirty = !!cfg && (provider !== cfg.provider || (provider === "openai" && (baseUrl.trim() !== (cfg.base_url || "") || model.trim() !== (cfg.model || ""))));
  return (
    <>
      <section className="app-setting-card app-setting-lines">
        <div data-setting="translate" className="app-setting-line">
          <div className="app-setting-line-text">
            <b>{L("自动翻译", "Translate automatically")}</b>
            <span>{isReady
              ? L("agent 的回复和进展跟 App 的语言不一样时，自动翻成 App 的语言（每条下面能看原文）。打开后，这些消息会发给下面选的翻译服务。每条消息时间旁的「翻译」随时可以手动翻。",
                "When what an agent says is in another language, show it in the app's language (each with its original a click away). With this on, those messages are sent to the service below. 「Translate」 by any message's time works either way.")
              : L("先在下面选一个翻译服务，填好密钥并保存；之后消息时间旁才有「翻译」，这里也才会生效。",
                "First choose a service below and save its key; then messages get 「Translate」 and this takes effect.")}</span>
          </div>
          <div className="seg" role="tablist" aria-label={L("自动翻译", "Translate automatically")}>
            {[false, true].map((on) => (
              <button key={String(on)} type="button" role="tab" aria-selected={autoOn === on} className={cn("seg-btn", autoOn === on && "active")} onClick={() => setAutoTranslate(on)}>
                {on ? L("开", "On") : L("关", "Off")}
              </button>
            ))}
          </div>
        </div>
      </section>
      <h4 className="app-setting-group">{L("翻译服务", "Service")}</h4>
      <section className="app-setting-card app-setting-lines">
        <div className="app-setting-line tr-services">
          <div className="seg" role="tablist" aria-label={L("翻译服务", "Service")}>
            {SERVICES.map((x) => (
              <button key={x.key} type="button" role="tab" aria-selected={provider === x.key} className={cn("seg-btn", provider === x.key && "active")} onClick={() => { setProvider(x.key); setTried(""); setError(null); }}>
                {x.label}
              </button>
            ))}
          </div>
          <p className="tr-note">{svc.note}</p>
        </div>
        {provider === "openai" && (
          <div className="app-setting-line tr-fields">
            <label>{L("地址", "Address")}<input className="app-input mono" value={baseUrl} onChange={(e) => setBaseUrl(e.target.value)} placeholder="https://api.openai.com/v1" spellCheck={false} /></label>
            <label>{L("模型", "Model")}<input className="app-input mono" value={model} onChange={(e) => setModel(e.target.value)} placeholder="gpt-4o-mini" spellCheck={false} /></label>
          </div>
        )}
        {needsKey && (
          <div className="app-setting-line tr-fields">
            <label>{L("密钥", "Key")}
              <input className="app-input mono" type="password" value={key} onChange={(e) => setKey(e.target.value)} autoComplete="off" spellCheck={false}
                placeholder={hasKey ? L("已保存在系统钥匙串里（不显示）", "Kept in the system keychain (not shown)") : L("粘贴 API 密钥", "Paste the API key")} />
            </label>
            {hasKey && <button type="button" className="app-btn app-btn-quiet" disabled={busy} onClick={() => void save({ clear_key: true })}>{L("删掉密钥", "Remove the key")}</button>}
          </div>
        )}
        <div className="app-setting-line tr-actions">
          <button type="button" className="app-btn app-btn-primary" disabled={busy || (!dirty && !key.trim())} onClick={() => void save(key.trim() ? { key: key.trim() } : {})}>
            {L("保存", "Save")}
          </button>
          <button type="button" className="app-btn" disabled={busy || dirty || (needsKey && !hasKey)} onClick={() => void tryIt()}>{L("试一下", "Try it")}</button>
          {tried && <span className="tr-tried"><Check />{tried}</span>}
        </div>
        <ErrorText error={error} />
      </section>
    </>
  );
}

/** How the App reaches its workspaces, update checks, translation and
 *  voice services: the proxy in the environment or the system settings, none, or one
 *  set here (HTTP or SOCKS5; a password goes to the keychain). Addresses on
 *  this computer and the local network go direct. 「试一下」 tries the
 *  setting before it is saved, against a workspace's address. */
function ProxySection({ hubsOv }: { hubsOv?: HubOverview[] }) {
  const [cfg, setCfg] = useState<ProxySetting | null>(null);
  const [mode, setMode] = useState<ProxySetting["mode"]>("system");
  const [type, setType] = useState<NonNullable<ProxySetting["type"]>>("socks5");
  const [host, setHost] = useState("");
  const [port, setPort] = useState("");
  const [user, setUser] = useState("");
  const [password, setPassword] = useState("");
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<unknown>(null);
  const [tried, setTried] = useState<{ ok: boolean; text: string } | null>(null);
  const [saved, setSaved] = useState(false);
  const fill = (c: ProxySetting) => {
    setCfg(c); setMode(c.mode); setType(c.type || "socks5"); setHost(c.host || ""); setPort(c.port ? String(c.port) : ""); setUser(c.user || "");
  };
  useEffect(() => { appApi.proxy().then(fill, setError); }, []);
  const input = (): ProxyInput => mode === "manual"
    ? { mode, type, host: host.trim(), port: Number(port) || 0, user: user.trim(), ...(password ? { password } : {}) }
    : { mode };
  const dirty = !!cfg && (mode !== cfg.mode || (mode === "manual" && (type !== (cfg.type || "socks5") || host.trim() !== (cfg.host || "") || (Number(port) || 0) !== (cfg.port || 0) || user.trim() !== (cfg.user || "") || !!password)));
  const save = async (extra: { clear_password?: boolean } = {}) => {
    setBusy(true); setError(null); setTried(null); setSaved(false);
    try {
      fill(await appApi.putProxy({ ...input(), ...extra }));
      setPassword("");
      setSaved(true);
    } catch (e) { setError(e); } finally { setBusy(false); }
  };
  const reasons: Record<string, string> = {
    timeout: L("12 秒内没有回应", "No answer within 12 seconds"),
    refused: L("代理拒绝了连接：它在运行吗，端口对吗？", "The proxy refused the connection: is it running, on that port?"),
    not_found: L("找不到这个地址", "That address was not found"),
    auth: L("代理要用户名和密码，或者没接受填的这组", "The proxy wants a user name and password, or did not accept these"),
  };
  // (against the workspace you are on, else GitHub)
  const target = hubsOv?.find((h) => h.ok)?.id;
  const tryIt = async () => {
    setBusy(true); setError(null); setTried(null); setSaved(false);
    try {
      const hubUrl = target ? (await appApi.hubs().catch(() => [])).find((h) => h.id === target)?.url : undefined;
      const r = await appApi.testProxy({ ...input(), url: hubUrl });
      setTried(r.ok
        ? { ok: true, text: L(E`连通了，用时 ${r.ms} 毫秒`, E`Connected in ${r.ms} ms`) }
        : { ok: false, text: (r.reason && reasons[r.reason]) || r.error || L("连不上", "Could not connect") });
    } catch (e) { setError(e); } finally { setBusy(false); }
  };
  const modes: { key: ProxySetting["mode"]; label: string }[] = [
    { key: "system", label: L("跟系统环境", "From the environment") },
    { key: "none", label: L("不用代理", "No proxy") },
    { key: "manual", label: L("手动设置", "Set here") },
  ];
  return (
    <section className="app-setting-card app-setting-lines">
      <div data-setting="proxy" className="app-setting-line">
        <div className="app-setting-line-text">
          <b>{L("代理", "Proxy")}</b>
          <span>{L("App 连工作区、检查更新、翻译和语音服务时走的代理。这台电脑和局域网里的地址（比如本机的工作区）总是直连。",
            "The proxy the App uses to reach workspaces, update checks, translation and voice services. Addresses on this computer and the local network (a workspace here, say) are always reached directly.")}</span>
        </div>
      </div>
      <div className="app-setting-line tr-services">
        <div className="seg" role="tablist" aria-label={L("代理", "Proxy")}>
          {modes.map((x) => (
            <button key={x.key} type="button" role="tab" aria-selected={mode === x.key} className={cn("seg-btn", mode === x.key && "active")}
              onClick={() => { setMode(x.key); setTried(null); setSaved(false); setError(null); }}>{x.label}</button>
          ))}
        </div>
        <p className="tr-note">{mode === "system"
          ? L("用环境变量里的代理（HTTPS_PROXY、HTTP_PROXY、ALL_PROXY）；没有就用系统网络设置里的代理（Clash 等软件的「系统代理」），代理软件没在运行时直连。", "Uses the proxy in the environment (HTTPS_PROXY, HTTP_PROXY, ALL_PROXY), else the one in the system's network settings (a proxy app's \"system proxy\"); connects directly when that proxy app isn't running.")
          : mode === "none" ? L("所有连接都直连，不走任何代理。", "Every connection goes directly, through no proxy.")
          : L("比如 Clash、V2Ray 一类本地代理：SOCKS5 常见端口 1080 / 7891，HTTP 常见 7890 / 8080。", "Such as a local Clash or V2Ray: SOCKS5 is often on 1080 / 7891, HTTP on 7890 / 8080.")}</p>
      </div>
      {mode === "manual" && (
        <>
          <div className="app-setting-line tr-fields">
            <div className="tr-field">{L("类型", "Type")}
              <div className="seg seg-sm" role="tablist" aria-label={L("代理类型", "Proxy type")}>
                {(["socks5", "http", "https"] as const).map((t) => (
                  <button key={t} type="button" role="tab" aria-selected={type === t} className={cn("seg-btn", type === t && "active")} onClick={() => setType(t)}>
                    {t === "socks5" ? "SOCKS5" : t.toUpperCase()}
                  </button>
                ))}
              </div>
            </div>
          </div>
          <div className="app-setting-line tr-fields">
            <label>{L("地址", "Host")}<input className="app-input mono" value={host} onChange={(e) => setHost(e.target.value)} placeholder="127.0.0.1" spellCheck={false} autoComplete="off" /></label>
            <label>{L("端口", "Port")}<input className="app-input mono" value={port} onChange={(e) => setPort(e.target.value.replace(/[^0-9]/g, "").slice(0, 5))} placeholder={type === "socks5" ? "1080" : "7890"} inputMode="numeric" spellCheck={false} /></label>
          </div>
          <div className="app-setting-line tr-fields">
            <label>{L("用户名（可不填）", "User (optional)")}<input className="app-input mono" value={user} onChange={(e) => setUser(e.target.value)} spellCheck={false} autoComplete="off" /></label>
            <label>{L("密码（可不填）", "Password (optional)")}
              <input className="app-input mono" type="password" value={password} onChange={(e) => setPassword(e.target.value)} autoComplete="off" spellCheck={false}
                placeholder={cfg?.has_password ? L("已保存在系统钥匙串里（不显示）", "Kept in the system keychain (not shown)") : ""} />
            </label>
            {cfg?.has_password && <button type="button" className="app-btn app-btn-quiet" disabled={busy} onClick={() => void save({ clear_password: true })}>{L("删掉密码", "Remove the password")}</button>}
          </div>
        </>
      )}
      <div className="app-setting-line tr-actions">
        <button type="button" className="app-btn app-btn-primary" disabled={busy || !dirty} onClick={() => void save()}>{L("保存", "Save")}</button>
        {mode === "manual" && <button type="button" className="app-btn" disabled={busy || !host.trim() || !port} onClick={() => void tryIt()}>{L("试一下", "Try it")}</button>}
        {saved && !dirty && <span className="tr-tried"><Check />{L("已保存，马上生效", "Saved; in effect now")}</span>}
        {tried && <span className={cn("tr-tried", !tried.ok && "is-error")}>{tried.ok && <Check />}{tried.text}</span>}
      </div>
      <ErrorText error={error} />
    </section>
  );
}

/** Voice calls: the model the voice assistant talks with (by default the
 *  translation's OpenAI-compatible one) and the speech service it speaks
 *  with, one of those the backend lists (voice_sync.go). Keys go to the
 *  system keychain and are never shown. The settings are the person's: kept
 *  on the workspaces' hubs too, so their other devices have them. */
const OTHER = "\u0000other";

/** Voices by language: Chinese first, then English, then the rest in the list's order. */
function voiceGroups(voices: TTSVoice[]): [string, TTSVoice[]][] {
  const by = new Map<string, TTSVoice[]>();
  for (const v of voices) { const g = by.get(v.lang); if (g) g.push(v); else by.set(v.lang, [v]); }
  const first = ["zh", "en"];
  return [...by.entries()].sort((a, b) => {
    const i = first.indexOf(a[0]), j = first.indexOf(b[0]);
    return (i < 0 ? 9 : i) - (j < 0 ? 9 : j);
  });
}

const VOICE_LANGS: Record<string, [string, string]> = {
  zh: ["中文", "Chinese"], en: ["英语", "English"], ja: ["日语", "Japanese"], ko: ["韩语", "Korean"],
  es: ["西班牙语", "Spanish"], mx: ["西班牙语（墨西哥）", "Spanish (Mexico)"], pt: ["葡萄牙语（巴西）", "Portuguese (Brazil)"],
  fr: ["法语", "French"], de: ["德语", "German"], it: ["意大利语", "Italian"], ru: ["俄语", "Russian"],
  id: ["印尼语", "Indonesian"], ms: ["马来语", "Malay"], th: ["泰语", "Thai"], vi: ["越南语", "Vietnamese"],
  ar: ["阿拉伯语", "Arabic"], tl: ["菲律宾语", "Filipino"],
};
function voiceLangName(code: string): string {
  const n = VOICE_LANGS[code];
  return n ? L(n[0], n[1]) : code;
}

const DOUBAO: VoiceTTSProvider = { id: "doubao", name: "豆包语音", name_en: "Doubao Speech", default_speaker: "zh_male_wennuanahu_uranus_bigtts", has_key: false };

function VoiceSection() {
  const [info, setInfo] = useState<VoiceInfo | null>(null);
  const [baseUrl, setBaseUrl] = useState("");
  const [model, setModel] = useState("");
  const [llmKey, setLlmKey] = useState("");
  const [provider, setProvider] = useState("doubao");
  const [ttsModel, setTtsModel] = useState("");
  const [ttsRegion, setTtsRegion] = useState("mainland");
  const [preset, setPreset] = useState("custom");
  const [speaker, setSpeaker] = useState("");
  const [rate, setRate] = useState(0);
  const [callRecognition, setCallRecognition] = useState<"system" | "doubao">("system");
  const [recognition, setRecognition] = useState<"doubao" | "system">("system");
  const [words, setWords] = useState("");
  const [ttsKey, setTtsKey] = useState("");
  const [asrKey, setAsrKey] = useState("");
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<unknown>(null);
  const [saved, setSaved] = useState(false);
  // Typing a voice ID (one not on the list, like a cloned voice).
  const [typing, setTyping] = useState(false);
  const [trying, setTrying] = useState(false);
  const audio = useRef<HTMLAudioElement | null>(null);
  const load = (v: VoiceInfo) => {
    setInfo(v);
    setBaseUrl(v.config.llm_base_url || ""); setModel(v.config.llm_model || "");
    const pid = v.config.tts_provider || "doubao";
    setProvider(pid);
    setPreset(voicePresetForURL(v.config.llm_base_url || ""));
    setTtsModel(v.config.tts_model || ""); setTtsRegion(v.config.tts_region || "mainland");
    const sp = v.config.tts_speaker || "";
    setSpeaker(sp); setRate(v.config.tts_rate || 0);
    setCallRecognition(v.config.call_recognition === "doubao" ? "doubao" : "system");
    setRecognition(v.config.input_recognition === "doubao" ? "doubao" : "system");
    setWords((v.config.words || []).join("\n"));
    const list = v.tts_providers?.find((p) => p.id === pid)?.voices || [];
    setTyping(!!sp && list.length > 0 && !list.some((x) => x.id === sp));
  };
  useEffect(() => () => { audio.current?.pause(); }, []);
  const tryVoice = async () => {
    setTrying(true); setError(null);
    try {
      const wav = await appApi.previewVoice({ tts_provider: provider, tts_speaker: speaker.trim(), tts_rate: rate, tts_model: ttsModel, tts_region: ttsRegion, lang: lang(), ...(ttsKey.trim() ? { tts_key: ttsKey.trim() } : {}) });
      audio.current?.pause();
      const url = URL.createObjectURL(wav);
      const a = new Audio(url);
      a.onended = () => URL.revokeObjectURL(url);
      audio.current = a;
      await a.play();
    } catch (e) { setError(e); } finally { setTrying(false); }
  };
  useEffect(() => {
    let off = false;
    // What this computer has, at once; then what another device may have
    // changed since (the hubs keep the settings).
    appApi.voice().then((v) => {
      if (off) return;
      load(v);
      appApi.voiceSync().then((n) => { if (!off) { load(n); window.dispatchEvent(new Event("myco-voice-changed")); } }, () => undefined);
    }, setError);
    return () => { off = true; };
  }, []);
  const save = async (extra: { clear_llm_key?: boolean; clear_tts_key?: boolean; clear_asr_key?: boolean; share?: boolean; polish?: boolean } = {}) => {
    setBusy(true); setError(null); setSaved(false);
    try {
      const v = await appApi.putVoiceConfig({
        llm_base_url: baseUrl.trim(), llm_model: model.trim(), tts_provider: provider, tts_speaker: speaker.trim(), tts_rate: rate, tts_model: ttsModel, tts_region: ttsRegion,
        input_recognition: recognition, call_recognition: callRecognition,
        ...(asrKey.trim() ? { asr_key: asrKey.trim() } : {}),
        words: words.split("\n").map((w) => w.trim()).filter(Boolean),
        ...(llmKey.trim() ? { llm_key: llmKey.trim() } : baseUrl.trim() !== (info?.config.llm_base_url || "") ? { clear_llm_key: true } : {}), ...(ttsKey.trim() ? { tts_key: ttsKey.trim() } : {}), ...extra,
      });
      load(v); setLlmKey(""); setTtsKey(""); setAsrKey(""); setSaved(true);
      window.dispatchEvent(new Event("myco-voice-changed")); // the chats' round buttons
    } catch (e) { setError(e); } finally { setBusy(false); }
  };
  if (!info) return <ErrorText error={error} />;
  const providers = info.tts_providers?.length ? info.tts_providers : [DOUBAO];
  const svc = providers.find((p) => p.id === provider) || providers[0];
  const voices = svc.voices || [];
  // The voice on the list, or the default one when none is set.
  const chosen = speaker.trim() || svc.default_speaker || "";
  const svcName = L(svc.name, svc.name_en);
  const svcHelp = L(svc.help || "", svc.help_en || svc.help || "");
  // The key shown as kept is the chosen service's.
  const hasTtsKey = info.tts_providers ? svc.has_key : info.has_tts_key;
  const share = info.share !== false;
  const polish = info.config.polish !== false;
  const sync = info.sync || [];
  const behind = sync.filter((h) => h.state === "unsupported");
  const away = sync.filter((h) => h.state === "unreachable");
  const kept = sync.filter((h) => h.state === "synced");
  return (
    <>
      <section className="app-setting-card app-setting-lines">
        <div data-setting="voice-chat" className="app-setting-line">
          <div className="app-setting-line-text">
            <b>{L("和 agent 语音聊天", "Voice chat with an agent")}</b>
            <span>{info.available
              ? L("配好下面的模型和语音合成后，对话里输入框空着时，右边的圆按钮就是语音聊天：像给这个 agent 本人打电话。要它做的事它直接接下（有活就补充，空着就是新任务），做完了或有问题要问你，它挑空档告诉你；你一开口它就停下来听。录音不保存。",
                "Once the model and the speech service below are set up, the round button beside an empty box starts a voice chat: a call with that agent itself. It takes on what you ask (added to its task at work, or a new task), and tells you in a pause when it is done or has a question; it stops as soon as you speak. No recordings are kept.")
              : L("语音聊天目前只在 Mac 版 App 和手机 App 里有。这里的设置会同步过去。", "Voice chat is in the Mac app and the phone app for now. What is set here is shared with them.")}</span>
          </div>
        </div>
      </section>
      <h4 className="app-setting-group">{L("语音输入", "Voice input")}</h4>
      <section className="app-setting-card app-setting-lines">
        <div className="app-setting-line tr-fields" data-setting="voice-recognition">
          <label>{L("语音输入识别", "Speech recognition")}
            <select className="app-select-field" data-testid="voice-recognition" value={recognition} disabled={busy}
              onChange={(e) => { setRecognition(e.target.value as typeof recognition); setSaved(false); }}>
              <option value="system">{L("系统", "System")}</option>
              <option value="doubao">{L("豆包", "Doubao")}</option>
            </select>
          </label>
        </div>
        <div className="app-setting-line tr-fields" data-setting="voice-call-recognition">
          <label>{L("通话语音识别", "Call speech recognition")}
            <select className="app-select-field" data-testid="voice-call-recognition" value={callRecognition} disabled={busy}
              onChange={(e) => { setCallRecognition(e.target.value as typeof callRecognition); setSaved(false); }}>
              <option value="system">{L("系统", "System")}</option>
              <option value="doubao">{L("豆包", "Doubao")}</option>
            </select>
          </label>
        </div>
        <div className="app-setting-line"><p className="tr-note">{L("通话默认使用系统识别。选择豆包后，通话声音会发送给豆包；静音会停止上传。通话识别使用下面同一份识别密钥。", "Calls use system recognition by default. Choosing Doubao sends call audio to Doubao; muting stops upload. Calls use the same recognition key below.")}</p></div>
        {(recognition === "doubao" || callRecognition === "doubao") && <>
          <div className="app-setting-line tr-fields" data-setting="voice-asr-key">
            <label>{L("识别密钥", "Recognition key")}
              <input className="app-input mono" data-testid="voice-asr-key" type="password" value={asrKey} disabled={busy}
                onChange={(e) => { setAsrKey(e.target.value); setSaved(false); }} autoComplete="off" spellCheck={false}
                placeholder={info.has_asr_key ? L("已保存在系统钥匙串里（不显示）", "Kept in the system keychain (not shown)") : L("粘贴 API 密钥", "Paste the API key")} />
            </label>
            <button type="button" className="app-btn app-btn-primary" data-testid="voice-asr-save" disabled={busy} onClick={() => void save()}>{L("保存", "Save")}</button>
            {info.has_asr_key && <button type="button" className="app-btn app-btn-quiet" data-testid="voice-asr-clear" disabled={busy} onClick={() => { setAsrKey(""); void save({ clear_asr_key: true }); }}>{L("删掉密钥", "Remove the key")}</button>}
          </div>
          {!info.has_asr_key && info.has_asr_fallback_key && <div className="app-setting-line" data-testid="voice-asr-fallback"><p className="tr-note">{L(
            "未单独填写，使用「语音合成 › 豆包语音」的密钥。",
            "No separate key is saved; using the key from Speech › Doubao Speech.")}</p></div>}
          <div className="app-setting-line"><p className="tr-note">{L(
            "在火山引擎开通「豆包流式语音识别」，将该密钥粘贴到这里。不单独填写时使用豆包语音合成的密钥；语音合成不会使用识别密钥。",
            "Enable Doubao streaming speech recognition in Volcengine and paste its key here. Leave it empty to use the Doubao synthesis key; synthesis never uses the recognition key.")}</p></div>
        </>}
        <div className="app-setting-line"><p className="tr-note">{L(
          "听写和通话分别选择识别方式，默认均为系统。豆包缺少密钥、启动失败或连接中断时会提示并改用系统识别。Windows 语音输入使用系统识别。录音不保存。",
          "Dictation and calls have separate recognition choices, both defaulting to System. A missing Doubao key, startup failure or lost connection switches to system recognition with a notice. Windows dictation uses system recognition. No recordings are saved.")}</p></div>
      </section>
      <h4 className="app-setting-group">{L("语音用的模型", "The voice's model")}</h4>
      <section className="app-setting-card app-setting-lines">
        <div className="app-setting-line">
          <p className="tr-note">{L("任意 OpenAI 兼容接口（OpenAI、DeepSeek、豆包、OpenRouter…）。选反应快的模型，它不用很聪明：它只替 agent 在电话里开口，真正的活还是 agent 在自己的会话里做。不填就用「翻译」里配好的那个。",
            "Any OpenAI-compatible API (OpenAI, DeepSeek, Doubao, OpenRouter…). Pick a fast model; it need not be clever: it only speaks for the agent on the call, while the agent does the real work in its own session. Left empty, the one set up under Translation is used.")}</p>
        </div>
        <div className="app-setting-line tr-fields">
          <label>{L("模型服务", "Model service")}
            <select className="app-select-field" data-testid="voice-model-preset" value={preset} onChange={(e) => {
              const id = e.target.value; const next = applyVoicePreset(id, baseUrl, model);
              setPreset(id); setBaseUrl(next.base); setModel(next.model); setLlmKey(""); setSaved(false);
            }}>
              {voiceModelPresets.map((p) => <option key={p.id} value={p.id}>{p.name}</option>)}
              <option value="custom">{L("自定义", "Custom")}</option>
            </select>
          </label>
          <datalist id="voice-model-suggestions">{voiceModelPresets.find((p) => p.id === preset)?.models.map((m) => <option key={m} value={m} />)}</datalist>
        </div>
        <div className="app-setting-line tr-fields">
          <label>{L("地址", "Address")}<input className="app-input mono" value={baseUrl} onChange={(e) => { setBaseUrl(e.target.value); setPreset(voicePresetForURL(e.target.value)); }} placeholder="https://api.deepseek.com/v1" spellCheck={false} /></label>
          <label>{L("模型", "Model")}<input className="app-input mono" list="voice-model-suggestions" value={model} onChange={(e) => setModel(e.target.value)} placeholder="deepseek-chat" spellCheck={false} /></label>
        </div>
        <div className="app-setting-line tr-fields">
          <label>{L("密钥", "Key")}
            <input className="app-input mono" type="password" value={llmKey} onChange={(e) => setLlmKey(e.target.value)} autoComplete="off" spellCheck={false}
              placeholder={info.has_llm_key && baseUrl.trim() === (info.config.llm_base_url || "") ? L("已保存在系统钥匙串里（不显示）", "Kept in the system keychain (not shown)") : L("粘贴 API 密钥", "Paste the API key")} />
          </label>
          {info.has_llm_key && <button type="button" className="app-btn app-btn-quiet" disabled={busy} onClick={() => void save({ clear_llm_key: true })}>{L("删掉密钥", "Remove the key")}</button>}
        </div>
      </section>
      <h4 className="app-setting-group">{L("语音合成", "Speech")}</h4>
      <section className="app-setting-card app-setting-lines">
        <div className="app-setting-line tr-services">
          <div className="seg vs-services" role="tablist" aria-label={L("语音合成服务", "Speech service")}>
            {providers.map((p) => (
              <button key={p.id} type="button" role="tab" aria-selected={svc.id === p.id} className={cn("seg-btn", svc.id === p.id && "active")}
                onClick={() => { setProvider(p.id); setTtsModel(""); setTtsKey(""); setSpeaker(""); setTyping(false); setSaved(false); setError(null); }}>
                {L(p.name, p.name_en)}
              </button>
            ))}
          </div>
          <p className="tr-note">{svcHelp || L("它把 agent 在电话里的话说出来。", "It says the agent's words out loud on the call.")}</p>
        </div>
        {provider !== "doubao" && <div className="app-setting-line tr-fields">
          <label>{L("模型", "Model")}<select className="app-select-field" data-testid="voice-tts-model" value={ttsModel || (provider === "minimax" ? "speech-02-turbo" : "gpt-4o-mini-tts")} onChange={(e) => { setTtsModel(e.target.value); setSaved(false); }}>
            {(provider === "minimax" ? ["speech-02-turbo", "speech-02-hd"] : ["gpt-4o-mini-tts", "tts-1", "tts-1-hd"]).map((m) => <option key={m} value={m}>{m}</option>)}
          </select></label>
          {provider === "minimax" && <label>{L("服务地区", "Service region")}<select className="app-select-field" data-testid="voice-tts-region" value={ttsRegion} onChange={(e) => { setTtsRegion(e.target.value); setSaved(false); }}>
            <option value="mainland">{L("中国大陆", "Mainland China")}</option>
            <option value="international">{L("国际", "International")}</option>
          </select></label>}
        </div>}
        <div className="app-setting-line tr-fields">
          {voices.length > 0 && (
            <label className="vs-voice">{L("音色", "Voice")}
              <select className="app-select-field" data-testid="voice-speaker" value={typing ? OTHER : chosen}
                onChange={(e) => { const other = e.target.value === OTHER; setTyping(other); setSpeaker(other ? "" : e.target.value); setSaved(false); }}>
                {voiceGroups(voices).map(([lg, vs]) => (
                  <optgroup key={lg} label={voiceLangName(lg)}>
                    {vs.map((v) => <option key={v.id} value={v.id}>{L(v.name, v.name_en || v.name)} · {v.gender === "female" ? L("女", "female") : L("男", "male")}</option>)}
                  </optgroup>
                ))}
                <option value={OTHER}>{L("其他（填音色 ID）", "Other (type a voice ID)")}</option>
              </select>
            </label>
          )}
          {(typing || voices.length === 0) && (
            <label>{voices.length ? L("音色 ID", "Voice ID") : L("音色", "Voice")}
              <input className="app-input mono" value={speaker} onChange={(e) => setSpeaker(e.target.value)} placeholder={voices.length && provider === "doubao" ? "S_…" : svc.default_speaker || ""} spellCheck={false} />
            </label>
          )}
          <label className="vs-rate">{L("语速", "Speed")}
            <input className="app-input" type="number" min={-50} max={100} step={5} value={rate} onChange={(e) => setRate(Number(e.target.value) || 0)} />
          </label>
          <button type="button" className="app-btn" data-testid="voice-try" disabled={trying || (!hasTtsKey && !ttsKey.trim()) || (typing && !speaker.trim())}
            title={!hasTtsKey && !ttsKey.trim() ? L("先填 API Key", "Type the API key first") : undefined} onClick={() => void tryVoice()}>
            {trying ? L("合成中…", "Speaking…") : L("试听", "Try it")}
          </button>
        </div>
        <div className="app-setting-line tr-fields">
          <label>{L("API Key", "API key")}
            <input className="app-input mono" type="password" value={ttsKey} onChange={(e) => setTtsKey(e.target.value)} autoComplete="off" spellCheck={false}
              placeholder={hasTtsKey ? L("已保存在系统钥匙串里（不显示）", "Kept in the system keychain (not shown)") : L(E`粘贴${svcName}的 API Key`, E`Paste the ${svcName} API key`)} />
          </label>
          {hasTtsKey && <button type="button" className="app-btn app-btn-quiet" disabled={busy} onClick={() => void save({ clear_tts_key: true })}>{L("删掉密钥", "Remove the key")}</button>}
        </div>
        <div className="app-setting-line tr-actions">
          <button type="button" className="app-btn app-btn-primary" disabled={busy} onClick={() => void save()}>{L("保存", "Save")}</button>
          {saved && <span className="tr-tried"><Check />{L("已保存", "Saved")}</span>}
        </div>
        <ErrorText error={error} />
      </section>
      <h4 className="app-setting-group">{L("要听准的词", "Words to hear right")}</h4>
      <section className="app-setting-card app-setting-lines" data-setting="voice-words">
        <div className="app-setting-line">
          <p className="tr-note">{L("语音聊天和语音输入都会留意这些词，听成别的也会改回来。agent、项目和成员的名字，还有 Claude、Codex、GitHub 这些常用词已经自动加上了。一行一个；常被听错的写成「Claude = 克劳德, CLOU」（常用词不会被当成别名，免得改错你的话）。",
            "Voice chat and dictation listen for these words, and fix them when they are heard as something else. The names of agents, projects and members, and common words such as Claude, Codex and GitHub, are already included. One per line; for one often misheard, write \"Claude = CLOU, Claud\" (everyday words are not taken as aliases, so nothing you mean is changed).")}</p>
        </div>
        <div className="app-setting-line">
          <textarea className="app-input mono vs-words" rows={4} value={words} onChange={(e) => { setWords(e.target.value); setSaved(false); }} spellCheck={false}
            aria-label={L("要听准的词", "Words to hear right")} placeholder={L("Kettu\n前端小王\nClaude = 克劳德, CLOU", "Kettu\nFrontend Wang\nClaude = CLOU, Claud")} />
        </div>
        <div className="app-setting-line tr-actions">
          <button type="button" className="app-btn app-btn-primary" disabled={busy} onClick={() => void save()}>{L("保存", "Save")}</button>
          {saved && <span className="tr-tried"><Check />{L("已保存", "Saved")}</span>}
        </div>
        <div data-setting="voice-polish" className="app-setting-line">
          <div className="app-setting-line-text">
            <b>{L("用模型纠正听错的名字", "Fix misheard names with the model")}</b>
            <span>{L("说完的话照常立刻出来、照常发送；上面的模型在后台把听错的名字（只限这些词）改过来，标「已纠正」，可以撤回。两秒内没结果就保持原样。会把识别出的文字发给这个模型。",
              "What you said comes out and is sent at once, as usual; the model above then fixes names it misheard (only these words) in the background, marked Corrected, with Undo. With no answer within two seconds it stays as heard. The recognized text goes to that model.")}</span>
          </div>
          <div className="seg" role="tablist" aria-label={L("用模型纠正听错的名字", "Fix misheard names with the model")}>
            {[false, true].map((on) => (
              <button key={String(on)} type="button" role="tab" aria-selected={polish === on} disabled={busy} className={cn("seg-btn", polish === on && "active")} onClick={() => { if (polish !== on) void save({ polish: on }); }}>
                {on ? L("开", "On") : L("关", "Off")}
              </button>
            ))}
          </div>
        </div>
      </section>
      <h4 className="app-setting-group">{L("多设备同步", "On your other devices")}</h4>
      <section className="app-setting-card app-setting-lines">
        <div data-setting="voice-keep" className="app-setting-line">
          <div className="app-setting-line-text">
            <b>{L("把这些设置存到工作区", "Keep these settings on the workspaces")}</b>
            <span>{L("打开后，上面的设置和密钥存在你连着的工作区（Hub）里，你的手机和别的电脑不用再填一遍；哪台设备后改的算数。密钥只给你自己的设备，但 Hub 所在机器的管理员读得到它的数据库：不是你自己的 Hub，介意就关掉。",
              "With this on, the settings above and their keys are kept on the workspaces (hubs) you are signed in to, so your phone and other computers need not be set up again; the device that changed them last wins. The keys are handed only to your own devices, but whoever administers a hub's machine can read its database: turn this off for a hub that is not yours, if that matters.")}</span>
            {share && sync.length > 0 && (
              <span className="vs-sync" data-testid="voice-sync">
                {kept.length > 0 && L(E`已存到：${kept.map((h) => h.name).join("、")}。`, E`Kept on: ${kept.map((h) => h.name).join(", ")}. `)}
                {behind.length > 0 && L(E`${behind.map((h) => h.name).join("、")} 的 Hub 版本太旧，还不能存，升级它的 myco 就可以。`, E`${behind.map((h) => h.name).join(", ")}: the hub is too old to keep them; update its myco. `)}
                {away.length > 0 && L(E`${away.map((h) => h.name).join("、")} 现在连不上，下次再试。`, E`${away.map((h) => h.name).join(", ")}: not reachable now; tried again next time.`)}
              </span>
            )}
          </div>
          <div className="seg" role="tablist" aria-label={L("把这些设置存到工作区", "Keep these settings on the workspaces")}>
            {[false, true].map((on) => (
              <button key={String(on)} type="button" role="tab" aria-selected={share === on} disabled={busy} className={cn("seg-btn", share === on && "active")} onClick={() => { if (share !== on) void save({ share: on }); }}>
                {on ? L("开", "On") : L("关", "Off")}
              </button>
            ))}
          </div>
        </div>
      </section>
    </>
  );
}

/** 聊天背景: the default for every conversation (each can have its own). */
function ChatBgLine() {
  const [open, setOpen] = useState(false);
  return (
    <div className="app-setting-line" data-setting="chat-bg">
      <div className="app-setting-line-text">
        <b>{L("聊天背景", "Chat background")}</b>
        <span>{L("所有对话默认用的背景，只在这台电脑上。单个对话在它顶栏的「⋯」里换。", "The background every conversation uses, on this computer only. Change one conversation's in its header's ⋯.")}</span>
      </div>
      <button type="button" className="app-btn" onClick={() => setOpen(true)}>{L("选择…", "Choose…")}</button>
      <ChatBgDialog open={open} onClose={() => setOpen(false)} />
    </div>
  );
}


/** What pages may use of this computer (myco.os), as the person allowed it
 *  in the App's dialogs: kept ("always"), for this run, refused; each can be
 *  taken back (the page asks again next time). */
function AppPermissionsSection({ hubs }: { hubs: Hub[] }) {
  const [rows, setRows] = useState<OsGrantRow[] | null>(null);
  const [error, setError] = useState<unknown>(null);
  const load = useCallback(() => { appApi.osGrants().then(setRows, (e) => { setError(e); setRows([]); }); }, []);
  useEffect(load, [load]);
  const hubName = (id: string) => hubs.find((h) => h.id === id)?.name || "";
  const revoke = (r: OsGrantRow, group = "") => { appApi.osRevoke(r.hub, r.page, group).then(load, setError); };
  if (!rows) return <section className="app-setting-card"><div className="app-empty-note">{L("正在读取…", "Loading…")}</div></section>;
  return (
    <section className="app-setting-card app-setting-lines" data-setting="app-permissions">
      {error ? <ErrorText error={error} /> : null}
      {!rows.length && <div className="app-empty-note">{L("还没有应用用过这台电脑。应用第一次要读文件、录音、联网这些时，App 会先问你。", "No app has used this computer yet. The first time one wants to read files, record, use the network and the like, the App asks you.")}</div>}
      {rows.map((r) => {
        const items: { key: string; group: string; host?: string; note: string; denied?: boolean }[] = [
          ...(r.always || []).map((g) => ({ key: `a${g}`, group: g, note: L("始终允许，以后不再问", "Always allowed: not asked again") })),
          ...(r.once || []).filter((g) => !(r.always || []).includes(g)).map((g) => ({ key: `o${g}`, group: g, note: L("这次允许，App 关掉就失效", "This time, until the App quits") })),
          ...(r.hosts || []).map((h) => ({ key: `h${h}`, group: "network", host: h, note: L("允许", "Allowed") })),
          ...(r.denied || []).map((g) => ({ key: `d${g}`, group: g, note: L("不允许", "Refused"), denied: true })),
        ];
        return (
          <div key={`${r.hub}/${r.page}`} className="app-perm-page">
            <div className="app-setting-line">
              <div className="app-setting-line-text">
                <b>{r.name || r.page}</b>
                <span>{[hubName(r.hub), r.page].filter(Boolean).join(" · ")}</span>
              </div>
              <button type="button" className="app-btn app-btn-small" onClick={() => revoke(r)}>{L("全部收回", "Take all back")}</button>
            </div>
            {items.map((it) => {
              const w = osWant(it.group, it.host);
              return (
                <div key={it.key} className="app-setting-line app-perm-item">
                  <div className="app-setting-line-text">
                    <b>{L(w.zh, w.en)}</b>
                    <span>{it.note}</span>
                  </div>
                  <button type="button" className="app-btn app-btn-small" onClick={() => revoke(r, it.group)}
                    title={L("收回以后，这个应用下次要用时会再问你", "Once taken back, the app asks you again next time")}>
                    {it.denied ? L("不再拒绝", "Stop refusing") : L("收回", "Take back")}
                  </button>
                </div>
              );
            })}
          </div>
        );
      })}
    </section>
  );
}
