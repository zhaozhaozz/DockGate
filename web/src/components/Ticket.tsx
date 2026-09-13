import { useEffect, useState } from "react";
import type { GrantWithInvite } from "../types";
import { copy, remaining } from "../util";
import { useToast } from "./Toast";

// Ticket is the one-sentence hand-off the admin pastes to the agent.
export function Ticket({ result }: { result: GrantWithInvite }) {
  const [lang, setLang] = useState<"zh" | "en">("zh");
  const [, tick] = useState(0);
  const toast = useToast();
  useEffect(() => { const t = setInterval(() => tick((x) => x + 1), 15000); return () => clearInterval(t); }, []);
  const text = lang === "zh" ? result.sentence : result.sentence_en;
  return (
    <div className="ticket">
      <span className="stamp">复制给 Agent</span>
      <p className="sentence">{text}</p>
      <div className="meta">
        <span>邀请链接一次性有效，{remaining(result.invite_expires_at)}；兑换后授权按自身有效期计算。</span>
        <span className="actions">
          <button className="btn sm ghost" onClick={() => setLang(lang === "zh" ? "en" : "zh")}>{lang === "zh" ? "English" : "中文"}</button>
          <button className="btn sm" onClick={async () => toast((await copy(text)) ? "已复制" : "复制失败，请手动选择文本", "ok")}>复制这句话</button>
        </span>
      </div>
    </div>
  );
}
