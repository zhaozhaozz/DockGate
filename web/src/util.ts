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
export async function copy(text: string): Promise<boolean> {
  try { await navigator.clipboard.writeText(text); return true; } catch {
    const ta = document.createElement("textarea");
    ta.value = text; document.body.appendChild(ta); ta.select();
    const ok = document.execCommand("copy"); ta.remove(); return ok;
  }
}
export function errMsg(e: unknown): string { return e instanceof Error ? e.message : String(e); }
