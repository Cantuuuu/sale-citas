import { randomUUID } from "node:crypto";
import { mkdir } from "node:fs/promises";
import { fileURLToPath } from "node:url";
import { expect, type FrameLocator, test } from "@playwright/test";
import { openCustomerScreen, openMerchantScreen } from "./sale";

const screenshotDir = fileURLToPath(new URL("../scratch/shots/", import.meta.url));

function tomorrowInMexicoCity() {
  const parts = new Intl.DateTimeFormat("en-US", {
    timeZone: "America/Mexico_City",
    year: "numeric",
    month: "2-digit",
    day: "2-digit",
  }).formatToParts(new Date());
  const part = (type: string) => Number(parts.find((item) => item.type === type)?.value);
  return new Date(Date.UTC(part("year"), part("month") - 1, part("day") + 1))
    .toISOString()
    .slice(0, 10);
}

async function ensureCorte(settings: FrameLocator) {
  const rows = settings.locator("#service-list > li");
  let activeIndex: number | null = null;
  let inactiveIndex: number | null = null;
  for (let index = 0; index < (await rows.count()); index += 1) {
    const row = rows.nth(index);
    if ((await row.locator("strong").textContent()) !== "Corte") continue;
    if (await row.getByRole("button", { name: "Desactivar Corte" }).count()) activeIndex ??= index;
    else inactiveIndex ??= index;
  }

  const targetIndex = activeIndex ?? inactiveIndex;
  for (let index = 0; index < (await rows.count()); index += 1) {
    if (index === targetIndex) continue;
    const row = rows.nth(index);
    if ((await row.locator("strong").textContent()) !== "Corte") continue;
    const deactivate = row.getByRole("button", { name: "Desactivar Corte" });
    if (await deactivate.count()) {
      await deactivate.click();
      await expect(deactivate).toHaveCount(0);
    }
  }

  if (targetIndex !== null) {
    const row = rows.nth(targetIndex);
    await row.getByRole("button", { name: "Editar Corte" }).click();
    const form = row.locator("form");
    await form.getByLabel("Nombre de Corte").fill("Corte");
    await form.getByLabel("Duración de Corte").selectOption("30");
    await form.getByLabel("Precio de Corte en pesos").fill("200");
    await form.getByLabel("Servicio activo").check();
    await form.getByRole("button", { name: "Guardar cambios" }).click();
    await expect(row.getByRole("button", { name: "Desactivar Corte" })).toBeVisible();
    return;
  }

  const form = settings.locator("#service-form");
  await form.getByLabel("Nombre del servicio").fill("Corte");
  await form.getByLabel("Duración").selectOption("30");
  await form.getByLabel("Precio en pesos").fill("200");
  await settings.getByRole("button", { name: "Agregar servicio" }).click();
  await expect(
    settings.locator("#service-list").getByRole("button", { name: "Desactivar Corte" }),
  ).toBeVisible();
}

test("el dueño configura un servicio, su anticipo y ve horarios libres", async ({ browser }) => {
  const owner = await (await browser.newContext()).newPage();
  const settings = await openMerchantScreen(owner, "citas");
  await expect(settings.getByRole("heading", { name: "Configura tus servicios" })).toBeVisible();

  await ensureCorte(settings);

  await settings.getByLabel("Tipo de anticipo").selectOption("fixed");
  await settings.getByLabel("Monto del anticipo en pesos o porcentaje").fill("50");
  await settings.getByLabel("Si cancelas con tiempo").selectOption("3");
  await settings.getByLabel("Servicio para la vista previa").selectOption({ label: "Corte" });
  for (const day of await settings.locator("[name=open_days]").all()) await day.check();
  await settings.getByRole("button", { name: "Guardar reglas" }).click();
  await expect(settings.locator("#deposit-preview")).toHaveText(
    "Anticipo de $50. Se descuenta de tu servicio. Si cancelas al menos 3 horas antes, te lo devuelven. Si no llegas, no se devuelve.",
  );

  const customer = await owner.context().newPage();
  await openCustomerScreen(customer, "citas");
  await expect(customer.locator("iframe")).toHaveAttribute("src", /[?&]install_id=/);
  const frameSrc = await customer.locator("iframe").getAttribute("src");
  if (!frameSrc) throw new Error("La pantalla pública no mostró la instalación.");
  const frameURL = new URL(frameSrc);
  const installID = frameURL.searchParams.get("install_id");
  expect(installID).not.toBeNull();
  const catalogURL = new URL("/catalog", frameURL.origin);
  catalogURL.searchParams.set("install_id", String(installID));
  const catalogResponse = await owner.request.get(catalogURL.toString());
  expect(catalogResponse.ok()).toBe(true);
  const catalog: {
    services: Array<{
      id: string;
      name: string;
      minutes: number;
      price_cents: number;
      deposit_cents: number;
    }>;
  } = await catalogResponse.json();
  const corte = catalog.services.find((service) => service.name === "Corte");
  expect(corte).toBeDefined();
  if (!corte) throw new Error("Corte no apareció en el catálogo.");
  expect(corte).toMatchObject({
    name: "Corte",
    minutes: 30,
    price_cents: 20000,
    deposit_cents: 5000,
  });

  const slotsURL = new URL("/slots", frameURL.origin);
  slotsURL.searchParams.set("install_id", String(installID));
  slotsURL.searchParams.set("service_id", corte.id);
  slotsURL.searchParams.set("date", tomorrowInMexicoCity());
  const slotsResponse = await owner.request.get(slotsURL.toString());
  expect(slotsResponse.ok()).toBe(true);
  expect(await slotsResponse.json()).not.toHaveLength(0);
  await customer.close();

  const settingsURL = await owner.locator("iframe").getAttribute("src");
  if (!settingsURL) throw new Error("No se encontró la pantalla de configuración.");
  await owner.goto(settingsURL);
  await expect(owner.getByRole("heading", { name: "Configura tus servicios" })).toBeVisible();
  await expect(owner.locator("#service-list")).toHaveAttribute("aria-busy", "false");
  await expect(owner.locator("#deposit-preview")).toHaveText(
    "Anticipo de $50. Se descuenta de tu servicio. Si cancelas al menos 3 horas antes, te lo devuelven. Si no llegas, no se devuelve.",
  );
  await mkdir(screenshotDir, { recursive: true });
  await owner.setViewportSize({ width: 390, height: 844 });
  await owner.evaluate(() => window.scrollTo(0, 0));
  await owner.screenshot({
    path: fileURLToPath(new URL("../scratch/shots/citas-settings-390.png", import.meta.url)),
    fullPage: true,
  });
  await owner.setViewportSize({ width: 1280, height: 1400 });
  await owner.evaluate(() => window.scrollTo(0, 0));
  await owner.screenshot({
    path: fileURLToPath(new URL("../scratch/shots/citas-settings-1280.png", import.meta.url)),
    fullPage: true,
  });
  for (const width of [320, 360, 820, 1280, 1440]) {
    await owner.setViewportSize({ width, height: 800 });
    const content = await owner.evaluate(() => document.documentElement.scrollWidth);
    expect(content, `a ${width} px`).toBeLessThanOrEqual(width);
  }
  await owner.context().close();
});

test("customer y team siguen como placeholders sin enviar ready", async ({ page }) => {
  await page.addInitScript(() => {
    window.addEventListener("message", (event) => {
      if (event.data?.type === "sale:ready") document.documentElement.dataset.saleReady = "true";
    });
  });
  const installID = randomUUID();
  for (const [path, heading] of [
    ["/", "Elige un servicio"],
    ["/team", "Agenda del equipo"],
  ]) {
    await page.goto(`http://localhost:8782${path}?install_id=${installID}`);
    await expect(page.getByRole("heading", { name: heading })).toBeVisible();
    await expect(page.locator("script")).toHaveCount(0);
    expect(await page.locator("html").getAttribute("data-sale-ready")).toBeNull();
  }
});
