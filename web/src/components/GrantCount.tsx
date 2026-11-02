import { useEffect, useState } from "react";
import { get } from "../api";
import type { Grant } from "../types";
import { Badge } from "./Bits";

// Grants that still matter to an agent: usable now, waiting for the invite to
// be claimed, or paused (resumable). Revoked and expired ones are history.
export const LIVE_STATUSES = ["active", "pending", "paused"];
export const isLiveGrant = (g: Grant) => LIVE_STATUSES.includes(g.effective_status);

const STATUS_LABEL: Record<string, string> = { active: "生效中", pending: "待兑换", paused: "已暂停" };

// useLiveGrants loads every live grant once (and every 30 s) and indexes them
// by "<resource type>:<resource key>" so list pages can mark granted rows.
export function useLiveGrants(): Map<string, Grant[]> {
  const [map, setMap] = useState<Map<string, Grant[]>>(new Map());
  useEffect(() => {
    let stop = false;
    const load = () => get<Grant[]>("/api/admin/grants").then((xs) => {
      if (stop) return;
      const m = new Map<string, Grant[]>();
      for (const g of xs) {
        if (!isLiveGrant(g)) continue;
        const k = `${g.resource_type}:${g.resource_key}`;
        m.set(k, [...(m.get(k) ?? []), g]);
      }
      setMap(m);
    }).catch(() => {});
    load();
    const t = setInterval(load, 30000);
    return () => { stop = true; clearInterval(t); };
  }, []);
  return map;
}

// GrantCount is the "AI 授权" cell of a resource row: how many live grants it
// has (teal when at least one is usable now), with the agents in the tooltip.
export function GrantCount({ grants }: { grants?: Grant[] }) {
  if (!grants || grants.length === 0) return <span className="note">—</span>;
  const active = grants.some((g) => g.effective_status === "active");
  const who = grants.map((g) => `${g.agent_name || "待注册 Agent"}（${STATUS_LABEL[g.effective_status] ?? g.effective_status}）`).join("、");
  return <Badge tone={active ? "teal" : "grey"} title={who}>{grants.length} 条</Badge>;
}
