import { mkdir } from "node:fs/promises";
import { fileURLToPath } from "node:url";
import { expect, type FrameLocator, type Page, test } from "@playwright/test";
import { openCustomerScreen, openMerchantScreen, openTeamScreen, pay, payAsTeam } from "./sale";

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
    if (await row.getByRole("button", { name: "Desactivar Corte" }).count()) {
      activeIndex ??= index;
    } else if (inactiveIndex === null) {
      inactiveIndex = index;
    }
  }

  const targetIndex = activeIndex ?? inactiveIndex;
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
    settings.locator("#service-list").getByRole("button", { name: "Desactivar Corte" }).first(),
  ).toBeVisible();
}

async function selectCorte(frame: FrameLocator) {
  const serviceID = await frame
    .locator("#service option")
    .evaluateAll(
      (options) =>
        options
          .find((option) => option.textContent?.trim() === "Corte · $200.00")
          ?.getAttribute("value") ?? "",
    );
  if (!serviceID) throw new Error("No se encontró Corte en el catálogo.");
  await frame.locator("#service").selectOption(serviceID);
  return serviceID;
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

async function configureCitas(page: Page, settings: FrameLocator) {
  await expect(settings.locator("#service-list")).toHaveAttribute("aria-busy", "false");
  await ensureCorte(settings);
  await settings.getByLabel("Tipo de anticipo").selectOption("fixed");
  await settings.getByLabel("Si cancelas con tiempo").selectOption("3");
  for (const day of await settings.locator("[name=open_days]").all()) await day.check();
  await saveDeposit(page, settings, "50");
}

async function bookAndPayDeposit(page: Page, frame: FrameLocator, date: string) {
  const serviceID = await selectCorte(frame);
  await frame.locator(`#day-list button[data-date="${date}"]`).click();
  const firstSlot = frame.locator("#slot-list button").first();
  await expect(firstSlot).toBeVisible();
  const startsAt = await firstSlot.getAttribute("data-starts-at");
  if (!startsAt) throw new Error("No se encontró la hora elegida.");
  await firstSlot.click();

  const frameSrc = await page.locator("iframe").getAttribute("src");
  if (!frameSrc) throw new Error("No se encontró la pantalla de cliente.");
  const frameURL = new URL(frameSrc, page.url());
  const installID = frameURL.searchParams.get("install_id");
  if (!installID) throw new Error("La pantalla pública no mostró la instalación.");
  const responsePromise = page.waitForResponse((response) => {
    const url = new URL(response.url());
    return url.pathname === "/appointments" && response.request().method() === "POST";
  });
  await frame.getByRole("button", { name: /Apartar con \$50/ }).click();
  const response = await responsePromise;
  expect(response.ok()).toBe(true);
  const booking: { folio: string } = await response.json();
  await pay(page);

  const appointmentURL = new URL(`/appointments/${booking.folio}`, frameURL.origin);
  appointmentURL.searchParams.set("install_id", installID);
  await expect
    .poll(async () => {
      const appointment = await page.request.get(appointmentURL.toString());
      if (!appointment.ok()) return "missing";
      return ((await appointment.json()) as { status: string }).status;
    })
    .toBe("booked");
  return { folio: booking.folio, startsAt, serviceID, installID, origin: frameURL.origin };
}

function todayInMexicoCity() {
  const parts = new Intl.DateTimeFormat("en-US", {
    timeZone: "America/Mexico_City",
    year: "numeric",
    month: "2-digit",
    day: "2-digit",
  }).formatToParts(new Date());
  const part = (type: string) => Number(parts.find((item) => item.type === type)?.value);
  return new Date(Date.UTC(part("year"), part("month") - 1, part("day")))
    .toISOString()
    .slice(0, 10);
}

async function showAgendaDate(settings: FrameLocator, date: string) {
  const dateLabel = settings.locator("#agenda-date");
  await expect(dateLabel).toHaveAttribute("data-date", todayInMexicoCity());
  let current = await dateLabel.getAttribute("data-date");
  while (current && current < date) {
    const previous = current;
    await settings.getByRole("button", { name: "Día siguiente" }).click();
    await expect(dateLabel).not.toHaveAttribute("data-date", previous);
    current = await dateLabel.getAttribute("data-date");
  }
  while (current && current > date) {
    const previous = current;
    await settings.getByRole("button", { name: "Día anterior" }).click();
    await expect(dateLabel).not.toHaveAttribute("data-date", previous);
    current = await dateLabel.getAttribute("data-date");
  }
  await expect(dateLabel).toHaveAttribute("data-date", date);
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
  await selectCorte(frame);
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

test("el equipo cobra el resto por folio y la agenda muestra Pagada", async ({ browser }) => {
  const context = await browser.newContext();
  const owner = await context.newPage();
  const settings = await openMerchantScreen(owner, "citas");
  await configureCitas(owner, settings);

  const customer = await context.newPage();
  const customerFrame = await openCustomerScreen(customer, "citas");
  const tomorrow = tomorrowInMexicoCity();
  const booking = await bookAndPayDeposit(customer, customerFrame, tomorrow);

  const teamPage = await context.newPage();
  await teamPage.setViewportSize({ width: 390, height: 844 });
  await teamPage.addInitScript(() => {
    window.addEventListener("message", (event) => {
      if (event.data?.type === "sale:ready") document.documentElement.dataset.saleReady = "true";
    });
  });
  const team = await openTeamScreen(teamPage, "citas");
  await expect(teamPage.locator("html")).toHaveAttribute("data-sale-ready", "true");
  await team.getByLabel("Folio de la cita").fill(booking.folio);
  await team.getByRole("button", { name: "Consultar cita" }).click();
  const teamCard = team.locator("#appointment-card");
  await expect(teamCard.getByRole("heading", { name: "Apartada" })).toBeVisible();
  const chargeRest = teamCard.getByRole("button", { name: /Cobrar resto \$150/ });
  await expect(chargeRest).toBeVisible();
  await mkdir(screenshotDir, { recursive: true });
  await teamPage.locator("iframe").screenshot({
    path: fileURLToPath(new URL("../scratch/shots/citas-team-390.png", import.meta.url)),
  });
  await chargeRest.click();
  await payAsTeam(teamPage);
  const paidTeam = await openTeamScreen(teamPage, "citas");
  await paidTeam.getByLabel("Folio de la cita").fill(booking.folio);
  await paidTeam.getByRole("button", { name: "Consultar cita" }).click();
  await expect(
    paidTeam.locator("#appointment-card").getByRole("heading", { name: "Listo, quedó pagada" }),
  ).toBeVisible();

  const secondCustomerContext = await browser.newContext();
  const secondCustomer = await secondCustomerContext.newPage();
  const secondCustomerFrame = await openCustomerScreen(secondCustomer, "citas");
  await bookAndPayDeposit(secondCustomer, secondCustomerFrame, tomorrow);
  await secondCustomerContext.close();

  await showAgendaDate(settings, tomorrow);
  await settings.getByRole("button", { name: "Actualizar agenda" }).click();
  const paidCard = settings.locator(`[data-folio="${booking.folio}"]`);
  await expect(paidCard.getByText("Pagada")).toBeVisible();
  await expect(
    paidCard.getByText("Anticipo: $50.00 · Resto pagado", { exact: true }),
  ).toBeVisible();
  const dayCards = settings.locator("#agenda-appointments > li");
  expect(await dayCards.count()).toBeGreaterThan(1);
  for (const card of await dayCards.all()) {
    await expect(card.locator("h4")).toHaveText(/^\d{2}:\d{2} · Corte$/);
  }
  await settings.locator("#agenda").scrollIntoViewIfNeeded();
  await owner.setViewportSize({ width: 1280, height: 1400 });
  await owner.locator("iframe").screenshot({
    path: fileURLToPath(new URL("../scratch/shots/citas-agenda-1280.png", import.meta.url)),
  });
  await context.close();
});

test("el cliente puede pagar el resto desde el folio", async ({ browser }) => {
  const context = await browser.newContext();
  const owner = await context.newPage();
  const settings = await openMerchantScreen(owner, "citas");
  await configureCitas(owner, settings);
  const customer = await context.newPage();
  const frame = await openCustomerScreen(customer, "citas");
  const booking = await bookAndPayDeposit(customer, frame, tomorrowInMexicoCity());

  const restPage = await context.newPage();
  const restFrame = await openCustomerScreen(restPage, "citas");
  await restFrame.getByRole("button", { name: "Ya tengo cita" }).click();
  await restFrame.getByLabel("Folio de tu cita").fill(booking.folio);
  await restFrame.getByRole("button", { name: "Consultar cita" }).click();
  await expect(restFrame.getByRole("heading", { name: "Apartada" })).toBeVisible();
  const chargeRest = restFrame.getByRole("button", { name: /Pagar el resto \$150/ });
  await expect(chargeRest).toBeVisible();
  await chargeRest.click();
  await pay(restPage);
  const appointmentURL = new URL(`/appointments/${booking.folio}`, booking.origin);
  appointmentURL.searchParams.set("install_id", booking.installID);
  await expect
    .poll(async () => {
      const response = await restPage.request.get(appointmentURL.toString());
      return ((await response.json()) as { status: string }).status;
    })
    .toBe("paid");

  const statusPage = await context.newPage();
  const statusFrame = await openCustomerScreen(statusPage, "citas");
  await statusFrame.getByRole("button", { name: "Ya tengo cita" }).click();
  await statusFrame.getByLabel("Folio de tu cita").fill(booking.folio);
  await statusFrame.getByRole("button", { name: "Consultar cita" }).click();
  await expect(statusFrame.getByRole("heading", { name: "Listo, quedó pagada" })).toBeVisible();
  await context.close();
});

test("el dueño devuelve el anticipo y libera la hora", async ({ browser }) => {
  const context = await browser.newContext();
  const owner = await context.newPage();
  const settings = await openMerchantScreen(owner, "citas");
  await configureCitas(owner, settings);
  const customer = await context.newPage();
  const customerFrame = await openCustomerScreen(customer, "citas");
  const booking = await bookAndPayDeposit(customer, customerFrame, tomorrowInMexicoCity());

  await showAgendaDate(settings, tomorrowInMexicoCity());
  const card = settings.locator(`[data-folio="${booking.folio}"]`);
  await expect(card.getByRole("button", { name: "Cancelar cita" })).toBeVisible();
  await card.getByRole("button", { name: "Cancelar cita" }).click();
  await expect(card.getByText("Según tu política, toca devolverlo.")).toBeVisible();
  await card.getByRole("button", { name: /Cancelar y devolver \$50/ }).click();
  await expect(card.getByText("Por devolver")).toBeVisible();
  await expect(card.getByText("Anticipo: $50.00", { exact: true })).toBeVisible();
  await expect(card.getByText(/Devuélvele \$50/)).toBeVisible();
  await owner.setViewportSize({ width: 390, height: 844 });
  await settings.locator("#agenda").scrollIntoViewIfNeeded();
  await owner.locator("iframe").screenshot({
    path: fileURLToPath(new URL("../scratch/shots/citas-agenda-390.png", import.meta.url)),
  });
  await card.getByRole("button", { name: "Ya lo devolví" }).click();
  await expect(card.getByText("Devuelto")).toBeVisible();
  await expect(card.getByText("Anticipo: $50.00", { exact: true })).toBeVisible();

  const slotsURL = new URL("/slots", booking.origin);
  slotsURL.searchParams.set("install_id", booking.installID);
  slotsURL.searchParams.set("service_id", booking.serviceID);
  slotsURL.searchParams.set("date", tomorrowInMexicoCity());
  await expect
    .poll(async () => {
      const response = await customer.request.get(slotsURL.toString());
      const slots: string[] = await response.json();
      return slots.some(
        (slot) => new Date(slot).getTime() === new Date(booking.startsAt).getTime(),
      );
    })
    .toBe(true);
  await context.close();
});

test("el dueño registra el resto en efectivo", async ({ browser }) => {
  const context = await browser.newContext();
  const owner = await context.newPage();
  const settings = await openMerchantScreen(owner, "citas");
  await configureCitas(owner, settings);
  const customer = await context.newPage();
  const customerFrame = await openCustomerScreen(customer, "citas");
  const booking = await bookAndPayDeposit(customer, customerFrame, tomorrowInMexicoCity());

  await showAgendaDate(settings, tomorrowInMexicoCity());
  const card = settings.locator(`[data-folio="${booking.folio}"]`);
  await card.getByRole("button", { name: "Pagó en efectivo" }).click();
  await expect(card.getByText("¿Te pagaron $150.00 en efectivo?")).toBeVisible();
  await card.getByRole("button", { name: "Confirmar efectivo" }).click();
  await expect(card.getByText("Pagada")).toBeVisible();
  await context.close();
});

test("el resumen semanal separa anticipos, resto de SALE y efectivo", async ({ browser }) => {
  const context = await browser.newContext();
  const owner = await context.newPage();
  let settings = await openMerchantScreen(owner, "citas");
  await configureCitas(owner, settings);
  await expect(settings.locator("#week-summary")).toHaveAttribute("aria-busy", "false");
  await expect(settings.locator("#week-next")).toBeDisabled();

  const readCents = async (selector: string) =>
    Number(await settings.locator(selector).getAttribute("data-cents"));
  const before = {
    deposit: await readCents("#week-deposit-cents"),
    restSale: await readCents("#week-rest-sale-cents"),
    restCash: await readCents("#week-rest-cash-cents"),
  };

  const firstCustomer = await context.newPage();
  const firstFrame = await openCustomerScreen(firstCustomer, "citas");
  const saleBooking = await bookAndPayDeposit(firstCustomer, firstFrame, tomorrowInMexicoCity());
  const teamPage = await context.newPage();
  const team = await openTeamScreen(teamPage, "citas");
  await team.getByLabel("Folio de la cita").fill(saleBooking.folio);
  await team.getByRole("button", { name: "Consultar cita" }).click();
  await team.getByRole("button", { name: /Cobrar resto \$150/ }).click();
  await payAsTeam(teamPage);

  settings = await openMerchantScreen(owner, "citas");
  await expect(settings.locator("#week-summary")).toHaveAttribute("aria-busy", "false");
  const afterSale = {
    deposit: await readCents("#week-deposit-cents"),
    restSale: await readCents("#week-rest-sale-cents"),
    restCash: await readCents("#week-rest-cash-cents"),
  };
  expect(afterSale.deposit).toBe(before.deposit + 5000);
  expect(afterSale.restSale).toBe(before.restSale + 15000);
  expect(afterSale.restCash).toBe(before.restCash);

  const cashContext = await browser.newContext();
  const secondCustomer = await cashContext.newPage();
  const secondFrame = await openCustomerScreen(secondCustomer, "citas");
  const cashBooking = await bookAndPayDeposit(secondCustomer, secondFrame, tomorrowInMexicoCity());
  await cashContext.close();
  await showAgendaDate(settings, tomorrowInMexicoCity());
  const cashCard = settings.locator(`[data-folio="${cashBooking.folio}"]`);
  await cashCard.getByRole("button", { name: "Pagó en efectivo" }).click();
  await cashCard.getByRole("button", { name: "Confirmar efectivo" }).click();
  await expect(settings.locator("#week-summary")).toHaveAttribute("aria-busy", "false");

  expect(await readCents("#week-deposit-cents")).toBe(afterSale.deposit + 5000);
  expect(await readCents("#week-rest-sale-cents")).toBe(afterSale.restSale);
  expect(await readCents("#week-rest-cash-cents")).toBe(afterSale.restCash + 15000);
  await context.close();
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
