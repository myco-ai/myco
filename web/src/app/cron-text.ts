import { L, E } from "@/lib/i18n";

// (whole phrases, one per day, so each language words them its own way)
const weekly = (d: number, at: string): string => {
  switch (d) {
    case 0: return L(E`每周日 ${at}`, E`Sundays at ${at}`);
    case 1: return L(E`每周一 ${at}`, E`Mondays at ${at}`);
    case 2: return L(E`每周二 ${at}`, E`Tuesdays at ${at}`);
    case 3: return L(E`每周三 ${at}`, E`Wednesdays at ${at}`);
    case 4: return L(E`每周四 ${at}`, E`Thursdays at ${at}`);
    case 5: return L(E`每周五 ${at}`, E`Fridays at ${at}`);
    default: return L(E`每周六 ${at}`, E`Saturdays at ${at}`);
  }
};

const pad = (n: number) => String(n).padStart(2, "0");

/**
 * A 5-field cron in words, for the common shapes a page proposes ("30 18 * * *"
 * → "Every day at 18:30", "0 10 * * 0" → "Sundays at 10:00", "0 9 * * 1-5" →
 * "Weekdays at 09:00"). Anything else comes back as the cron itself.
 */
export function cronText(cron: string, tz = ""): string {
  const f = cron.trim().split(/\s+/);
  const zone = tz ? ` (${tz})` : "";
  if (f.length !== 5) return cron;
  const [min, hour, dom, mon, dow] = f;
  if (!/^\d+$/.test(min) || !/^\d+$/.test(hour) || dom !== "*" || mon !== "*") return cron;
  const m = Number(min), h = Number(hour);
  if (m > 59 || h > 23) return cron;
  const at = `${pad(h)}:${pad(m)}`;
  if (dow === "*") return L(E`每天 ${at}`, E`Every day at ${at}`) + zone;
  if (dow === "1-5") return L(E`工作日 ${at}`, E`Weekdays at ${at}`) + zone;
  if (/^[0-7]$/.test(dow)) {
    return weekly(Number(dow) % 7, at) + zone;
  }
  return cron;
}
