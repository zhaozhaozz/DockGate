import { useEffect, useState } from "react";
import { get } from "../api";
import { useToast } from "../components/Toast";
import type { HostInfo } from "../types";
import { copy, errMsg, fmtBytes } from "../util";

// Snippet is a copyable command block with its heading.
function Snippet({ title, text }: { title: string; text: string }) {
  const toast = useToast();
  return (
    <>
      <h3>{title} <button className="btn link sm" onClick={async () => toast((await copy(text)) ? "已复制" : "复制失败，请手动选择文本", "ok")}>复制</button></h3>
      <div className="snippet">{text}</div>
    </>
  );
}

export function Settings() {
  const [info, setInfo] = useState<{ host: HostInfo; public_url: string; version: string } | null>(null);
  const [err, setErr] = useState("");
  useEffect(() => { get<{ host: HostInfo; public_url: string; version: string }>("/api/admin/host").then(setInfo).catch((e) => setErr(errMsg(e))); }, []);
  const url = info?.public_url ?? window.location.origin;
  return (
    <>
      <div className="page-head"><div><h1>设置</h1><div className="sub">运行环境与接入方式</div></div></div>
      {err && <div className="err">{err}</div>}
      <div style={{ maxWidth: 860 }}>
        <div className="section">
          <h2>Docker 主机</h2>
          {info ? (
            <dl className="kv">
              <dt>主机</dt><dd>{info.host.name}</dd>
              <dt>Docker</dt><dd>{info.host.server_version}</dd>
              <dt>系统</dt><dd>{info.host.operating_system} · {info.host.kernel_version} · {info.host.architecture}</dd>
              <dt>资源</dt><dd>{info.host.ncpu} CPU · {fmtBytes(info.host.mem_total)} 内存</dd>
              <dt>对象</dt><dd>{info.host.containers} 个容器（{info.host.containers_running} 运行中）· {info.host.images} 个镜像</dd>
              <dt>DockGate</dt><dd>v{info.version} · 公开地址 <span className="mono">{info.public_url}</span></dd>
            </dl>
          ) : <div className="empty">加载中…</div>}
        </div>
        <div className="section">
          <h2>Agent 如何接入</h2>
          <p>Agent 需要一次初始化：拿到凭证并配置 MCP（推荐），或安装 docker-manager skill 并使用 <span className="mono">dockai</span>。之后每次授权只需要粘贴一句话。</p>
          <Snippet title="MCP（Claude Code）" text={`claude mcp add --transport http dockgate ${url}/mcp --header "Authorization: Bearer <agent credential>"`} />
          <Snippet title="Skill + dockai" text={`dockai connect --server ${url} --credential <agent credential>\n# 或者直接用邀请链接注册新 Agent：\ndockai claim "${url}/invite/iv_..." --name "Claude Code / MacBook"`} />
          <p className="note">MCP 端点始终列出全部 23 个工具，但每次调用都会重新检查授权；没有授权的调用会返回“resource not found or not authorized”。</p>
        </div>
        <div className="section">
          <h2>安全提醒</h2>
          <ul style={{ margin: 0, paddingLeft: 20 }}>
            <li>DockGate 挂载了 docker.sock，进程本身拥有宿主机的高权限。请把管理端口放在 HTTPS 反向代理之后并限制访问来源。</li>
            <li>邀请链接只能兑换一次、默认 10 分钟过期，服务端只保存其哈希；凭证同样只保存哈希。</li>
            <li>Agent 看不到完整 inspect 输出：环境变量值、宿主机路径和非 Compose 标签不会返回。</li>
            <li>exec 默认不授权；即使授权也只能执行单条非交互命令，带超时和输出上限，并记录命令与退出码。</li>
            <li>环境变量：<span className="mono">DOCKGATE_LISTEN</span>、<span className="mono">DOCKGATE_DATA_DIR</span>、<span className="mono">DOCKGATE_PUBLIC_URL</span>、<span className="mono">DOCKGATE_ADMIN_TOKEN</span>、<span className="mono">DOCKGATE_INVITE_TTL_SECONDS</span>、<span className="mono">DOCKGATE_EXEC_TIMEOUT_MAX_SECONDS</span>。</li>
          </ul>
        </div>
      </div>
    </>
  );
}
