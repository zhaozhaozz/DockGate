import type { ReactNode } from "react";

export function StatusDot({ state }: { state: string }) {
  return <span className={`dot ${state}`} title={state} />;
}

export function Badge({ tone, children, title }: { tone?: "green" | "amber" | "red" | "grey" | "teal"; children: ReactNode; title?: string }) {
  return <span className={`badge ${tone ?? ""}`} title={title}>{children}</span>;
}

export function GrantStatusBadge({ status }: { status: string }) {
  const map: Record<string, { tone: "green" | "amber" | "red" | "grey" | "teal"; label: string }> = {
    active: { tone: "green", label: "生效中" },
    pending: { tone: "amber", label: "待兑换" },
    paused: { tone: "grey", label: "已暂停" },
    revoked: { tone: "red", label: "已撤销" },
    expired: { tone: "grey", label: "已过期" },
  };
  const m = map[status] ?? { tone: "grey" as const, label: status };
  return <Badge tone={m.tone}>{m.label}</Badge>;
}

export function Empty({ title, children }: { title: string; children?: ReactNode }) {
  return <div className="empty"><b>{title}</b>{children}</div>;
}

export function Tabs<T extends string>({ value, onChange, items }: { value: T; onChange: (v: T) => void; items: { key: T; label: string }[] }) {
  return (
    <div className="tabs" role="tablist">
      {items.map((it) => (
        <button key={it.key} role="tab" aria-selected={value === it.key} className={value === it.key ? "on" : ""} onClick={() => onChange(it.key)}>{it.label}</button>
      ))}
    </div>
  );
}
