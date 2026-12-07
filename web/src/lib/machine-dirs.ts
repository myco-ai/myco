import type { Machine, Whoami } from "@/api";
import { E, L } from "@/lib/i18n";

/** Console transport input. The machine-node fallback only accepts add. */
export interface MachineDirsInput { add?: string[]; remove?: string[]; here?: boolean }

/** Administrators cannot expand another person's computer scope, and an
 *  owner an administrator assigned can't either until the computer confirms
 *  them (`unconfirmed`). */
export function ownsMachineFolders(viewer: Whoami | undefined, ownerId?: string, unconfirmed?: boolean): boolean {
  if (unconfirmed) return false;
  const member = viewer?.member;
  if (member) return ownerId === member.id || (!ownerId && member.role === "owner");
  return !!viewer?.admin && (!ownerId || ownerId === viewer.effective_member_id);
}

/** The viewer is the owner the workspace names for this computer, but the
 *  computer has not confirmed them: owner-only changes from another
 *  computer wait for `myco machine owner confirm` there. */
export function awaitsOwnerConfirmation(viewer: Whoami | undefined, m: Pick<Machine, "owner_id" | "owner_unconfirmed">): boolean {
  if (!m.owner_unconfirmed || !m.owner_id) return false;
  const member = viewer?.member;
  return member ? member.id === m.owner_id : !!viewer?.admin && viewer.effective_member_id === m.owner_id;
}

/** What the person at that computer runs to confirm its owner. */
export function confirmOwnerHint(m: Pick<Machine, "name" | "owner_id">): string {
  const cmd = `myco machine owner confirm --owner ${m.owner_id ?? ""}`;
  return L(E`「${m.name}」还没确认你是它的主人，确认之前不能从这里允许文件夹或改设置。请在那台电脑上运行：${cmd}`,
    E`“${m.name}” hasn't confirmed you as its owner, so you can't allow folders or change its settings from here yet. On that computer, run: ${cmd}`);
}
