import { attempt, pesos, propose, ready, toCents } from "./ui/sale.js";

const form = document.querySelector("form");
const submit = form.querySelector("button");
const billCents = () => toCents(form.elements.bill.value);
const percent = () => Number(form.elements.percent.value);

// Solo es una guía: lo que se cobra lo calcula el servidor.
form.addEventListener("input", () => {
  const total = billCents() + Math.round((billCents() * percent()) / 100);
  submit.textContent = total > 0 ? `Seguir con ${pesos(total)}` : "Seguir";
});

form.addEventListener("submit", (event) => {
  event.preventDefault();
  attempt(() => propose("proposals", { bill_cents: billCents(), percent: percent() }));
});

ready();
