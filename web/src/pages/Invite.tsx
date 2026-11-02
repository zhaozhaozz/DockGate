import { useParams } from "react-router-dom";
import { Logo } from "../components/Layout";

// Public page: a human opened an invite link meant for an agent.
export function Invite() {
  const { code = "" } = useParams();
  const url = `${window.location.origin}/invite/${code}`;
  return (
    <div className="invite">
      <div className="brand" style={{ color: "var(--ink)", padding: "0 0 18px" }}><Logo size={30} /><span>DockGate<small style={{ color: "var(--muted)" }}>Docker manager for AI agents</small></span></div>
      <h1 style={{ marginBottom: 10 }}>这是一个给 AI Agent 的邀请链接</h1>
      <p>它本身不包含任何权限，只能由 Agent 兑换一次，并且会在几分钟内过期。把整个链接粘贴给你的 Agent（例如 Claude Code），它会调用 <span className="mono">claim_invite</span> 或 <span className="mono">dockai claim</span> 来领取授权。</p>
      <pre>{url}</pre>
      <p className="note">如果你是管理员并且想查看或撤销这条授权，请登录 DockGate 管理界面，在「授权」页或对应资源页面的 AI Access 面板中操作。</p>
    </div>
  );
}
