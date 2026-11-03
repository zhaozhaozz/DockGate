import type { Meta } from "./types";

// Names of audited actions that are not resource actions in /api/meta
// (admin-only operations, grant lifecycle, agent management).
const EXTRA_LABEL: Record<string, string> = {
  "container.create": "创建容器", "container.recreate": "更新重建", "compose.save": "保存 Compose 定义", "compose.forget": "移除导入定义",
  "grant.create": "创建授权", "grant.update": "修改授权", "grant.paused": "暂停授权", "grant.active": "恢复授权", "grant.revoked": "撤销授权",
  "grant.reinvite": "重新生成邀请", "grant.delete": "删除授权记录", "invite.claim": "兑换邀请",
  "agent.create": "注册 Agent", "agent.update": "修改 Agent", "agent.delete": "删除 Agent", "agent.revoke_all": "撤销全部授权", "agent.rotate_credential": "重新生成凭证",
};
export function auditLabels(meta?: Meta | null): Record<string, string> {
  const labels = { ...EXTRA_LABEL };
  for (const list of Object.values(meta?.actions ?? {})) for (const action of list) labels[action.action] = action.label_zh;
  return labels;
}
