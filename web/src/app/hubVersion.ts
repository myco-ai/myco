/** Whether a hub's version is at least want ("0.19.2"). Unknown is older. */
export function hubAtLeast(version: string | undefined, want: string): boolean {
  if (!version) return false;
  const a = version.replace(/^v/i, "").split(/[.+-]/).map((x) => Number.parseInt(x, 10) || 0);
  const b = want.split(".").map((x) => Number.parseInt(x, 10) || 0);
  for (let i = 0; i < Math.max(a.length, b.length); i++) {
    const x = a[i] ?? 0;
    const y = b[i] ?? 0;
    if (x !== y) return x > y;
  }
  return true;
}

/** Confirm the restarted workspace itself reports the requested version.
 * An accepted upgrade request alone is not evidence that it has upgraded.
 * Read failures during download/restart consume the same bounded wait.
 */
export async function waitForHubVersion(
  want: string,
  readVersion: () => Promise<string | undefined>,
  sleep: (ms: number) => Promise<void> = (ms) => new Promise((resolve) => setTimeout(resolve, ms)),
  signal?: AbortSignal,
): Promise<boolean> {
  const target = want.replace(/^v/i, "");
  if (!target) return false;
  for (let attempt = 0; attempt < 100; attempt++) {
    if (signal?.aborted) return false;
    await sleep(3000);
    if (signal?.aborted) return false;
    const version = await readVersion().catch(() => undefined);
    if (version && hubAtLeast(version, target)) return true;
  }
  return false;
}

/** Whether a hub was built after v0.19.4: a later release (v0.19.5+), or a
 *  build from a later main, which reports a version like
 *  `v0.19.4-13-g8484653` above the last release without a new tag. Features
 *  added since that release are on these, not on released hubs up to v0.19.4. */
export function hubAfter0194(version: string | undefined): boolean {
  if (hubAtLeast(version, "0.19.5")) return true;
  return !!version && /-g[0-9a-f]{4,}$/i.test(version) && hubAtLeast(version, "0.19.4");
}

/** Whether a hub carries agents' resume lines (from v0.19.5). */
export function hubHasResume(version: string | undefined): boolean {
  return hubAfter0194(version);
}

/** Whether a hub can hand a node over to another session (「换一个来接着做」):
 *  after v0.19.22 (a later release, or a build from a later main). Machines
 *  that start the new session need the same. */
export function hubHasHandover(version: string | undefined): boolean {
  if (hubAtLeast(version, "0.19.23")) return true;
  return !!version && /-g[0-9a-f]{4,}$/i.test(version) && hubAtLeast(version, "0.19.22");
}

/** Whether a computer makes a new conversation's folder under ~/myco when
 *  none is given: its myco after v0.20.11 (a later release, or a build from
 *  a later main). Older ones need an existing folder. */
export function machineMakesFolders(version: string | undefined): boolean {
  if (hubAtLeast(version, "0.20.12")) return true;
  return !!version && /-g[0-9a-f]{4,}$/i.test(version) && hubAtLeast(version, "0.20.11");
}

/** Whether a computer's myco says what it allows and has (its folders,
 *  AIs and sessions): v0.20.14 on, or a build from main after v0.20.13. */
export function machineTellsInfo(version: string | undefined): boolean {
  if (hubAtLeast(version, "0.20.14")) return true;
  return !!version && /-g[0-9a-f]{4,}$/i.test(version) && hubAtLeast(version, "0.20.13");
}
