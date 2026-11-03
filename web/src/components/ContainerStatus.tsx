import { Badge } from "./Bits";

export function ContainerStateBadge({ state, status }: { state: string; status?: string }) {
  const states: Record<string, { label: string; tone: "green" | "amber" | "red" | "grey" }> = {
    created: { label: "已创建", tone: "grey" },
    running: { label: "运行中", tone: "green" },
    paused: { label: "已暂停", tone: "amber" },
    restarting: { label: "重启中", tone: "amber" },
    removing: { label: "删除中", tone: "amber" },
    exited: { label: "已退出", tone: "grey" },
    dead: { label: "异常", tone: "red" },
  };
  const value = states[state];
  return <Badge tone={value?.tone ?? "grey"} title={status || state}>{value?.label ?? (state || "未知")}</Badge>;
}

export function ContainerHealthBadge({ health }: { health?: string }) {
  if (!health) return null;
  const labels: Record<string, string> = { healthy: "健康", unhealthy: "不健康", starting: "健康检查中" };
  return <Badge tone={health === "healthy" ? "green" : health === "unhealthy" ? "red" : "amber"} title={health}>{labels[health] ?? health}</Badge>;
}
