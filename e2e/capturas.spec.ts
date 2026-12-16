import { mkdir } from "node:fs/promises";
import { resolve } from "node:path";
import { fileURLToPath } from "node:url";
import { expect, type FrameLocator, type Locator, type Page, test } from "@playwright/test";
import {
  openCustomerReader,
  openCustomerScreen,
  openMerchantScreen,
  openTeamScreen,
  pay,
  payAsTeam,
} from "./sale";

test.skip(!process.env.CAPTURAS, "Solo con make capturas");

const shotsDirectory = fileURLToPath(new URL("../docs/capturas", import.meta.url));

type CaptureBooking = { folio: string; date: string };
type Screen = Page | FrameLocator;

async function ensureCorte(settings: FrameLocator) {
  const rows = settings.locator("#service-list > li");
  let row: Locator | null = null;
  for (let index = 0; index < (await rows.count()); index += 1) {
    const candidate = rows.nth(index);
    if ((await candidate.locator("strong").textContent()) === "Corte") {
      row = candidate;
      break;
    }
  }
  if (row) {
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

async function configureCitas(page: Page, settings: FrameLocator) {
  await expect(settings.locator("#service-list")).toHaveAttribute("aria-busy", "false");
  await ensureCorte(settings);
  await settings.getByLabel("Tipo de anticipo").selectOption("fixed");
  await settings.getByLabel("Monto del anticipo en pesos o porcentaje").fill("50");
  await settings.getByLabel("Si cancelas con tiempo").selectOption("3");
  for (const day of await settings.locator("[name=open_days]").all()) await day.check();
  const saved = page.waitForResponse(
    (response) =>
      new URL(response.url()).pathname.endsWith("/settings/rules") &&
      response.request().method() === "PUT",
  );
  await settings.getByRole("button", { name: "Guardar reglas" }).click();
  expect((await saved).status()).toBe(204);
}

async function selectCorte(frame: Screen): Promise<string> {
  await frame.locator("#service").selectOption({ label: "Corte · $200.00" });
  const slot = frame.locator("#slot-list button").first();
  const days = frame.locator("#day-list button");
  const slotsEmpty = frame.locator("#slots-empty");
  let selectedDate = "";
  for (let index = 0; index < (await days.count()); index++) {
    await days.nth(index).click();
    await expect
      .poll(async () => (await slot.isVisible()) || (await slotsEmpty.isVisible()))
      .toBe(true);
    if (await slot.isVisible()) {
      selectedDate = (await days.nth(index).getAttribute("data-date")) ?? "";
      await slot.click();
      break;
    }
  }
  if (!selectedDate) throw new Error("No se encontraron horarios libres para Corte.");
  await expect(frame.locator("#summary")).toBeVisible();
  return selectedDate;
}

async function bookAndPay(page: Page, frame: FrameLocator, date: string): Promise<CaptureBooking> {
  const responsePromise = page.waitForResponse(
    (response) =>
      new URL(response.url()).pathname === "/appointments" &&
      response.request().method() === "POST",
  );
  await frame.getByRole("button", { name: /Apartar con \$50/ }).click();
  const response = await responsePromise;
  expect(response.ok()).toBe(true);
  const booking: { folio: string } = await response.json();
  await pay(page);
  await waitForStatus(page, booking.folio, "booked");
  return { ...booking, date };
}

async function waitForStatus(page: Page, folio: string, status: string) {
  const reader = await openCustomerReader(page);
  await expect.poll(() => reader.appointmentStatus(folio)).toBe(status);
  await reader.close();
}

/** SALE's frame gives the customer and team screens their margin; outside it, add the same one. */
const frameMargin = (page: Page) =>
  page.evaluate(() => {
    if (!document.body.classList.contains("merchant")) document.body.style.padding = "16px 20px";
  });

async function capture(
  page: Page,
  name: string,
  width: number,
  prepare?: (screen: Page) => Promise<void>,
  only?: string,
) {
  const url = await page.locator("iframe").getAttribute("src");
  await page.goto(String(url));
  await page.setViewportSize({ width, height: 844 });
  await frameMargin(page);
  await prepare?.(page);
  const options = {
    path: resolve(shotsDirectory, `${name}-${width}.png`),
    animations: "disabled",
  } as const;
  if (only) await page.locator(only).screenshot(options);
  else await page.screenshot({ ...options, fullPage: true });
}

test("capturas del módulo", async ({ browser, page }) => {
  await mkdir(shotsDirectory, { recursive: true });

  const owner = await browser.newPage();
  const settings = await openMerchantScreen(owner, "citas");
  await configureCitas(owner, settings);
  await owner.close();

  const customerCapture = await browser.newPage();
  await openCustomerScreen(customerCapture, "citas");
  await capture(customerCapture, "customer", 390, async (screen) => {
    await selectCorte(screen);
    await expect(screen.locator("#deposit-text")).toContainText(
      "Si cancelas al menos 3 horas antes",
    );
  });
  await customerCapture.close();

  const customer = await openCustomerScreen(page, "citas");
  const customerDate = await selectCorte(customer);
  const booking = await bookAndPay(page, customer, customerDate);

  const teamCapture = await browser.newPage();
  await openTeamScreen(teamCapture, "citas");
  await capture(teamCapture, "team", 390, async (screen) => {
    await screen.getByLabel("Folio de la cita").fill(booking.folio);
    await screen.getByRole("button", { name: "Consultar cita" }).click();
    await expect(screen.getByRole("heading", { name: "Apartada" })).toBeVisible();
  });
  await teamCapture.close();

  const team = await openTeamScreen(page, "citas");
  await team.getByLabel("Folio de la cita").fill(booking.folio);
  await team.getByRole("button", { name: "Consultar cita" }).click();
  await team.getByRole("button", { name: /Cobrar resto \$150/ }).click();
  await payAsTeam(page);
  await waitForStatus(page, booking.folio, "paid");

  const cashContext = await browser.newContext();
  const secondCustomer = await cashContext.newPage();
  const secondCustomerFrame = await openCustomerScreen(secondCustomer, "citas");
  const cashDate = await selectCorte(secondCustomerFrame);
  const cashBooking = await bookAndPay(secondCustomer, secondCustomerFrame, cashDate);
  await cashContext.close();

  const cashOwner = await browser.newPage();
  const cashScreen = await openMerchantScreen(cashOwner, "citas");
  const agendaDate = cashScreen.locator("#agenda-date");
  await expect(agendaDate).not.toHaveAttribute("data-date", "");
  let currentDate = await agendaDate.getAttribute("data-date");
  while (currentDate && currentDate < cashBooking.date) {
    await cashScreen.getByRole("button", { name: "Día siguiente" }).click();
    await expect(agendaDate).not.toHaveAttribute("data-date", currentDate);
    currentDate = await agendaDate.getAttribute("data-date");
  }
  const cashCard = cashScreen.locator(`[data-folio="${cashBooking.folio}"]`);
  await cashCard.getByRole("button", { name: "Pagó en efectivo" }).click();
  await cashCard.getByRole("button", { name: "Confirmar efectivo" }).click();
  await expect(cashScreen.locator("#week-summary")).toHaveAttribute("aria-busy", "false");
  await cashOwner.close();

  const summaryPage = await browser.newPage();
  await openMerchantScreen(summaryPage, "citas");
  await capture(
    summaryPage,
    "merchant",
    1280,
    async (screen) => {
      await expect(screen.locator("#week-summary")).toHaveAttribute("aria-busy", "false");
    },
    "#week-summary",
  );
  await summaryPage.close();
});
