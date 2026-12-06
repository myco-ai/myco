import type { Whoami } from "@/api";

/** Console transport input. The machine-node fallback only accepts add. */
export interface MachineDirsInput { add?: string[]; remove?: string[]; here?: boolean }

/** Administrators cannot expand another person's computer scope. */
export function ownsMachineFolders(viewer: Whoami | undefined, ownerId?: string): boolean {
  const member = viewer?.member;
  if (member) return ownerId === member.id || (!ownerId && member.role === "owner");
  return !!viewer?.admin && (!ownerId || ownerId === viewer.effective_member_id);
}
