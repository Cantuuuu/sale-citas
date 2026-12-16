# Citas con anticipo

Citas ayuda a agendar servicios con un anticipo. El comercio configura los horarios y los precios; la persona elige una hora y paga el anticipo desde SALE. **SALE sigue proponiendo y cobrando: Citas no mueve dinero.**

## Pantallas

| Quién    | Para qué                                                                                                 |
| -------- | -------------------------------------------------------------------------------------------------------- |
| Cliente  | Elige servicio, día y hora; consulta el anticipo antes de pagar y guarda el folio de su cita.            |
| Equipo   | Busca una cita por folio y propone el cobro del resto a SALE.                                            |
| Comercio | Configura servicios y horarios, consulta la agenda, anota pagos en efectivo y revisa el resumen semanal. |

![Resumen de la cita antes de pagar](docs/capturas/customer-390.png)

![Consulta de una cita por el equipo](docs/capturas/team-390.png)

![Agenda y resumen semanal del comercio](docs/capturas/merchant-1280.png)

## Cómo funciona el anticipo

El comercio puede pedir un monto fijo, un porcentaje o el precio completo. Por ejemplo, si un servicio cuesta **$200** y el anticipo fijo es **$50**, la persona paga $50 para apartar y quedan **$150**. Citas calcula el anticipo en el servidor y conserva el precio, el anticipo y la política de devolución que se mostraron al apartar.

La cita queda apartada cuando SALE confirma el pago. El folio permite consultar el estado sin nombre, celular ni motivo. El resto se puede proponer a SALE desde el folio o anotarse como efectivo desde la cuenta del comercio. Anotar efectivo no comprueba que se haya recibido.

Si el comercio marca una cita para devolver, Citas la muestra en **Por devolver**. El comercio hace la devolución desde su cuenta de SALE y después marca que ya la devolvió. Si llega un pago después de que la cita ya quedó pagada o cancelada, aparecerá en **Pagos de más** para que el comercio lo revise.

## Resumen de la semana

La semana empieza el lunes en `America/Mexico_City`. Las citas se agrupan por la hora de inicio; los importes de SALE se agrupan por la fecha en que se confirmó el pago. Los anticipos retenidos por una falta y las devoluciones pendientes se muestran aparte. Los pagos de más no se mezclan con los totales normales. Lo que el comercio anota en efectivo o cierra como "Cobrado fuera de SALE" aparece aparte, como **fuera de SALE**: SALE no lo comprueba.

## Qué guarda y qué no

Citas guarda servicios, horarios, folios, estados de las citas e importes necesarios para presentar el resumen. No pide ni conserva el nombre, celular, motivo ni otros datos personales de quien paga. Tampoco recibe ni mueve el dinero: SALE confirma los pagos.

## Decisiones y límites

- No hay clave de enlace. SALE identifica el comercio en las pantallas públicas y verifica al comercio en cada operación privada.
- No hay recordatorios ni avisos automáticos para quien paga.
- Las devoluciones son manuales desde la cuenta de SALE.
- La persona que reservó no puede cancelar por su cuenta; el comercio administra la agenda.
- El efectivo lo anota el comercio y SALE no lo comprueba.
- Un cobro que el comercio cierra como "Cobrado fuera de SALE" aparta o paga la cita igual que un pago, pero SALE no lo comprueba y el resumen semanal lo cuenta aparte de los montos de SALE.
- [Peticiones para SALE](docs/peticiones-sale.md).

## Cómo correrlo

Necesitas Docker, Go 1.27, Node 24 y pnpm.

1. Instala las pruebas: `cd e2e && pnpm install && pnpm exec playwright install chromium && cd ..`
2. Corre `make dev` y abre http://localhost:8780.
3. En el tablero puedes entrar como cliente o comercio y revisar los eventos que recibe Citas.

| Comando         | Para qué                                                                           |
| --------------- | ---------------------------------------------------------------------------------- |
| `make dev`      | Levanta SALE y Citas.                                                              |
| `make check`    | Revisa formato, Go y tipos del navegador.                                          |
| `make test`     | Corre las pruebas del servidor.                                                    |
| `make conforme` | Revisa el contrato con SALE; necesita `make dev` corriendo.                        |
| `make e2e`      | Prueba flujos completos en un navegador.                                           |
| `make capturas` | Genera las imágenes del README; necesita `make dev` y reemplaza los datos locales. |
| `make audit`    | Revisa vulnerabilidades conocidas en dependencias.                                 |
| `make publicar` | Publica en Google Cloud con `infra/produccion.env`; la primera vez lo crea todo.   |
| `make secreto`  | Guarda en Google Cloud el secreto que te contestó `make registro`.                 |
| `make stop`     | Apaga SALE y elimina los datos de prueba de todos tus módulos.                     |

## Para publicarlo

La publicación, el registro y los secretos los haces tú:

1. Confirma que pasen `make check`, `make test`, `make e2e` y `make audit`.
2. Prepara un servidor con HTTPS y PostgreSQL 18 o más nuevo. Antes de cada versión corre `/server migrate`.
3. Revisa `sale.module.json` y `icon.png`; el ícono debe ser cuadrado, de 128 a 512 px y pesar menos de 256 KB.
4. Pide una llave de registro a [sale@crucerlabs.com](mailto:sale@crucerlabs.com). Sirve para un módulo, una vez, y vence a los 30 días.
5. Publica con las direcciones de `kit/produccion.env`, `MODULE_DATABASE_URL` y `SALE_MODULE_SECRET`. Nunca uses el secreto de `dev/env.sh` en tu servidor.
6. En tu terminal, corre `make registro DIRECCION=<la de tu módulo>` y pega la llave. SALE muestra el secreto una sola vez; guárdalo en `SALE_MODULE_SECRET` de tu servidor, nunca en Git.

SALE revisará la ficha, los datos que guarda y los servicios que usa. Si cambias la ficha después, pide que aprueben la nueva antes de quitar o mover rutas.

### En Google Cloud, con un comando

[`infra/publicar.sh`](infra/publicar.sh) hace los pasos 2 y 6: Cloud Run para el servidor, con https; Cloud SQL con PostgreSQL 18 para los datos, y Secret Manager para las contraseñas (`citas-database-url` y `citas-sale-secret`).

**Sirve para muchos módulos.** Todos comparten una sola base (`modulos`), y cada uno tiene ahí su propia base, usuario y secretos: un módulo solo puede conectarse a su propia base. Cada servidor se duerme cuando nadie lo usa y despierta en uno o dos segundos.

1. Instala [gcloud](https://cloud.google.com/sdk/docs/install) y entra con `gcloud auth login`. Necesitas un proyecto con facturación activa.
2. Copia `infra/produccion.env.example` como `infra/produccion.env` (no se sube a Git) y pon tu proyecto y las cuatro direcciones que te dio SALE.
3. `make publicar`. La primera vez crea la base compartida (tarda unos 10 minutos); al final te dice la dirección del módulo.
4. `make registro DIRECCION=<la dirección del módulo>` y pega la llave.
5. `make secreto` y pega el secreto que te contestó. El módulo se reinicia con él.

Para cada versión nueva, solo `make publicar`: migra la base antes de cambiar el servidor.

## Licencia

El código es MIT. SALE compilado (`ghcr.io/sale-mx/sale-dev`) es solo para desarrollar y probar módulos.
