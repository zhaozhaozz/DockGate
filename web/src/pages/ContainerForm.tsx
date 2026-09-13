import { useEffect, useState } from "react";
import { Link, useNavigate, useParams } from "react-router-dom";
import { get, post } from "../api";
import { useToast } from "../components/Toast";
import type { ContainerDetail, ContainerSpec, RecreateOutput } from "../types";
import { errMsg, joinArgs, parsePortLine, portSpecString, splitArgs } from "../util";

const RESTART = [["no", "不自动重启"], ["unless-stopped", "unless-stopped（推荐）"], ["always", "always"], ["on-failure:5", "on-failure（最多 5 次）"]] as const;

type Draft = {
  name: string; image: string; command: string; entrypoint: string; env: string; ports: string; volumes: string;
  restart: string; network: string; workingDir: string; user: string; hostname: string; privileged: boolean; extraHosts: string;
};

function toDraft(sp: ContainerSpec): Draft {
  return {
    name: sp.name, image: sp.image, command: joinArgs(sp.command), entrypoint: joinArgs(sp.entrypoint),
    env: sp.env.join("\n"), ports: sp.ports.map(portSpecString).join("\n"), volumes: sp.volumes.join("\n"),
    restart: sp.restart_policy || "no", network: sp.network ?? "", workingDir: sp.working_dir ?? "", user: sp.user ?? "",
    hostname: sp.hostname ?? "", privileged: sp.privileged, extraHosts: (sp.extra_hosts ?? []).join("\n"),
  };
}

const lines = (s: string) => s.split("\n").map((x) => x.trim()).filter(Boolean);

// fromDraft merges the edited fields back onto the original spec so that
// fields the form does not show (labels, cap_add, networks) survive an edit.
function fromDraft(d: Draft, base?: ContainerSpec): ContainerSpec {
  const restart = RESTART.some(([v]) => v === d.restart) ? d.restart : d.restart.trim() || "no";
  return {
    ...(base ?? { privileged: false }),
    name: d.name.trim(), image: d.image.trim(),
    command: d.command.trim() ? splitArgs(d.command) : undefined,
    entrypoint: d.entrypoint.trim() ? splitArgs(d.entrypoint) : undefined,
    env: lines(d.env), ports: lines(d.ports).map(parsePortLine), volumes: lines(d.volumes),
    restart_policy: restart, network: d.network.trim() || undefined,
    working_dir: d.workingDir.trim() || undefined, user: d.user.trim() || undefined, hostname: d.hostname.trim() || undefined,
    privileged: d.privileged, extra_hosts: lines(d.extraHosts),
  } as ContainerSpec;
}

const EMPTY: Draft = { name: "", image: "", command: "", entrypoint: "", env: "", ports: "", volumes: "", restart: "unless-stopped", network: "", workingDir: "", user: "", hostname: "", privileged: false, extraHosts: "" };

function ContainerForm({ mode, base, containerId }: { mode: "create" | "edit"; base?: ContainerSpec; containerId?: string }) {
  const nav = useNavigate();
  const toast = useToast();
  const [d, setD] = useState<Draft>(base ? toDraft(base) : EMPTY);
  const [pull, setPull] = useState(mode === "create");
  const [busy, setBusy] = useState(false);
  const [err, setErr] = useState("");
  const [advanced, setAdvanced] = useState(mode === "edit" && !!(base?.user || base?.hostname || base?.working_dir || base?.privileged || base?.extra_hosts?.length || base?.entrypoint?.length));
  const set = (k: keyof Draft, v: string | boolean) => setD((x) => ({ ...x, [k]: v }));

  const submit = async () => {
    setBusy(true); setErr("");
    try {
      const spec = fromDraft(d, base);
      if (mode === "create") {
        const c = await post<ContainerDetail>("/api/admin/containers", { spec, pull });
        toast(`已创建并启动 ${c.name}`);
        nav(`/containers/${c.id}`);
      } else {
        const out = await post<RecreateOutput>(`/api/admin/containers/${containerId}/recreate`, { pull, spec });
        toast(`已按新配置重建${out.result.pulled ? "（已拉取镜像）" : ""}，${out.migrated_grants} 条授权已迁移`);
        nav(`/containers/${out.result.new_id}`, { replace: true });
      }
    } catch (e) { setErr(errMsg(e)); } finally { setBusy(false); }
  };

  return (
    <div style={{ maxWidth: 760 }}>
      {err && <div className="err">{err}</div>}
      {mode === "edit" && <div className="warn" style={{ marginBottom: 16 }}>保存会用新配置重建容器：容器会短暂停止并获得新的 ID，容器名、数据卷和 AI 授权保留。</div>}
      <div className="field"><label>容器名称</label><input type="text" className="mono" value={d.name} onChange={(e) => set("name", e.target.value)} placeholder="nginx" /></div>
      <div className="field">
        <label>镜像</label>
        <div className="inline">
          <input type="text" className="mono" value={d.image} onChange={(e) => set("image", e.target.value)} placeholder="nginx:1.27 或 ghcr.io/org/app:tag" />
          <label className="inline" style={{ fontWeight: 400 }}><input type="checkbox" checked={pull} onChange={(e) => setPull(e.target.checked)} /> {mode === "create" ? "创建前拉取镜像" : "重建前拉取最新镜像"}</label>
        </div>
      </div>
      <div className="field"><label>命令（可选，覆盖镜像 CMD）</label><input type="text" className="mono" value={d.command} onChange={(e) => set("command", e.target.value)} placeholder={'例如 sh -c "while true; do date; sleep 5; done"'} /></div>
      <div className="field"><label>端口映射（每行一个）</label><textarea value={d.ports} onChange={(e) => set("ports", e.target.value)} style={{ minHeight: 70 }} placeholder={"8080:80\n127.0.0.1:5353:53/udp"} spellCheck={false} /></div>
      <div className="field"><label>数据卷（每行一个）</label><textarea value={d.volumes} onChange={(e) => set("volumes", e.target.value)} style={{ minHeight: 70 }} placeholder={"/srv/app/data:/data\nmyvolume:/var/lib/app:ro"} spellCheck={false} /><span className="hint">来源可以是宿主机绝对路径或卷名。</span></div>
      <div className="field"><label>环境变量（每行 KEY=VALUE）</label><textarea value={d.env} onChange={(e) => set("env", e.target.value)} style={{ minHeight: 90 }} placeholder={"TZ=Asia/Shanghai\nAPP_MODE=prod"} spellCheck={false} /><span className="hint">这里显示的是容器自己的变量，镜像自带的默认值已省略。</span></div>
      <div className="field">
        <label>重启策略</label>
        <select value={RESTART.some(([v]) => v === d.restart) ? d.restart : "custom"} onChange={(e) => set("restart", e.target.value === "custom" ? d.restart : e.target.value)}>
          {RESTART.map(([v, l]) => <option key={v} value={v}>{l}</option>)}
          {!RESTART.some(([v]) => v === d.restart) && <option value="custom">{d.restart}</option>}
        </select>
      </div>
      <div className="field"><label>网络</label><input type="text" className="mono" value={d.network} onChange={(e) => set("network", e.target.value)} placeholder="bridge（默认）、host、none 或自定义网络名" /></div>
      <button className="btn link sm" onClick={() => setAdvanced(!advanced)}>{advanced ? "收起高级选项" : "高级选项…"}</button>
      {advanced && (
        <div style={{ marginTop: 12 }}>
          <div className="field"><label>Entrypoint（可选）</label><input type="text" className="mono" value={d.entrypoint} onChange={(e) => set("entrypoint", e.target.value)} /></div>
          <div className="field"><label>工作目录</label><input type="text" className="mono" value={d.workingDir} onChange={(e) => set("workingDir", e.target.value)} /></div>
          <div className="field"><label>用户</label><input type="text" className="mono" value={d.user} onChange={(e) => set("user", e.target.value)} placeholder="uid[:gid] 或用户名" /></div>
          <div className="field"><label>主机名</label><input type="text" className="mono" value={d.hostname} onChange={(e) => set("hostname", e.target.value)} /></div>
          <div className="field"><label>额外 hosts（每行 host:ip）</label><textarea value={d.extraHosts} onChange={(e) => set("extraHosts", e.target.value)} style={{ minHeight: 60 }} placeholder="host.docker.internal:host-gateway" spellCheck={false} /></div>
          <div className="field"><label className="inline" style={{ color: "var(--red)" }}><input type="checkbox" checked={d.privileged} onChange={(e) => set("privileged", e.target.checked)} /> 特权模式（privileged）</label></div>
        </div>
      )}
      <div className="actions" style={{ marginTop: 18 }}>
        <button className="btn primary" disabled={busy || !d.name.trim() || !d.image.trim()} onClick={submit}>{busy ? (mode === "create" ? "创建中…" : "重建中…") : (mode === "create" ? "创建并启动" : "保存并重建")}</button>
        <Link className="btn" to={containerId ? `/containers/${containerId}` : "/containers"}>取消</Link>
      </div>
    </div>
  );
}

export function ContainerCreate() {
  return (
    <>
      <div className="crumbs"><Link to="/containers">Containers</Link> / 创建</div>
      <div className="page-head"><div><h1>创建容器</h1><div className="sub">相当于 docker run -d。创建后可以在容器页授权给 AI，之后用“更新重建”拉取新镜像。</div></div></div>
      <ContainerForm mode="create" />
    </>
  );
}

export function ContainerEdit() {
  const { id = "" } = useParams();
  const [spec, setSpec] = useState<ContainerSpec | null>(null);
  const [detail, setDetail] = useState<ContainerDetail | null>(null);
  const [err, setErr] = useState("");
  useEffect(() => {
    Promise.all([get<ContainerSpec>(`/api/admin/containers/${id}/spec`), get<ContainerDetail>(`/api/admin/containers/${id}`)])
      .then(([s, d]) => { setSpec(s); setDetail(d); }).catch((e) => setErr(errMsg(e)));
  }, [id]);
  if (err) return <><div className="crumbs"><Link to="/containers">Containers</Link></div><div className="err">{err}</div></>;
  if (!spec || !detail) return <div className="empty">加载中…</div>;
  if (detail.compose_project) return <><div className="crumbs"><Link to="/containers">Containers</Link> / {detail.name}</div><div className="warn">这个容器属于 Compose 项目 <Link to={`/compose/${detail.compose_project}`}>{detail.compose_project}</Link>，请在项目的 Compose 定义中修改并执行 Up。</div></>;
  return (
    <>
      <div className="crumbs"><Link to="/containers">Containers</Link> / <Link to={`/containers/${id}`}>{detail.name}</Link> / 编辑</div>
      <div className="page-head"><div><h1>编辑容器 {detail.name}</h1><div className="sub">未在表单中展示的设置（标签、capabilities、资源限制等）会原样保留。</div></div></div>
      <ContainerForm mode="edit" base={spec} containerId={id} />
    </>
  );
}
