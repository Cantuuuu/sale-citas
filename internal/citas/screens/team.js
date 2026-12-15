import { attempt, call, pesos, ready } from "./ui/sale.js";

const installID = new URLSearchParams(location.search).get("install_id");
const lookupForm = document.querySelector("#lookup-form");
const appointmentCard = document.querySelector("#appointment-card");

const dayFormatter = new Intl.DateTimeFormat("es-MX", {
  weekday: "short",
  day: "numeric",
  month: "short",
  timeZone: "UTC",
});

function formatDay(value) {
  return dayFormatter.format(new Date(`${value}T12:00:00Z`));
}

async function findAppointment(folio) {
  const query = new URLSearchParams({ install_id: installID });
  return call("GET", `appointments/${encodeURIComponent(folio)}?${query}`);
}

function pollPayment(folio, remaining = 300) {
  if (remaining <= 0) return;
  setTimeout(async () => {
    try {
      const appointment = await findAppointment(folio);
      if (appointment.status === "paid") {
        renderAppointment(appointment, true);
        return;
      }
      if (appointment.status !== "booked") return;
    } catch {}
    pollPayment(folio, remaining - 1);
  }, 2000);
}

function renderAppointment(appointment, paymentComplete = false) {
  appointmentCard.replaceChildren();
  appointmentCard.dataset.folio = appointment.folio;
  const heading = document.createElement("h2");
  heading.textContent =
    paymentComplete || appointment.status === "paid"
      ? "Listo, quedó pagada"
      : appointment.status_label;
  appointmentCard.append(heading);

  for (const [label, value] of [
    ["Servicio", appointment.service_name],
    ["Fecha", formatDay(appointment.local_date)],
    ["Hora", appointment.local_time],
    ["Precio", pesos(appointment.price_cents)],
    ["Anticipo", pesos(appointment.deposit_cents)],
    ["Resto", pesos(appointment.rest_cents)],
  ]) {
    const row = document.createElement("p");
    const strong = document.createElement("strong");
    strong.textContent = `${label}: `;
    row.append(strong, document.createTextNode(value));
    appointmentCard.append(row);
  }

  if (appointment.status === "booked" && appointment.rest_cents > 0) {
    const charge = document.createElement("button");
    charge.type = "button";
    charge.className = "primary";
    charge.textContent = `Cobrar resto ${pesos(appointment.rest_cents)}`;
    charge.addEventListener("click", () =>
      attempt(async () => {
        charge.disabled = true;
        try {
          const proposal = await call(
            "POST",
            `team/appointments/${encodeURIComponent(appointment.folio)}/rest`,
            { install_id: installID },
          );
          parent.postMessage(
            { type: "sale:proposal", proposalId: proposal.proposal_id },
            document.body.dataset.saleOrigin,
          );
          pollPayment(appointment.folio);
        } catch (error) {
          charge.disabled = false;
          throw error;
        }
      }),
    );
    appointmentCard.append(charge);
  }
  appointmentCard.hidden = false;
}

lookupForm.addEventListener("submit", (event) => {
  event.preventDefault();
  attempt(async () => {
    const folio = lookupForm.elements.folio.value.trim().toUpperCase();
    const appointment = await findAppointment(folio);
    renderAppointment(appointment);
  });
});

ready();
