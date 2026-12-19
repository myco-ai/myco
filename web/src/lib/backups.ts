/** App-owned backup work; closing its dialog never cancels the two stages. */
export interface LocalBackupJob {
  id: string;
  state: "creating" | "downloading" | "done" | "failed";
  name?: string;
  path?: string;
  error?: string;
  started_at: string;
  finished_at?: string;
}
