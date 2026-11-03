import { useCallback, useEffect, useMemo, useState } from "react";
import { Link, useNavigate, useParams } from "react-router-dom";
import { del, get, loadMeta, patch, post } from "../api";
import { auditLabels } from "../audit";
import { Badge, Empty, GrantStatusBadge } from "../components/Bits";
import { Modal } from "../components/Modal";
import { Th, useSort } from "../components/Sort";
import { useToast } from "../components/Toast";
import { useConfirm } from "../components/Confirm";
import type { Agent, AuditEntry, Grant, Meta } from "../types";
import { copy, errMsg, fmtTime, grantResourceLink, remaining, timeAgo } from "../util";

const TYPES = ["claude-code", "codex", "opencode", "cursor", "gemini-cli", "other"];

const agentColumns = {
  name: (a: Agent) => a.name,
  type: (a: Agent) => a.type,
  credential: (a: Agent) => a.credential_prefix,
  grants: (a: Agent) => a.grant_count,
  seen: (a: Agent) => (a.last_seen_at ? new Date(a.last_seen_at) : undefined),
  created: (a: Agent) => new Date(a.created_at),
  status: (a: Agent) => a.status,
};

const grantColumns = {
  resource: (g: Grant) => `${g.resource_type} ${g.resource_label}`,
  actions: (g: Grant) => g.actions.length,
  mode: (g: Grant) => (g.mode === "persistent" ? "0" : "1" + (g.expires_at ?? "")),
  status: (g: Grant) => g.effective_status,
};

function CredentialBox({ credential, publicUrl }: { credential: string; publicUrl: string }) {
  const toast = useToast();
  const mcp = JSON.stringify({ mcpServers: { dockgate: { type: "http", url: `${publicUrl}/mcp`, headers: { Authorization: `Bearer ${credential}` } } } }, null, 2);
  const cli = `claude mcp add --transport http dockgate ${publicUrl}/mcp --header "Authorization: Bearer ${credential}"`;
  const dockai = `dockai connect --server ${publicUrl} --credential ${credential}`;
  const Snip = ({ text, label }: { text: string; label: string }) => (
    <div className="field">
      <label>{label} <button className="btn link sm" onClick={async () => toast((await copy(text)) ? "已复制" : "复制失败")}>复制</button></label>
      <div className="snippet">{text}</div>
    </div>
  );
  return (
    <div>
      <div className="warn" style={{ marginBottom: 14 }}>凭证只显示这一次。它只证明“我是这个 Agent”，具体能操作什么由授权决定。</div>
      <Snip label="Agent 凭证" text={credential} />
      <Snip label="Claude Code：一条命令接入 MCP" text={cli} />
      <Snip label="通用 MCP 配置（.mcp.json / 其他客户端）" text={mcp} />
      <Snip label="Skill + dockai 模式" text={dockai} />
    </div>
  );
}

export function Agents() {
  const [items, setItems] = useState<Agent[] | null>(null);
  const [err, setErr] = useState("");
  const [creating, setCreating] = useState(false);
  const [name, setName] = useState("");
  const [type, setType] = useState("claude-code");
  const [note, setNote] = useState("");
  const [created, setCreated] = useState<{ agent: Agent; credential: string } | null>(null);
  const [meta, setMeta] = useState<Meta | null>(null);
  const [busy, setBusy] = useState(false);
  const [cerr, setCerr] = useState("");
  const nav = useNavigate();
  const load = useCallback(() => get<Agent[]>("/api/admin/agents").then(setItems).catch((e) => setErr(errMsg(e))), []);
  useEffect(() => { load(); loadMeta().then(setMeta); }, [load]);
  const { sorted, sort, toggle } = useSort(items ?? [], agentColumns, { key: "created", dir: "desc" }, "agents");
  const create = async () => {
    setBusy(true); setCerr("");
    try { setCreated(await post<{ agent: Agent; credential: string }>("/api/admin/agents", { name, type, note })); setName(""); setNote(""); load(); } catch (e) { setCerr(errMsg(e)); } finally { setBusy(false); }
  };
  return (
    <>
      <div className="page-head">
        <div><h1>Agent</h1><div className="sub">已注册的 AI 客户端。凭证证明身份，授权决定能力。</div></div>
        <div className="actions"><button className="btn primary" onClick={() => setCreating(true)}>注册 Agent</button></div>
      </div>
      {err && <div className="err">{err}</div>}
      <div className="tbl-wrap">
        <table>
          <thead><tr><Th k="name" sort={sort} onSort={toggle}>名称</Th><Th k="type" sort={sort} onSort={toggle}>类型</Th><Th k="credential" sort={sort} onSort={toggle}>凭证</Th><Th k="grants" sort={sort} onSort={toggle} className="num">授权数</Th><Th k="seen" sort={sort} onSort={toggle}>最后访问</Th><Th k="created" sort={sort} onSort={toggle}>注册时间</Th><Th k="status" sort={sort} onSort={toggle}>状态</Th></tr></thead>
          <tbody>
            {sorted.map((a) => (
              <tr key={a.id} className="row-link" onClick={() => nav(`/agents/${a.id}`)}>
                <td><b>{a.name}</b>{a.note && <div className="note">{a.note}</div>}</td>
                <td>{a.type || <span className="note">—</span>}</td>
                <td className="mono">{a.credential_prefix}…</td>
                <td className="num">{a.grant_count}</td>
                <td>{timeAgo(a.last_seen_at)}</td>
                <td>{fmtTime(a.created_at)}</td>
                <td>{a.status === "active" ? <Badge tone="green">启用</Badge> : <Badge tone="red">已禁用</Badge>}</td>
              </tr>
            ))}
            {items && items.length === 0 && <tr><td colSpan={7}><Empty title="还没有注册任何 Agent">注册一个 Agent 并把凭证配置到它的 MCP 或 dockai 中；临时授权也可以让 Agent 在兑换邀请时自动注册。</Empty></td></tr>}
          </tbody>
        </table>
      </div>
      {creating && !created && (
        <Modal title="注册 Agent" onClose={() => setCreating(false)} foot={<><button className="btn" onClick={() => setCreating(false)}>取消</button><button className="btn primary" disabled={busy || !name.trim()} onClick={create}>{busy ? "创建中…" : "创建并生成凭证"}</button></>}>
          {cerr && <div className="err">{cerr}</div>}
          <div className="field"><label>名称</label><input type="text" value={name} onChange={(e) => setName(e.target.value)} placeholder="Claude Code / MacBook" autoFocus /><span className="hint">建议“工具 / 所在机器”，方便在审计日志里辨认。</span></div>
          <div className="field"><label>类型</label><select value={type} onChange={(e) => setType(e.target.value)}>{TYPES.map((t) => <option key={t}>{t}</option>)}</select></div>
          <div className="field"><label>备注</label><input type="text" value={note} onChange={(e) => setNote(e.target.value)} /></div>
        </Modal>
      )}
      {created && (
        <Modal title={`已注册：${created.agent.name}`} onClose={() => { setCreated(null); setCreating(false); }} wide foot={<button className="btn primary" onClick={() => { setCreated(null); setCreating(false); }}>我已保存凭证</button>}>
          <CredentialBox credential={created.credential} publicUrl={meta?.public_url ?? window.location.origin} />
        </Modal>
      )}
    </>
  );
}

export function AgentDetail() {
  const { id = "" } = useParams();
  const nav = useNavigate();
  const toast = useToast();
  const confirm = useConfirm();
  const [a, setA] = useState<Agent | null>(null);
  const [grants, setGrants] = useState<Grant[]>([]);
  const [recent, setRecent] = useState<AuditEntry[] | null>(null);
  const [auditError, setAuditError] = useState("");
  const [err, setErr] = useState("");
  const [rotated, setRotated] = useState<string | null>(null);
  const [meta, setMeta] = useState<Meta | null>(null);
  const [editing, setEditing] = useState(false);
  const [form, setForm] = useState({ name: "", type: "", note: "" });
  const load = useCallback(() => {
    get<{ agent: Agent; grants: Grant[] }>(`/api/admin/agents/${id}`).then((d) => { setA(d.agent); setGrants(d.grants); setForm({ name: d.agent.name, type: d.agent.type, note: d.agent.note }); }).catch((e) => setErr(errMsg(e)));
    get<{ entries: AuditEntry[] }>(`/api/admin/audit?${new URLSearchParams({ agent_id: id, limit: "10" })}`).then((d) => { setRecent(d.entries); setAuditError(""); }).catch((e) => setAuditError(errMsg(e)));
  }, [id]);
  useEffect(() => { load(); loadMeta().then(setMeta); }, [load]);
  // Revoked and expired grants stay folded by default, as in the AI Access panel.
  const [showAll, setShowAll] = useState(false);
  const live = useMemo(() => grants.filter((g) => ["active", "pending", "paused"].includes(g.effective_status)), [grants]);
  const gs = useSort(showAll ? grants : live, grantColumns, null, "agent-grants");
  const op = async (fn: () => Promise<unknown>, ok: string) => { try { await fn(); toast(ok); load(); } catch (e) { toast(errMsg(e), "err"); } };
  const label = (rt: string, act: string) => meta?.actions[rt as keyof Meta["actions"]]?.find((m) => m.action === act)?.label_zh ?? act;

  const recentLabels = auditLabels(meta);

  if (err) return <><div className="crumbs"><Link to="/agents">Agent</Link></div><div className="err">{err}</div></>;
  if (!a) return <div className="empty">加载中…</div>;
  return (
    <>
      <div className="crumbs"><Link to="/agents">Agent</Link> / {a.name}</div>
      <div className="page-head">
        <div><h1>{a.name} {a.status === "active" ? <Badge tone="green">启用</Badge> : <Badge tone="red">已禁用</Badge>}</h1>
          <div className="sub">{a.type || "未设置类型"} · 凭证 <span className="mono">{a.credential_prefix}…</span> · 最后访问 {timeAgo(a.last_seen_at)} · 注册于 {fmtTime(a.created_at)}{a.note && ` · ${a.note}`}</div></div>
        <div className="actions">
          <button className="btn" onClick={() => setEditing(true)}>编辑</button>
          {a.status === "active"
            ? <button className="btn" onClick={async () => { if (await confirm({ title: `禁用 ${a.name}？`, body: "该 Agent 的所有请求会立即被拒绝；授权不会删除，重新启用后恢复。", confirmLabel: "禁用", danger: true })) op(() => patch(`/api/admin/agents/${id}`, { status: "disabled" }), "已禁用"); }}>禁用</button>
            : <button className="btn" onClick={() => op(() => patch(`/api/admin/agents/${id}`, { status: "active" }), "已启用")}>启用</button>}
          <button className="btn danger" disabled={live.length === 0} title={live.length === 0 ? "没有有效的授权" : undefined} onClick={async () => { if (await confirm({ title: `撤销 ${a.name} 的全部授权？`, body: `${live.length} 条有效授权会被撤销，Agent 的下一次请求会立即被拒绝。`, confirmLabel: "全部撤销", danger: true })) op(() => post(`/api/admin/agents/${id}/revoke-all`), "已撤销全部授权"); }}>撤销全部授权</button>
          <button className="btn" onClick={async () => { if (!(await confirm({ title: "重新生成凭证？", body: "旧凭证立即失效，需要把新凭证更新到 Agent 端的配置里。", confirmLabel: "重新生成", danger: true }))) return; try { const r = await post<{ credential: string }>(`/api/admin/agents/${id}/rotate`); setRotated(r.credential); load(); } catch (e) { toast(errMsg(e), "err"); } }}>重新生成凭证</button>
          <button className="btn danger" onClick={async () => { if (await confirm({ title: `删除 Agent ${a.name}？`, body: "它的全部授权会一起删除，凭证立即失效。", confirmLabel: "删除", danger: true })) op(async () => { await del(`/api/admin/agents/${id}`); nav("/agents"); }, "已删除"); }}>删除</button>
        </div>
      </div>
      <div className="section">
        <h2>授权（{live.length} 条有效）</h2>
        <div className="tbl-wrap"><table>
          <thead><tr><Th k="resource" sort={gs.sort} onSort={gs.toggle}>资源</Th><Th k="actions" sort={gs.sort} onSort={gs.toggle}>权限</Th><Th k="mode" sort={gs.sort} onSort={gs.toggle}>类型</Th><Th k="status" sort={gs.sort} onSort={gs.toggle}>状态</Th><th></th></tr></thead>
          <tbody>
            {gs.sorted.map((g) => (
              <tr key={g.id}>
                <td><Badge>{{ container: "容器", compose: "Compose", image: "镜像" }[g.resource_type]}</Badge> <Link to={grantResourceLink(g)}>{g.resource_label}</Link>{g.note && <div className="note">{g.note}</div>}</td>
                <td>{g.actions.map((x) => label(g.resource_type, x)).join("、")}</td>
                <td>{g.mode === "persistent" ? "长期" : `临时 · ${g.effective_status === "active" ? remaining(g.expires_at) : `${Math.round(g.duration_seconds / 60)} 分钟`}`}</td>
                <td><GrantStatusBadge status={g.effective_status} /></td>
                <td className="actions">
                  {g.effective_status === "active" && <button className="btn sm" onClick={() => op(() => post(`/api/admin/grants/${g.id}/pause`), "已暂停")}>暂停</button>}
                  {g.effective_status === "paused" && <button className="btn sm" onClick={() => op(() => post(`/api/admin/grants/${g.id}/resume`), "已恢复")}>恢复</button>}
                  {["active", "pending", "paused"].includes(g.effective_status) && <button className="btn sm danger" onClick={async () => { if (await confirm({ title: `撤销对 ${g.resource_label} 的授权？`, body: "Agent 的下一次请求会立即被拒绝。", confirmLabel: "撤销", danger: true })) op(() => post(`/api/admin/grants/${g.id}/revoke`), "已撤销"); }}>撤销</button>}
                  {["revoked", "expired"].includes(g.effective_status) && <button className="btn sm" onClick={() => op(() => del(`/api/admin/grants/${g.id}`), "已删除")}>删除记录</button>}
                </td>
              </tr>
            ))}
            {grants.length === 0 && <tr><td colSpan={5}><Empty title="这个 Agent 还没有任何授权">到容器、Compose 或镜像页面的 AI Access 面板创建授权。</Empty></td></tr>}
            {grants.length > 0 && gs.sorted.length === 0 && <tr><td colSpan={5}><Empty title="没有有效的授权">已撤销和已过期的授权默认收起。</Empty></td></tr>}
          </tbody>
        </table></div>
        {grants.length > live.length && <button className="btn link sm" style={{ marginTop: 10 }} onClick={() => setShowAll(!showAll)}>{showAll ? "只看有效的" : `显示 ${grants.length - live.length} 条已失效的授权`}</button>}
      </div>
      <section className="section" aria-label="最近操作">
        <h2>最近操作</h2>
        {auditError ? <div className="err">{auditError}</div> : recent === null ? <div className="empty">加载中…</div> : recent.length === 0 ? <Empty title="这个 Agent 还没有操作记录" /> : (
          <div className="tbl-wrap"><table>
            <thead><tr><th>时间</th><th>操作</th><th>资源</th><th>结果</th></tr></thead>
            <tbody>{recent.map((e) => <tr key={e.id}>
              <td>{fmtTime(e.time)}</td>
              <td>{recentLabels[e.action] ?? e.action}<div className="note mono">{e.action}</div></td>
              <td>{e.resource_label || "—"}</td>
              <td>{e.result === "success" ? <Badge tone="green">成功</Badge> : e.result === "denied" ? <Badge tone="amber">拒绝</Badge> : <Badge tone="red">失败</Badge>}{e.error && <div className="note">{e.error}</div>}</td>
            </tr>)}</tbody>
          </table></div>
        )}
        <p className="note">最近 10 条。<Link to={`/audit?agent_id=${a.id}`}>在审计日志中查看该 Agent 的全部操作</Link></p>
      </section>
      {rotated && <Modal title="新的凭证" onClose={() => setRotated(null)} wide foot={<button className="btn primary" onClick={() => setRotated(null)}>我已保存凭证</button>}><CredentialBox credential={rotated} publicUrl={meta?.public_url ?? window.location.origin} /></Modal>}
      {editing && (
        <Modal title="编辑 Agent" onClose={() => setEditing(false)} foot={<><button className="btn" onClick={() => setEditing(false)}>取消</button><button className="btn primary" onClick={() => op(async () => { await patch(`/api/admin/agents/${id}`, form); setEditing(false); }, "已保存")}>保存</button></>}>
          <div className="field"><label>名称</label><input type="text" value={form.name} onChange={(e) => setForm({ ...form, name: e.target.value })} /></div>
          <div className="field"><label>类型</label><select value={form.type} onChange={(e) => setForm({ ...form, type: e.target.value })}><option value="">—</option>{TYPES.map((t) => <option key={t}>{t}</option>)}</select></div>
          <div className="field"><label>备注</label><input type="text" value={form.note} onChange={(e) => setForm({ ...form, note: e.target.value })} /></div>
        </Modal>
      )}
    </>
  );
}
