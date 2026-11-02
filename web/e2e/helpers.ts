import { expect, type Page } from "@playwright/test";
import { E2E_TOKEN, SHOTS } from "./env";

// login signs in with the admin token (kept in localStorage afterwards).
export async function login(page: Page) {
  await page.goto("/");
  await page.getByLabel("管理员令牌").fill(E2E_TOKEN);
  await page.getByRole("button", { name: "登录", exact: true }).click();
  await expect(page.getByRole("navigation")).toBeVisible();
}

// shot saves a full-page screenshot for visual review.
export async function shot(page: Page, name: string) {
  await page.screenshot({ path: `${SHOTS}/${name}.png`, fullPage: true });
}
