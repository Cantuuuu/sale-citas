import { randomUUID } from "node:crypto";
import { mkdir } from "node:fs/promises";
import { fileURLToPath } from "node:url";
import { expect, type FrameLocator, type Page, test } from "@playwright/test";
import { openCustomerScreen, openMerchantScreen, pay } from "./sale";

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

async function saveDeposit(page: Page, settings: FrameLocator, value: string) {
  await settings.getByLabel("Monto del anticipo en pesos o porcentaje").fill(value);
  const saved = page.waitForResponse(
    (response) =>
      new URL(response.url()).pathname.endsWith("/settings/rules") &&
      response.request().method() === "PUT",
  );
  await settings.getByRole("button", { name: "Guardar reglas" }).click();
  expect((await saved).status()).toBe(204);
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
      refund_hours: number;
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
    refund_hours: 3,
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

test("el cliente aparta Corte, paga el anticipo y consulta su folio", async ({ browser }) => {
  const context = await browser.newContext();
  const owner = await context.newPage();
  const settings = await openMerchantScreen(owner, "citas");
  await ensureCorte(settings);
  await settings.getByLabel("Tipo de anticipo").selectOption("fixed");
  await settings.getByLabel("Monto del anticipo en pesos o porcentaje").fill("50");
  await settings.getByLabel("Si cancelas con tiempo").selectOption("3");
  for (const day of await settings.locator("[name=open_days]").all()) await day.check();
  await settings.getByRole("button", { name: "Guardar reglas" }).click();

  const customer = await context.newPage();
  await customer.addInitScript(() => {
    if (window.parent !== window) {
      Object.defineProperty(window, "sessionStorage", {
        configurable: true,
        get() {
          throw new DOMException("Blocked", "SecurityError");
        },
      });
    }
    window.addEventListener("message", (event) => {
      if (event.data?.type === "sale:ready") document.documentElement.dataset.saleReady = "true";
    });
  });
  const frame = await openCustomerScreen(customer, "citas");
  await expect(frame.getByRole("heading", { name: "Aparta tu cita" })).toBeVisible();
  await expect(customer.locator("html")).toHaveAttribute("data-sale-ready", "true");
  await expect(frame.locator("input:not(#folio)")).toHaveCount(0);
  await frame.getByLabel("Servicio").selectOption({ label: "Corte · $200.00" });
  const tomorrow = tomorrowInMexicoCity();
  await frame.locator(`#day-list button[data-date="${tomorrow}"]`).click();
  const firstSlot = frame.locator("#slot-list button").first();
  await expect(firstSlot).toBeVisible();
  const startsAt = await firstSlot.getAttribute("data-starts-at");
  if (!startsAt) throw new Error("No se encontró la hora elegida.");
  await firstSlot.click();
  await expect(frame.locator("#deposit-text")).toHaveText(
    "Anticipo de $50. Se descuenta de tu servicio. Si cancelas al menos 3 horas antes, te lo devuelven. Si no llegas, no se devuelve.",
  );
  await expect(frame.locator("#summary")).toBeVisible();

  const iframeSrc = await customer.locator("iframe").getAttribute("src");
  if (!iframeSrc) throw new Error("No se encontró la pantalla de cliente.");
  const summaryPage = await context.newPage();
  await summaryPage.setViewportSize({ width: 390, height: 844 });
  await summaryPage.goto(iframeSrc);
  await summaryPage.getByLabel("Servicio").selectOption({ label: "Corte · $200.00" });
  await summaryPage.locator(`#day-list button[data-date="${tomorrow}"]`).click();
  await summaryPage.locator("#slot-list button").first().click();
  await expect(summaryPage.locator("#deposit-text")).toHaveText(
    "Anticipo de $50. Se descuenta de tu servicio. Si cancelas al menos 3 horas antes, te lo devuelven. Si no llegas, no se devuelve.",
  );
  await expect(summaryPage.locator("#summary")).toBeVisible();
  await mkdir(screenshotDir, { recursive: true });
  await summaryPage.screenshot({
    path: fileURLToPath(new URL("../scratch/shots/citas-customer-390.png", import.meta.url)),
    fullPage: true,
  });
  await summaryPage.close();

  await saveDeposit(owner, settings, "60");
  const staleQuoteResponse = customer.waitForResponse((response) => {
    const url = new URL(response.url());
    return url.pathname === "/appointments" && response.request().method() === "POST";
  });
  await frame.getByRole("button", { name: /Apartar con \$50/ }).click();
  const staleQuote = await staleQuoteResponse;
  expect(staleQuote.status()).toBe(409);
  expect(await staleQuote.request().postDataJSON()).toMatchObject({
    price_cents: 20000,
    deposit_cents: 5000,
    refund_hours: 3,
  });
  await expect(frame.locator("#problem")).toHaveText(
    "El anticipo cambió. Revísalo y vuelve a apartar.",
  );
  await expect(frame.locator("#summary-deposit")).toHaveText("$60.00");
  await expect(frame.locator("#deposit-text")).toHaveText(
    "Anticipo de $60. Se descuenta de tu servicio. Si cancelas al menos 3 horas antes, te lo devuelven. Si no llegas, no se devuelve.",
  );

  await saveDeposit(owner, settings, "50");
  const refreshedQuoteResponse = customer.waitForResponse((response) => {
    const url = new URL(response.url());
    return url.pathname === "/appointments" && response.request().method() === "POST";
  });
  await frame.getByRole("button", { name: /Apartar con \$60/ }).click();
  const refreshedQuote = await refreshedQuoteResponse;
  expect(refreshedQuote.status()).toBe(409);
  await expect(frame.locator("#problem")).toHaveText(
    "El anticipo cambió. Revísalo y vuelve a apartar.",
  );
  await expect(frame.locator("#summary-deposit")).toHaveText("$50.00");

  const appointmentResponse = customer.waitForResponse((response) => {
    const url = new URL(response.url());
    return url.pathname === "/appointments" && response.request().method() === "POST";
  });
  await frame.getByRole("button", { name: /Apartar con \$50/ }).click();
  const booked = await appointmentResponse;
  expect(booked.ok()).toBe(true);
  const booking: { folio: string } = await booked.json();
  await expect(frame.locator("#booking-result")).toBeVisible();
  const folio = booking.folio;
  expect(folio).toMatch(/^C-[23456789ABCDEFGHJKMNPQRSTUVWXYZ]{6}$/);
  await expect(frame.locator("#booking-message")).toHaveText(
    `Tu folio: ${folio}. Guárdalo para tu cita.`,
  );
  await pay(customer);

  const iframeURL = new URL(iframeSrc);
  const installID = iframeURL.searchParams.get("install_id");
  if (!installID) throw new Error("La pantalla pública no mostró la instalación.");
  const catalogResponse = await customer.request.get(
    `${iframeURL.origin}/catalog?install_id=${installID}`,
  );
  expect(catalogResponse.ok()).toBe(true);
  const catalog: { services: Array<{ id: string; name: string }> } = await catalogResponse.json();
  const corte = catalog.services.find((service) => service.name === "Corte");
  if (!corte) throw new Error("Corte no apareció en el catálogo.");
  const query = new URLSearchParams({
    install_id: installID,
    service_id: corte.id,
    date: tomorrow,
  });
  const slotsURL = new URL("/slots", iframeURL.origin);
  slotsURL.search = query.toString();
  await expect
    .poll(async () => {
      const response = await customer.request.get(slotsURL.toString());
      const slots: string[] = await response.json();
      return slots.some((slot) => new Date(slot).getTime() === new Date(startsAt).getTime());
    })
    .toBe(false);

  const lookupContext = await browser.newContext();
  const lookupPage = await lookupContext.newPage();
  const lookupFrame = await openCustomerScreen(lookupPage, "citas");
  await lookupFrame.getByRole("button", { name: "Ya tengo cita" }).click();
  await lookupFrame.getByLabel("Folio de tu cita").fill(folio);
  await lookupFrame.getByRole("button", { name: "Consultar cita" }).click();
  await expect(lookupFrame.getByRole("heading", { name: "Apartada" })).toBeVisible();
  await expect(lookupFrame.getByText("Resto: $150.00")).toBeVisible();

  const lookupSrc = await lookupPage.locator("iframe").getAttribute("src");
  if (!lookupSrc) throw new Error("No se encontró la pantalla de consulta.");
  const folioPage = await lookupContext.newPage();
  await folioPage.setViewportSize({ width: 390, height: 844 });
  await folioPage.goto(lookupSrc);
  await folioPage.getByRole("button", { name: "Ya tengo cita" }).click();
  await folioPage.getByLabel("Folio de tu cita").fill(folio);
  await folioPage.getByRole("button", { name: "Consultar cita" }).click();
  await expect(folioPage.getByRole("heading", { name: "Apartada" })).toBeVisible();
  await expect(folioPage.getByText("Resto: $150.00")).toBeVisible();
  await folioPage.screenshot({
    path: fileURLToPath(new URL("../scratch/shots/citas-folio-390.png", import.meta.url)),
    fullPage: true,
  });
  await lookupContext.close();
  await context.close();
});

test("team sigue como placeholder sin enviar ready", async ({ page }) => {
  await page.addInitScript(() => {
    window.addEventListener("message", (event) => {
      if (event.data?.type === "sale:ready") document.documentElement.dataset.saleReady = "true";
    });
  });
  await page.goto(`http://localhost:8782/team?install_id=${randomUUID()}`);
  await expect(page.getByRole("heading", { name: "Agenda del equipo" })).toBeVisible();
  await expect(page.locator("script")).toHaveCount(0);
  expect(await page.locator("html").getAttribute("data-sale-ready")).toBeNull();
});

test("cliente sin servicios deja a SALE tomar el control", async ({ browser }) => {
  const context = await browser.newContext();
  const owner = await context.newPage();
  const settings = await openMerchantScreen(owner, "citas");
  await expect(settings.locator("#service-list")).toHaveAttribute("aria-busy", "false");
  const deactivate = settings.getByRole("button", { name: /^Desactivar / });
  while (true) {
    const activeServices = await deactivate.count();
    if (activeServices === 0) break;
    await deactivate.first().click();
    await expect(deactivate).toHaveCount(activeServices - 1);
  }

  const customer = await context.newPage();
  await customer.addInitScript(() => {
    window.addEventListener("message", (event) => {
      if (event.data?.type === "sale:ready") document.documentElement.dataset.saleReady = "true";
    });
  });
  const frame = await openCustomerScreen(customer, "citas");
  await expect(frame.getByText("No hay servicios disponibles.")).toBeVisible();
  expect(await customer.locator("html").getAttribute("data-sale-ready")).toBeNull();
  await context.close();
});
