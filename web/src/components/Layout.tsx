import { NavLink, Outlet } from "react-router-dom";
import { setToken } from "../api";

// [path, Chinese label (primary), English name (secondary)]
const NAV = [
  ["/containers", "容器", "Containers"],
  ["/compose", "项目", "Compose"],
  ["/images", "镜像", "Images"],
  ["/agents", "Agent", "Agents"],
  ["/grants", "授权", "Grants"],
  ["/audit", "审计", "Audit"],
  ["/settings", "设置", "Settings"],
] as const;

export function Logo({ size = 26 }: { size?: number }) {
  return (
    <svg width={size} height={size} viewBox="0 0 32 32" aria-hidden="true">
      <rect width="32" height="32" rx="6" fill="#14213D" />
      <path d="M8 20h16M10 20V12h4v8M18 20v-5h4v5" stroke="#F2C14E" strokeWidth="2.4" fill="none" strokeLinecap="round" />
    </svg>
  );
}

export function Layout({ version, onLogout }: { version: string; onLogout: () => void }) {
  return (
    <div className="shell">
      <aside className="sidebar">
        <div className="brand"><Logo /><span>DockGate<small>Docker manager for AI agents</small></span></div>
        <nav className="nav">
          {NAV.map(([to, zh, en]) => <NavLink key={to} to={to}><span className="zh">{zh}</span><span className="en">{en}</span></NavLink>)}
        </nav>
        <div className="sidebar-foot">
          <div>v{version}</div>
          <button onClick={() => { setToken(""); onLogout(); }}>退出登录</button>
        </div>
      </aside>
      <main className="main"><Outlet /></main>
    </div>
  );
}
