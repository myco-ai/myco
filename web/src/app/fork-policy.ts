import type { AgentRow } from "@/app/types";
import { canManage, isInbox, machineOfRow } from "@/app/nodes";
import { L, E } from "@/lib/i18n";

const spawnable = new Set(["claude", "codex", "pi", "kiro", "cursor", "gemini", "opencode", "qoder", "qwen", "kimi", "goose", "copilot", "auggie", "codebuddy", "kilo", "cline", "grok", "antigravity", "atomcode"]);

/** One rule for every copy entry point. Unavailable actions stay discoverable. */
export function forkEntry(row: AgentRow | undefined): { show: boolean; why?: string } {
  const a = row?.st.agent;
  if (!row || !a) return { show: false };
  const no = (why: string) => ({ show: true, why });
  const cli = a.binding.harness || "";
  if (isInbox(a) || cli.endsWith("-cloud")) return no(L("云端或收件箱会话不能复制", "Cloud and inbox-only sessions cannot be copied"));
  if (["exec", "shell", "machine"].includes(cli)) return no(L("终端和电脑没有可复制的对话", "Terminals and computers have no conversation to copy"));
  if (!spawnable.has(cli)) return no(L("这个会话没有可复制的启动配置", "This session has no launch configuration for a copy"));
  if (!a.binding.session_id || a.binding.session_id.startsWith("new:")) return no(L("先发一条消息，再复制这个会话", "Send its first message before making a copy"));
  if (!a.binding.workdir) return no(L("缺少原会话的文件夹", "The original session's folder is missing"));
  const features = a.runtime?.features || [];
  if (features.includes("fork_unsupported")) return no(L("当前接入方式不支持复制会话", "This connection cannot copy sessions"));
  // Existing Claude/Codex runners already know native fork. Other CLIs need
  // positive runtime evidence, not a guess based on the program's name.
  if (cli !== "claude" && cli !== "codex" && !features.includes("fork")) {
    return no(features.includes("fork_pending")
      ? L("运行一次会话后确认复制支持", "Run this session once to check copy support")
      : L("在电脑上更新 myco 后确认复制支持", "Update myco on that computer to check copy support"));
  }
  const machine = machineOfRow(row);
  if (!machine) return no(L("还不知道它在哪台电脑上", "Its computer is not known yet"));
  if (!canManage(row.hub, machine.owner_id)) return no(L("只有那台电脑的主人能在上面开会话", "Only that computer's owner can start sessions on it"));
  if (!machine.online) return no(L(E`「${machine.name}」不在线`, E`“${machine.name}” is away`));
  if (!machine.can_spawn) return no(L(E`「${machine.name}」现在开不了新会话`, E`“${machine.name}” cannot start sessions now`));
  return { show: true };
}
