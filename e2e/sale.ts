// Lo que hacen las personas en SALE antes y después de tu pantalla. Lo tuyo va en tus pruebas.
import { expect, type Page } from "@playwright/test";

const BOARD = "http://localhost:8780";
let counter = 0;

/** Espera a que SALE dé de alta el módulo: una página abierta antes no lo muestra hasta recargarla. */
async function waitForModule(page: Page, module: string) {
  const qr = `ejemploqr${module}`;
  const isRegistered = async () => {
    const response = await page.request.get(`/api/q/${qr}`);
    return response.ok() && (await response.json()).module !== "";
  };
  await expect.poll(isRegistered, { timeout: 30_000 }).toBe(true);
  return qr;
}

async function teamPoint(page: Page, module: string) {
  const response = await page.request.get("/api/merchant/qrs");
  if (!response.ok()) return "";
  const { qrs } = (await response.json()) as { qrs: { id: string; team_modules: string[] }[] };
  return qrs.find((qr) => qr.team_modules.includes(module))?.id ?? "";
}

async function waitForTeamModule(page: Page, module: string) {
  let point = "";
  const offersIt = async () => {
    point = await teamPoint(page, module);
    return point !== "";
  };
  await expect.poll(offersIt, { timeout: 30_000 }).toBe(true);
  return point;
}

/** El QR del comercio de ejemplo que abre el módulo. */
export async function openCustomerScreen(page: Page, module: string) {
  const qr = await waitForModule(page, module);
  await page.goto(`/p/q/${qr}`);
  const phoneInput = page.getByLabel("Tu número de celular");
  const frame = page.locator("iframe");
  await expect
    .poll(async () => (await phoneInput.isVisible()) || (await frame.isVisible()), {
      timeout: 15_000,
    })
    .toBe(true);
  if (await phoneInput.isVisible()) {
    counter += 1;
    const phone = `55${String(Date.now()).slice(-5)}${String(counter).padStart(3, "0")}`;
    await phoneInput.fill(phone);
    await page.getByRole("button", { name: "Continuar" }).click();
  }
  await expect(frame).toBeVisible();
  return page.frameLocator("iframe");
}

/** Opens the module screen in SALE Cobros. */
export async function openTeamScreen(page: Page, module: string) {
  const response = await page.request.post("/api/merchant/login", {
    data: { email: "dueno@ejemplo.mx", password: "desarrollo" },
  });
  expect(response.ok()).toBe(true);
  const point = await waitForTeamModule(page, module);
  await page.goto(`/comercio/cobrar/modulo/${module}?qr=${point}`);
  const useInBrowser = page.getByRole("button", { name: "Usarla aquí, en el navegador" });
  if (await useInBrowser.isVisible()) await useInBrowser.click();
  await expect(page.locator("iframe")).toBeVisible();
  return page.frameLocator("iframe");
}

/** Confirma lo que propuso el módulo y lo acepta en el banco simulado. */
export async function pay(page: Page) {
  await page.getByRole("button", { name: "Mandar el cobro a mi banco" }).click();
  await expect(page.getByRole("heading", { name: "Acepta en la app de tu banco" })).toBeVisible();
  const response = await page.request.post(`${BOARD}/pagar-push`);
  expect(response.ok()).toBe(true);
  await expect(page.getByRole("heading", { name: /Ya pagaste/ })).toBeVisible({ timeout: 15_000 });
}

/** Sends a team proposal and accepts it in the simulated bank. */
export async function payAsTeam(page: Page) {
  counter += 1;
  const phone = `56${String(Date.now()).slice(-5)}${String(counter).padStart(3, "0")}`;
  await page.getByLabel("Celular de tu cliente").fill(phone);
  await page.getByRole("checkbox", { name: /aceptó recibir este cobro/ }).check();
  await page.getByRole("button", { name: "Mandar a su banco" }).click();
  await expect(page.getByRole("heading", { name: "Esperando el pago" })).toBeVisible();
  const response = await page.request.post("http://localhost:8780/pagar-push");
  expect(response.ok()).toBe(true);
  await expect(page.getByRole("heading", { name: "Ya te pagaron" })).toBeVisible({
    timeout: 15_000,
  });
}

/** Entra como el dueño del comercio de ejemplo a la configuración del módulo. */
export async function openMerchantScreen(page: Page, module: string) {
  // Cinco entradas fallidas bloquean la cuenta; las correctas no cuentan.
  const response = await page.request.post("/api/merchant/login", {
    data: { email: "dueno@ejemplo.mx", password: "desarrollo" },
  });
  expect(response.ok()).toBe(true);
  await waitForModule(page, module);
  await page.goto(`/panel/modulos/${module}`);
  return page.frameLocator("iframe");
}

/** Abre sin marco la pantalla que está enseñando SALE y comprueba que nada se salga por un lado, del celular a la computadora. */
export async function expectFits(page: Page, loaded: string) {
  const url = await page.locator("iframe").getAttribute("src");
  await page.goto(String(url));
  await expect(page.getByText(loaded)).toBeVisible();
  for (const width of [320, 360, 820, 1280, 1440]) {
    await page.setViewportSize({ width, height: 800 });
    const content = await page.evaluate(() => document.documentElement.scrollWidth);
    expect(content, `a ${width} px`).toBeLessThanOrEqual(width);
  }
}
