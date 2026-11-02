import { useCallback, useEffect, useMemo, useState } from "react";
import { Link } from "react-router-dom";
import { del, get, loadMeta, post } from "../api";
import { EditGrant } from "../components/AiAccessPanel";
import { Badge, Empty, GrantStatusBadge } from "../components/Bits";
import { useConfirm } from "../components/Confirm";
import { isLiveGrant } from "../components/GrantCount";
import { Modal } from "../components/Modal";
import { Th, useSort } from "../components/Sort";
import { Ticket } from "../components/Ticket";
import { useToast } from "../components/Toast";
import type { Agent, Grant, GrantWithInvite, Meta, ResourceType } from "../types";
import { errMsg, fmtTime, grantResourceLink, remaining } from "../util";

const KIND: Record<ResourceType, string> = { container: "容器", compose: "Compose", image: "镜像" };

const columns = {
  resource: (g: Grant) => `${g.resource_type} ${g.resource_label}`,
  agent: (g: Grant) => g.agent_name ?? "",
  actions: (g: Grant) => g.actions.length,
  validity: (g: Grant) => (g.mode === "persistent" ? "0" : "1" + (g.expires_at ?? "")),
  status: (g: Grant) => g.effective_status,
  created: (g: Grant) => new Date(g.created_at),
};

// Grants is the overview of who can do what: every grant across containers,
// Compose projects and image repositories, with the same actions as the AI
// Access panel. New grants are still created on the resource pages.
export function Grants() {
  const toast = useToast();
  const confirm = useConfirm();
  const [items, setItems] = useState<Grant[] | null>(null);
  const [agents, setAgents] = useState<Agent[]>([]);
  const [meta, setMeta] = useState<Meta | null>(null);
  const [err, setErr] = useState("");
  const [type, setType] = useState("");
  const [agentId, setAgentId] = useState("");
  const [q, setQ] = useState("");
  const [showAll, setShowAll] = useState(false);
  const [editing, setEditing] = useState<Grant | null>(null);
  const [reinvite, setReinvite] = useState<GrantWithInvite | null>(null);

  const load = useCallback(() => { get<Grant[]>("/api/admin/grants").then((xs) => { setItems(xs); setErr(""); }).catch((e) => setErr(errMsg(e))); }, []);
  useEffect(() => {
    load();
    get<Agent[]>("/api/admin/agents").then(setAgents).catch(() => {});
    loadMeta().then(setMeta).catch(() => {});
    const t = setInterval(load, 30000);
    return () => clearInterval(t);
  }, [load]);

  const label = (g: Grant, a: string) => meta?.actions[g.resource_type]?.find((m) => m.action === a)?.label_zh ?? a;
  const op = async (fn: () => Promise<unknown>, ok: string) => { try { await fn(); toast(ok); load(); } catch (e) { toast(errMsg(e), "err"); } };

  const all = items ?? [];
  const needle = q.trim().toLowerCase();
  const filtered = useMemo(() => all.filter((g) => (!type || g.resource_type === type) && (!agentId || g.agent_id === agentId)
    && (!needle || g.resource_label.toLowerCase().includes(needle) || (g.note ?? "").toLowerCase().includes(needle))), [all, type, agentId, needle]);
  const live = useMemo(() => filtered.filter(isLiveGrant), [filtered]);
  const { sorted, sort, toggle } = useSort(showAll ? filtered : live, columns, { key: "created", dir: "desc" }, "grants");
  const ended = filtered.length - live.length;

  return (
    <>
      <div className="page-head">
        <div><h1>授权</h1><div className="sub">{items ? `${all.filter(isLiveGrant).length} 条有效授权，共 ${all.length} 条` : "加载中…"}。新授权在容器、Compose 项目或镜像页面的 AI Access 面板创建；修改、暂停和撤销在下一次请求时生效。</div></div>
      </div>
      {err && <div className="err">{err}</div>}
      <div className="filters" style={{ marginBottom: 12 }}>
        <select value={type} onChange={(e) => setType(e.target.value)} style={{ maxWidth: 160 }}><option value="">全部资源</option><option value="container">容器</option><option value="compose">Compose 项目</option><option value="image">镜像仓库</option></select>
        <select value={agentId} onChange={(e) => setAgentId(e.target.value)} style={{ maxWidth: 240 }}><option value="">全部 Agent</option>{agents.map((a) => <option key={a.id} value={a.id}>{a.name}</option>)}</select>
        <input type="text" placeholder="按资源名称或备注筛选" value={q} onChange={(e) => setQ(e.target.value)} style={{ maxWidth: 280 }} />
      </div>
      <div className="tbl-wrap">
        <table>
          <thead><tr>
            <Th k="resource" sort={sort} onSort={toggle}>资源</Th><Th k="agent" sort={sort} onSort={toggle}>Agent</Th><Th k="actions" sort={sort} onSort={toggle}>权限</Th>
            <Th k="validity" sort={sort} onSort={toggle}>有效期</Th><Th k="status" sort={sort} onSort={toggle}>状态</Th><Th k="created" sort={sort} onSort={toggle}>创建时间</Th><th></th>
          </tr></thead>
          <tbody>
            {sorted.map((g) => (
              <tr key={g.id}>
                <td><Badge>{KIND[g.resource_type]}</Badge> <Link to={grantResourceLink(g)}>{g.resource_label}</Link>{g.note && <div className="note">{g.note}</div>}</td>
                <td>{g.agent_id ? <Link to={`/agents/${g.agent_id}`}>{g.agent_name || g.agent_id}</Link> : <span className="note">待注册的 Agent</span>}</td>
                <td>{g.actions.map((a) => label(g, a)).join("、")}</td>
                <td className="nowrap">{g.mode === "persistent" ? "长期" : `临时 · ${g.effective_status === "active" ? remaining(g.expires_at) : `${Math.round(g.duration_seconds / 60)} 分钟`}`}
                  {g.effective_status === "pending" && g.invite && <div className="note">{g.invite.expired ? "邀请已过期" : `邀请${remaining(g.invite.expires_at)}`}</div>}</td>
                <td><GrantStatusBadge status={g.effective_status} /></td>
                <td className="nowrap">{fmtTime(g.created_at)}</td>
                <td className="actions">
                  {["active", "paused"].includes(g.effective_status) && <button className="btn sm" onClick={() => setEditing(g)}>修改</button>}
                  {g.effective_status === "active" && <button className="btn sm" onClick={() => op(() => post(`/api/admin/grants/${g.id}/pause`), "已暂停")}>暂停</button>}
                  {g.effective_status === "paused" && <button className="btn sm" onClick={() => op(() => post(`/api/admin/grants/${g.id}/resume`), "已恢复")}>恢复</button>}
                  {g.effective_status === "pending" && <button className="btn sm" onClick={async () => { try { setReinvite(await post<GrantWithInvite>(`/api/admin/grants/${g.id}/reinvite`)); load(); } catch (e) { toast(errMsg(e), "err"); } }}>重新生成邀请</button>}
                  {isLiveGrant(g) && <button className="btn sm danger" onClick={async () => { if (await confirm({ title: `撤销对 ${g.resource_label} 的授权？`, body: `${g.agent_name || "待注册 Agent"} 的下一次请求会立即被拒绝。`, confirmLabel: "撤销", danger: true })) op(() => post(`/api/admin/grants/${g.id}/revoke`), "已撤销"); }}>撤销</button>}
                  {!isLiveGrant(g) && <button className="btn sm" onClick={() => op(() => del(`/api/admin/grants/${g.id}`), "已删除")}>删除记录</button>}
                </td>
              </tr>
            ))}
            {items && all.length === 0 && <tr><td colSpan={7}><Empty title="还没有任何授权">打开一个容器、Compose 项目或镜像，在右侧 AI Access 面板创建授权，把生成的一句话交给 Agent。</Empty></td></tr>}
            {items && all.length > 0 && sorted.length === 0 && <tr><td colSpan={7}><Empty title={filtered.length === 0 ? "没有匹配的授权" : "没有有效的授权"}>{filtered.length > 0 && "已撤销和已过期的授权默认收起。"}</Empty></td></tr>}
          </tbody>
        </table>
      </div>
      {ended > 0 && <button className="btn link sm" style={{ marginTop: 10 }} onClick={() => setShowAll(!showAll)}>{showAll ? "只看有效的" : `显示 ${ended} 条已失效的授权`}</button>}
      {editing && meta && <EditGrant grant={editing} meta={meta.actions[editing.resource_type] ?? []} onClose={() => { setEditing(null); load(); }} />}
      {reinvite && <Modal title="新的邀请" onClose={() => setReinvite(null)} foot={<button className="btn primary" onClick={() => setReinvite(null)}>完成</button>}><Ticket result={reinvite} /></Modal>}
    </>
  );
}
