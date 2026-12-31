export interface Integration {
  id: string;
  name: string;
  protocol: Protocol;
  topic?: string;
  enabled: boolean;
  credential_hint: string;
  created_at: string;
  rotated_at?: string;
  last_received_at?: string;
  mapping?: Mapping;
}

/** Which payload fields fill a webhook message; an empty one is detected. */
export interface Mapping {
  title?: string;
  text?: string;
  priority?: string;
  link?: string;
}

export interface Sample {
  received_at: string;
  body: string;
  fields: { path: string; preview: string }[];
}

export type Protocol = "ntfy" | "gotify" | "discord" | "slack" | "webhook" | "apprise" | "telegram";

export interface CredentialResult {
  integration: Integration;
  credential: string;
  ingest_url: string;
  example: string;
}

export interface Device {
  id: string;
  name: string;
  platform: string;
  created_at: string;
  last_seen_at: string;
  connected: boolean;
  can_create_integrations: boolean;
}

export interface PairingToken {
  server_url: string;
  pairing_token: string;
  expires_at: string;
  qr_payload: string;
}

export interface TextStyle {
  style: string;
  start: number;
  end: number;
}

/** A file sent with a message: kept by the server (id, type, size) or only linked to by the sender (url). */
export interface Attachment {
  id?: string;
  name: string;
  type?: string;
  size?: number;
  url?: string;
}

export interface Message {
  id: string;
  cursor: number;
  source: { integration_id: string; protocol: string; name: string; topic?: string };
  received_at: string;
  title?: string;
  text: string;
  /** Parts of text its sender styled, counted as JavaScript counts characters. */
  styles?: TextStyle[];
  priority: { original?: { scale: string; value: number }; mapped: string };
  metadata?: { tags?: string[]; click_url?: string; fallback_notices?: string[] };
  attachments?: Attachment[];
}

export interface Settings {
  retention_hours: number;
  max_storage_bytes: number;
  /** The largest file kept with a message; 0 keeps none. */
  max_attachment_bytes: number;
}

export class ApiError extends Error {
  constructor(
    public status: number,
    public code: string,
    message: string,
  ) {
    super(message);
  }
}

// The CSRF token comes with the session and is kept only in memory; the
// cookie alone never authorizes a change.
let csrf = "";
export function setCsrf(token: string) {
  csrf = token;
}

async function call<T>(method: string, path: string, body?: unknown): Promise<T> {
  const headers: Record<string, string> = {};
  if (body !== undefined) headers["Content-Type"] = "application/json";
  if (method !== "GET") headers["X-CSRF-Token"] = csrf;
  let res: Response;
  try {
    res = await fetch(path, {
      method,
      headers,
      credentials: "same-origin",
      body: body === undefined ? undefined : JSON.stringify(body),
    });
  } catch {
    throw new ApiError(0, "network", "The server could not be reached.");
  }
  if (res.status === 204) return undefined as T;
  const data = await res.json().catch(() => null);
  if (!res.ok) {
    const e = data?.error;
    throw new ApiError(res.status, e?.code ?? "error", e?.message ?? `Request failed (${res.status}).`);
  }
  return data as T;
}

export interface SessionInfo {
  admin: { username: string };
  csrf_token: string;
  server_version: string;
}

export const api = {
  async session(): Promise<SessionInfo> {
    const s = await call<SessionInfo>("GET", "/api/v1/admin/session");
    setCsrf(s.csrf_token);
    return s;
  },
  async login(username: string, password: string): Promise<SessionInfo> {
    const s = await call<SessionInfo>("POST", "/api/v1/admin/login", { username, password });
    setCsrf(s.csrf_token);
    return s;
  },
  logout: () => call<void>("POST", "/api/v1/admin/logout"),
  integrations: () => call<{ integrations: Integration[] }>("GET", "/api/v1/admin/integrations"),
  integration: (id: string) => call<{ integration: Integration }>("GET", `/api/v1/admin/integrations/${encodeURIComponent(id)}`),
  createIntegration: (name: string, protocol: Protocol, topic: string) =>
    call<CredentialResult>("POST", "/api/v1/admin/integrations", { name, protocol, topic: topic || undefined }),
  setEnabled: (id: string, enabled: boolean) =>
    call<{ integration: Integration }>("PATCH", `/api/v1/admin/integrations/${encodeURIComponent(id)}`, { enabled }),
  rotate: (id: string) => call<CredentialResult>("POST", `/api/v1/admin/integrations/${encodeURIComponent(id)}/rotate`),
  remove: (id: string) => call<void>("DELETE", `/api/v1/admin/integrations/${encodeURIComponent(id)}`),
  test: (id: string) => call<{ id: string; cursor: number }>("POST", `/api/v1/admin/integrations/${encodeURIComponent(id)}/test`),
  messages: (integrationId: string, limit = 50) =>
    call<{ messages: Message[]; has_more: boolean }>(
      "GET",
      `/api/v1/messages?integration_id=${encodeURIComponent(integrationId)}&before_cursor=${Number.MAX_SAFE_INTEGER}&limit=${limit}`,
    ),
  deleteMessage: (id: string) => call<void>("DELETE", `/api/v1/admin/messages/${encodeURIComponent(id)}`),
  devices: () => call<{ devices: Device[] }>("GET", "/api/v1/admin/devices"),
  pairingToken: () => call<PairingToken>("POST", "/api/v1/admin/devices/pairing-token"),
  allowCreating: (id: string, allowed: boolean) =>
    call<{ device: Device }>("PATCH", `/api/v1/admin/devices/${encodeURIComponent(id)}`, { can_create_integrations: allowed }),
  revokeDevice: (id: string) => call<void>("DELETE", `/api/v1/admin/devices/${encodeURIComponent(id)}`),
  setMapping: (id: string, m: Mapping) =>
    call<{ integration: Integration }>("PUT", `/api/v1/admin/integrations/${encodeURIComponent(id)}/mapping`, m),
  sample: (id: string) => call<Sample>("GET", `/api/v1/admin/integrations/${encodeURIComponent(id)}/sample`),
  settings: () => call<Settings>("GET", "/api/v1/admin/settings"),
  updateSettings: (change: Partial<Settings>) => call<Settings>("PATCH", "/api/v1/admin/settings", change),
};
