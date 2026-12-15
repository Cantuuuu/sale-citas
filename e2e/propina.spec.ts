import { expect, test } from "@playwright/test";
import { expectFits, openCustomerScreen, openMerchantScreen, pay } from "./sale";

test("la propina que elige quien paga llega al comercio", async ({ page, browser }) => {
  const owner = await (await browser.newContext()).newPage();
  const settings = await openMerchantScreen(owner, "propina");
  await settings.getByLabel("Porcentajes que ofreces").fill("12, 18");
  await settings.getByRole("button", { name: "Guardar" }).click();
  await expect(settings.getByText("Guardado.")).toBeVisible();
  const before = Number((await settings.locator("#earned").innerText()).replace(/[$,]/g, ""));

  const bill = await openCustomerScreen(page, "propina");
  await bill.getByLabel("Total de la cuenta").fill("100");
  await bill.getByText("18%").click();
  await bill.getByRole("button", { name: "Seguir con $118.00" }).click();
  await expect(page.getByText("Cuenta con 18% de propina")).toBeVisible();
  await expect(page.getByText("$118.00", { exact: true })).toBeVisible();
  await pay(page);

  await expect(async () => {
    await owner.reload();
    const earned = owner.frameLocator("iframe").locator("#earned");
    await expect(earned).toHaveText(`$${(before + 18).toFixed(2)}`, { timeout: 1_000 });
  }).toPass({ timeout: 15_000 });
});

test("las pantallas caben en celular, tablet y computadora", async ({ page }) => {
  await openMerchantScreen(page, "propina");
  await expectFits(page, "Porcentajes que ofreces");
  await openCustomerScreen(page, "propina");
  await expectFits(page, "Total de la cuenta");
});
