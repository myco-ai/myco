import { useRef, type KeyboardEvent } from "react";
import { createImeGuard } from "@/lib/ime";

/** Bind these handlers to the input (or its form), before any keyboard action. */
export function useImeGuard() {
  const guard = useRef<ReturnType<typeof createImeGuard>>();
  if (!guard.current) guard.current = createImeGuard();
  const state = guard.current;
  return {
    onCompositionStart: state.start,
    onCompositionEnd: state.end,
    onKeyUp: state.release,
    onBlur: state.reset,
    onPointerUp: state.release,
    ignoreKeyDown: (e: KeyboardEvent) => {
      const reason = state.keyDown(e.nativeEvent);
      if (!reason) return false;
      // The IME still owns native composition/229 events: do not cancel its
      // default commit. A late, ordinary Enter must not insert a newline or
      // implicitly submit a form after composition has already committed.
      if (reason === "commit") e.preventDefault();
      return true;
    },
  };
}
