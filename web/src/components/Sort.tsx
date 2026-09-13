import { useEffect, useMemo, useState, type ReactNode } from "react";

export type SortDir = "asc" | "desc";
export type SortState = { key: string; dir: SortDir } | null;
export type Getter<T> = (x: T) => string | number | boolean | Date | null | undefined;

function compare(a: unknown, b: unknown): number {
  if (typeof a === "number" && typeof b === "number") return a - b;
  if (typeof a === "boolean" && typeof b === "boolean") return Number(a) - Number(b);
  if (a instanceof Date && b instanceof Date) return a.getTime() - b.getTime();
  return String(a).localeCompare(String(b), "zh-Hans-CN", { numeric: true, sensitivity: "base" });
}

const empty = (v: unknown) => v === null || v === undefined || v === "" || (v instanceof Date && isNaN(v.getTime()));

// useSort sorts items by one of the given column getters. Empty values always
// sink to the bottom, ties keep the incoming order, and the choice is
// remembered per table in localStorage when a storageKey is given.
export function useSort<T>(items: T[], columns: Record<string, Getter<T>>, initial: SortState = null, storageKey?: string) {
  const [sort, setSort] = useState<SortState>(() => {
    if (storageKey) {
      try {
        const raw = localStorage.getItem("dockgate_sort_" + storageKey);
        if (raw) { const s = JSON.parse(raw) as SortState; if (s && columns[s.key] && (s.dir === "asc" || s.dir === "desc")) return s; }
      } catch { /* ignore */ }
    }
    return initial;
  });
  useEffect(() => {
    if (!storageKey) return;
    try { sort ? localStorage.setItem("dockgate_sort_" + storageKey, JSON.stringify(sort)) : localStorage.removeItem("dockgate_sort_" + storageKey); } catch { /* ignore */ }
  }, [sort, storageKey]);

  const toggle = (key: string) => setSort((s) => (s?.key === key ? { key, dir: s.dir === "asc" ? "desc" : "asc" } : { key, dir: "asc" }));

  const sorted = useMemo(() => {
    if (!sort || !columns[sort.key]) return items;
    const get = columns[sort.key];
    const dir = sort.dir === "asc" ? 1 : -1;
    return items
      .map((x, i) => ({ x, i, v: get(x) }))
      .sort((p, q) => {
        const pe = empty(p.v), qe = empty(q.v);
        if (pe || qe) return pe && qe ? p.i - q.i : pe ? 1 : -1;
        const c = compare(p.v, q.v);
        return c !== 0 ? c * dir : p.i - q.i;
      })
      .map((p) => p.x);
  }, [items, sort, columns]);

  return { sorted, sort, toggle };
}

// Th is a clickable header cell bound to one sort key.
export function Th({ k, sort, onSort, children, className }: { k: string; sort: SortState; onSort: (k: string) => void; children: ReactNode; className?: string }) {
  const active = sort?.key === k;
  return (
    <th className={`sortable ${active ? "on" : ""} ${className ?? ""}`} aria-sort={active ? (sort.dir === "asc" ? "ascending" : "descending") : "none"} onClick={() => onSort(k)} title="点击排序">
      {children}<span className="arrow" aria-hidden="true">{active ? (sort.dir === "asc" ? "▲" : "▼") : "↕"}</span>
    </th>
  );
}

// stateRank orders container/project states from "most alive" to "dead".
export function stateRank(state: string): number {
  return ({ running: 0, partial: 1, restarting: 2, paused: 3, created: 4, empty: 5, stopped: 6, exited: 6, dead: 7 } as Record<string, number>)[state] ?? 8;
}
