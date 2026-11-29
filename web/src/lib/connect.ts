/** Connect exposes metadata only; account credentials stay in the host. */
export interface ConnectHost {
  id: string; owner: string; label: string; url: string; state: string;
  port: number; created_at: string; last_seen_at: string;
}
export interface LocalConnectStatus { enabled: boolean; host?: ConnectHost; cleanup_pending?: boolean }
export interface ConnectRegister { public_key: string; label: string; port: number }
export interface ConnectHosts { hosts: ConnectHost[] }
export interface ConnectToken { token: string }
