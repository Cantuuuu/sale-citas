// Lo que toda pantalla necesita para hablar con SALE y con su propio servidor.

/** Permiso de un solo propósito que da SALE. Nunca se guarda ni se interpreta. */
const pass = location.hash.slice(1);
const NO_CONNECTION = "No hay conexión. Intenta otra vez.";

const tellSale = (message) => parent.postMessage(message, document.body.dataset.saleOrigin);

/** Avisa que la pantalla ya se puede usar. Si no hay nada que ofrecer, no se llama: SALE deja escribir el monto. */
export const ready = () => tellSale({ type: "sale:ready" });

const formatter = new Intl.NumberFormat("es-MX", { style: "currency", currency: "MXN" });
export const pesos = (cents) => formatter.format(cents / 100);
export const toCents = (text) => Math.round(Number(text) * 100);

/** Llama al servidor del módulo con el pase. Un error trae un mensaje para la persona y su status. */
export async function call(method, path, body) {
  const response = await fetch(path, {
    method,
    headers: { Authorization: `Bearer ${pass}`, "Content-Type": "application/json" },
    body: body && JSON.stringify(body),
    signal: AbortSignal.timeout(20_000),
  }).catch(() => {
    throw new Error(NO_CONNECTION);
  });
  if (response.status === 204) return null;
  const reply = await response.json().catch(() => ({}));
  if (!response.ok) {
    const error = new Error(reply.error ?? "Algo salió mal. Intenta otra vez.");
    throw Object.assign(error, { status: response.status });
  }
  return reply;
}

/** Manda el pedido al servidor del módulo y le pasa a SALE la propuesta que resulte. */
export async function propose(path, order) {
  const { proposal_id: proposalId } = await call("POST", path, {
    install_id: new URLSearchParams(location.search).get("install_id"),
    ...order,
  });
  tellSale({ type: "sale:proposal", proposalId });
}

/** Bloquea la pantalla mientras dura la acción, para que un doble toque no la repita, y enseña lo que falle en #problem. */
export async function attempt(action) {
  const problem = document.querySelector("#problem");
  problem.hidden = true;
  document.body.inert = true;
  try {
    await action();
  } catch (error) {
    problem.textContent = error.message;
    problem.hidden = false;
    problem.scrollIntoView({ block: "nearest" });
  }
  document.body.inert = false;
}
