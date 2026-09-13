import type { Meta } from "./types";

const TOKEN_KEY = "dockgate_admin_token";

export function getToken(): string {
  try { return localStorage.getItem(TOKEN_KEY) ?? ""; } catch { return ""; }
}
export function setToken(t: string) {
  try { t ? localStorage.setItem(TOKEN_KEY, t) : localStorage.removeItem(TOKEN_KEY); } catch { /* private mode */ }
}

export class ApiError extends Error {
  constructor(public status: number, message: string) { super(message); }
}

async function request<T>(method: string, path: string, body?: unknown): Promise<T> {
  const headers: Record<string, string> = { Authorization: `Bearer ${getToken()}` };
  if (body !== undefined) headers["Content-Type"] = "application/json";
  const res = await fetch(path, { method, headers, body: body !== undefined ? JSON.stringify(body) : undefined });
  const text = await res.text();
  let data: unknown = null;
  try { data = text ? JSON.parse(text) : null; } catch { data = { error: text }; }
  if (!res.ok) {
    if (res.status === 401 && path.startsWith("/api/admin")) window.dispatchEvent(new Event("dockgate:unauthorized"));
    const msg = (data as { error?: string } | null)?.error ?? res.statusText;
    throw new ApiError(res.status, msg);
  }
  return data as T;
}

export const get = <T,>(p: string) => request<T>("GET", p);
export const post = <T,>(p: string, b?: unknown) => request<T>("POST", p, b ?? {});
export const patch = <T,>(p: string, b: unknown) => request<T>("PATCH", p, b);
export const del = <T,>(p: string) => request<T>("DELETE", p);

export async function fetchText(path: string): Promise<string> {
  const res = await fetch(path, { headers: { Authorization: `Bearer ${getToken()}` } });
  const text = await res.text();
  if (!res.ok) {
    let msg = text;
    try { msg = (JSON.parse(text) as { error: string }).error; } catch { /* plain */ }
    throw new ApiError(res.status, msg);
  }
  return text;
}

// streamLines follows an SSE log endpoint. EventSource cannot send the
// Authorization header, so the stream is parsed from fetch() by hand.
export async function streamLines(path: string, onLine: (line: string) => void, signal: AbortSignal): Promise<void> {
  const res = await fetch(path, { headers: { Authorization: `Bearer ${getToken()}` }, signal });
  if (!res.ok || !res.body) {
    const text = await res.text();
    let msg = text;
    try { msg = (JSON.parse(text) as { error: string }).error; } catch { /* plain */ }
    throw new ApiError(res.status, msg);
  }
  const reader = res.body.getReader();
  const dec = new TextDecoder();
  let buf = "";
  for (;;) {
    const { value, done } = await reader.read();
    if (done) break;
    buf += dec.decode(value, { stream: true });
    let idx: number;
    while ((idx = buf.indexOf("\n\n")) >= 0) {
      const event = buf.slice(0, idx);
      buf = buf.slice(idx + 2);
      if (event.startsWith("event: end")) return;
      for (const l of event.split("\n")) if (l.startsWith("data: ")) onLine(l.slice(6));
    }
  }
}

let metaCache: Promise<Meta> | null = null;
export function loadMeta(): Promise<Meta> {
  if (!metaCache) metaCache = get<Meta>("/api/meta");
  return metaCache;
}
