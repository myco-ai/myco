/** Connect exposes metadata only; account credentials stay in the host. */
export interface ConnectHost {
  id: string; owner: string; label: string; url: string; state: string;
  port: number; created_at: string; last_seen_at: string;
}
export interface ConnectReadiness {
  state: "unknown" | "connecting" | "connected" | "disconnected";
  ready_connections: number; checked_at: string; since?: string;
  diagnostic?: "dns_error" | "fake_ip" | "edge_unreachable" | "unknown";
  stage?: "starting" | "dns" | "edge" | "connected";
  dns_fallback?: "resolving" | "ready" | "active" | "unavailable" | "unsupported";
}
export interface LocalConnectStatus { enabled: boolean; host?: ConnectHost; cleanup_pending?: boolean; readiness?: ConnectReadiness }
export interface ConnectRegister { public_key: string; label: string; port: number }
export interface ConnectHosts { hosts: ConnectHost[] }
export interface ConnectToken { token: string }
