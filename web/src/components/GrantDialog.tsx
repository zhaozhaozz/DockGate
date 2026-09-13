import { useEffect, useMemo, useState } from "react";
import { get, loadMeta, post } from "../api";
import type { Action, ActionMeta, Agent, Grant, GrantWithInvite, Meta, ResourceType } from "../types";
import { errMsg } from "../util";
import { Modal } from "./Modal";
import { Ticket } from "./Ticket";

const DURATIONS = [
  { v: 600, l: "10 分钟" }, { v: 3600, l: "1 小时" }, { v: 86400, l: "24 小时" }, { v: 7 * 86400, l: "7 天" },
];

type Props = {
  resourceType: ResourceType;
  resourceId: string;      // container id, compose project name, or image repository
  resourceLabel: string;
  onClose: () => void;
  onCreated?: (g: Grant) => void;
};

// GrantDialog is the "create AI authorization" form: agent, preset,
// advanced actions, validity. On success it shows the Ticket.
export function GrantDialog({ resourceType, resourceId, resourceLabel, onClose, onCreated }: Props) {
  const [meta, setMeta] = useState<Meta | null>(null);
  const [agents, setAgents] = useState<Agent[]>([]);
  const [agentId, setAgentId] = useState("");
  const [preset, setPreset] = useState<"readonly" | "operate" | "full">("readonly");
  const [actions, setActions] = useState<Set<Action>>(new Set());
  const [mode, setMode] = useState<"temporary" | "persistent">("temporary");
  const [duration, setDuration] = useState(3600);
  const [note, setNote] = useState("");
  const [busy, setBusy] = useState(false);
  const [err, setErr] = useState("");
  const [result, setResult] = useState<GrantWithInvite | null>(null);

  useEffect(() => {
    loadMeta().then(setMeta);
    get<Agent[]>("/api/admin/agents").then((xs) => { setAgents(xs); const first = xs.find((a) => a.status === "active"); if (first) setAgentId(first.id); });
  }, []);

  const actionMeta: ActionMeta[] = useMemo(() => meta?.actions[resourceType] ?? [], [meta, resourceType]);

  // applying a preset never ticks high-risk actions; they must be chosen by hand
  useEffect(() => {
    if (!meta) return;
    const base = meta.presets[resourceType][preset] ?? [];
    setActions(new Set(base.filter((a) => !actionMeta.find((m) => m.action === a)?.high_risk)));
  }, [meta, preset, resourceType, actionMeta]);

  const toggle = (a: Action) => setActions((s) => { const n = new Set(s); n.has(a) ? n.delete(a) : n.add(a); return n; });

  const submit = async () => {
    setBusy(true); setErr("");
    try {
      const res = await post<GrantWithInvite>("/api/admin/grants", {
        agent_id: agentId || "", resource_type: resourceType, resource_id: resourceId, preset,
        actions: [...actions], mode, duration_seconds: mode === "temporary" ? duration : 0, note,
      });
      setResult(res); onCreated?.(res.grant);
    } catch (e) { setErr(errMsg(e)); } finally { setBusy(false); }
  };

  const kind = { container: "容器", compose: "Compose 项目", image: "镜像仓库" }[resourceType];

  if (result) {
    return (
      <Modal title="授权已创建" onClose={onClose} foot={<button className="btn primary" onClick={onClose}>完成</button>}>
        <p className="note" style={{ marginBottom: 10 }}>把下面这句话粘贴给 Agent。Agent 兑换邀请后，授权才开始生效；在此之前显示为“待兑换”。</p>
        <Ticket result={result} />
      </Modal>
    );
  }

  return (
    <Modal title={`授权给 AI：${kind} ${resourceLabel}`} onClose={onClose}
      foot={<><button className="btn" onClick={onClose}>取消</button><button className="btn primary" disabled={busy || actions.size === 0 || (mode === "persistent" && !agentId)} onClick={submit}>{busy ? "创建中…" : "创建授权并生成邀请"}</button></>}>
      {err && <div className="err">{err}</div>}
      <div className="field">
        <label>Agent</label>
        <select value={agentId} onChange={(e) => setAgentId(e.target.value)}>
          {mode === "temporary" && <option value="">未注册的新 Agent（兑换邀请时自动注册）</option>}
          {agents.map((a) => <option key={a.id} value={a.id} disabled={a.status !== "active"}>{a.name}{a.type ? ` · ${a.type}` : ""}{a.status !== "active" ? "（已禁用）" : ""}</option>)}
        </select>
        <span className="hint">{agents.length === 0 ? "还没有注册的 Agent；临时授权可以让 Agent 在兑换时自行注册，长期授权必须先在 Agents 页面创建。" : "长期授权必须绑定已注册的 Agent。"}</span>
      </div>
      <div className="field">
        <label>权限预设</label>
        <div className="choice">
          {([["readonly", "只读"], ["operate", "运行"], ["full", "完整管理"]] as const).map(([v, l]) => (
            <label key={v}><input type="radio" name="preset" checked={preset === v} onChange={() => setPreset(v)} />{l}</label>
          ))}
        </div>
      </div>
      <div className="field">
        <label>高级权限</label>
        <div className="checks">
          {actionMeta.map((m) => (
            <label key={m.action} className={m.high_risk ? "risk" : ""}>
              <input type="checkbox" checked={actions.has(m.action)} onChange={() => toggle(m.action)} />
              <span>{m.label_zh}<small>{m.action}{m.high_risk ? " · 高风险" : ""}</small></span>
            </label>
          ))}
        </div>
        <span className="hint">高风险权限（exec、删除、down）不会被预设自动勾选，需要单独确认。</span>
      </div>
      <div className="field">
        <label>有效期</label>
        <div className="choice">
          <label><input type="radio" name="mode" checked={mode === "temporary"} onChange={() => setMode("temporary")} />临时</label>
          <label><input type="radio" name="mode" checked={mode === "persistent"} onChange={() => { setMode("persistent"); if (!agentId && agents[0]) setAgentId(agents[0].id); }} />长期</label>
        </div>
        {mode === "temporary" ? (
          <div className="choice" style={{ marginTop: 6 }}>
            {DURATIONS.map((d) => <label key={d.v}><input type="radio" name="dur" checked={duration === d.v} onChange={() => setDuration(d.v)} />{d.l}</label>)}
          </div>
        ) : <span className="hint">长期授权没有到期时间，但可以随时暂停、修改或撤销。</span>}
      </div>
      <div className="field">
        <label>备注（可选）</label>
        <input type="text" value={note} onChange={(e) => setNote(e.target.value)} placeholder="例如：排查 502 问题" />
      </div>
    </Modal>
  );
}
