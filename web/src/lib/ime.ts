/** One input's composition state, including WebKit's commit-before-keydown order. */
export function createImeGuard(now = () => performance.now()) {
  let composing = false;
  let endedAt = -Infinity;
  let commitEnterHeld = false;
  // Some WebKit/input-method combinations finish composition before delivering
  // the confirming Enter, with isComposing=false (and sometimes keyCode=13).
  // Keyup releases the guard, so a second Enter never waits for this fallback.
  // Use dispatch timestamps, not handler arrival time: rendering may delay
  // delivery and Safari may deliver the underlying events in inverted order.
  // The short fallback expires mouse/programmatic commits with no keyup.
  const commitWindow = 100;
  const release = () => { endedAt = -Infinity; commitEnterHeld = false; };
  return {
    start: () => { composing = true; release(); },
    end: (e?: { timeStamp: number }) => { composing = false; endedAt = e?.timeStamp ?? now(); },
    release,
    reset: () => { composing = false; release(); },
    keyDown: (e: { key: string; isComposing: boolean; keyCode: number; timeStamp?: number }) => {
      if (composing || e.isComposing || e.keyCode === 229) {
        if (e.key === "Enter") commitEnterHeld = true;
        return "composition";
      }
      if (e.key !== "Enter") { release(); return; }
      if (commitEnterHeld || Math.abs((e.timeStamp ?? now()) - endedAt) < commitWindow) {
        commitEnterHeld = true;
        return "commit";
      }
    },
  };
}
