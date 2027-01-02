import { useImeGuard } from "@/app/useImeGuard";
import { useId, useLayoutEffect, useRef, useState } from "react";
import { L } from "@/lib/i18n";
import { Markdown } from "@/app/Markdown";
import { cn } from "@/lib/utils";

/*
 * A longer text that is read as Markdown (a prompt, a note): a box to write
 * it in and a preview of how it reads, as in GitHub's comment box. Enter on
 * a list line starts the next item (an empty one ends the list), Tab
 * indents, and ⌘/Ctrl+Enter submits when the form has somewhere to go.
 */
export function MarkdownField({ label, value, onChange, placeholder, rows = 8, disabled, maxLength, onSubmit, testId }: {
  label: string;
  value: string;
  onChange: (value: string) => void;
  placeholder?: string;
  rows?: number;
  disabled?: boolean;
  maxLength?: number;
  /** ⌘/Ctrl+Enter */
  onSubmit?: () => void;
  testId?: string;
}) {
  const [preview, setPreview] = useState(false);
  const [height, setHeight] = useState(0);
  const box = useRef<HTMLTextAreaElement>(null);
  const { ignoreKeyDown, ...imeHandlers } = useImeGuard();
  const id = useId();
  const show = (on: boolean) => {
    if (on && box.current) setHeight(box.current.offsetHeight);
    setPreview(on);
    if (!on) requestAnimationFrame(() => box.current?.focus());
  };
  // Where the caret goes once a replaced value is in (the fallback below).
  const pendingCaret = useRef<number | null>(null);
  useLayoutEffect(() => {
    const el = box.current, at = pendingCaret.current;
    if (el && at !== null) { el.selectionStart = el.selectionEnd = at; pendingCaret.current = null; }
  });
  /** Replace [from, to) with text and put the caret at caret. As typing
   *  (so ⌘Z undoes it and the caret moves before the next key), else by
   *  setting the value. */
  const edit = (el: HTMLTextAreaElement, from: number, to: number, text: string, caret: number) => {
    const next = el.value.slice(0, from) + text + el.value.slice(to);
    if (maxLength && next.length > maxLength) return;
    el.setSelectionRange(from, to);
    // eslint-disable-next-line @typescript-eslint/no-deprecated -- the one way to edit a textarea that keeps its undo history
    if (document.execCommand(text ? "insertText" : "delete", false, text) && el.value === next) {
      el.selectionStart = el.selectionEnd = caret;
      return;
    }
    pendingCaret.current = caret;
    onChange(next);
  };
  const onKeyDown = (e: React.KeyboardEvent<HTMLTextAreaElement>) => {
    if (ignoreKeyDown(e)) return;
    const el = e.currentTarget;
    if (e.key === "Enter" && (e.metaKey || e.ctrlKey)) {
      if (onSubmit) { e.preventDefault(); onSubmit(); }
      return;
    }
    const { selectionStart: s, selectionEnd: t, value: v } = el;
    const lineStart = v.lastIndexOf("\n", s - 1) + 1;
    if (e.key === "Enter" && !e.shiftKey && !e.altKey && s === t) {
      const line = v.slice(lineStart, s);
      const m = /^(\s*)([-*+]|(\d+)([.)]))(\s+)(\[[ xX~-]\]\s+)?/.exec(line);
      if (!m) return;
      e.preventDefault();
      if (m[0].length === line.length && v.slice(s, v.indexOf("\n", s) < 0 ? v.length : v.indexOf("\n", s)).trim() === "") {
        // An empty item ends the list.
        edit(el, lineStart, s, "", lineStart);
        return;
      }
      const marker = m[3] ? `${Number(m[3]) + 1}${m[4]}` : m[2];
      const next = `\n${m[1]}${marker}${m[5]}${m[6] ? "[ ] " : ""}`;
      edit(el, s, t, next, s + next.length);
      return;
    }
    if (e.key === "Tab" && s === t) {
      const line = v.slice(lineStart, s);
      if (e.shiftKey) {
        const lead = /^ {1,2}/.exec(v.slice(lineStart))?.[0].length || 0;
        if (!lead) return;
        e.preventDefault();
        edit(el, lineStart, lineStart + lead, "", s - lead);
      } else if (/^\s*([-*+]|\d+[.)])\s/.test(line)) {
        e.preventDefault();
        edit(el, lineStart, lineStart, "  ", s + 2);
      }
    }
  };
  return (
    <div className="app-field md-field" data-testid={testId}>
      <div className="md-field-head">
        <label className="app-field-label" htmlFor={id}>{label}</label>
        <div className="seg seg-sm" role="tablist" aria-label={label}>
          <button type="button" role="tab" aria-selected={!preview} className={cn("seg-btn", !preview && "active")} onClick={() => show(false)}>{L("编辑", "Write")}</button>
          <button type="button" role="tab" aria-selected={preview} className={cn("seg-btn", preview && "active")} onClick={() => show(true)}>{L("预览", "Preview")}</button>
        </div>
      </div>
      {preview
        ? <div className="md-field-preview" style={height ? { minHeight: height } : undefined} data-testid={testId && `${testId}-preview`}>
          {value.trim() ? <Markdown text={value} zoom={false} /> : <p className="app-empty-note">{L("还没有内容。", "Nothing to preview yet.")}</p>}
        </div>
        : <textarea ref={box} id={id} className="app-input md-field-input" rows={rows} value={value} placeholder={placeholder}
          disabled={disabled} maxLength={maxLength} spellCheck={false} onChange={(e) => onChange(e.target.value)} {...imeHandlers} onKeyDown={onKeyDown} />}
      <div className="md-field-foot">
        <span>{L("支持 Markdown：# 标题、- 列表、- [ ] 待办", "Markdown: # heading, - list, - [ ] to-do")}</span>
        {maxLength && value.length > maxLength * 0.8 && <span className={cn(value.length >= maxLength && "is-bad")}>{value.length}/{maxLength}</span>}
      </div>
    </div>
  );
}
