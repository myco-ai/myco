import { useEffect, useState, type ReactNode } from "react";
import { CopyButton } from "@/app/copy";
import { errorDetail } from "@/app/dialogs";
import { cn } from "@/lib/utils";
import { L } from "@/lib/i18n";

/** A problem on a computer's page, said for people: what happened (title),
 *  why or what it means (one sentence), and the action that gets past it
 *  (upgrade, confirm, go back, retry). The raw error stays one click away
 *  under 详细信息, with its request id, to copy. */
export function ProblemCard({ icon, title, text, children, actions, error, tone = "warn", compact, testid }: {
  icon: ReactNode; title: string; text?: ReactNode; children?: ReactNode; actions?: ReactNode;
  error?: unknown; tone?: "warn" | "info" | "bad"; compact?: boolean; testid?: string;
}) {
  const [open, setOpen] = useState(false);
  useEffect(() => setOpen(false), [error]);
  const detail = error ? errorDetail(error) : "";
  return (
    <div className={cn("problem", `is-${tone}`, compact && "is-compact")} role="status" data-testid={testid ?? "problem"}>
      <span className="problem-icon" aria-hidden>{icon}</span>
      <div className="problem-main">
        <b className="problem-title">{title}</b>
        {text && <p className="problem-text">{text}</p>}
        {children}
        {(actions || detail) && (
          <div className="problem-actions">
            {actions}
            {detail && <button type="button" className="problem-more" aria-expanded={open} onClick={() => setOpen((o) => !o)}>{open ? L("收起", "Hide") : L("详细信息", "Details")}</button>}
          </div>
        )}
        {open && detail && <div className="problem-detail"><pre className="mono">{detail}</pre><CopyButton value={detail} /></div>}
      </div>
    </div>
  );
}
