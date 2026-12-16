// The helpers ship with the kit, together with the SALE version they are tested against.
// Only what is specific to this module lives here.
import { devices, expect, type FrameLocator, type Page } from "@playwright/test";

import { openCustomerScreen } from "../kit/e2e/sale";

export * from "../kit/e2e/sale";

const BOARD = "http://localhost:8780";
let counter = 0;

/** Opens the current module screen directly and checks narrow and wide layouts. */
export async function expectFits(page: Page, loaded: string) {
  const url = await page.locator("iframe").getAttribute("src");
  await page.goto(String(url));
  await expect(page.getByText(loaded, { exact: true }).first()).toBeVisible();
  for (const width of [320, 360, 820, 1280, 1440]) {
    await page.setViewportSize({ width, height: 800 });
    const content = await page.evaluate(() => document.documentElement.scrollWidth);
    expect(content, `at ${width} px`).toBeLessThanOrEqual(width);
  }
}

/** Submits the team charge and accepts it in the simulated bank. */
export async function payAsTeam(page: Page) {
  counter += 1;
  const phone = `56${String(Date.now()).slice(-5)}${String(counter).padStart(3, "0")}`;
  await page.getByLabel("Celular de tu cliente").fill(phone);
  await page.getByRole("checkbox", { name: /aceptó recibir este cobro/ }).check();
  await page.getByRole("button", { name: "Mandar a su banco" }).click();
  await expect(page.getByRole("heading", { name: "Esperando el pago" })).toBeVisible();
  const response = await page.request.post(`${BOARD}/pagar-push`);
  expect(response.ok()).toBe(true);
  await expect(page.getByRole("heading", { name: "Ya te pagaron" })).toBeVisible({
    timeout: 15_000,
  });
}

/** Calls the module server from inside one of its screens, so the request carries that screen's own pass. */
export async function callFromScreen<T>(
  frame: FrameLocator,
  method: string,
  path: string,
  body?: unknown,
): Promise<T> {
  return frame.locator("body").evaluate(
    async (_body, request) => {
      const { call } = await import(new URL("ui/sale.js", location.href).href);
      return call(request.method, request.path, request.body);
    },
    { method, path, body },
  ) as Promise<T>;
}

/** Opens a fresh customer screen, like a second phone, to read what the module tells customers. */
export async function openCustomerReader(page: Page) {
  // Its own browser context: SALE remembers who opened a screen, and a reader is a different phone.
  const browser = page.context().browser();
  if (!browser) throw new Error("No browser to open a second phone.");
  const readerContext = await browser.newContext({
    ...devices["Pixel 7"],
    baseURL: "http://localhost:8781",
  });
  const reader = await readerContext.newPage();
  const frame = await openCustomerScreen(reader, "citas");
  await expect(frame.locator("#loading")).toBeHidden();
  return {
    appointmentStatus: async (folio: string) =>
      (await callFromScreen<{ status: string }>(frame, "GET", `appointments/${folio}`)).status,
    freeSlots: (serviceID: string, date: string) =>
      callFromScreen<string[]>(
        frame,
        "GET",
        `slots?${new URLSearchParams({ service_id: serviceID, date })}`,
      ),
    catalog: () =>
      callFromScreen<{ services: Array<{ id: string; name: string }> }>(frame, "GET", "catalog"),
    close: () => readerContext.close(),
  };
}
