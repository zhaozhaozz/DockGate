import { expect, test, type Page } from "@playwright/test";
import { login, shot } from "./helpers";

// Specs share one throwaway database and run in order (workers: 1): the agent
// registered first is the one the grant specs use.
test.describe.configure({ mode: "serial" });
test.beforeEach(async ({ page }) => { await login(page); });

const AGENT = "e2e-agent";
let credential = "";
let activityCount = 0;

// firstContainer opens the first container of the list and returns its name;
// the spec is skipped on a host without containers.
async function firstContainer(page: Page): Promise<string> {
  await page.goto("/containers");
  await expect(page.locator(".page-head .sub")).not.toHaveText("加载中…");
  const rows = page.locator("tbody tr.row-link");
  test.skip((await rows.count()) === 0, "no containers on this Docker host");
  const name = (await rows.first().locator("td b").first().innerText()).trim();
  await rows.first().click();
  await expect(page.getByRole("heading", { level: 1 })).toContainText(name);
  return name;
}

test("sidebar groups the navigation and every page renders", async ({ page }) => {
  await expect(page.locator(".nav-title")).toHaveText(["资源", "访问控制", "系统"]);
  await expect(page.locator(".nav a .zh")).toHaveText(["容器", "项目", "镜像", "Agent", "授权", "审计", "设置"]);
  const pages: [string, string][] = [["/containers", "容器"], ["/compose", "Compose 项目"], ["/images", "镜像"], ["/agents", "Agent"], ["/grants", "授权"], ["/audit", "审计"], ["/settings", "设置"]];
  for (const [path, title] of pages) {
    await page.goto(path);
    await expect(page.getByRole("heading", { level: 1 })).toHaveText(title);
    await page.waitForLoadState("networkidle");
    await shot(page, `page${path.replace("/", "-")}`);
    await page.screenshot({ path: `../temp/e2e/shots/view${path.replace("/", "-")}.png` });
    // Tables fit the page: long values wrap or shorten instead of pushing columns off screen.
    const overflow = await page.locator(".tbl-wrap").evaluateAll((els) => els.filter((el) => el.scrollWidth > el.clientWidth + 1).length);
    expect(overflow, `${path}: a table is wider than the page`).toBe(0);
  }
});

test("register an agent and keep its credential", async ({ page }) => {
  await page.goto("/agents");
  await page.getByRole("button", { name: "注册 Agent" }).click();
  const dlg = page.getByRole("dialog", { name: "注册 Agent" });
  await dlg.getByPlaceholder("Claude Code / MacBook").fill(AGENT);
  await dlg.getByRole("button", { name: "创建并生成凭证" }).click();
  const done = page.getByRole("dialog", { name: `已注册：${AGENT}` });
  await expect(done).toContainText("凭证只显示这一次");
  credential = (await done.locator(".snippet").first().innerText()).trim();
  await done.getByRole("button", { name: "我已保存凭证" }).click();
  await expect(page.locator("tbody tr", { hasText: AGENT })).toBeVisible();
});

test("grant a container, see it in the list and on the grants page, revoke it", async ({ page }) => {
  const name = await firstContainer(page);
  const containerID = page.url().split("/containers/")[1];
  await page.getByRole("button", { name: "+ 创建 AI 授权" }).click();
  const dlg = page.getByRole("dialog", { name: `授权给 AI：容器 ${name}` });
  await expect(dlg.locator("select").first()).toHaveValue(/.+/); // the registered agent is preselected
  await dlg.getByRole("button", { name: "创建授权并生成邀请" }).click();
  const ticket = page.getByRole("dialog", { name: "授权已创建" });
  await expect(ticket.locator(".ticket .sentence")).toContainText("/invite/");
  const invite = (await ticket.locator(".ticket .sentence").innerText()).match(/https?:\/\/\S+\/invite\/iv_[A-Za-z0-9_-]+/)?.[0];
  expect(invite).toBeTruthy();
  await shot(page, "grant-ticket");
  await ticket.getByRole("button", { name: "完成" }).click();
  await expect(page.locator(".panel .grant")).toContainText("待兑换");

  // The container list marks the row in the "AI 授权" column.
  await page.goto("/containers");
  const row = page.locator("tbody tr.row-link").filter({ has: page.getByText(name, { exact: true }) });
  await expect(row.locator(".badge", { hasText: "1 条" })).toBeVisible();
  await shot(page, "containers-ai-column");

  // The overview lists it; revoking goes through the confirm dialog and folds it away.
  await page.goto("/grants");
  const grant = page.locator("tbody tr", { hasText: name });
  await expect(grant).toContainText(AGENT);
  await expect(grant).toContainText("待兑换");
  await shot(page, "grants-overview");
  // Only read Docker resources. These real calls also populate the agent's
  // own audit trail; admin actions belong to the admin, not this agent.
  const headers = { Authorization: `Bearer ${credential}` };
  const claim = await page.request.post("/api/agent/invites/claim", { headers, data: { invite } });
  expect(claim.ok(), await claim.text()).toBeTruthy();
  for (let i = 0; i < 12; i++) {
    const read = await page.request.get(`/api/agent/containers/${containerID}`, { headers });
    expect(read.ok(), await read.text()).toBeTruthy();
    activityCount++;
  }
  await grant.getByRole("button", { name: "撤销" }).click();
  const confirm = page.getByRole("dialog", { name: `撤销对 ${name} 的授权？` });
  await expect(confirm.getByRole("button", { name: "撤销" })).toHaveClass(/danger/);
  await shot(page, "grants-revoke-confirm");
  await confirm.getByRole("button", { name: "撤销" }).click();
  await expect(page.getByText("没有有效的授权")).toBeVisible();
  await page.getByRole("button", { name: "显示 1 条已失效的授权" }).click();
  await expect(page.locator("tbody tr", { hasText: name })).toContainText("已撤销");
});

test("agent page: disable asks first, delete removes the agent", async ({ page }) => {
  await page.goto("/agents");
  await page.locator("tbody tr", { hasText: AGENT }).click();
  await expect(page.getByRole("heading", { level: 1 })).toContainText(AGENT);
  const recent = page.getByRole("region", { name: "最近操作" });
  if (activityCount > 0) {
    await expect(recent.locator("tbody tr")).toHaveCount(10);
    await expect(recent).toContainText("查看状态");
  } else {
    await expect(recent).toContainText("这个 Agent 还没有操作记录");
  }
  const audit = recent.getByRole("link", { name: "在审计日志中查看该 Agent 的全部操作" });
  await expect(audit).toHaveAttribute("href", /\/audit\?agent_id=ag_/);
  await shot(page, "agent-detail");
  await page.getByRole("button", { name: "禁用" }).click();
  const disable = page.getByRole("dialog", { name: `禁用 ${AGENT}？` });
  await expect(disable).toContainText("授权不会删除");
  await disable.getByRole("button", { name: "取消" }).click();
  await expect(page.getByRole("heading", { level: 1 })).toContainText("启用");
  await page.getByRole("button", { name: "删除", exact: true }).click();
  await page.getByRole("dialog", { name: `删除 Agent ${AGENT}？` }).getByRole("button", { name: "删除" }).click();
  await page.waitForURL(/\/agents$/);
  await expect(page.locator("tbody tr", { hasText: AGENT })).toHaveCount(0);
});

test("image list filters by tag and takes the filter from the URL", async ({ page }) => {
  await page.goto("/images");
  const filter = page.getByPlaceholder("按标签或 ID 筛选");
  await filter.fill("zz-no-such-image");
  await expect(page.getByText("没有匹配的镜像")).toBeVisible();
  await page.goto("/images?q=zz-from-url");
  await expect(filter).toHaveValue("zz-from-url");
});

test("container state and health badges use Chinese labels and retain Docker details", async ({ page }) => {
  const states = { running: "运行中", exited: "已退出", restarting: "重启中", paused: "已暂停", created: "已创建", removing: "删除中", dead: "异常" };
  const containers = Object.keys(states).map((state) => ({ id: `status-${state}`, name: `status-${state}`, state, status: `Docker status: ${state}`, health: state === "running" ? "healthy" : undefined, image: "example:latest", image_id: "test", created: "2026-11-03T00:00:00Z", ports: [] }));
  await page.route("**/api/admin/containers", (route) => route.fulfill({ json: containers }));
  await page.goto("/containers");
  for (const [state, label] of Object.entries(states)) {
    const row = page.locator("tbody tr", { hasText: `status-${state}` });
    await expect(row.locator("td").last()).toHaveText(label);
    await expect(row.getByTitle(`Docker status: ${state}`, { exact: true })).toHaveText(label);
  }
  await expect(page.getByTitle("healthy", { exact: true })).toHaveText("健康");
  await shot(page, "container-state-labels");
});

test("compose project actions are labelled in Chinese", async ({ page }) => {
  await page.goto("/compose");
  await page.waitForLoadState("networkidle");
  const rows = page.locator("tbody tr.row-link");
  test.skip((await rows.count()) === 0, "no Compose projects on this Docker host");
  await rows.first().click();
  await expect(page.locator(".page-head .actions")).toContainText("重启");
  await expect(page.locator(".page-head .actions").getByRole("button", { name: /^(Pull|Up|Down)$/ })).toHaveCount(0);
  expect(await page.locator(".tbl-wrap").evaluateAll((els) => els.filter((el) => el.scrollWidth > el.clientWidth + 1).length)).toBe(0);
  await shot(page, "compose-detail");
});

test("audit shows readable action names; settings snippets can be copied", async ({ page }) => {
  await page.goto("/audit");
  await expect(page.locator("tbody tr", { hasText: "注册 Agent" }).first()).toBeVisible();
  await expect(page.locator("select optgroup")).toHaveCount(5);
  const from = page.getByLabel("起始时间", { exact: true });
  const until = page.getByLabel("截止时间", { exact: true });
  await from.fill("2099-01-01T00:00");
  await expect(page.getByText("没有匹配的记录")).toBeVisible();
  await page.reload();
  await expect(from).toHaveValue("2099-01-01T00:00");
  await until.fill("2000-01-01T00:00");
  await expect(page.locator(".err")).toContainText("起始时间不能晚于截止时间");
  await from.clear();
  await expect(page.getByText("没有匹配的记录")).toBeVisible();
  await until.clear();
  await expect(page.locator(".err")).toHaveCount(0);
  await expect(page.locator("tbody tr", { hasText: "注册 Agent" }).first()).toBeVisible();
  await shot(page, "audit");
  await page.goto("/settings");
  await expect(page.getByRole("button", { name: "复制" })).toHaveCount(2);
});
