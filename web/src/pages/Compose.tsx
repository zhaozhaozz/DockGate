import { Fragment, useCallback, useEffect, useMemo, useState } from "react";
import { Link, useNavigate, useParams, useSearchParams } from "react-router-dom";
import { del, get, post } from "../api";
import { AiAccessPanel } from "../components/AiAccessPanel";
import { Badge, Empty, StatusDot, Tabs } from "../components/Bits";
import type { ContainerDetail, ServiceView } from "../types";
import { fmtTime as fmtT } from "../util";
import { LogViewer } from "../components/LogViewer";
import { ContainerHealthBadge, ContainerStateBadge } from "../components/ContainerStatus";
import { Modal } from "../components/Modal";
import { GrantCount, useLiveGrants } from "../components/GrantCount";
import { stateRank, Th, useSort } from "../components/Sort";
import { useToast } from "../components/Toast";
import { useConfirm, type ConfirmOptions } from "../components/Confirm";
import type { ComposeProject, ProjectView, RunResult } from "../types";
import { errMsg, fmtTime, imageLabel, mountLabel, portLabels } from "../util";

// projectPorts lists a project's published ports once each, across services.
const projectPorts = (p: ProjectView): string[] => {
  const out: string[] = [];
  for (const s of p.services) for (const c of s.containers) for (const l of portLabels(c.ports, true)) if (!out.includes(l)) out.push(l);
  return out;
};

const projectColumns = {
  name: (p: ProjectView) => p.name,
  services: (p: ProjectView) => p.services.length,
  running: (p: ProjectView) => p.running,
  ports: (p: ProjectView) => { const hp = p.services.flatMap((s) => s.containers.flatMap((c) => c.ports.map((x) => x.host_port ?? 0))).filter(Boolean); return hp.length ? Math.min(...hp) : undefined; },
  managed: (p: ProjectView) => p.managed,
  status: (p: ProjectView) => stateRank(p.status),
};

type ServiceRow = { service: string; c: ProjectView["services"][number]["containers"][number] };
const serviceColumns = {
  service: (r: ServiceRow) => r.service,
  container: (r: ServiceRow) => r.c.name,
  image: (r: ServiceRow) => r.c.image,
  ports: (r: ServiceRow) => r.c.ports.find((p) => p.host_port)?.host_port ?? r.c.ports[0]?.container_port,
  state: (r: ServiceRow) => stateRank(r.c.state),
};


// ProjectOverview aggregates images, published ports, networks and volumes
// across all services of a project.
function ProjectOverview({ services }: { services: ServiceView[] }) {
  const images = new Set<string>(); const nets = new Set<string>(); const vols = new Map<string, Set<string>>(); const ports: string[] = [];
  for (const s of services) for (const c of s.containers) {
    images.add(c.image);
    for (const l of portLabels(c.ports, true)) { const e = `${l} (${s.name})`; if (!ports.includes(e)) ports.push(e); }
    for (const n of c.detail?.networks ?? []) nets.add(n.name);
    for (const m of c.detail?.mounts ?? []) {
      const k = mountLabel(m); if (!vols.has(k)) vols.set(k, new Set()); vols.get(k)!.add(s.name);
    }
  }
  const none = <span className="note">无</span>;
  return (
    <dl className="kv" style={{ marginBottom: 18 }}>
      <dt>镜像</dt><dd>{images.size ? [...images].map((i) => <div key={i} className="mono">{i}</div>) : none}</dd>
      <dt>已发布端口</dt><dd>{ports.length ? ports.map((p) => <div key={p} className="mono">{p}</div>) : none}</dd>
      <dt>网络</dt><dd>{nets.size ? [...nets].sort().map((n) => <div key={n} className="mono">{n}</div>) : none}</dd>
      <dt>数据卷与挂载</dt><dd>{vols.size ? [...vols].map(([k, ss]) => <div key={k} className="mono">{k} <span className="note">({[...ss].join(", ")})</span></div>) : none}</dd>
    </dl>
  );
}

function ContainerDetailRows({ d }: { d: ContainerDetail }) {
  return (
    <dl className="kv">
      <dt>容器 ID</dt><dd className="mono">{d.id.slice(0, 12)} <Link to={`/containers/${d.id}`}>打开容器页</Link></dd>
      <dt>命令</dt><dd className="mono">{d.command || "-"}</dd>
      <dt>重启策略</dt><dd>{d.restart_policy || "no"} <span className="note">· 已重启 {d.restart_count} 次</span></dd>
      <dt>启动时间</dt><dd>{fmtT(d.started_at)}{d.health && <> · <ContainerHealthBadge health={d.health} /></>}</dd>
      <dt>端口</dt><dd className="mono">{d.ports.length ? portLabels(d.ports).join(", ") : "-"}</dd>
      <dt>网络</dt><dd>{d.networks.length ? d.networks.map((n) => <div key={n.name}>{n.name} <span className="mono">{n.ip_address}</span>{n.aliases?.length ? <span className="note"> · {n.aliases.join(", ")}</span> : null}</div>) : "-"}</dd>
      <dt>挂载</dt><dd>{d.mounts.length ? d.mounts.map((m, i) => <div key={i} className="mono">{mountLabel(m)}</div>) : "-"}</dd>
      <dt>环境变量</dt><dd>{d.env_keys?.length ? <span className="mono">{d.env_keys.join(", ")}</span> : "-"}</dd>
    </dl>
  );
}

export function Compose() {
  const [items, setItems] = useState<ProjectView[] | null>(null);
  const [err, setErr] = useState("");
  const nav = useNavigate();
  const grants = useLiveGrants();
  const grantsOf = (p: ProjectView) => grants.get(`compose:local/${p.name}`);
  const load = useCallback(() => get<ProjectView[]>("/api/admin/compose").then(setItems).catch((e) => setErr(errMsg(e))), []);
  useEffect(() => { load(); const t = setInterval(load, 10000); return () => clearInterval(t); }, [load]);
  const columns = useMemo(() => ({ ...projectColumns, ai: (p: ProjectView) => grantsOf(p)?.length ?? 0 }), [grants]); // eslint-disable-line react-hooks/exhaustive-deps
  const { sorted, sort, toggle } = useSort(items ?? [], columns, { key: "name", dir: "asc" }, "compose");
  return (
    <>
      <div className="page-head">
        <div><h1>Compose 项目</h1><div className="sub">通过容器标签发现的项目，以及已导入 DockGate 的项目</div></div>
        <div className="actions"><Link className="btn primary" to="/compose/import">导入 Compose 项目</Link></div>
      </div>
      {err && <div className="err">{err}</div>}
      <div className="tbl-wrap">
        <table>
          <thead><tr><Th k="name" sort={sort} onSort={toggle}>项目</Th><Th k="services" sort={sort} onSort={toggle}>服务</Th><Th k="running" sort={sort} onSort={toggle} className="num">容器</Th><Th k="ports" sort={sort} onSort={toggle}>已发布端口</Th><Th k="managed" sort={sort} onSort={toggle}>管理方式</Th><Th k="ai" sort={sort} onSort={toggle}>AI 授权</Th><Th k="status" sort={sort} onSort={toggle}>状态</Th></tr></thead>
          <tbody>
            {sorted.map((p) => (
              <tr key={p.name} className="row-link" onClick={() => nav(`/compose/${p.name}`)}>
                <td><StatusDot state={p.status} /><b>{p.name}</b></td>
                <td>{p.services.map((s) => s.name).join(", ") || <span className="note">—</span>}</td>
                <td className="num">{p.running} / {p.total}</td>
                <td className="mono">{projectPorts(p).join(", ") || <span className="note">—</span>}</td>
                <td>{p.managed ? <Badge tone="teal">已导入</Badge> : <Badge tone="grey">外部</Badge>}</td>
                <td><GrantCount grants={grantsOf(p)} /></td>
                <td style={{ whiteSpace: "nowrap" }}>{{ running: "全部运行", partial: "部分运行", stopped: "已停止", empty: "无容器" }[p.status] ?? p.status}</td>
              </tr>
            ))}
            {items && items.length === 0 && <tr><td colSpan={7}><Empty title="没有 Compose 项目">用 docker compose 启动的项目会自动出现在这里。</Empty></td></tr>}
          </tbody>
        </table>
      </div>
    </>
  );
}

const VERBS: Record<string, string> = { start: "启动", stop: "停止", restart: "重启", pull: "拉取镜像", up: "部署", recreate: "强制重建", down: "下线" };
// Deployment verbs that remove containers ask first.
const CONFIRM: Record<string, (name: string) => ConfirmOptions> = {
  recreate: (n) => ({ title: `强制重建项目 ${n}？`, body: "执行 docker compose up -d --force-recreate：所有容器会被删除并按当前定义重新创建，数据卷保留。", confirmLabel: "强制重建", danger: true }),
  down: (n) => ({ title: `下线项目 ${n}？`, body: "执行 docker compose down：所有容器和项目网络会被删除，数据卷保留。", confirmLabel: "下线", danger: true }),
};

export function ComposeDetail() {
  const { name = "" } = useParams();
  const toast = useToast();
  const confirm = useConfirm();
  const [p, setP] = useState<ProjectView | null>(null);
  const [err, setErr] = useState("");
  const [tab, setTab] = useState<"services" | "logs" | "definition">("services");
  const [busy, setBusy] = useState("");
  const [run, setRun] = useState<{ verb: string; res?: RunResult; err?: string } | null>(null);
  const [open, setOpen] = useState<Record<string, boolean>>({});
  const load = useCallback(() => get<ProjectView>(`/api/admin/compose/${name}`).then((d) => { setP(d); setErr(""); }).catch((e) => setErr(errMsg(e))), [name]);
  useEffect(() => { load(); const t = setInterval(load, 10000); return () => clearInterval(t); }, [load]);
  const rows = useMemo<ServiceRow[]>(() => (p?.services ?? []).flatMap((s) => s.containers.map((c) => ({ service: s.name, c }))), [p]);
  const svc = useSort(rows, serviceColumns, { key: "service", dir: "asc" }, "compose-services");

  const act = async (verb: string) => {
    if (CONFIRM[verb] && !(await confirm(CONFIRM[verb](name)))) return;
    setBusy(verb);
    try {
      const res = await post<RunResult | ProjectView>(`/api/admin/compose/${name}/${verb}`);
      if ("output" in res) setRun({ verb, res }); else toast(`已${VERBS[verb]}`);
      await load();
    } catch (e) {
      const msg = errMsg(e);
      if (["pull", "up", "recreate", "down"].includes(verb)) setRun({ verb, err: msg }); else toast(msg, "err");
    } finally { setBusy(""); }
  };
  const forget = async () => {
    if (!(await confirm({ title: `移除 ${name} 的导入定义？`, body: "运行中的容器不受影响，但之后无法再从 DockGate 拉取镜像、部署或下线。", confirmLabel: "移除", danger: true }))) return;
    try { await del(`/api/admin/compose/${name}`); toast("已移除导入定义"); await load(); } catch (e) { toast(errMsg(e), "err"); }
  };

  if (err) return <><div className="crumbs"><Link to="/compose">Compose 项目</Link></div><div className="err">{err}</div></>;
  if (!p) return <div className="empty">加载中…</div>;
  return (
    <>
      <div className="crumbs"><Link to="/compose">Compose 项目</Link> / {p.name}</div>
      <div className="page-head">
        <div>
          <h1><StatusDot state={p.status} />{p.name} {p.managed ? <Badge tone="teal">已导入</Badge> : <Badge tone="grey">外部项目</Badge>}</h1>
          <div className="sub">{p.running} / {p.total} 个容器运行中{p.working_dir && <> · <span className="mono">{p.working_dir}</span></>}</div>
        </div>
        <div className="actions">
          <button className="btn" disabled={!!busy} onClick={() => act("start")}>启动</button>
          <button className="btn" disabled={!!busy} onClick={() => act("stop")}>停止</button>
          <button className="btn" disabled={!!busy} onClick={() => act("restart")}>{busy === "restart" ? "重启中…" : "重启"}</button>
          {p.managed ? (
            <>
              <span className="act-sep" aria-hidden="true" />
              <button className="btn" disabled={!!busy} onClick={() => act("pull")} title="docker compose pull">{busy === "pull" ? "拉取中…" : "拉取镜像"}</button>
              <button className="btn primary" disabled={!!busy} onClick={() => act("up")} title="docker compose up -d：按定义创建或更新容器">{busy === "up" ? "部署中…" : "部署"}</button>
              <button className="btn" disabled={!!busy} onClick={() => act("recreate")} title="docker compose up -d --force-recreate">{busy === "recreate" ? "重建中…" : "强制重建"}</button>
              <button className="btn danger" disabled={!!busy} onClick={() => act("down")} title="docker compose down">{busy === "down" ? "下线中…" : "下线"}</button>
            </>
          ) : <Link className="btn" to={`/compose/import?name=${encodeURIComponent(p.name)}`}>导入以启用部署操作</Link>}
        </div>
      </div>
      {!p.managed && <div className="warn" style={{ marginBottom: 16 }}>这是由外部命令启动的项目。DockGate 只能查看状态、日志并操作现有容器；要执行 pull / up / down，请先导入它的 compose 文件。</div>}
      <div className="detail">
        <div>
          <Tabs value={tab} onChange={setTab} items={[{ key: "services", label: "服务" }, { key: "logs", label: "日志" }, ...(p.managed ? [{ key: "definition" as const, label: "Compose 定义" }] : [])]} />
          {tab === "services" && (
            <>
              <ProjectOverview services={p.services} />
              <div className="tbl-wrap"><table>
                <thead><tr><Th k="service" sort={svc.sort} onSort={svc.toggle}>服务</Th><Th k="container" sort={svc.sort} onSort={svc.toggle}>容器</Th><Th k="image" sort={svc.sort} onSort={svc.toggle}>镜像</Th><Th k="ports" sort={svc.sort} onSort={svc.toggle}>端口</Th><Th k="state" sort={svc.sort} onSort={svc.toggle}>状态</Th></tr></thead>
                <tbody>
                  {svc.sorted.map(({ service, c }) => (
                    <Fragment key={c.id}>
                      <tr className="row-link" onClick={() => setOpen((o) => ({ ...o, [c.id]: !o[c.id] }))} title="点击展开详情">
                        <td><b>{service}</b></td>
                        <td><StatusDot state={c.state} /><Link to={`/containers/${c.id}`} onClick={(e) => e.stopPropagation()}>{c.name}</Link></td>
                        <td className="mono" title={c.image}>{imageLabel(c.image)}</td>
                        <td className="mono">{portLabels(c.ports, true).join(", ") || <span className="note">{c.ports.length ? `${portLabels(c.ports).length} 个未发布` : "—"}</span>}</td>
                        <td><ContainerStateBadge state={c.state} status={c.status} /> <ContainerHealthBadge health={c.health} />{c.detail?.mounts.length ? <span className="note"> · {c.detail.mounts.length} 个挂载</span> : null}</td>
                      </tr>
                      {open[c.id] && c.detail && <tr><td colSpan={5} style={{ background: "#fafbfd" }}><ContainerDetailRows d={c.detail} /></td></tr>}
                    </Fragment>
                  ))}
                  {p.total === 0 && <tr><td colSpan={5}><Empty title="这个项目当前没有容器">{p.managed ? "点击「部署」创建容器。" : ""}</Empty></td></tr>}
                </tbody>
              </table></div>
            </>
          )}
          {tab === "logs" && <LogViewer base={`/api/admin/compose/${name}/logs`} />}
          {tab === "definition" && <Definition name={name} onForget={forget} />}
        </div>
        <AiAccessPanel resourceType="compose" resourceKey={`local/${p.name}`} resourceId={p.name} resourceLabel={p.name} />
      </div>
      {run && (
        <Modal title={`docker compose ${run.verb}`} onClose={() => setRun(null)} wide foot={<button className="btn primary" onClick={() => setRun(null)}>关闭</button>}>
          {run.err && <div className="err">{run.err}</div>}
          {run.res && <div className="note" style={{ marginBottom: 8 }}>退出码 {run.res.exit_code} · {run.res.duration_ms} ms · <span className="mono">{run.res.command.join(" ")}</span></div>}
          {run.res && <div className="exec-out">{run.res.output || "(无输出)"}</div>}
        </Modal>
      )}
    </>
  );
}

function Definition({ name, onForget }: { name: string; onForget: () => void }) {
  const [def, setDef] = useState<ComposeProject | null>(null);
  const [yaml, setYaml] = useState("");
  const [env, setEnv] = useState("");
  const [err, setErr] = useState("");
  const [busy, setBusy] = useState(false);
  const toast = useToast();
  useEffect(() => { get<ComposeProject>(`/api/admin/compose/${name}/definition`).then((d) => { setDef(d); setYaml(d.compose_yaml); setEnv(d.env_file); }).catch((e) => setErr(errMsg(e))); }, [name]);
  const save = async () => {
    setBusy(true); setErr("");
    try { const d = await post<ComposeProject>("/api/admin/compose", { name, compose_yaml: yaml, env_file: env }); setDef(d); toast("已保存，执行「部署」或「强制重建」以应用"); } catch (e) { setErr(errMsg(e)); } finally { setBusy(false); }
  };
  if (!def && !err) return <div className="empty">加载中…</div>;
  return (
    <div>
      {err && <div className="err">{err}</div>}
      {def && <p className="note">保存在 <span className="mono">{def.work_dir}</span>，更新于 {fmtTime(def.updated_at)}。</p>}
      <div className="field"><label>compose.yaml</label><textarea value={yaml} onChange={(e) => setYaml(e.target.value)} style={{ minHeight: 320 }} spellCheck={false} /></div>
      <div className="field"><label>.env（可选）</label><textarea value={env} onChange={(e) => setEnv(e.target.value)} style={{ minHeight: 80 }} spellCheck={false} placeholder="KEY=value" /></div>
      <div className="actions">
        <button className="btn primary" disabled={busy} onClick={save}>{busy ? "校验并保存中…" : "保存定义"}</button>
        <button className="btn danger" onClick={onForget}>移除导入定义</button>
      </div>
    </div>
  );
}

export function ComposeImport() {
  const [sp] = useSearchParams();
  const nav = useNavigate();
  const toast = useToast();
  const [name, setName] = useState(sp.get("name") ?? "");
  const [yaml, setYaml] = useState("");
  const [env, setEnv] = useState("");
  const [err, setErr] = useState("");
  const [busy, setBusy] = useState(false);
  const [hint, setHint] = useState("");

  const tryHost = async () => {
    setHint("");
    try {
      const r = await get<{ available: boolean; compose_yaml?: string; env_file?: string; error?: string }>(`/api/admin/compose/${name}/import-hint`);
      if (r.available) { setYaml(r.compose_yaml ?? ""); setEnv(r.env_file ?? ""); setHint("已从主机读取原始文件，请检查后保存。"); } else setHint(`无法从主机读取：${r.error}。请手动粘贴 compose 文件。`);
    } catch (e) { setHint(errMsg(e)); }
  };
  const save = async () => {
    setBusy(true); setErr("");
    try { await post("/api/admin/compose", { name: name.trim(), compose_yaml: yaml, env_file: env }); toast("已导入"); nav(`/compose/${name.trim()}`); } catch (e) { setErr(errMsg(e)); } finally { setBusy(false); }
  };
  return (
    <>
      <div className="crumbs"><Link to="/compose">Compose 项目</Link> / 导入</div>
      <div className="page-head"><div><h1>导入 Compose 项目</h1><div className="sub">导入后 DockGate 会保存 compose 文件，并可以用固定命令执行 pull / up / recreate / down。</div></div></div>
      <div style={{ maxWidth: 820 }}>
        {err && <div className="err">{err}</div>}
        <div className="field">
          <label>项目名称</label>
          <div className="inline">
            <input type="text" value={name} onChange={(e) => setName(e.target.value)} placeholder="例如 immich" />
            <button className="btn" disabled={!name} onClick={tryHost}>尝试从主机读取现有文件</button>
          </div>
          <span className="hint">对应 <span className="mono">docker compose -p &lt;name&gt;</span>。若名称与现有外部项目相同，导入后它会变成受管项目。{hint && <> {hint}</>}</span>
        </div>
        <div className="field"><label>compose.yaml</label><textarea value={yaml} onChange={(e) => setYaml(e.target.value)} style={{ minHeight: 320 }} spellCheck={false} placeholder={"services:\n  app:\n    image: ..."} /></div>
        <div className="field"><label>.env（可选）</label><textarea value={env} onChange={(e) => setEnv(e.target.value)} style={{ minHeight: 80 }} spellCheck={false} placeholder="KEY=value" /></div>
        <button className="btn primary" disabled={busy || !name || !yaml.trim()} onClick={save}>{busy ? "校验并保存中…" : "导入"}</button>
      </div>
    </>
  );
}
