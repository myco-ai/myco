import { mcpPresets, mcpServiceURL, type ManagedMcpServer } from "./managedMcp";

export interface ConnectorCandidate {
  server: ManagedMcpServer;
  preset: boolean;
  /** Names only. Credential values and the original input never leave parsing. */
  keyNames: string[];
  needsAdvanced: boolean;
  issue?: "mixed_auth" | "multiple_headers";
}

const object = (v: unknown): v is Record<string, unknown> => !!v && typeof v === "object" && !Array.isArray(v);
const nameOf = (v: string) => v.toLowerCase().replace(/[^a-z0-9_-]+/g, "-").replace(/^-+|-+$/g, "").slice(0, 48);
const envName = /^[A-Za-z_][A-Za-z0-9_]*$/;
const headerName = /^[!#$%&'*+.^_`|~0-9A-Za-z-]+$/;

/** A tokenizer, never a shell evaluator. Reject operators/substitutions rather
 * than accidentally turning an installation pipeline into a server command. */
function words(input: string): string[] | undefined {
  const tokens: string[] = [];
  let token = "", quote = "", active = false;
  for (let i = 0; i < input.length; i++) {
    const ch = input[i];
    if (ch === "\\" && quote !== "'") {
      if (++i >= input.length) return;
      if (input[i] !== "\n") { token += input[i]; active = true; }
    } else if (quote) {
      if (ch === quote) quote = "";
      else { token += ch; active = true; }
    } else if (ch === "'" || ch === '"') { quote = ch; active = true; }
    else if (/\s/.test(ch)) { if (active) tokens.push(token); token = ""; active = false; }
    else if (/[|;&<>`]/.test(ch) || ch === "$" && input[i + 1] === "(") return;
    else { token += ch; active = true; }
  }
  if (quote) return;
  if (active) tokens.push(token);
  return tokens;
}

function candidate(name: string, raw: Record<string, unknown>, env: string[] = [], headers: string[] = []): ConnectorCandidate | undefined {
  const url = typeof raw.url === "string" ? raw.url.trim() : undefined;
  if (url && !mcpServiceURL(url)) return;
  const command = typeof raw.command === "string" ? raw.command.trim() : undefined;
  if (!url && !command || url && command) return;
  if (raw.env !== undefined && !object(raw.env) || raw.headers !== undefined && !object(raw.headers)) return;
  const preset = url ? mcpPresets.find((p) => p.url?.replace(/\/$/, "") === url.replace(/\/$/, "")) : undefined;
  const environment = [...new Set([...env, ...(object(raw.env) ? Object.keys(raw.env) : [])])];
  const headerKeys = [...new Set([...headers, ...(object(raw.headers) ? Object.keys(raw.headers) : [])])];
  if (environment.some((k) => !envName.test(k)) || headerKeys.some((k) => !headerName.test(k))) return;
  const server: ManagedMcpServer = preset ? { ...preset, oauth_scopes: preset.oauth_scopes?.slice() } : {
    name: nameOf(name), title: name || undefined, transport: url ? "http" : "stdio", auth: "none", enabled: true,
  };
  if (!server.name || !/^[a-z][a-z0-9_-]{0,47}$/.test(server.name) || server.name === "myco") return;
  if (url) server.url = url;
  else {
    server.command = command;
    if (raw.args !== undefined && (!Array.isArray(raw.args) || !raw.args.every((v) => typeof v === "string"))) return;
    // Credentials in command arguments must be entered through the advanced
    // form instead. Do not return a partially redacted executable command.
    const args = (raw.args ?? []) as string[];
    if (args.some((arg) => /^(?:-e|-H|--env|--header|--headers)(?:=|$)/.test(arg))) return;
    server.args = args.slice();
  }
  const issue = environment.length && headerKeys.length || url && environment.length || command && headerKeys.length
    ? "mixed_auth" : headerKeys.length > 1 ? "multiple_headers" : undefined;
  // Whitelist public definition fields: never spread pasted JSON into a DTO.
  if (url && headerKeys.length) { server.auth = "header"; server.header = headerKeys[0]; }
  if (command && environment.length) { server.auth = "env"; server.env = environment; }
  return { server, preset: !!preset, keyNames: [...environment, ...headerKeys], needsAdvanced: !preset || !!issue, issue };
}

function cli(input: string): ConnectorCandidate[] {
  const tokens = words(input);
  if (!tokens || !["claude", "codex"].includes(tokens[0]) || tokens[1] !== "mcp" || tokens[2] !== "add") return [];
  const positional: string[] = [], env: string[] = [], headers: string[] = [];
  let command: string[] | undefined;
  let transport: string | undefined;
  let url: string | undefined;
  for (let i = 3; i < tokens.length; i++) {
    const token = tokens[i];
    if (token === "--") { command = tokens.slice(i + 1); break; }
    const [flag, ...rest] = token.split("=");
    const option = () => rest.length ? rest.join("=") : tokens[++i];
    if (["-e", "--env"].includes(flag)) {
      const value = option();
      const key = value?.split("=", 1)[0];
      if (!key || !value.includes("=") || !envName.test(key)) return [];
      env.push(key);
    } else if (["-H", "--header", "--headers"].includes(flag)) {
      const value = option();
      const colon = value?.indexOf(":") ?? -1;
      if (!value || colon < 1) return [];
      const key = value.slice(0, colon).trim();
      if (!headerName.test(key)) return [];
      headers.push(key);
    } else if (["--transport", "-t"].includes(flag)) transport = option();
    else if (flag === "--url") url = option();
    else if (["--scope", "-s"].includes(flag)) { if (!option()) return []; }
    else if (token.startsWith("-")) return [];
    else positional.push(token);
  }
  if (transport && !["http", "stdio"].includes(transport)) return [];
  const name = positional.shift();
  if (!name) return [];
  if (!command && !url && positional[0]?.match(/^https?:\/\//)) url = positional.shift();
  if (!command && !url && positional.length) command = positional.splice(0);
  if (positional.length || url && command || transport === "stdio" && url || transport === "http" && !url) return [];
  const found = candidate(name, url ? { url } : { command: command?.[0], args: command?.slice(1) }, env, headers);
  return found ? [found] : [];
}

/** Parse locally into credential-free candidates. No fetching, storage, logs,
 * execution, or echoing of raw input (including error messages). */
export function parseConnectorPaste(input: string): ConnectorCandidate[] {
  const text = input.trim();
  if (!text || text.length > 65_536) return [];
  try {
    if (text.startsWith("{")) {
      const raw: unknown = JSON.parse(text);
      if (!object(raw)) return [];
      if (object(raw.mcpServers)) {
        const entries = Object.entries(raw.mcpServers);
        if (!entries.length || entries.length > 50) return [];
        const results = entries.map(([name, value]) => object(value) ? candidate(name, value) : undefined);
        // Do not silently lose invalid members of a pasted configuration.
        return results.every((value): value is ConnectorCandidate => !!value) ? results : [];
      }
      const name = typeof raw.name === "string" ? raw.name : typeof raw.url === "string" ? new URL(raw.url).hostname.split(".")[0] : "connector";
      const found = candidate(name, raw);
      return found ? [found] : [];
    }
    if (/^https?:\/\//.test(text)) {
      const found = candidate(new URL(text).hostname.split(".")[0], { url: text });
      return found ? [found] : [];
    }
    return cli(text);
  } catch { return []; }
}
