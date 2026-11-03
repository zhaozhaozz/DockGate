import { Fragment, useCallback, useEffect, useState } from "react";
import { Link, useSearchParams } from "react-router-dom";
import { get, loadMeta } from "../api";
import { auditLabels } from "../audit";
import { Badge, Empty } from "../components/Bits";
import { Th, useSort } from "../components/Sort";
import type { Agent, AuditEntry, Meta } from "../types";
import { errMsg, fmtTime } from "../util";

const GROUPS: [string, string][] = [["container.", "容器"], ["compose.", "Compose"], ["image.", "镜像"], ["grant.", "授权"], ["invite.", "授权"], ["agent.", "Agent"]];
const CHANNEL_LABEL: Record<string, string> = { web: "管理界面", rest: "REST", mcp: "MCP" };

const auditColumns = {
  time: (e: AuditEntry) => new Date(e.time),
  actor: (e: AuditEntry) => (e.actor_type === "admin" ? "管理员" : e.agent_name || e.agent_id || ""),
  action: (e: AuditEntry) => e.action,
  resource: (e: AuditEntry) => e.resource_label ?? "",
  result: (e: AuditEntry) => e.result,
  channel: (e: AuditEntry) => e.channel,
  duration: (e: AuditEntry) => e.duration_ms,
};

export function Audit() {
  const [sp, setSp] = useSearchParams();
  const [agents, setAgents] = useState<Agent[]>([]);
  const [data, setData] = useState<{ entries: AuditEntry[]; total: number } | null>(null);
  const [err, setErr] = useState("");
  const [open, setOpen] = useState<number | null>(null);
  const [meta, setMeta] = useState<Meta | null>(null);
  const limit = 50;
  const page = Number(sp.get("page") ?? "0");
  const f = { agent_id: sp.get("agent_id") ?? "", resource_type: sp.get("resource_type") ?? "", action: sp.get("action") ?? "", result: sp.get("result") ?? "", from: sp.get("from") ?? "", to: sp.get("to") ?? "" };
  const set = (k: string, v: string) => { const n = new URLSearchParams(sp); v ? n.set(k, v) : n.delete(k); n.delete("page"); setSp(n); };

  const load = useCallback(() => {
    setErr("");
    const q = new URLSearchParams({ ...Object.fromEntries(Object.entries(f).filter(([, v]) => v)), limit: String(limit), offset: String(page * limit) });
    // datetime-local uses the browser's timezone; the API expects RFC3339.
    for (const key of ["from", "to"] as const) {
      if (!f[key]) continue;
      const value = new Date(f[key]);
      if (Number.isNaN(value.getTime())) { setErr("请输入有效的起始时间和截止时间"); setData(null); return; }
      q.set(key, value.toISOString());
    }
    if (f.from && f.to && q.get("from")! > q.get("to")!) { setErr("起始时间不能晚于截止时间"); setData(null); return; }
    get<{ entries: AuditEntry[]; total: number }>(`/api/admin/audit?${q}`).then(setData).catch((e) => setErr(errMsg(e)));
  }, [f.agent_id, f.resource_type, f.action, f.result, f.from, f.to, page]); // eslint-disable-line react-hooks/exhaustive-deps
  useEffect(() => { load(); }, [load]);
  useEffect(() => { get<Agent[]>("/api/admin/agents").then(setAgents).catch(() => {}); loadMeta().then(setMeta).catch(() => {}); }, []);

  // Action labels: resource actions from /api/meta, the rest from EXTRA_LABEL.
  const labels = auditLabels(meta);
  const actionGroups = GROUPS.reduce<Record<string, string[]>>((acc, [prefix, group]) => {
    const keys = Object.keys(labels).filter((k) => k.startsWith(prefix)).sort();
    acc[group] = [...(acc[group] ?? []), ...keys];
    return acc;
  }, {});

  const pages = data ? Math.ceil(data.total / limit) : 0;
  const { sorted, sort, toggle } = useSort(data?.entries ?? [], auditColumns, null, "audit");
  return (
    <>
      <div className="page-head">
        <div><h1>审计</h1><div className="sub">{data ? `${data.total} 条记录` : "加载中…"}</div></div>
        <div className="actions">
          <select value={f.agent_id} onChange={(e) => set("agent_id", e.target.value)}><option value="">全部 Agent</option>{agents.map((a) => <option key={a.id} value={a.id}>{a.name}</option>)}</select>
          <select value={f.resource_type} onChange={(e) => set("resource_type", e.target.value)}><option value="">全部资源</option><option value="container">容器</option><option value="compose">Compose</option><option value="image">镜像</option></select>
          <select value={f.action} onChange={(e) => set("action", e.target.value)}><option value="">全部操作</option>{Object.entries(actionGroups).map(([g, keys]) => <optgroup key={g} label={g}>{keys.map((a) => <option key={a} value={a}>{labels[a]} · {a}</option>)}</optgroup>)}</select>
          <select value={f.result} onChange={(e) => set("result", e.target.value)}><option value="">全部结果</option><option value="success">成功</option><option value="denied">被拒绝</option><option value="error">失败</option></select>
          <input type="datetime-local" aria-label="起始时间" title="起始时间" value={f.from} onChange={(e) => set("from", e.target.value)} />
          <input type="datetime-local" aria-label="截止时间" title="截止时间" value={f.to} onChange={(e) => set("to", e.target.value)} />
        </div>
      </div>
      {err && <div className="err">{err}</div>}
      <div className="tbl-wrap">
        <table>
          <thead><tr><Th k="time" sort={sort} onSort={toggle}>时间</Th><Th k="actor" sort={sort} onSort={toggle}>操作者</Th><Th k="action" sort={sort} onSort={toggle}>操作</Th><Th k="resource" sort={sort} onSort={toggle}>资源</Th><Th k="result" sort={sort} onSort={toggle}>结果</Th><Th k="channel" sort={sort} onSort={toggle}>通道</Th><Th k="duration" sort={sort} onSort={toggle} className="num">耗时</Th></tr></thead>
          <tbody>
            {sorted.map((e) => (
              <Fragment key={e.id}>
                <tr className="row-link" onClick={() => setOpen(open === e.id ? null : e.id)}>
                  <td style={{ whiteSpace: "nowrap" }}>{fmtTime(e.time)}</td>
                  <td>{e.actor_type === "admin" ? <Badge tone="teal">管理员</Badge> : <Link to={`/agents/${e.agent_id}`} onClick={(x) => x.stopPropagation()}>{e.agent_name || e.agent_id}</Link>}</td>
                  <td>{labels[e.action] ?? e.action}<div className="note mono">{e.action}</div></td>
                  <td>{e.resource_label || <span className="note">—</span>}</td>
                  <td>{e.result === "success" ? <Badge tone="green">成功</Badge> : e.result === "denied" ? <Badge tone="amber">拒绝</Badge> : <Badge tone="red">失败</Badge>}</td>
                  <td>{CHANNEL_LABEL[e.channel] ?? e.channel}</td>
                  <td className="num">{e.duration_ms} ms</td>
                </tr>
                {open === e.id && (
                  <tr><td colSpan={7} style={{ background: "#fafbfd" }}>
                    <dl className="kv">
                      {e.error && <><dt>错误</dt><dd className="mono" style={{ color: "var(--red)" }}>{e.error}</dd></>}
                      <dt>资源键</dt><dd className="mono">{e.resource_key || "-"}</dd>
                      {e.grant_id && <><dt>授权</dt><dd className="mono">{e.grant_id}</dd></>}
                      <dt>参数</dt><dd className="mono">{e.params && Object.keys(e.params).length ? JSON.stringify(e.params) : "-"}</dd>
                    </dl>
                  </td></tr>
                )}
              </Fragment>
            ))}
            {data && data.entries.length === 0 && <tr><td colSpan={7}><Empty title="没有匹配的记录" /></td></tr>}
          </tbody>
        </table>
      </div>
      {pages > 1 && (
        <div className="actions" style={{ marginTop: 12 }}>
          <button className="btn sm" disabled={page <= 0} onClick={() => { const n = new URLSearchParams(sp); n.set("page", String(page - 1)); setSp(n); }}>上一页</button>
          <span className="note">第 {page + 1} / {pages} 页</span>
          <button className="btn sm" disabled={page >= pages - 1} onClick={() => { const n = new URLSearchParams(sp); n.set("page", String(page + 1)); setSp(n); }}>下一页</button>
        </div>
      )}
    </>
  );
}
