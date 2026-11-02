import { useCallback, useEffect, useMemo, useState } from "react";
import { Link, useNavigate, useParams, useSearchParams } from "react-router-dom";
import { get, post } from "../api";
import { AiAccessPanel } from "../components/AiAccessPanel";
import { Empty } from "../components/Bits";
import { GrantCount, useLiveGrants } from "../components/GrantCount";
import { Th, useSort } from "../components/Sort";
import { useToast } from "../components/Toast";
import { useConfirm } from "../components/Confirm";
import type { ImageDetail as ID, ImageSummary } from "../types";
import { errMsg, fmtBytes, fmtTime, shortId } from "../util";

const imageColumns = {
  tags: (im: ImageSummary) => im.repo_tags[0] ?? "",
  id: (im: ImageSummary) => im.id,
  size: (im: ImageSummary) => im.size,
  containers: (im: ImageSummary) => im.containers,
  created: (im: ImageSummary) => new Date(im.created),
};

export function Images() {
  const [items, setItems] = useState<ImageSummary[] | null>(null);
  const [err, setErr] = useState("");
  const [ref, setRef] = useState("");
  const [sp] = useSearchParams();
  const [q, setQ] = useState(sp.get("q") ?? "");
  const grants = useLiveGrants();
  // Image grants cover a repository; an image lists every repository it is tagged in.
  const grantsOf = (im: ImageSummary) => im.repositories.flatMap((r) => grants.get(`image:local/${r}`) ?? []);
  const [hideUntagged, setHideUntagged] = useState(false);
  const [busy, setBusy] = useState(false);
  const nav = useNavigate();
  const toast = useToast();
  const load = useCallback(() => get<ImageSummary[]>("/api/admin/images").then(setItems).catch((e) => setErr(errMsg(e))), []);
  useEffect(() => { load(); }, [load]);
  const pull = async () => {
    if (!ref.trim()) return;
    setBusy(true);
    try { const r = await post<{ status: string }>("/api/admin/images/pull", { ref: ref.trim() }); toast(`${ref}: ${r.status}`); setRef(""); load(); } catch (e) { toast(errMsg(e), "err"); } finally { setBusy(false); }
  };
  const total = (items ?? []).reduce((a, b) => a + b.size, 0);
  const untagged = (items ?? []).filter((im) => im.repo_tags.length === 0).length;
  const needle = q.trim().toLowerCase();
  const shown = (items ?? []).filter((im) => (!hideUntagged || im.repo_tags.length > 0)
    && (!needle || im.repo_tags.some((t) => t.toLowerCase().includes(needle)) || shortId(im.id).includes(needle)));
  const columns = useMemo(() => ({ ...imageColumns, ai: (im: ImageSummary) => grantsOf(im).length }), [grants]); // eslint-disable-line react-hooks/exhaustive-deps
  const { sorted, sort, toggle } = useSort(shown, columns, { key: "created", dir: "desc" }, "images");
  return (
    <>
      <div className="page-head">
        <div><h1>镜像</h1><div className="sub">{items ? `${items.length} 个镜像，共 ${fmtBytes(total)}` : "加载中…"}</div></div>
        <div className="actions inline">
          <input type="text" className="mono" placeholder="nginx:1.27 或 ghcr.io/org/app:tag" value={ref} onChange={(e) => setRef(e.target.value)} onKeyDown={(e) => e.key === "Enter" && pull()} style={{ width: 280 }} />
          <button className="btn primary" disabled={busy || !ref.trim()} onClick={pull}>{busy ? "拉取中…" : "拉取镜像"}</button>
        </div>
      </div>
      {err && <div className="err">{err}</div>}
      <div className="filters" style={{ marginBottom: 12 }}>
        <input type="text" placeholder="按标签或 ID 筛选" value={q} onChange={(e) => setQ(e.target.value)} style={{ maxWidth: 320 }} />
        {untagged > 0 && <label className="inline note"><input type="checkbox" checked={hideUntagged} onChange={(e) => setHideUntagged(e.target.checked)} /> 隐藏 {untagged} 个无标签镜像</label>}
        {needle && items && <span className="note">匹配 {shown.length} 个</span>}
      </div>
      <div className="tbl-wrap">
        <table>
          <thead><tr><Th k="tags" sort={sort} onSort={toggle}>标签</Th><Th k="id" sort={sort} onSort={toggle}>ID</Th><Th k="size" sort={sort} onSort={toggle} className="num">大小</Th><Th k="containers" sort={sort} onSort={toggle} className="num">容器</Th><Th k="ai" sort={sort} onSort={toggle}>AI 授权</Th><Th k="created" sort={sort} onSort={toggle}>创建时间</Th></tr></thead>
          <tbody>
            {sorted.map((im) => (
              <tr key={im.id} className="row-link" onClick={() => nav(`/images/${encodeURIComponent(im.id)}`)}>
                <td className="mono">{im.repo_tags.length ? im.repo_tags.join(", ") : <span className="note">&lt;none&gt;</span>}</td>
                <td className="mono nowrap">{shortId(im.id)}</td>
                <td className="num">{fmtBytes(im.size)}</td>
                <td className="num">{im.containers > 0 ? im.containers : ""}</td>
                <td><GrantCount grants={grantsOf(im)} /></td>
                <td className="nowrap">{fmtTime(im.created)}</td>
              </tr>
            ))}
            {items && items.length === 0 && <tr><td colSpan={6}><Empty title="没有本地镜像">在右上角输入镜像名拉取。</Empty></td></tr>}
            {items && items.length > 0 && shown.length === 0 && <tr><td colSpan={6}><Empty title="没有匹配的镜像" /></td></tr>}
          </tbody>
        </table>
      </div>
    </>
  );
}

export function ImageDetail() {
  const { id = "" } = useParams();
  const nav = useNavigate();
  const toast = useToast();
  const confirm = useConfirm();
  const [im, setIm] = useState<ID | null>(null);
  const [err, setErr] = useState("");
  const [repo, setRepo] = useState("");
  useEffect(() => { get<ID>(`/api/admin/images/inspect?ref=${encodeURIComponent(id)}`).then((d) => { setIm(d); setRepo(d.repositories[0] ?? ""); }).catch((e) => setErr(errMsg(e))); }, [id]);
  const remove = async (ref: string) => {
    const whole = ref === im?.id;
    if (!(await confirm(whole
      ? { title: `删除镜像 ${shortId(ref)}？`, body: "镜像会从本机删除；有容器（包括已停止的）在使用时会删除失败。", confirmLabel: "删除镜像", danger: true }
      : { title: `移除标签 ${ref}？`, body: "只移除这个标签；如果它是镜像的最后一个标签，镜像本身也会被删除。", confirmLabel: "移除标签", danger: true }))) return;
    try { const r = await post<{ result: string[] }>("/api/admin/images/remove", { ref, force: false }); toast(r.result.join("; ") || "已删除"); if (ref === im?.id || (im?.repo_tags.length ?? 0) <= 1) nav("/images"); else setIm(await get<ID>(`/api/admin/images/inspect?ref=${encodeURIComponent(id)}`)); } catch (e) { toast(errMsg(e), "err"); }
  };
  const familiar = (r: string) => r.replace(/^docker\.io\/library\//, "").replace(/^docker\.io\//, "");
  if (err) return <><div className="crumbs"><Link to="/images">镜像</Link></div><div className="err">{err}</div></>;
  if (!im) return <div className="empty">加载中…</div>;
  return (
    <>
      <div className="crumbs"><Link to="/images">镜像</Link> / {shortId(im.id)}</div>
      <div className="page-head">
        <div><h1 className="mono" style={{ fontSize: 18 }}>{im.repo_tags[0] ?? shortId(im.id)}</h1><div className="sub">{fmtBytes(im.size)} · {im.os}/{im.architecture} · 创建于 {fmtTime(im.created)}</div></div>
        <div className="actions"><button className="btn danger" onClick={() => remove(im.id)}>删除镜像</button></div>
      </div>
      <div className="detail">
        <div>
          <dl className="kv">
            <dt>ID</dt><dd className="mono">{im.id}</dd>
            <dt>标签</dt><dd>{im.repo_tags.length ? im.repo_tags.map((t) => <div key={t} className="mono">{t} <button className="btn link sm" onClick={() => remove(t)}>移除标签</button></div>) : "-"}</dd>
            <dt>Digest</dt><dd>{im.repo_digests.map((d) => <div key={d} className="mono">{d}</div>)}</dd>
            <dt>使用中的容器</dt><dd>{im.containers > 0 ? im.containers : "0"}</dd>
            <dt>标签（labels）</dt><dd>{im.labels && Object.keys(im.labels).length ? Object.entries(im.labels).map(([k, v]) => <div key={k} className="mono">{k}={v}</div>) : "-"}</dd>
          </dl>
        </div>
        <div>
          {im.repositories.length > 1 && (
            <div className="field"><label>授权的镜像仓库</label>
              <select value={repo} onChange={(e) => setRepo(e.target.value)}>{im.repositories.map((r) => <option key={r} value={r}>{familiar(r)}</option>)}</select>
              <span className="hint">镜像授权按仓库（repository）划分：Agent 可以查看、拉取和删除该仓库下的任意标签。</span>
            </div>
          )}
          {repo ? <AiAccessPanel resourceType="image" resourceKey={`local/${repo}`} resourceId={repo} resourceLabel={familiar(repo)} />
            : <div className="panel"><div className="panel-body"><Empty title="无标签镜像不能授权给 AI">镜像授权以仓库名为范围；请先给镜像打标签。</Empty></div></div>}
        </div>
      </div>
    </>
  );
}
