import { useState } from "react";
import { get, setToken } from "../api";
import { Logo } from "../components/Layout";
import { errMsg } from "../util";

export function Login({ onLogin }: { onLogin: () => void }) {
  const [tok, setTok] = useState("");
  const [err, setErr] = useState("");
  const [busy, setBusy] = useState(false);
  const submit = async (e: React.FormEvent) => {
    e.preventDefault();
    setBusy(true); setErr("");
    setToken(tok.trim());
    try { await get("/api/admin/me"); onLogin(); } catch (x) { setToken(""); setErr(errMsg(x) === "admin token required" ? "管理员令牌不正确" : errMsg(x)); } finally { setBusy(false); }
  };
  return (
    <div className="login">
      <form className="box" onSubmit={submit}>
        <div className="brand"><Logo size={30} /><span>DockGate<small>Docker manager for AI agents</small></span></div>
        <div className="field">
          <label htmlFor="tok">管理员令牌</label>
          <input id="tok" type="password" value={tok} onChange={(e) => setTok(e.target.value)} autoFocus placeholder="dg_admin_…" />
          <span className="hint">首次启动时令牌打印在服务日志里；也可以通过 DOCKGATE_ADMIN_TOKEN 固定，或运行 <span className="mono">dockgate reset-admin-token</span> 重新生成。</span>
        </div>
        {err && <div className="err">{err}</div>}
        <button className="btn primary" type="submit" disabled={busy || !tok.trim()} style={{ width: "100%", justifyContent: "center" }}>{busy ? "验证中…" : "登录"}</button>
      </form>
    </div>
  );
}
