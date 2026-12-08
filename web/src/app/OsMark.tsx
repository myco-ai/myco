import type { Machine } from "@/api";
import type { MachineSystem } from "@/appapi";

import { osInfo } from "@/app/nodes";
import { OS_LOGOS, type OsLogo } from "@/app/osLogos";
import { cn } from "@/lib/utils";

// A computer's system logo (macOS, Windows, Linux and its distribution),
// in the same quiet tile as other icons. Distributions come from what the
// computer reported (os-release); unknown ones show Tux, and systems the
// App cannot tell keep the plain icon.

// os-release IDs (and ID_LIKE words) to logo keys.
const DISTRO: Record<string, string> = {
  ubuntu: "ubuntu", debian: "debian", fedora: "fedora", arch: "archlinux", archarm: "archlinux",
  centos: "centos", alpine: "alpinelinux", opensuse: "opensuse", "opensuse-leap": "opensuse",
  "opensuse-tumbleweed": "opensuse", sles: "opensuse", suse: "opensuse", rhel: "redhat",
  raspbian: "raspberrypi", nixos: "nixos", manjaro: "manjaro", "manjaro-arm": "manjaro",
  linuxmint: "linuxmint", rocky: "rockylinux", kali: "kalilinux", gentoo: "gentoo",
  almalinux: "almalinux", pop: "popos", elementary: "elementary",
};

/** The logo key for a Linux distribution, by its ID, then ID_LIKE. */
export function distroLogo(sys?: MachineSystem | null): string {
  if (!sys) return "linux";
  for (const id of [sys.id || "", ...(sys.id_like || "").split(/\s+/)]) {
    if (DISTRO[id]) return DISTRO[id];
  }
  return "linux";
}

/** What to call a computer's system: "Ubuntu 24.04 · WSL", "macOS". */
export function osLabel(m: Machine, sys?: MachineSystem | null): string {
  if (m.os !== "linux" || !sys) return osInfo(m.os).label;
  const name = sys.name ? sys.name.replace(/\s+(GNU\/Linux|LTS)\b/g, "").replace(/\s*\(.*\)$/, "") : "";
  const base = name && !/^linux$/i.test(name) ? name : "Linux";
  return sys.wsl ? `${base} · WSL` : base;
}

// Brand colours too dark to read on a dark tile draw in the text colour there.
function dim(hex: string): boolean {
  const c = [0, 2, 4].map((i) => parseInt(hex.slice(i, i + 2), 16) / 255)
    .map((v) => (v <= 0.03928 ? v / 12.92 : ((v + 0.055) / 1.055) ** 2.4));
  return 0.2126 * c[0] + 0.7152 * c[1] + 0.0722 * c[2] < 0.06;
}

export function OsMark({ machine, system, small }: { machine: Machine; system?: MachineSystem | null; small?: boolean }) {
  const key = machine.os === "darwin" ? "apple" : machine.os === "windows" ? "windows" : machine.os === "linux" ? distroLogo(system) : "";
  const logo: OsLogo | undefined = key ? OS_LOGOS[key] : undefined;
  const title = osLabel(machine, system);
  if (!logo) {
    const Icon = osInfo(machine.os).icon;
    return <span className={cn("tp-icon", small && "is-small")} title={title}><Icon /></span>;
  }
  // Black marks (Apple) and Tux follow the text colour; others keep theirs.
  const ink = key === "apple" || key === "linux" || logo.hex === "000000" ? undefined : `#${logo.hex}`;
  return (
    <span className={cn("tp-icon os-mark", small && "is-small", ink && dim(logo.hex) && "is-dim")} title={title} data-os={key}>
      <svg viewBox="0 0 24 24" role="img" aria-label={logo.title} style={ink ? { color: ink } : undefined}><path fill="currentColor" d={logo.d} /></svg>
      {system?.wsl && <span className="os-mark-wsl" aria-label="WSL" title="WSL"><svg viewBox="0 0 24 24"><path fill="currentColor" d={OS_LOGOS.windows.d} /></svg></span>}
    </span>
  );
}
