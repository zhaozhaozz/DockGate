import { useEffect, useRef, useState } from "react";
import { fetchText, streamLines } from "../api";
import { errMsg } from "../util";

// LogViewer shows the last N lines and can follow the stream live over SSE.
export function LogViewer({ base }: { base: string }) {
  const [tail, setTail] = useState(200);
  const [follow, setFollow] = useState(false);
  const [lines, setLines] = useState<string[]>([]);
  const [err, setErr] = useState("");
  const [busy, setBusy] = useState(false);
  const box = useRef<HTMLDivElement>(null);
  const stick = useRef(true);

  useEffect(() => {
    const ctrl = new AbortController();
    setErr(""); setLines([]);
    if (!follow) {
      setBusy(true);
      fetchText(`${base}?tail=${tail}`).then((t) => setLines(t ? t.replace(/\n$/, "").split("\n") : [])).catch((e) => setErr(errMsg(e))).finally(() => setBusy(false));
    } else {
      let pending: string[] = [];
      let timer: number | undefined;
      const flush = () => { const p = pending; pending = []; timer = undefined; setLines((xs) => [...xs, ...p].slice(-5000)); };
      streamLines(`${base}?tail=${tail}&follow=1`, (l) => { pending.push(l); if (!timer) timer = window.setTimeout(flush, 80); }, ctrl.signal)
        .catch((e) => { if (!ctrl.signal.aborted) setErr(errMsg(e)); });
    }
    return () => ctrl.abort();
  }, [base, tail, follow]);

  useEffect(() => {
    if (stick.current && box.current) box.current.scrollTop = box.current.scrollHeight;
  }, [lines]);

  return (
    <div>
      <div className="log-tools">
        <select value={tail} onChange={(e) => setTail(Number(e.target.value))}>
          {[50, 200, 500, 1000, 5000].map((n) => <option key={n} value={n}>最近 {n} 行</option>)}
        </select>
        <button className={`btn sm ${follow ? "primary" : ""}`} onClick={() => setFollow(!follow)}>{follow ? "正在实时跟随" : "实时跟随"}</button>
        <button className="btn sm" onClick={() => setLines([])}>清空</button>
        {busy && <span className="note">加载中…</span>}
      </div>
      {err && <div className="err">{err}</div>}
      <div className="logbox" ref={box} onScroll={(e) => { const el = e.currentTarget; stick.current = el.scrollHeight - el.scrollTop - el.clientHeight < 24; }}>
        {lines.length === 0 && !busy ? <span className="l" style={{ color: "#6b7690" }}>(暂无日志)</span> : lines.map((l, i) => <span className="l" key={i}>{l}</span>)}
      </div>
    </div>
  );
}
