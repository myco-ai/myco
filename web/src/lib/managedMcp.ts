export type McpTransport = "http" | "stdio";
export type McpAuth = "none" | "oauth" | "header" | "env";
export type McpStatus = "ok" | "needs_sign_in" | "needs_key" | "expired" | "unreachable";

export interface ManagedMcpServer {
  name: string;
  title?: string;
  transport: McpTransport;
  auth: McpAuth;
  enabled?: boolean;
  url?: string;
  command?: string;
  args?: string[];
  header?: string;
  env?: string[];
  preset?: string;
  client_id?: string;
  client_id_required?: boolean;
  client_secret_required?: boolean;
  oauth_scopes?: string[];
  oauth_redirect_uri?: string;
}

export type ProjectMcpSettings = Record<string, { enabled: boolean } | ManagedMcpServer>;
export interface McpServers { servers: ManagedMcpServer[] }
export interface McpConnection { name: string; status: McpStatus; reason?: string }
export interface McpMachineStatus { machine: string; servers: McpConnection[] }
export interface McpAction {
  name: string;
  project?: string;
  action: "login" | "complete" | "logout" | "test" | "status";
  flow_id?: string;
  redirect?: string;
}
export interface McpActionResult extends McpConnection {
  flow_id?: string;
  authorization_url?: string;
  redirect_uri?: string;
  expires_at?: string;
  tools_count?: number;
}

export const mcpPresets: ManagedMcpServer[] = [
  { name: "linear", title: "Linear", transport: "http", url: "https://mcp.linear.app/mcp", auth: "oauth", enabled: true, preset: "linear" },
  {
    name: "slack", title: "Slack", transport: "http", url: "https://mcp.slack.com/mcp", auth: "oauth", enabled: true,
    preset: "slack", client_id_required: true, client_secret_required: true, oauth_scopes: ["search:read.public"],
  },
  { name: "figma-desktop", title: "Figma (desktop app)", transport: "http", url: "http://127.0.0.1:3845/mcp", auth: "none", enabled: true, preset: "figma-desktop" },
  { name: "github", title: "GitHub", transport: "http", url: "https://api.githubcopilot.com/mcp/", auth: "header", header: "Authorization", enabled: true, preset: "github" },
  { name: "notion", title: "Notion", transport: "http", url: "https://mcp.notion.com/mcp", auth: "oauth", enabled: true, preset: "notion" },
  { name: "sentry", title: "Sentry", transport: "http", url: "https://mcp.sentry.dev/mcp", auth: "oauth", enabled: true, preset: "sentry" },
  { name: "atlassian", title: "Atlassian", transport: "http", url: "https://mcp.atlassian.com/v2/mcp", auth: "oauth", enabled: true, preset: "atlassian" },
];

export function isLoopbackHostname(hostname: string): boolean {
  return ["localhost", "127.0.0.1", "[::1]"].includes(hostname);
}

export function mcpServiceURL(value: string): boolean {
  try {
    const url = new URL(value);
    return !url.username && !url.password && !url.search && !url.hash &&
      (url.protocol === "https:" || (url.protocol === "http:" && isLoopbackHostname(url.hostname)));
  } catch {
    return false;
  }
}

export function mcpOAuthCallbackURL(value: string): boolean {
  const port = value.match(/^http:\/\/(?:localhost|127\.0\.0\.1|\[::1\]):([0-9]+)\//i)?.[1];
  return Boolean(port && Number(port) > 0 && mcpServiceURL(value) && !/[?#]/.test(value));
}
