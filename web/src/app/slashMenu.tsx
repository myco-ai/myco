import { useEffect, useRef, useState } from "react";
import type { LucideIcon } from "lucide-react";
import { L } from "@/lib/i18n";
import { cn } from "@/lib/utils";

/*
 * Commands typed into a chat's box: "/" at its start opens a menu above it
 * (as Claude Code and Slack do), narrowed as you type, ↑↓ to move, Enter or
 * Tab to run, Esc to leave it. What it lists is what the chat's ⋯ menu
 * holds and a little more; a command runs and the "/…" goes from the box.
 * Nothing matching: no menu, and Enter sends the text as it is.
 */
export type SlashCommand = {
  /** what follows "/" (English, lower case) */
  key: string;
  label: string;
  /** a word more, beside it */
  hint?: string;
  icon?: LucideIcon;
  /** more ways to find it (pinyin, Chinese) */
  aliases?: string[];
  run: () => void;
};

/** The text after "/" when the box holds only a command being typed. */
export function slashQuery(text: string): string | null {
  const m = /^\/([^\s/]*)$/.exec(text);
  return m ? m[1].toLowerCase() : null;
}

export function matchSlash(commands: SlashCommand[], q: string): SlashCommand[] {
  if (!q) return commands;
  const starts = (s: string) => s.toLowerCase().startsWith(q);
  return commands.filter((c) => starts(c.key) || c.label.toLowerCase().includes(q) || (c.aliases || []).some(starts));
}

export function useSlashMenu(commands: SlashCommand[], text: string, clear: () => void) {
  const q = slashQuery(text);
  const items = q === null ? [] : matchSlash(commands, q);
  const [active, setActive] = useState(0);
  // Esc leaves the menu for this text (typing on opens it again).
  const [dismissed, setDismissed] = useState<string | null>(null);
  useEffect(() => { setActive(0); }, [q]);
  useEffect(() => { if (dismissed !== null && text !== dismissed) setDismissed(null); }, [text, dismissed]);
  const open = items.length > 0 && dismissed !== text;
  const at = Math.min(active, Math.max(0, items.length - 1));
  const run = (c: SlashCommand) => { clear(); c.run(); };
  const listRef = useRef<HTMLDivElement>(null);
  useEffect(() => {
    listRef.current?.querySelector<HTMLElement>(`[data-index="${at}"]`)?.scrollIntoView({ block: "nearest" });
  }, [at, open]);

  /** Handles the key when the menu is open; true when it did. */
  const onKeyDown = (e: React.KeyboardEvent): boolean => {
    if (!open || e.nativeEvent.isComposing) return false;
    if (e.key === "ArrowDown" || e.key === "ArrowUp") {
      e.preventDefault();
      const n = items.length;
      setActive((a) => (Math.min(a, n - 1) + (e.key === "ArrowDown" ? 1 : n - 1)) % n);
      return true;
    }
    if ((e.key === "Enter" && !e.shiftKey) || e.key === "Tab") {
      e.preventDefault();
      run(items[at]);
      return true;
    }
    if (e.key === "Escape") {
      e.preventDefault();
      e.stopPropagation();
      setDismissed(text);
      return true;
    }
    return false;
  };

  const menu = open ? (
    <div ref={listRef} className="slash-menu" role="listbox" aria-label={L("命令", "Commands")} data-testid="slash-menu"
      onMouseDown={(e) => e.preventDefault()}>
      {items.map((c, i) => {
        const Icon = c.icon;
        return (
          <div key={c.key} role="option" aria-selected={i === at} data-index={i} className={cn("slash-item", i === at && "is-active")}
            onMouseEnter={() => setActive(i)} onClick={(e) => { e.stopPropagation(); run(c); }}>
            {Icon ? <Icon className="slash-icon" aria-hidden /> : <span className="slash-icon" aria-hidden />}
            <span className="slash-label">{c.label}</span>
            {c.hint && <span className="slash-hint">{c.hint}</span>}
            <span className="slash-key">/{c.key}</span>
          </div>
        );
      })}
    </div>
  ) : null;

  return { open, onKeyDown, menu };
}
