# Qué puede hacer un módulo

Antes de construir, parte la idea en necesidades y busca cada una aquí. **Lo que no está en la tabla no existe:** se pide, no se improvisa.

| Necesidad | ¿Se puede? | Cómo |
|---|---|---|
| Que quien paga arme su pedido al escanear un QR | Sí | Pantalla `customer` y una propuesta |
| Que el equipo arme la cuenta en SALE Cobros | Sí | Pantalla `team` y una propuesta |
| Que el dueño lo configure | Sí | Pantalla `merchant` |
| Saber que se pagó lo que propuso | Sí | Evento `payment.paid` |
| Saber en qué QR (mesa o caja) se pidió | Sí | `point` del evento `payment.paid` |
| Leer códigos de barras en la caja | Sí | Con un lector USB o Bluetooth, que escribe en un campo de texto de la pantalla `team` |
| Usar la cámara en la caja o en el panel del dueño | Sí, con revisión | `camera.business`, para las pantallas `team` y `merchant`. El comercio lo acepta al encenderlo. Cómo pedirla: [screens.md](screens.md#cámara) |
| Usar la cámara de quien paga | Sí, con revisión, si acepta | `camera.customer`. El comercio lo acepta y, además, SALE le pregunta a cada persona en su celular |
| Usar el micrófono o la ubicación | No | El marco no los permite. La cámara da solo video |
| Saber de todos los pagos del comercio | Sí, con revisión | `events.all_payments`. El comercio lo acepta al encenderlo, o después si lo pides más tarde |
| Reconocer a quien regresa | Sí, si acepta | `payer_purpose`. Recibe un código distinto en cada comercio, nunca su celular |
| Guardar sus propios datos | Sí | En su base, separados por `install_id` |
| Llamar a servicios ajenos | Sí, con revisión | Solo desde su servidor, declarados en `external_services` |
| Cobrar, o elegir a quién va el dinero | **Nunca** | Solo SALE cobra, y solo a la cuenta del comercio |
| Ver el celular, la CLABE o el nombre de quien paga | **Nunca** | |
| Pedir en su pantalla celular, contraseñas, tarjetas o datos del banco | **Nunca** | |
| Saber quién pagó con QR de CoDi | No | El banco no lo dice: `payer_ref` llega vacío |
| Enterarse de cobros vencidos o rechazados | No | Un cobro vencido se puede volver a intentar |
| Mandar avisos a quien paga | No | |
| Devolver dinero o cobrar cada mes | No | |
| Ver datos de otro módulo o de otro comercio | No | |
| Cargar en su pantalla recursos de otros sitios | No | Letras, imágenes y scripts van en el propio módulo |
| Crear un cobro para un pedido que nace en otro sitio, como una tienda en línea | Todavía no | Está previsto como `POST /modules/v1/{module}/links` |
| Cobrarle una cuota al comercio por usar el módulo | Todavía no | Con `"is_paid": true` el comercio lo ve como "Gratis por ahora" |
| Que todos los comercios lo vean | Al verificarlo | Entra "No verificado": solo lo ven los negocios que SALE asigna a quien lo hizo |

## Límites

- Propuestas: 30 cada 10 minutos por persona que paga y 120 por quien cobra. Cada una vence en 10 minutos.
- Concepto: hasta 40 caracteres.
- Cada solicitud a SALE pesa hasta 16 KB.
- El pase de quien paga dura 15 minutos. El del comercio y el del equipo, hasta 12 horas o hasta que cierren sesión.
