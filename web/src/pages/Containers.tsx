import { useCallback, useEffect, useMemo, useState } from "react";
import { Link, useNavigate, useParams } from "react-router-dom";
import { del, get, post } from "../api";
import { AiAccessPanel } from "../components/AiAccessPanel";
import { Badge, Empty, StatusDot, Tabs } from "../components/Bits";
import { LogViewer } from "../components/LogViewer";
import { ContainerHealthBadge, ContainerStateBadge } from "../components/ContainerStatus";
import { GrantCount, useLiveGrants } from "../components/GrantCount";
import { stateRank, Th, useSort } from "../components/Sort";
import { useToast } from "../components/Toast";
import { useConfirm } from "../components/Confirm";
import type { ContainerDetail as CD, ContainerStats, ContainerSummary, ExecResult, RecreateOutput } from "../types";
import { errMsg, fmtBytes, fmtTime, imageLabel, mountLabel, portLabels, shortId } from "../util";

const containerColumns = {
  name: (c: ContainerSummary) => c.name,
  image: (c: ContainerSummary) => c.image,
  project: (c: ContainerSummary) => c.compose_project ?? "",
  ports: (c: ContainerSummary) => c.ports.find((p) => p.host_port)?.host_port ?? c.ports[0]?.container_port,
  state: (c: ContainerSummary) => stateRank(c.state),
};

function ports(p: ContainerSummary["ports"]): string {
  const pub = portLabels(p, true);
  return (pub.length ? pub : portLabels(p)).join(", ");
}

export function Containers() {
  const [items, setItems] = useState<ContainerSummary[] | null>(null);
  const [err, setErr] = useState("");
  const [q, setQ] = useState("");
  const nav = useNavigate();
  const grants = useLiveGrants();
  const grantsOf = (c: ContainerSummary) => grants.get(`container:local/${c.id}`);
  const load = useCallback(() => get<ContainerSummary[]>("/api/admin/containers").then(setItems).catch((e) => setErr(errMsg(e))), []);
  useEffect(() => { load(); const t = setInterval(load, 10000); return () => clearInterval(t); }, [load]);
  const needle = q.trim().toLowerCase();
  const shown = (items ?? []).filter((c) => !needle || [c.name, c.image, c.compose_project ?? ""].some((v) => v.toLowerCase().includes(needle)));
  const columns = useMemo(() => ({ ...containerColumns, ai: (c: ContainerSummary) => grantsOf(c)?.length ?? 0 }), [grants]); // eslint-disable-line react-hooks/exhaustive-deps
  const { sorted, sort, toggle } = useSort(shown, columns, { key: "name", dir: "asc" }, "containers");
  const running = (items ?? []).filter((c) => c.state === "running").length;
  return (
    <>
      <div className="page-head">
        <div><h1>容器</h1><div className="sub">{items ? `${items.length} 个容器，${running} 个运行中` : "加载中…"}</div></div>
        <div className="actions"><input type="text" placeholder="按名称、镜像或项目筛选" value={q} onChange={(e) => setQ(e.target.value)} style={{ width: 240 }} /><Link className="btn primary" to="/containers/new">创建容器</Link></div>
      </div>
      {err && <div className="err">{err}</div>}
      <div className="tbl-wrap">
        <table>
          <thead><tr><Th k="name" sort={sort} onSort={toggle}>名称</Th><Th k="image" sort={sort} onSort={toggle}>镜像</Th><Th k="project" sort={sort} onSort={toggle}>Compose 项目</Th><Th k="ports" sort={sort} onSort={toggle}>端口</Th><Th k="ai" sort={sort} onSort={toggle}>AI 授权</Th><Th k="state" sort={sort} onSort={toggle}>状态</Th></tr></thead>
          <tbody>
            {sorted.map((c) => (
              <tr key={c.id} className="row-link" onClick={() => nav(`/containers/${c.id}`)}>
                <td><StatusDot state={c.state} /><b>{c.name}</b>{c.health && <> <ContainerHealthBadge health={c.health} /></>}</td>
                <td className="mono" title={c.image}>{imageLabel(c.image)}</td>
                <td>{c.compose_project ? <Link to={`/compose/${c.compose_project}`} onClick={(e) => e.stopPropagation()}>{c.compose_project}</Link> : <span className="note">独立容器</span>}</td>
                <td className="mono">{ports(c.ports)}</td>
                <td><GrantCount grants={grantsOf(c)} /></td>
                <td><ContainerStateBadge state={c.state} status={c.status} /></td>
              </tr>
            ))}
            {items && shown.length === 0 && <tr><td colSpan={6}><Empty title="没有匹配的容器" /></td></tr>}
          </tbody>
        </table>
      </div>
    </>
  );
}

export function ContainerDetail() {
  const { id = "" } = useParams();
  const nav = useNavigate();
  const toast = useToast();
  const confirm = useConfirm();
  const [c, setC] = useState<CD | null>(null);
  const [err, setErr] = useState("");
  const [tab, setTab] = useState<"logs" | "stats" | "exec" | "info">("logs");
  const [busy, setBusy] = useState("");
  const load = useCallback(() => get<CD>(`/api/admin/containers/${id}`).then((d) => { setC(d); setErr(""); }).catch((e) => setErr(errMsg(e))), [id]);
  useEffect(() => { load(); const t = setInterval(load, 10000); return () => clearInterval(t); }, [load]);

  const act = async (verb: string) => {
    setBusy(verb);
    try { await post(`/api/admin/containers/${id}/${verb}`); toast(`已${{ start: "启动", stop: "停止", restart: "重启" }[verb]}`); await load(); } catch (e) { toast(errMsg(e), "err"); } finally { setBusy(""); }
  };
  const recreate = async () => {
    if (!c || !(await confirm({ title: `更新重建 ${c.name}？`, body: "会拉取最新镜像并用相同配置重建容器：容器 ID 会变，数据卷和 AI 授权保留。", confirmLabel: "更新重建" }))) return;
    setBusy("recreate");
    try {
      const out = await post<RecreateOutput>(`/api/admin/containers/${id}/recreate`, { pull: true });
      toast(`已重建${out.result.pulled ? "（已拉取镜像）" : ""}，${out.migrated_grants} 条授权已迁移`);
      nav(`/containers/${out.result.new_id}`, { replace: true });
    } catch (e) { toast(errMsg(e), "err"); } finally { setBusy(""); }
  };
  const remove = async () => {
    if (!c || !(await confirm({ title: `删除容器 ${c.name}？`, body: "此操作不可撤销，相关 AI 授权会同时失效。", confirmLabel: "删除", danger: true }))) return;
    try { await del(`/api/admin/containers/${id}?force=1`); toast("已删除"); nav("/containers"); } catch (e) { toast(errMsg(e), "err"); }
  };

  if (err) return <><div className="crumbs"><Link to="/containers">容器</Link></div><div className="err">{err}</div></>;
  if (!c) return <div className="empty">加载中…</div>;
  return (
    <>
      <div className="crumbs"><Link to="/containers">容器</Link> / {c.name}</div>
      <div className="page-head">
        <div>
          <h1><StatusDot state={c.state} />{c.name}</h1>
          <div className="sub"><ContainerStateBadge state={c.state} status={c.status} /> <ContainerHealthBadge health={c.health} /> · <span className="mono" title={c.image}>{imageLabel(c.image)}</span>{c.compose_project ? <> · 属于 <Link to={`/compose/${c.compose_project}`}>{c.compose_project}</Link> / {c.compose_service}，更新请在项目页「拉取镜像」后「部署」</> : " · 独立容器"}</div>
        </div>
        <div className="actions">
          {c.state !== "running" && <button className="btn" disabled={!!busy} onClick={() => act("start")}>启动</button>}
          {c.state === "running" && <button className="btn" disabled={!!busy} onClick={() => act("stop")}>停止</button>}
          <button className="btn" disabled={!!busy} onClick={() => act("restart")}>{busy === "restart" ? "重启中…" : "重启"}</button>
          {!c.compose_project && <button className="btn" disabled={!!busy} onClick={recreate}>{busy === "recreate" ? "更新中…" : "更新重建"}</button>}
          {!c.compose_project && <Link className="btn" to={`/containers/${id}/edit`}>编辑</Link>}
          <button className="btn danger" onClick={remove}>删除</button>
        </div>
      </div>
      <div className="detail">
        <div>
          <Tabs value={tab} onChange={setTab} items={[{ key: "logs", label: "日志" }, { key: "stats", label: "资源占用" }, { key: "exec", label: "执行命令" }, { key: "info", label: "详细信息" }]} />
          {tab === "logs" && <LogViewer base={`/api/admin/containers/${id}/logs`} />}
          {tab === "stats" && <Stats id={id} running={c.state === "running"} />}
          {tab === "exec" && <Exec id={id} running={c.state === "running"} />}
          {tab === "info" && <Info c={c} />}
        </div>
        <AiAccessPanel resourceType="container" resourceKey={`local/${c.id}`} resourceId={c.id} resourceLabel={c.name} />
      </div>
    </>
  );
}

function Info({ c }: { c: CD }) {
  return (
    <dl className="kv">
      <dt>ID</dt><dd className="mono">{c.id}</dd>
      <dt>镜像</dt><dd className="mono">{c.image} <span className="note">({shortId(c.image_id)})</span></dd>
      <dt>命令</dt><dd className="mono">{c.command || "-"}</dd>
      <dt>创建时间</dt><dd>{fmtTime(c.created)}</dd>
      <dt>启动时间</dt><dd>{fmtTime(c.started_at)}</dd>
      {c.state !== "running" && <><dt>退出</dt><dd>退出码 {c.exit_code}，{fmtTime(c.finished_at)}</dd></>}
      <dt>重启策略</dt><dd>{c.restart_policy || "no"} <span className="note">· 已重启 {c.restart_count} 次</span></dd>
      <dt>端口</dt><dd className="mono">{ports(c.ports) || "-"}</dd>
      <dt>网络</dt><dd>{c.networks.length ? c.networks.map((n) => <div key={n.name}>{n.name} <span className="mono">{n.ip_address}</span>{n.aliases?.length ? <span className="note"> · {n.aliases.join(", ")}</span> : null}</div>) : "-"}</dd>
      <dt>挂载</dt><dd>{c.mounts.length ? c.mounts.map((m, i) => <div key={i} className="mono">{mountLabel(m)}{m.type === "volume" && m.source ? <span className="note"> · {m.source}</span> : null}</div>) : "-"}</dd>
      <dt>环境变量</dt><dd>{c.env_keys?.length ? <span className="mono">{c.env_keys.join(", ")}</span> : "-"}<div className="note">只显示变量名；值不会暴露给 Agent，管理员可在“编辑”中查看和修改。</div></dd>
      <dt>其他</dt><dd>{c.privileged && <Badge tone="red">privileged</Badge>} {c.tty && <Badge>tty</Badge>} {c.platform}</dd>
      <dt>标签</dt><dd>{c.labels && Object.keys(c.labels).length ? Object.entries(c.labels).map(([k, v]) => <div key={k} className="mono">{k}={v}</div>) : "-"}</dd>
    </dl>
  );
}

function Stats({ id, running }: { id: string; running: boolean }) {
  const [s, setS] = useState<ContainerStats | null>(null);
  const [err, setErr] = useState("");
  useEffect(() => {
    if (!running) return;
    let stop = false;
    const tick = () => get<ContainerStats>(`/api/admin/containers/${id}/stats`).then((x) => { if (!stop) setS(x); }).catch((e) => setErr(errMsg(e)));
    tick(); const t = setInterval(tick, 3000);
    return () => { stop = true; clearInterval(t); };
  }, [id, running]);
  if (!running) return <div className="empty">容器未运行，没有资源占用数据。</div>;
  if (err) return <div className="err">{err}</div>;
  if (!s) return <div className="empty">采样中…</div>;
  return (
    <div className="stat-row">
      <div className="stat"><div className="v">{s.cpu_percent.toFixed(1)}%</div><div className="k">CPU（{s.online_cpus} 核）</div></div>
      <div className="stat"><div className="v">{fmtBytes(s.memory_usage)}</div><div className="k">内存 {s.memory_limit ? `/ ${fmtBytes(s.memory_limit)} (${s.memory_percent.toFixed(1)}%)` : ""}</div></div>
      <div className="stat"><div className="v">{fmtBytes(s.net_rx)} ↓</div><div className="k">网络接收 · 发送 {fmtBytes(s.net_tx)}</div></div>
      <div className="stat"><div className="v">{fmtBytes(s.block_read)}</div><div className="k">磁盘读 · 写 {fmtBytes(s.block_write)}</div></div>
      <div className="stat"><div className="v">{s.pids}</div><div className="k">进程数</div></div>
    </div>
  );
}

function Exec({ id, running }: { id: string; running: boolean }) {
  const [cmd, setCmd] = useState("");
  const [timeout, setTo] = useState(30);
  const [res, setRes] = useState<ExecResult | null>(null);
  const [err, setErr] = useState("");
  const [busy, setBusy] = useState(false);
  const run = async () => {
    if (!cmd.trim()) return;
    setBusy(true); setErr(""); setRes(null);
    try { setRes(await post<ExecResult>(`/api/admin/containers/${id}/exec`, { cmd: ["sh", "-c", cmd], timeout_seconds: timeout })); } catch (e) { setErr(errMsg(e)); } finally { setBusy(false); }
  };
  if (!running) return <div className="empty">容器未运行，无法执行命令。</div>;
  return (
    <div>
      <div className="inline" style={{ marginBottom: 10 }}>
        <span className="mono note">sh -c</span>
        <input type="text" className="mono" value={cmd} onChange={(e) => setCmd(e.target.value)} onKeyDown={(e) => e.key === "Enter" && run()} placeholder="ls -la /app" />
        <select value={timeout} onChange={(e) => setTo(Number(e.target.value))} style={{ width: "auto" }}>{[10, 30, 60, 120, 300].map((n) => <option key={n} value={n}>{n}s 超时</option>)}</select>
        <button className="btn primary" disabled={busy} onClick={run}>{busy ? "执行中…" : "执行"}</button>
      </div>
      <p className="note">非交互执行，输出最多保留 64 KB；命令、退出码和耗时会写入审计日志。</p>
      {err && <div className="err">{err}</div>}
      {res && (
        <div>
          <div className="note" style={{ marginBottom: 6 }}>退出码 {res.exit_code} · {res.duration_ms} ms{res.timed_out && " · 已超时"}{res.truncated && " · 输出已截断"}</div>
          <div className="exec-out">{res.stdout}{res.stderr && <span className="stderr">{res.stderr}</span>}{!res.stdout && !res.stderr && <span className="note">(无输出)</span>}</div>
        </div>
      )}
    </div>
  );
}
