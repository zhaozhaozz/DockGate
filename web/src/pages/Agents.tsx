import { useCallback, useEffect, useState } from "react";
import { Link, useNavigate, useParams } from "react-router-dom";
import { del, get, loadMeta, patch, post } from "../api";
import { Badge, Empty, GrantStatusBadge } from "../components/Bits";
import { Modal } from "../components/Modal";
import { useToast } from "../components/Toast";
import type { Agent, Grant, Meta } from "../types";
import { copy, errMsg, fmtTime, remaining, timeAgo } from "../util";

const TYPES = ["claude-code", "codex", "opencode", "cursor", "gemini-cli", "other"];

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
  const create = async () => {
    setBusy(true); setCerr("");
    try { setCreated(await post<{ agent: Agent; credential: string }>("/api/admin/agents", { name, type, note })); setName(""); setNote(""); load(); } catch (e) { setCerr(errMsg(e)); } finally { setBusy(false); }
  };
  return (
    <>
      <div className="page-head">
        <div><h1>Agents</h1><div className="sub">已注册的 AI 客户端。凭证证明身份，授权决定能力。</div></div>
        <div className="actions"><button className="btn primary" onClick={() => setCreating(true)}>注册 Agent</button></div>
      </div>
      {err && <div className="err">{err}</div>}
      <div className="tbl-wrap">
        <table>
          <thead><tr><th>名称</th><th>类型</th><th>凭证</th><th className="num">授权数</th><th>最后访问</th><th>注册时间</th><th>状态</th></tr></thead>
          <tbody>
            {(items ?? []).map((a) => (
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
  const [a, setA] = useState<Agent | null>(null);
  const [grants, setGrants] = useState<Grant[]>([]);
  const [err, setErr] = useState("");
  const [rotated, setRotated] = useState<string | null>(null);
  const [meta, setMeta] = useState<Meta | null>(null);
  const [editing, setEditing] = useState(false);
  const [form, setForm] = useState({ name: "", type: "", note: "" });
  const load = useCallback(() => get<{ agent: Agent; grants: Grant[] }>(`/api/admin/agents/${id}`).then((d) => { setA(d.agent); setGrants(d.grants); setForm({ name: d.agent.name, type: d.agent.type, note: d.agent.note }); }).catch((e) => setErr(errMsg(e))), [id]);
  useEffect(() => { load(); loadMeta().then(setMeta); }, [load]);
  const op = async (fn: () => Promise<unknown>, ok: string) => { try { await fn(); toast(ok); load(); } catch (e) { toast(errMsg(e), "err"); } };
  const label = (rt: string, act: string) => meta?.actions[rt as keyof Meta["actions"]]?.find((m) => m.action === act)?.label_zh ?? act;
  const link = (g: Grant) => g.resource_type === "container" ? `/containers/${g.resource_key.slice(6)}` : g.resource_type === "compose" ? `/compose/${g.resource_key.slice(6)}` : `/images`;

  if (err) return <><div className="crumbs"><Link to="/agents">Agents</Link></div><div className="err">{err}</div></>;
  if (!a) return <div className="empty">加载中…</div>;
  const live = grants.filter((g) => ["active", "pending", "paused"].includes(g.effective_status));
  return (
    <>
      <div className="crumbs"><Link to="/agents">Agents</Link> / {a.name}</div>
      <div className="page-head">
        <div><h1>{a.name} {a.status === "active" ? <Badge tone="green">启用</Badge> : <Badge tone="red">已禁用</Badge>}</h1>
          <div className="sub">{a.type || "未设置类型"} · 凭证 <span className="mono">{a.credential_prefix}…</span> · 最后访问 {timeAgo(a.last_seen_at)} · 注册于 {fmtTime(a.created_at)}{a.note && ` · ${a.note}`}</div></div>
        <div className="actions">
          <button className="btn" onClick={() => setEditing(true)}>编辑</button>
          {a.status === "active"
            ? <button className="btn" onClick={() => { if (confirm("禁用后该 Agent 的所有请求会立即被拒绝。继续？")) op(() => patch(`/api/admin/agents/${id}`, { status: "disabled" }), "已禁用"); }}>禁用</button>
            : <button className="btn" onClick={() => op(() => patch(`/api/admin/agents/${id}`, { status: "active" }), "已启用")}>启用</button>}
          <button className="btn" onClick={() => { if (confirm("撤销该 Agent 的全部授权？")) op(() => post(`/api/admin/agents/${id}/revoke-all`), "已撤销全部授权"); }}>撤销全部授权</button>
          <button className="btn" onClick={async () => { if (!confirm("重新生成凭证会让旧凭证立即失效，需要更新 Agent 端配置。继续？")) return; try { const r = await post<{ credential: string }>(`/api/admin/agents/${id}/rotate`); setRotated(r.credential); load(); } catch (e) { toast(errMsg(e), "err"); } }}>重新生成凭证</button>
          <button className="btn danger" onClick={() => { if (confirm(`删除 Agent ${a.name} 及其全部授权？`)) op(async () => { await del(`/api/admin/agents/${id}`); nav("/agents"); }, "已删除"); }}>删除</button>
        </div>
      </div>
      <div className="section">
        <h2>授权（{live.length} 条有效）</h2>
        <div className="tbl-wrap"><table>
          <thead><tr><th>资源</th><th>权限</th><th>类型</th><th>状态</th><th></th></tr></thead>
          <tbody>
            {grants.map((g) => (
              <tr key={g.id}>
                <td><Badge>{{ container: "容器", compose: "Compose", image: "镜像" }[g.resource_type]}</Badge> <Link to={link(g)}>{g.resource_label}</Link>{g.note && <div className="note">{g.note}</div>}</td>
                <td>{g.actions.map((x) => label(g.resource_type, x)).join("、")}</td>
                <td>{g.mode === "persistent" ? "长期" : `临时 · ${g.effective_status === "active" ? remaining(g.expires_at) : `${Math.round(g.duration_seconds / 60)} 分钟`}`}</td>
                <td><GrantStatusBadge status={g.effective_status} /></td>
                <td className="actions">
                  {g.effective_status === "active" && <button className="btn sm" onClick={() => op(() => post(`/api/admin/grants/${g.id}/pause`), "已暂停")}>暂停</button>}
                  {g.effective_status === "paused" && <button className="btn sm" onClick={() => op(() => post(`/api/admin/grants/${g.id}/resume`), "已恢复")}>恢复</button>}
                  {["active", "pending", "paused"].includes(g.effective_status) && <button className="btn sm danger" onClick={() => op(() => post(`/api/admin/grants/${g.id}/revoke`), "已撤销")}>撤销</button>}
                  {["revoked", "expired"].includes(g.effective_status) && <button className="btn sm" onClick={() => op(() => del(`/api/admin/grants/${g.id}`), "已删除")}>删除记录</button>}
                </td>
              </tr>
            ))}
            {grants.length === 0 && <tr><td colSpan={5}><Empty title="这个 Agent 还没有任何授权">到容器、Compose 或镜像页面的 AI Access 面板创建授权。</Empty></td></tr>}
          </tbody>
        </table></div>
      </div>
      <div className="section">
        <h2>最近操作</h2>
        <p className="note"><Link to={`/audit?agent_id=${a.id}`}>在审计日志中查看该 Agent 的全部操作</Link></p>
      </div>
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
