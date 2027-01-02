/** One input's composition state, including WebKit's commit-before-keydown order. */
export function createImeGuard(now = () => performance.now()) {
  let composing = false;
  let endedAt = -Infinity;
  let commitEnterHeld = false;
  // Some WebKit/input-method combinations finish composition before delivering
  // the confirming Enter, with isComposing=false (and sometimes keyCode=13).
  // Keyup releases the guard, so a second Enter never waits for this fallback.
  // The short fallback expires mouse/programmatic commits with no keyup.
  const commitWindow = 100;
  const release = () => { endedAt = -Infinity; commitEnterHeld = false; };
  return {
    start: () => { composing = true; release(); },
    end: () => { composing = false; endedAt = now(); },
    release,
    reset: () => { composing = false; release(); },
    keyDown: (e: { key: string; isComposing: boolean; keyCode: number }) => {
      if (composing || e.isComposing || e.keyCode === 229) {
        if (e.key === "Enter") commitEnterHeld = true;
        return "composition";
      }
      if (e.key !== "Enter") { release(); return; }
      if (commitEnterHeld || now() - endedAt < commitWindow) {
        commitEnterHeld = true;
        return "commit";
      }
    },
  };
}
