/** How long a read may take before it is given up (a later poll asks
 *  again). On a poor network a request can hang with no answer at all;
 *  one that never ends must not hold up the polls behind it (they skip
 *  while one is out), or the window shows old news until it restarts.
 *  The console bounds its own calls to a hub (12 s; 25 s for an overview; 45 s for a computer's
 *  details), so this is only for a request that went missing. Writes are
 *  not cut short: some take minutes (a session starting, an upload).
 *  The App's independent refresh lanes use the same deadline. */
export const READ_TIMEOUT_MS = 60_000;
