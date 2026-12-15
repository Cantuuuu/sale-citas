import { attempt, call, pesos, ready } from "./ui/sale.js";

const installID = new URLSearchParams(location.search).get("install_id");
const serviceSelect = document.querySelector("#service");
const bookingFlow = document.querySelector("#booking-flow");
const loading = document.querySelector("#loading");
const catalogEmpty = document.querySelector("#catalog-empty");
const retry = document.querySelector("#retry");
const dayStep = document.querySelector("#day-step");
const dayList = document.querySelector("#day-list");
const slotStep = document.querySelector("#slot-step");
const slotList = document.querySelector("#slot-list");
const slotsEmpty = document.querySelector("#slots-empty");
const summary = document.querySelector("#summary");
const bookingResult = document.querySelector("#booking-result");
const bookingHeading = document.querySelector("#booking-heading");
const bookingMessage = document.querySelector("#booking-message");
const bookingDetails = document.querySelector("#booking-details");
const lookup = document.querySelector("#lookup");
const lookupForm = document.querySelector("#lookup-form");
const lookupResult = document.querySelector("#lookup-result");
const openLookup = document.querySelector("#open-lookup");
let catalog;
let selectedService;
let selectedDay;
let selectedSlot;
let bookingPoll;

const dayFormatter = new Intl.DateTimeFormat("es-MX", {
  weekday: "short",
  day: "numeric",
  month: "short",
  timeZone: "UTC",
});
const timeFormatter = new Intl.DateTimeFormat("es-MX", {
  hour: "2-digit",
  minute: "2-digit",
  hourCycle: "h23",
  timeZone: "America/Mexico_City",
});

function formatDay(value) {
  return dayFormatter.format(new Date(`${value}T12:00:00Z`));
}

function makeButton(text, onClick) {
  const button = document.createElement("button");
  button.type = "button";
  button.textContent = text;
  button.addEventListener("click", onClick);
  return button;
}

function renderDays() {
  dayList.replaceChildren();
  for (const date of catalog.open_days) {
    const button = makeButton(formatDay(date), () => {
      selectedDay = date;
      selectedSlot = null;
      for (const choice of dayList.querySelectorAll("button")) {
        choice.setAttribute("aria-pressed", String(choice === button));
      }
      loadSlots();
    });
    button.dataset.date = date;
    button.setAttribute("aria-pressed", "false");
    dayList.append(button);
  }
  dayStep.hidden = !selectedService || catalog.open_days.length === 0;
}

async function loadSlots() {
  slotStep.hidden = true;
  slotsEmpty.hidden = true;
  summary.hidden = true;
  slotList.replaceChildren();
  if (!selectedService || !selectedDay) return;
  await attempt(async () => {
    const query = new URLSearchParams({
      install_id: installID,
      service_id: selectedService.id,
      date: selectedDay,
    });
    const slots = await call("GET", `slots?${query}`);
    slotStep.hidden = false;
    slotsEmpty.hidden = slots.length > 0;
    for (const slot of slots) {
      const button = makeButton(timeFormatter.format(new Date(slot)), () => {
        selectedSlot = slot;
        for (const choice of slotList.querySelectorAll("button")) {
          choice.setAttribute("aria-pressed", String(choice === button));
        }
        showSummary();
      });
      button.dataset.startsAt = slot;
      button.setAttribute("aria-pressed", "false");
      slotList.append(button);
    }
  });
}

function showSummary() {
  if (!selectedService || !selectedDay || !selectedSlot) return;
  document.querySelector("#summary-service").textContent = selectedService.name;
  document.querySelector("#summary-date").textContent =
    `${formatDay(selectedDay)} · ${timeFormatter.format(new Date(selectedSlot))}`;
  document.querySelector("#summary-price").textContent = pesos(selectedService.price_cents);
  document.querySelector("#summary-deposit").textContent = pesos(selectedService.deposit_cents);
  document.querySelector("#deposit-text").textContent = selectedService.deposit_text;
  document.querySelector("#book").textContent =
    `Apartar con ${pesos(selectedService.deposit_cents)}`;
  summary.hidden = false;
}

function pollRestPayment(folio, onPaid, remaining = 300) {
  if (remaining <= 0) return;
  setTimeout(async () => {
    try {
      const appointment = await findAppointment(folio);
      if (appointment.status === "paid") {
        onPaid(appointment);
        return;
      }
      if (appointment.status !== "booked") return;
    } catch {}
    pollRestPayment(folio, onPaid, remaining - 1);
  }, 2000);
}

function appointmentDetails(container, appointment, onRestPaid) {
  const details = [
    ["Servicio", appointment.service_name],
    ["Fecha", formatDay(appointment.local_date)],
    ["Hora", appointment.local_time],
    ["Duración", `${appointment.minutes} min`],
    ["Precio", pesos(appointment.price_cents)],
    ["Anticipo", pesos(appointment.deposit_cents)],
    ["Resto", pesos(appointment.rest_cents)],
    ["Estado", appointment.status_label],
  ];
  for (const [label, value] of details) {
    const row = document.createElement("p");
    const strong = document.createElement("strong");
    strong.textContent = `${label}: `;
    row.append(strong, document.createTextNode(value));
    container.append(row);
  }
  const policy = document.createElement("p");
  policy.className = "muted";
  policy.textContent = appointment.deposit_text;
  container.append(policy);
  if (appointment.status === "booked" && appointment.rest_cents > 0) {
    const button = document.createElement("button");
    button.type = "button";
    button.className = "primary";
    button.textContent = `Pagar el resto ${pesos(appointment.rest_cents)}`;
    button.addEventListener("click", () =>
      attempt(async () => {
        button.disabled = true;
        try {
          const proposal = await call(
            "POST",
            `appointments/${encodeURIComponent(appointment.folio)}/rest`,
            { install_id: installID },
          );
          const waiting = document.createElement("p");
          waiting.className = "muted";
          waiting.textContent = "Esperando el pago del resto…";
          button.after(waiting);
          parent.postMessage(
            { type: "sale:proposal", proposalId: proposal.proposal_id },
            document.body.dataset.saleOrigin,
          );
          pollRestPayment(appointment.folio, onRestPaid);
        } catch (error) {
          button.disabled = false;
          throw error;
        }
      }),
    );
    container.append(button);
  }
}

async function findAppointment(folio) {
  const query = new URLSearchParams({ install_id: installID });
  return call("GET", `appointments/${encodeURIComponent(folio)}?${query}`);
}

function readSavedFolio() {
  try {
    return sessionStorage.getItem("citas-folio");
  } catch {
    return null;
  }
}

function saveFolio(folio) {
  try {
    sessionStorage.setItem("citas-folio", folio);
  } catch {}
}

function clearSavedFolio() {
  try {
    sessionStorage.removeItem("citas-folio");
  } catch {}
}

function showBooking(appointment, folio) {
  bookingHeading.textContent =
    appointment.status === "booked"
      ? "Listo, tu cita quedó apartada"
      : appointment.status === "paid"
        ? "Listo, tu cita quedó pagada"
        : "Tu folio";
  bookingMessage.textContent = `Tu folio: ${folio}. Guárdalo para tu cita.`;
  bookingDetails.replaceChildren();
  appointmentDetails(bookingDetails, appointment, (updated) => showBooking(updated, folio));
  bookingResult.hidden = false;
  bookingFlow.hidden = true;
  lookup.hidden = true;
  openLookup.hidden = false;
}

function showLookup(appointment, paymentComplete = false) {
  const heading = document.createElement("h3");
  heading.textContent =
    paymentComplete || appointment.status === "paid"
      ? "Listo, quedó pagada"
      : appointment.status_label;
  lookupResult.replaceChildren(heading);
  appointmentDetails(lookupResult, appointment, (updated) => showLookup(updated, true));
  lookupResult.hidden = false;
}

async function refreshBooking(folio, remaining = 300) {
  if (remaining <= 0) return;
  try {
    const appointment = await findAppointment(folio);
    if (!lookup.hidden || !bookingFlow.hidden) return;
    showBooking(appointment, folio);
    if (appointment.status === "held" && appointment.status_label !== "El apartado venció") {
      bookingPoll = setTimeout(() => refreshBooking(folio, remaining - 1), 2000);
    }
  } catch {
    if (!lookup.hidden || !bookingFlow.hidden) return;
    bookingPoll = setTimeout(() => refreshBooking(folio, remaining - 1), 2000);
  }
}

function showBookingResult(response) {
  if (bookingPoll) clearTimeout(bookingPoll);
  saveFolio(response.folio);
  bookingHeading.textContent = "Tu folio";
  bookingMessage.textContent = `Tu folio: ${response.folio}. Guárdalo para tu cita.`;
  bookingDetails.replaceChildren();
  bookingResult.hidden = false;
  bookingFlow.hidden = true;
  lookup.hidden = true;
  openLookup.hidden = false;
  refreshBooking(response.folio);
  setTimeout(
    () =>
      parent.postMessage(
        { type: "sale:proposal", proposalId: response.proposal_id },
        document.body.dataset.saleOrigin,
      ),
    1200,
  );
}

serviceSelect.addEventListener("change", () => {
  selectedService = catalog.services.find((service) => service.id === serviceSelect.value);
  selectedDay = null;
  selectedSlot = null;
  slotStep.hidden = true;
  slotsEmpty.hidden = true;
  summary.hidden = true;
  renderDays();
});

document.querySelector("#book").addEventListener("click", () => {
  attempt(async () => {
    try {
      const response = await call("POST", "appointments", {
        install_id: installID,
        service_id: selectedService.id,
        starts_at: selectedSlot,
        price_cents: selectedService.price_cents,
        deposit_cents: selectedService.deposit_cents,
        refund_hours: selectedService.refund_hours,
      });
      showBookingResult(response);
    } catch (error) {
      if (
        error.status !== 409 ||
        error.message !== "El anticipo cambió. Revísalo y vuelve a apartar."
      ) {
        throw error;
      }
      const query = new URLSearchParams({ install_id: installID });
      catalog = await call("GET", `catalog?${query}`);
      selectedService = catalog.services.find((service) => service.id === selectedService.id);
      if (!selectedService) throw error;
      showSummary();
      const problem = document.querySelector("#problem");
      problem.textContent = error.message;
      problem.hidden = false;
      problem.scrollIntoView({ block: "nearest" });
    }
  });
});

document.querySelector("#open-lookup").addEventListener("click", () => {
  if (bookingPoll) clearTimeout(bookingPoll);
  bookingFlow.hidden = true;
  bookingResult.hidden = true;
  lookup.hidden = false;
  openLookup.hidden = true;
});

document.querySelector("#lookup-back").addEventListener("click", () => {
  lookup.hidden = true;
  bookingFlow.hidden = catalog.services.length === 0;
  catalogEmpty.hidden = catalog.services.length > 0;
  openLookup.hidden = false;
});

document.querySelector("#book-another").addEventListener("click", () => {
  if (bookingPoll) clearTimeout(bookingPoll);
  bookingResult.hidden = true;
  bookingFlow.hidden = catalog.services.length === 0;
  catalogEmpty.hidden = catalog.services.length > 0;
  openLookup.hidden = false;
});

lookupForm.addEventListener("submit", (event) => {
  event.preventDefault();
  lookupResult.hidden = true;
  attempt(async () => {
    const folio = lookupForm.elements.folio.value.trim().toUpperCase();
    const appointment = await findAppointment(folio);
    showLookup(appointment);
  });
});

retry.addEventListener("click", loadCatalog);

async function loadCatalog() {
  loading.hidden = false;
  retry.hidden = true;
  catalogEmpty.hidden = true;
  document.querySelector("#problem").hidden = true;
  try {
    const query = new URLSearchParams({ install_id: installID });
    catalog = await call("GET", `catalog?${query}`);
    serviceSelect.replaceChildren(new Option("Elige un servicio", ""));
    for (const service of catalog.services) {
      serviceSelect.append(
        new Option(`${service.name} · ${pesos(service.price_cents)}`, service.id),
      );
    }
    loading.hidden = true;
    bookingFlow.hidden = catalog.services.length === 0;
    catalogEmpty.hidden = catalog.services.length > 0;
    if (catalog.services.length > 0) ready();
  } catch (error) {
    loading.hidden = true;
    retry.hidden = false;
    const problem = document.querySelector("#problem");
    problem.textContent = error.message;
    problem.hidden = false;
  }
}

loadCatalog().then(async () => {
  const folio = readSavedFolio();
  if (folio) {
    try {
      const appointment = await findAppointment(folio);
      showBooking(appointment, folio);
      if (appointment.status === "held" && appointment.status_label !== "El apartado venció") {
        refreshBooking(folio);
      }
    } catch {
      clearSavedFolio();
    }
  }
});
