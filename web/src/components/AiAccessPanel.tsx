import { useCallback, useEffect, useState } from "react";
import { Link } from "react-router-dom";
import { del, get, loadMeta, patch, post } from "../api";
import type { ActionMeta, Grant, GrantWithInvite, ResourceType } from "../types";
import { errMsg, fmtTime, remaining } from "../util";
import { GrantStatusBadge } from "./Bits";
import { GrantDialog } from "./GrantDialog";
import { Modal } from "./Modal";
import { Ticket } from "./Ticket";
import { useToast } from "./Toast";
import { useConfirm } from "./Confirm";

type Props = { resourceType: ResourceType; resourceKey: string; resourceId: string; resourceLabel: string };

// AiAccessPanel lists the grants on one resource and hosts the create flow.
export function AiAccessPanel({ resourceType, resourceKey, resourceId, resourceLabel }: Props) {
  const [grants, setGrants] = useState<Grant[]>([]);
  const [meta, setMeta] = useState<ActionMeta[]>([]);
  const [creating, setCreating] = useState(false);
  const [editing, setEditing] = useState<Grant | null>(null);
  const [reinvite, setReinvite] = useState<GrantWithInvite | null>(null);
  const [showAll, setShowAll] = useState(false);
  const toast = useToast();
  const confirm = useConfirm();

  const load = useCallback(() => {
    get<Grant[]>(`/api/admin/grants?resource_type=${resourceType}&resource_key=${encodeURIComponent(resourceKey)}`).then(setGrants).catch((e) => toast(errMsg(e), "err"));
  }, [resourceType, resourceKey, toast]);

  useEffect(() => { load(); loadMeta().then((m) => setMeta(m.actions[resourceType])); }, [load, resourceType]);
  useEffect(() => { const t = setInterval(load, 30000); return () => clearInterval(t); }, [load]);

  const label = (a: string) => meta.find((m) => m.action === a)?.label_zh ?? a;
  const op = async (fn: () => Promise<unknown>, okMsg: string) => {
    try { await fn(); toast(okMsg); load(); } catch (e) { toast(errMsg(e), "err"); }
  };

  const live = grants.filter((g) => ["active", "pending", "paused"].includes(g.effective_status));
  const shown = showAll ? grants : live;

  return (
    <div className="panel">
      <div className="panel-head">
        <h2 style={{ margin: 0 }}>AI Access</h2>
        <button className="btn sm primary" onClick={() => setCreating(true)}>+ 创建 AI 授权</button>
      </div>
      <div className="panel-body">
        {shown.length === 0 && <div className="empty"><b>还没有 Agent 能访问这个资源</b>创建授权后会生成一句话，复制给 Agent 即可。</div>}
        {shown.map((g) => (
          <div className="grant" key={g.id}>
            <div className="who">
              <span>{g.agent_id ? <Link to={`/agents/${g.agent_id}`}>{g.agent_name || g.agent_id}</Link> : <span className="note">待注册的 Agent</span>}</span>
              <GrantStatusBadge status={g.effective_status} />
            </div>
            <div className="acts">{g.actions.map(label).join("、")}</div>
            <div className="when">
              {g.mode === "persistent" ? "长期授权" : `临时授权 · ${g.effective_status === "active" ? remaining(g.expires_at) : `${Math.round(g.duration_seconds / 60)} 分钟`}`}
              {g.effective_status === "pending" && g.invite && (g.invite.expired ? " · 邀请已过期" : ` · 邀请 ${remaining(g.invite.expires_at)}`)}
              {g.effective_status === "expired" && ` · 到期于 ${fmtTime(g.expires_at)}`}
              {g.note && ` · ${g.note}`}
            </div>
            <div className="ops">
              {["active", "paused"].includes(g.effective_status) && <button className="btn sm" onClick={() => setEditing(g)}>修改</button>}
              {g.effective_status === "active" && <button className="btn sm" onClick={() => op(() => post(`/api/admin/grants/${g.id}/pause`), "已暂停")}>暂停</button>}
              {g.effective_status === "paused" && <button className="btn sm" onClick={() => op(() => post(`/api/admin/grants/${g.id}/resume`), "已恢复")}>恢复</button>}
              {g.effective_status === "pending" && <button className="btn sm" onClick={async () => { try { setReinvite(await post<GrantWithInvite>(`/api/admin/grants/${g.id}/reinvite`)); load(); } catch (e) { toast(errMsg(e), "err"); } }}>重新生成邀请</button>}
              {["active", "pending", "paused"].includes(g.effective_status) && <button className="btn sm danger" onClick={async () => { if (await confirm({ title: `撤销 ${g.agent_name || "待注册 Agent"} 的这条授权？`, body: "Agent 的下一次请求会立即被拒绝。", confirmLabel: "撤销", danger: true })) op(() => post(`/api/admin/grants/${g.id}/revoke`), "已撤销"); }}>撤销</button>}
              {["revoked", "expired"].includes(g.effective_status) && <button className="btn sm" onClick={() => op(() => del(`/api/admin/grants/${g.id}`), "已删除")}>删除记录</button>}
            </div>
          </div>
        ))}
        {grants.length > live.length && <button className="btn link sm" style={{ marginTop: 8 }} onClick={() => setShowAll(!showAll)}>{showAll ? "只看有效的" : `显示 ${grants.length - live.length} 条已失效的授权`}</button>}
      </div>
      {creating && <GrantDialog resourceType={resourceType} resourceId={resourceId} resourceLabel={resourceLabel} onClose={() => { setCreating(false); load(); }} />}
      {editing && <EditGrant grant={editing} meta={meta} onClose={() => { setEditing(null); load(); }} />}
      {reinvite && <Modal title="新的邀请" onClose={() => setReinvite(null)} foot={<button className="btn primary" onClick={() => setReinvite(null)}>完成</button>}><Ticket result={reinvite} /></Modal>}
    </div>
  );
}

export function EditGrant({ grant, meta, onClose }: { grant: Grant; meta: ActionMeta[]; onClose: () => void }) {
  const [actions, setActions] = useState<Set<string>>(new Set(grant.actions));
  const [note, setNote] = useState(grant.note);
  const [err, setErr] = useState("");
  const toast = useToast();
  const save = async () => {
    try { await patch(`/api/admin/grants/${grant.id}`, { actions: [...actions], note }); toast("已更新，下一次请求生效"); onClose(); } catch (e) { setErr(errMsg(e)); }
  };
  return (
    <Modal title={`修改授权：${grant.agent_name || ""} → ${grant.resource_label}`} onClose={onClose}
      foot={<><button className="btn" onClick={onClose}>取消</button><button className="btn primary" disabled={actions.size === 0} onClick={save}>保存</button></>}>
      {err && <div className="err">{err}</div>}
      <div className="field"><label>权限</label>
        <div className="checks">
          {meta.map((m) => (
            <label key={m.action} className={m.high_risk ? "risk" : ""}>
              <input type="checkbox" checked={actions.has(m.action)} onChange={() => setActions((s) => { const n = new Set(s); n.has(m.action) ? n.delete(m.action) : n.add(m.action); return n; })} />
              <span>{m.label_zh}<small>{m.action}</small></span>
            </label>
          ))}
        </div>
      </div>
      <div className="field"><label>备注</label><input type="text" value={note} onChange={(e) => setNote(e.target.value)} /></div>
    </Modal>
  );
}
