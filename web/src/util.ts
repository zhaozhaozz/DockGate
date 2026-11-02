export function fmtBytes(n: number): string {
  if (!n) return "0 B";
  const u = ["B", "KB", "MB", "GB", "TB"];
  let i = 0; let v = n;
  while (v >= 1024 && i < u.length - 1) { v /= 1024; i++; }
  return `${v < 10 ? v.toFixed(2) : v < 100 ? v.toFixed(1) : Math.round(v)} ${u[i]}`;
}
export function fmtTime(s?: string): string {
  if (!s) return "-";
  const d = new Date(s);
  if (isNaN(d.getTime()) || d.getFullYear() < 2) return "-";
  return d.toLocaleString("zh-CN", { hour12: false });
}
export function timeAgo(s?: string): string {
  if (!s) return "从未";
  const diff = (Date.now() - new Date(s).getTime()) / 1000;
  if (diff < 60) return "刚刚";
  if (diff < 3600) return `${Math.floor(diff / 60)} 分钟前`;
  if (diff < 86400) return `${Math.floor(diff / 3600)} 小时前`;
  return `${Math.floor(diff / 86400)} 天前`;
}
export function remaining(s?: string): string {
  if (!s) return "长期";
  const diff = (new Date(s).getTime() - Date.now()) / 1000;
  if (diff <= 0) return "已过期";
  if (diff < 60) return `剩余 ${Math.floor(diff)} 秒`;
  if (diff < 3600) return `剩余 ${Math.floor(diff / 60)} 分钟`;
  if (diff < 86400) return `剩余 ${Math.floor(diff / 3600)} 小时 ${Math.floor((diff % 3600) / 60)} 分钟`;
  return `剩余 ${Math.floor(diff / 86400)} 天`;
}
export function shortId(id: string): string { return id.replace(/^sha256:/, "").slice(0, 12); }
// imageLabel shows a container's image; a bare image ID (built or untagged
// images report "sha256:<64 hex>") is cut to the short form used by docker ps.
export function imageLabel(image: string): string { return /^sha256:[0-9a-f]{64}$/.test(image) ? `sha256:${shortId(image)}` : image; }
export async function copy(text: string): Promise<boolean> {
  try { await navigator.clipboard.writeText(text); return true; } catch {
    const ta = document.createElement("textarea");
    ta.value = text; document.body.appendChild(ta); ta.select();
    const ok = document.execCommand("copy"); ta.remove(); return ok;
  }
}
export function errMsg(e: unknown): string { return e instanceof Error ? e.message : String(e); }

// splitArgs turns a command line into argv, honouring single/double quotes
// and backslash escapes (enough for typical `docker run` commands).
export function splitArgs(line: string): string[] {
  const out: string[] = [];
  let cur = ""; let quote: string | null = null; let has = false;
  for (let i = 0; i < line.length; i++) {
    const ch = line[i];
    if (quote) {
      if (ch === quote) { quote = null; } else if (ch === "\\" && quote === '"' && i + 1 < line.length) { cur += line[++i]; } else { cur += ch; }
    } else if (ch === "'" || ch === '"') { quote = ch; has = true; }
    else if (ch === "\\" && i + 1 < line.length) { cur += line[++i]; has = true; }
    else if (/\s/.test(ch)) { if (has) { out.push(cur); cur = ""; has = false; } }
    else { cur += ch; has = true; }
  }
  if (has) out.push(cur);
  return out;
}
export function joinArgs(args?: string[]): string {
  return (args ?? []).map((a) => (/[\s"']/.test(a) || a === "" ? `"${a.replace(/(["\\])/g, "\\$1")}"` : a)).join(" ");
}
type PortLike = { host_ip?: string; host_port?: number; container_port: number; protocol: string };
// portLabels renders port mappings, merging the IPv4/IPv6 wildcard bindings
// Docker reports separately (0.0.0.0 and ::) into one entry.
export function portLabels(ports: PortLike[], publishedOnly = false): string[] {
  const out: string[] = [];
  for (const p of ports) {
    if (publishedOnly && !p.host_port) continue;
    const ip = p.host_ip && p.host_ip !== "0.0.0.0" && p.host_ip !== "::" ? p.host_ip + ":" : "";
    const s = p.host_port ? `${ip}${p.host_port}→${p.container_port}/${p.protocol}` : `${p.container_port}/${p.protocol}`;
    if (!out.includes(s)) out.push(s);
  }
  return out;
}
const anonVolume = /^[0-9a-f]{64}$/;
// mountLabel shows a volume by name (anonymous volumes by a short id) and a
// bind by its host path; agents see no host path at all.
export function mountLabel(m: { type: string; name?: string; source?: string; destination: string; rw: boolean }): string {
  let src: string;
  if (m.type === "volume" && m.name) src = anonVolume.test(m.name) ? `匿名卷 ${m.name.slice(0, 12)}` : `卷 ${m.name}`;
  else src = m.source || (m.type === "volume" ? "匿名卷" : "(来源未显示)");
  return `${src} → ${m.destination}${m.rw ? "" : " (只读)"}`;
}
export function portSpecString(p: { host_ip?: string; host_port: number; container_port: number; protocol: string }): string {
  let s = String(p.container_port);
  if (p.host_port > 0) { s = `${p.host_port}:${s}`; if (p.host_ip) s = `${p.host_ip}:${s}`; }
  if (p.protocol && p.protocol !== "tcp") s += `/${p.protocol}`;
  return s;
}
export function parsePortLine(line: string): { host_ip?: string; host_port: number; container_port: number; protocol: string } {
  let s = line.trim(); let protocol = "tcp";
  const slash = s.lastIndexOf("/");
  if (slash >= 0) { protocol = s.slice(slash + 1).toLowerCase(); s = s.slice(0, slash); }
  const parts = s.split(":");
  const num = (x: string) => { const n = Number(x); if (!Number.isInteger(n) || n < 1 || n > 65535) throw new Error(`端口无效：${line}`); return n; };
  if (parts.length === 1) return { host_port: 0, container_port: num(parts[0]), protocol };
  if (parts.length === 2) return { host_port: num(parts[0]), container_port: num(parts[1]), protocol };
  return { host_ip: parts.slice(0, -2).join(":").replace(/^\[|\]$/g, ""), host_port: num(parts[parts.length - 2]), container_port: num(parts[parts.length - 1]), protocol };
}

// grantResourceLink is the page of the resource a grant covers. Grant keys are
// "<host>/<container id | project | repository>"; image grants cover a whole
// repository, which has no page of its own, so they open the filtered image list.
export function grantResourceLink(g: { resource_type: string; resource_key: string; resource_label: string }): string {
  const name = g.resource_key.slice(g.resource_key.indexOf("/") + 1);
  if (g.resource_type === "container") return `/containers/${name}`;
  if (g.resource_type === "compose") return `/compose/${encodeURIComponent(name)}`;
  return `/images?q=${encodeURIComponent(g.resource_label)}`;
}
