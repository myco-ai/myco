/** Incremental /exchanges pagination. Reuse the original updated_since on every
 * request, merge by message ID, and commit only after more=false. Older Hubs
 * omit cursor_version; more=true without next_cursor requires a Hub upgrade. */
export interface ExchangePagination {
  since?: number;
  more: boolean;
  next_cursor?: string;
  cursor_version?: number;
}
