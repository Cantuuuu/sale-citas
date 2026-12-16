import { attempt, call, pesos, ready, toCents } from "./ui/sale.js";

const serviceForm = document.querySelector("#service-form");
const rulesForm = document.querySelector("#rules-form");
const serviceList = document.querySelector("#service-list");
const serviceEmpty = document.querySelector("#service-empty");
const addService = document.querySelector("#add-service");
const previewService = document.querySelector("#preview-service");
const previewText = document.querySelector("#deposit-preview");
const rulesSaved = document.querySelector("#rules-saved");
const retry = document.querySelector("#retry");
const agendaDateLabel = document.querySelector("#agenda-date");
const agendaLoading = document.querySelector("#agenda-loading");
const agendaEmpty = document.querySelector("#agenda-empty");
const agendaAppointments = document.querySelector("#agenda-appointments");
const rearrangeEmpty = document.querySelector("#rearrange-empty");
const rearrangeAppointments = document.querySelector("#rearrange-appointments");
const agendaControls = [...document.querySelectorAll("[data-agenda-control]")];
const weekSummary = document.querySelector("#week-summary");
const weekLoading = document.querySelector("#week-loading");
const weekRangeLabel = document.querySelector("#week-range");
const weekContent = document.querySelector("#week-content");
const weekControls = [...document.querySelectorAll("[data-week-control]")];
const weekRefundPending = document.querySelector("#week-refund-pending");
const weekRefundPendingEmpty = document.querySelector("#week-refund-pending-empty");
const weekExtras = document.querySelector("#week-extras");
const weekExtrasEmpty = document.querySelector("#week-extras-empty");
let services = [];
let previewRequest = 0;
let agendaRequest = 0;
let weekRequest = 0;
let agendaDate = "";
let weekStart = "";
let readySent = false;
const agendaDateFormatter = new Intl.DateTimeFormat("es-MX", {
  weekday: "long",
  day: "numeric",
  month: "long",
  year: "numeric",
  timeZone: "UTC",
});
const agendaDayFormatter = new Intl.DateTimeFormat("es-MX", {
  weekday: "short",
  day: "numeric",
  month: "short",
  timeZone: "UTC",
});
const weekDateFormatter = new Intl.DateTimeFormat("es-MX", {
  day: "numeric",
  month: "short",
  year: "numeric",
  timeZone: "UTC",
});

function option(value, text) {
  const item = document.createElement("option");
  item.value = value;
  item.textContent = text;
  return item;
}

function fillTimes(select, includeEnd = false) {
  const times = [];
  for (let minute = includeEnd ? 30 : 0; minute < 24 * 60; minute += 30) {
    const hour = String(Math.floor(minute / 60)).padStart(2, "0");
    const rest = String(minute % 60).padStart(2, "0");
    const value = `${hour}:${rest}`;
    times.push(option(value, value));
  }
  if (includeEnd) times.push(option("24:00", "24:00"));
  select.replaceChildren(...times);
}

function input(labelText, name, value, options = {}) {
  const label = document.createElement("label");
  label.textContent = labelText;
  const field = document.createElement("input");
  field.name = name;
  field.value = value;
  field.required = true;
  Object.assign(field, options);
  label.append(field);
  return label;
}

function select(labelText, name, value, choices) {
  const label = document.createElement("label");
  label.textContent = labelText;
  const field = document.createElement("select");
  field.name = name;
  field.required = true;
  for (const [choiceValue, text] of choices) field.append(option(choiceValue, text));
  field.value = value;
  label.append(field);
  return label;
}

function button(text, onClick) {
  const element = document.createElement("button");
  element.type = "button";
  element.textContent = text;
  element.addEventListener("click", onClick);
  return element;
}

function formatAgendaDate(value) {
  return agendaDateFormatter.format(new Date(`${value}T12:00:00Z`));
}

function formatAgendaDay(value) {
  return agendaDayFormatter.format(new Date(`${value}T12:00:00Z`));
}

function shiftDate(value, days) {
  const [year, month, day] = value.split("-").map(Number);
  return new Date(Date.UTC(year, month - 1, day + days)).toISOString().slice(0, 10);
}

function currentWeekStart() {
  const parts = Object.fromEntries(
    new Intl.DateTimeFormat("en-CA", {
      timeZone: "America/Mexico_City",
      year: "numeric",
      month: "2-digit",
      day: "2-digit",
    })
      .formatToParts(new Date())
      .map(({ type, value }) => [type, value]),
  );
  const today = new Date(Date.UTC(Number(parts.year), Number(parts.month) - 1, Number(parts.day)));
  today.setUTCDate(today.getUTCDate() - ((today.getUTCDay() + 6) % 7));
  return today.toISOString().slice(0, 10);
}

function formatWeekDate(value) {
  return weekDateFormatter.format(new Date(`${value}T12:00:00Z`));
}

function appointmentAction(path, body) {
  return async () => {
    await call("POST", path, body);
    await Promise.all([refreshAgenda(agendaDate), refreshWeek(weekStart || null)]);
  };
}

function renderAppointment(appointment, showDate = false) {
  const card = document.createElement("li");
  card.className = "card stack";
  card.dataset.appointmentId = appointment.id;
  card.dataset.folio = appointment.folio;

  const heading = document.createElement("h4");
  const date = showDate ? `${formatAgendaDay(appointment.local_date)} · ` : "";
  heading.textContent = `${date}${appointment.local_time} · ${appointment.service_name}`;
  const folio = document.createElement("p");
  folio.textContent = `Folio: ${appointment.folio}`;
  const status = document.createElement("p");
  status.textContent = appointment.status_label;
  const amounts = document.createElement("p");
  if (appointment.status === "paid") {
    amounts.textContent = `Anticipo: ${pesos(appointment.deposit_cents)} · Resto pagado`;
  } else if (["cancelled", "refund_pending", "refunded", "no_show"].includes(appointment.status)) {
    amounts.textContent = `Anticipo: ${pesos(appointment.deposit_cents)}`;
  } else {
    amounts.textContent = `Anticipo: ${pesos(appointment.deposit_cents)} · Resto: ${pesos(appointment.rest_cents)}`;
  }
  card.append(heading, folio, status, amounts);

  if (appointment.conflict) {
    const warning = document.createElement("p");
    warning.className = "problem";
    warning.textContent = "Hay otra cita en este horario. Reacomódala con el cliente.";
    card.append(warning);
  }

  if (appointment.status === "booked") {
    const cancelActions = document.createElement("div");
    cancelActions.className = "stack";
    cancelActions.hidden = true;
    const hint = document.createElement("p");
    hint.className = "muted";
    hint.textContent = appointment.refund_suggested
      ? "Según tu política, toca devolverlo."
      : "Según tu política, no se devuelve.";
    cancelActions.append(
      hint,
      button(`Cancelar y devolver ${pesos(appointment.deposit_cents)}`, () =>
        attempt(
          appointmentAction(`settings/appointments/${appointment.id}/cancel`, { refund: true }),
        ),
      ),
      button("Cancelar sin devolver", () =>
        attempt(
          appointmentAction(`settings/appointments/${appointment.id}/cancel`, { refund: false }),
        ),
      ),
    );
    card.append(
      button("Cancelar cita", () => {
        cancelActions.hidden = !cancelActions.hidden;
      }),
      cancelActions,
    );

    if (appointment.rest_cents > 0) {
      const cashConfirmation = document.createElement("div");
      cashConfirmation.className = "stack";
      cashConfirmation.hidden = true;
      const question = document.createElement("p");
      question.textContent = `¿Te pagaron ${pesos(appointment.rest_cents)} en efectivo?`;
      cashConfirmation.append(
        question,
        button("Confirmar efectivo", () =>
          attempt(
            appointmentAction(`settings/appointments/${appointment.id}/cash`, {
              amount_cents: appointment.rest_cents,
            }),
          ),
        ),
        button("Volver", () => {
          cashConfirmation.hidden = true;
        }),
      );
      card.append(
        button("Pagó en efectivo", () => {
          cashConfirmation.hidden = !cashConfirmation.hidden;
        }),
        cashConfirmation,
      );
    }

    if (new Date(appointment.starts_at).getTime() <= Date.now()) {
      const noShowConfirmation = document.createElement("div");
      noShowConfirmation.className = "stack";
      noShowConfirmation.hidden = true;
      const question = document.createElement("p");
      question.textContent = "¿Confirmas que no llegó?";
      noShowConfirmation.append(
        question,
        button("Sí, marcar no llegó", () =>
          attempt(appointmentAction(`settings/appointments/${appointment.id}/no-show`)),
        ),
        button("Volver", () => {
          noShowConfirmation.hidden = true;
        }),
      );
      card.append(
        button("Marcar no llegó", () => {
          noShowConfirmation.hidden = !noShowConfirmation.hidden;
        }),
        noShowConfirmation,
      );
    }
  }

  if (appointment.status === "refund_pending") {
    const instruction = document.createElement("p");
    instruction.textContent = `Devuélvele ${pesos(appointment.deposit_cents)} desde tu cuenta de SALE.`;
    card.append(
      instruction,
      button("Ya lo devolví", () =>
        attempt(appointmentAction(`settings/appointments/${appointment.id}/refunded`)),
      ),
    );
  }
  return card;
}

function renderAgenda(agenda) {
  agendaDate = agenda.date;
  agendaDateLabel.dataset.date = agenda.date;
  agendaDateLabel.textContent = formatAgendaDate(agenda.date);
  agendaAppointments.replaceChildren(
    ...agenda.appointments.map((appointment) => renderAppointment(appointment)),
  );
  agendaEmpty.hidden = agenda.appointments.length > 0;
  rearrangeAppointments.replaceChildren(
    ...agenda.to_rearrange.map((appointment) => renderAppointment(appointment, true)),
  );
  rearrangeEmpty.hidden = agenda.to_rearrange.length > 0;
}

function setAgendaLoading(loading) {
  agendaLoading.hidden = !loading;
  agendaAppointments.setAttribute("aria-busy", String(loading));
  for (const control of agendaControls) {
    control.disabled =
      loading || (!agendaDate && !["agenda-today", "agenda-refresh"].includes(control.id));
  }
}

async function refreshAgenda(date = agendaDate || null) {
  const request = ++agendaRequest;
  setAgendaLoading(true);
  try {
    const query = date ? `?date=${encodeURIComponent(date)}` : "";
    const agenda = await call("GET", `settings/agenda${query}`);
    if (request === agendaRequest) renderAgenda(agenda);
  } finally {
    if (request === agendaRequest) setAgendaLoading(false);
  }
}

function setWeekLoading(loading) {
  weekSummary.setAttribute("aria-busy", String(loading));
  weekLoading.hidden = !loading;
  for (const control of weekControls) {
    const needsStart = !weekStart && !["week-today", "week-refresh"].includes(control.id);
    const futureWeek =
      control.id === "week-next" && weekStart && shiftDate(weekStart, 7) > currentWeekStart();
    control.disabled = loading || needsStart || Boolean(futureWeek);
  }
}

function renderWeek(summary) {
  weekStart = summary.start;
  weekRangeLabel.dataset.start = summary.start;
  weekRangeLabel.textContent = `Del ${formatWeekDate(summary.start)} al ${formatWeekDate(shiftDate(summary.start, 6))}`;
  document.querySelector("#week-booked-count").textContent = String(summary.booked_count);
  document.querySelector("#week-paid-count").textContent = String(summary.paid_count);
  document.querySelector("#week-no-show-count").textContent = String(summary.no_show_count);
  document.querySelector("#week-no-show-deposit").textContent = pesos(
    summary.no_show_deposit_cents,
  );
  document.querySelector("#week-cancelled-count").textContent = String(summary.cancelled_count);
  const depositCents = document.querySelector("#week-deposit-cents");
  depositCents.textContent = pesos(summary.deposit_cents);
  depositCents.dataset.cents = String(summary.deposit_cents);
  const restSaleCents = document.querySelector("#week-rest-sale-cents");
  restSaleCents.textContent = pesos(summary.rest_sale_cents);
  restSaleCents.dataset.cents = String(summary.rest_sale_cents);
  const restCashCents = document.querySelector("#week-rest-cash-cents");
  restCashCents.textContent = pesos(summary.rest_cash_cents);
  restCashCents.dataset.cents = String(summary.rest_cash_cents);
  const depositOutsideCents = document.querySelector("#week-deposit-outside-cents");
  depositOutsideCents.textContent = pesos(summary.deposit_outside_cents);
  depositOutsideCents.dataset.cents = String(summary.deposit_outside_cents);
  document.querySelector("#week-refund-pending-total").textContent = pesos(
    summary.refund_pending_cents,
  );
  weekRefundPending.replaceChildren(
    ...summary.refund_pending.map((refund) => {
      const item = document.createElement("li");
      item.className = "card";
      item.textContent = `${refund.folio} · ${formatAgendaDay(refund.local_date)} · ${pesos(refund.amount_cents)}`;
      return item;
    }),
  );
  weekRefundPendingEmpty.hidden = summary.refund_pending.length > 0;
  weekExtras.replaceChildren(
    ...summary.extras.map((payment) => {
      const item = document.createElement("li");
      item.className = "card";
      const kind = payment.kind === "deposit" ? "Anticipo" : "Resto";
      item.textContent = `${payment.folio} · ${formatAgendaDay(payment.local_date)} · ${pesos(payment.amount_cents)} · ${kind}`;
      return item;
    }),
  );
  weekExtrasEmpty.hidden = summary.extras.length > 0;
  weekContent.hidden = false;
}

async function refreshWeek(start = weekStart || null) {
  const request = ++weekRequest;
  setWeekLoading(true);
  try {
    const query = start ? `?start=${encodeURIComponent(start)}` : "";
    const summary = await call("GET", `settings/week${query}`);
    if (request === weekRequest) renderWeek(summary);
  } finally {
    if (request === weekRequest) setWeekLoading(false);
  }
}

function renderServices() {
  serviceList.replaceChildren();
  serviceEmpty.hidden = services.length > 0;
  const activeCount = services.filter((service) => service.active).length;
  addService.disabled = activeCount >= 50;
  for (const service of services) {
    const row = document.createElement("li");
    row.className = "card stack";
    const heading = document.createElement("div");
    const name = document.createElement("strong");
    name.textContent = service.name;
    const details = document.createElement("span");
    details.textContent = ` · ${service.minutes} min · ${pesos(service.price_cents)}`;
    const status = document.createElement("span");
    status.textContent = service.active ? "" : " · Inactivo";
    heading.append(name, details, status);

    const edit = document.createElement("button");
    edit.type = "button";
    edit.textContent = `Editar ${service.name}`;
    const form = document.createElement("form");
    form.className = "stack";
    form.hidden = true;
    form.append(
      input(`Nombre de ${service.name}`, "name", service.name, { maxLength: 40 }),
      select(`Duración de ${service.name}`, "minutes", String(service.minutes), [
        ["15", "15 minutos"],
        ["30", "30 minutos"],
        ["45", "45 minutos"],
        ["60", "1 hora"],
        ["90", "1 hora 30 minutos"],
        ["120", "2 horas"],
        ["180", "3 horas"],
      ]),
      input(`Precio de ${service.name} en pesos`, "price", (service.price_cents / 100).toFixed(2), {
        type: "number",
        min: 1,
        max: 20000,
        step: 0.01,
      }),
    );
    const activeLabel = document.createElement("label");
    const active = document.createElement("input");
    active.type = "checkbox";
    active.name = "active";
    active.checked = service.active;
    activeLabel.append(active, document.createTextNode(" Servicio activo"));
    form.append(activeLabel);
    const save = document.createElement("button");
    save.type = "submit";
    save.textContent = "Guardar cambios";
    form.append(save);
    edit.addEventListener("click", () => {
      form.hidden = !form.hidden;
    });
    form.addEventListener("submit", (event) => {
      event.preventDefault();
      attempt(async () => {
        await call("PUT", `settings/services/${service.id}`, {
          name: form.elements.name.value,
          minutes: Number(form.elements.minutes.value),
          price_cents: toCents(form.elements.price.value),
          active: form.elements.active.checked,
        });
        await refreshServices();
      });
    });
    row.append(heading, edit);
    if (service.active) {
      const deactivate = document.createElement("button");
      deactivate.type = "button";
      deactivate.textContent = `Desactivar ${service.name}`;
      deactivate.addEventListener("click", () => {
        attempt(async () => {
          await call("DELETE", `settings/services/${service.id}`);
          await refreshServices();
        });
      });
      row.append(deactivate);
    }
    row.append(form);
    serviceList.append(row);
  }
  renderPreviewServices();
}

function renderPreviewServices() {
  const previous = previewService.value;
  const active = services.filter((service) => service.active);
  previewService.replaceChildren(...active.map((service) => option(service.id, service.name)));
  previewService.disabled = active.length === 0;
  if (active.some((service) => service.id === previous)) previewService.value = previous;
  if (active.length === 0) previewText.textContent = "Agrega un servicio para ver el anticipo.";
}

async function refreshServices() {
  const result = await call("GET", "settings/services");
  services = result.services;
  renderServices();
  await refreshPreview();
}

function setDepositInput() {
  const kind = rulesForm.elements.deposit_kind.value;
  const value = rulesForm.elements.deposit_value;
  const fixed = kind === "fixed";
  value.min = fixed ? "1" : kind === "percent" ? "10" : "0";
  value.max = fixed ? "5000" : kind === "percent" ? "100" : "0";
  value.step = fixed ? "0.01" : "1";
  value.disabled = kind === "full";
  if (kind === "full") value.value = "0";
  else if (value.value === "" || Number(value.value) === 0) value.value = "50";
}

function fillRules(rule) {
  rulesForm.elements.deposit_kind.value = rule.deposit_kind;
  setDepositInput();
  rulesForm.elements.deposit_value.value =
    rule.deposit_kind === "fixed"
      ? (rule.deposit_value / 100).toFixed(2)
      : String(rule.deposit_value);
  rulesForm.elements.refund_hours.value = String(rule.refund_hours);
  for (const day of rulesForm.querySelectorAll("[name=open_days]")) {
    day.checked = rule.open_days.includes(Number(day.value));
  }
  rulesForm.elements.opens_at.value = rule.opens_at;
  rulesForm.elements.closes_at.value = rule.closes_at;
  rulesForm.elements.capacity.value = String(rule.capacity);
  rulesForm.elements.days_ahead.value = String(rule.days_ahead);
}

function previewInput() {
  const kind = rulesForm.elements.deposit_kind.value;
  const rawValue = rulesForm.elements.deposit_value.value;
  return {
    deposit_kind: kind,
    deposit_value: kind === "fixed" ? toCents(rawValue) : kind === "percent" ? Number(rawValue) : 0,
    refund_hours: Number(rulesForm.elements.refund_hours.value),
  };
}

function announceReady() {
  if (readySent) return;
  ready();
  readySent = true;
}

async function refreshPreview() {
  const service = services.find((item) => item.id === previewService.value && item.active);
  if (!service) {
    previewText.textContent = "Agrega un servicio para ver el anticipo.";
    return;
  }
  const request = ++previewRequest;
  try {
    const result = await call("POST", "settings/rules/preview", {
      service_id: service.id,
      ...previewInput(),
    });
    if (request === previewRequest) previewText.textContent = result.deposit_text;
  } catch (error) {
    if (request === previewRequest) previewText.textContent = error.message;
  }
}

function rulesPayload() {
  const value = previewInput();
  return {
    ...value,
    open_days: [...rulesForm.querySelectorAll("[name=open_days]:checked")].map((day) =>
      Number(day.value),
    ),
    opens_at: rulesForm.elements.opens_at.value,
    closes_at: rulesForm.elements.closes_at.value,
    capacity: Number(rulesForm.elements.capacity.value),
    days_ahead: Number(rulesForm.elements.days_ahead.value),
  };
}

async function load() {
  retry.hidden = true;
  serviceList.setAttribute("aria-busy", "true");
  try {
    const [serviceResult, rule] = await Promise.all([
      call("GET", "settings/services"),
      call("GET", "settings/rules"),
    ]);
    services = serviceResult.services;
    fillRules(rule);
    serviceForm.inert = false;
    rulesForm.inert = false;
    serviceList.setAttribute("aria-busy", "false");
    renderServices();
    await refreshPreview();
    await Promise.all([refreshAgenda(null), refreshWeek(null)]);
    announceReady();
  } catch (error) {
    retry.hidden = false;
    serviceList.setAttribute("aria-busy", "false");
    announceReady();
    throw error;
  }
}

serviceForm.addEventListener("submit", (event) => {
  event.preventDefault();
  attempt(async () => {
    await call("POST", "settings/services", {
      name: serviceForm.elements.name.value,
      minutes: Number(serviceForm.elements.minutes.value),
      price_cents: toCents(serviceForm.elements.price.value),
    });
    serviceForm.reset();
    await refreshServices();
  });
});

rulesForm.addEventListener("submit", (event) => {
  event.preventDefault();
  attempt(async () => {
    await call("PUT", "settings/rules", rulesPayload());
    rulesSaved.hidden = false;
    await refreshPreview();
  });
});

rulesForm.elements.deposit_kind.addEventListener("change", () => {
  setDepositInput();
  refreshPreview();
});
for (const field of rulesForm.querySelectorAll("[name=deposit_value], [name=refund_hours]")) {
  field.addEventListener("input", refreshPreview);
}
previewService.addEventListener("change", refreshPreview);
document
  .querySelector("#agenda-prev")
  .addEventListener("click", () => attempt(() => refreshAgenda(shiftDate(agendaDate, -1))));
document
  .querySelector("#agenda-today")
  .addEventListener("click", () => attempt(() => refreshAgenda(null)));
document
  .querySelector("#agenda-next")
  .addEventListener("click", () => attempt(() => refreshAgenda(shiftDate(agendaDate, 1))));
document
  .querySelector("#agenda-refresh")
  .addEventListener("click", () => attempt(() => refreshAgenda(agendaDate)));
document
  .querySelector("#week-prev")
  .addEventListener("click", () => attempt(() => refreshWeek(shiftDate(weekStart, -7))));
document
  .querySelector("#week-today")
  .addEventListener("click", () => attempt(() => refreshWeek(null)));
document
  .querySelector("#week-next")
  .addEventListener("click", () => attempt(() => refreshWeek(shiftDate(weekStart, 7))));
document
  .querySelector("#week-refresh")
  .addEventListener("click", () => attempt(() => refreshWeek(weekStart)));
document.querySelector("#retry").addEventListener("click", () => attempt(load));
fillTimes(rulesForm.elements.opens_at);
fillTimes(rulesForm.elements.closes_at, true);
attempt(load);
