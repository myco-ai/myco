import { L, E } from "@/lib/i18n";
import { cn } from "@/lib/utils";
import { describe, localZone, nextRun, soonLabel, toCron, weekChips, type Every } from "@/app/schedule";

export type ScheduleDraft = { mode: Every["kind"]; hour: number; minute: number; day: number; hours: number; cron: string };

/** Retain the other mode's fields when switching, just as automation editing does. */
export function createScheduleDraft(e: Every, previous: ScheduleDraft = { mode: "weekdays", hour: 9, minute: 0, day: 1, hours: 2, cron: "0 9 * * 1-5" }): ScheduleDraft {
  if (e.kind === "cron") return { ...previous, mode: e.kind, cron: e.cron };
  return { ...previous, mode: e.kind, minute: e.minute, cron: toCron(e), ...(e.kind === "hours" ? { hours: e.every } : { hour: e.hour }), ...(e.kind === "weekly" ? { day: e.day } : {}) };
}
export function scheduleEvery(d: ScheduleDraft): Every {
  return d.mode === "daily" ? { kind: "daily", hour: d.hour, minute: d.minute }
    : d.mode === "weekdays" ? { kind: "weekdays", hour: d.hour, minute: d.minute }
      : d.mode === "weekly" ? { kind: "weekly", day: d.day, hour: d.hour, minute: d.minute }
        : d.mode === "hours" ? { kind: "hours", every: d.hours, minute: d.minute }
          : { kind: "cron", cron: d.cron };
}
const modes = () => [
  { mode: "daily", label: L("每天", "Daily") },
  { mode: "weekdays", label: L("工作日", "Weekdays") },
  { mode: "weekly", label: L("每周", "Weekly") },
  { mode: "hours", label: L("每隔几小时", "Hourly") },
  { mode: "cron", label: L("自定义", "Custom") },
] as const;
const pad = (n: number) => String(n).padStart(2, "0");

/** Common schedule controls; advanced automation editing also allows custom cron. */
export function ScheduleEditor({ value, onChange, tz, now, disabled = false, allowCustom = true }: {
  value: ScheduleDraft; onChange: (value: ScheduleDraft) => void; tz: string; now: number; disabled?: boolean; allowCustom?: boolean;
}) {
  const { mode, hour, minute, day, hours, cron } = value;
  const busy = disabled;
  const setMode = (mode: ScheduleDraft["mode"]) => onChange({ ...value, mode });
  const setDay = (day: number) => onChange({ ...value, day });
  const setHours = (hours: number) => onChange({ ...value, hours });
  const setHour = (hour: number) => onChange({ ...value, hour });
  const setMinute = (minute: number) => onChange({ ...value, minute });
  const setCron = (cron: string) => onChange({ ...value, cron });
  const every = scheduleEvery(value);
  const next = tz === localZone() ? nextRun(every, new Date(now)) : null;
  const minutes = [...new Set([0, 5, 10, 15, 20, 25, 30, 35, 40, 45, 50, 55, minute])].sort((x, y) => x - y);
  return (
    <div className="au-sched">
      <div className="seg seg-sm seg-fill" role="radiogroup" aria-label={L("多久一次", "How often")}>
        {modes().filter((m) => allowCustom || m.mode !== "cron").map((m) => (
          <button key={m.mode} type="button" role="radio" aria-checked={mode === m.mode} className={cn("seg-btn", mode === m.mode && "active")}
            onClick={() => setMode(m.mode)} disabled={busy}>{m.label}</button>
        ))}
      </div>
      {mode === "weekly" && (
        <div className="au-chips" role="radiogroup" aria-label={L("星期几", "Which day")}>
          {weekChips().map((d) => (
            <button key={d.day} type="button" role="radio" aria-checked={day === d.day} className={cn("au-chip", day === d.day && "is-on")}
              onClick={() => setDay(d.day)} disabled={busy}>{d.label}</button>
          ))}
        </div>
      )}
      {mode === "hours" && (
        <div className="au-chips" role="radiogroup" aria-label={L("隔几小时", "How many hours")}>
          {[1, 2, 3, 4, 6, 8, 12].map((n) => (
            <button key={n} type="button" role="radio" aria-checked={hours === n} className={cn("au-chip", hours === n && "is-on")}
              onClick={() => setHours(n)} disabled={busy}>{L(E`${n} 小时`, E`${n} h`)}</button>
          ))}
        </div>
      )}
      {mode === "cron" ? (
        allowCustom && <input className="app-input mono au-cron" value={cron} onChange={(e) => setCron(e.target.value)} placeholder="0 9 * * 1-5" disabled={busy} aria-label="cron" />
      ) : (
        <div className="au-time">
          <span>{mode === "hours" ? L("在每个整点后第", "At minute") : L("几点", "At")}</span>
          {mode !== "hours" && (
            <select className="app-select-field" value={hour} onChange={(e) => setHour(+e.target.value)} disabled={busy} aria-label={L("几点", "Hour")}>
              {Array.from({ length: 24 }, (_, h) => <option key={h} value={h}>{pad(h)}</option>)}
            </select>
          )}
          {mode !== "hours" && <span>:</span>}
          <select className="app-select-field" value={minute} onChange={(e) => setMinute(+e.target.value)} disabled={busy} aria-label={L("几分", "Minute")}>
            {minutes.map((m) => <option key={m} value={m}>{pad(m)}</option>)}
          </select>
          {mode === "hours" && <span>{L("分", "")}</span>}
        </div>
      )}
      <div className="au-summary">
        {describe(toCron(every))}
        <span>{L(E`${tz} 时间`, E`${tz} time`)}</span>
        {next && <span>{L(E`下次 ${soonLabel(next, new Date(now))}`, E`next ${soonLabel(next, new Date(now))}`)}</span>}
      </div>
    </div>
  );
}
