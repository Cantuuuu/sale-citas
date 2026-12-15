# Pantallas

SALE abre la pantalla del módulo dentro de un marco (`iframe`), en la dirección del módulo:

```
https://ejemplo.mx/propina/?install_id=0198f2a0-…#PASE
```

| Pantalla | La ve | Trae `install_id` | El pase sirve para |
|---|---|---|---|
| `customer` | Quien paga, al escanear un QR | Sí | Proponer |
| `team` | El equipo del comercio, en SALE Cobros | Sí | Proponer |
| `merchant` | El dueño, en SALE Negocio | No: pregúntaselo a SALE con el pase (`/sessions`) | Configurar |

- El **pase** va después de `#` para que no llegue a los logs. Es una cadena opaca: mándala a tu servidor sin interpretarla.
- `install_id` en la dirección **no prueba nada**: cualquiera lo puede cambiar. Úsalo para enseñar lo público y deja que SALE revise el pase.
- En la pantalla `merchant`, confirma el pase con SALE en **cada** solicitud que lea o cambie algo.
- El marco no da el micrófono ni la ubicación, y la cámara solo si la pides (abajo). Un lector de códigos de barras USB o Bluetooth sirve siempre: escribe el código como un teclado en un campo de texto.

## La marca la pone SALE

SALE escribe el nombre y el ícono de tu módulo arriba del marco ("Pides con…", "Módulo de…") y los repite en el comprobante, en el correo, en las ventas del comercio y en la vista previa del enlace de un QR que te usa. No los pongas otra vez arriba de tu pantalla.
El ícono se ve desde 20 px, con esquinas redondeadas: que llene el cuadro y no lleve texto.

## Mensajes

La pantalla le habla a SALE con `parent.postMessage(mensaje, ORIGEN_DE_SALE)`. Nunca uses `"*"`.

| Mensaje | Cuándo |
|---|---|
| `{ "type": "sale:ready" }` | Ya se puede usar. Sin él, a los 8 segundos SALE ofrece otra salida |
| `{ "type": "sale:proposal", "proposalId": "…" }` | Ya hay propuesta. SALE sigue con el cobro |
| `{ "type": "sale:camera" }` | Quieres usar la cámara. SALE te contesta (abajo) |

Si no hay nada que ofrecer, por ejemplo un catálogo vacío, no mandes `sale:ready`: SALE deja escribir el monto.

## Cámara

Se pide en la ficha, con para qué la usas, en infinitivo y sin «tu» ni «su» (hasta 40 caracteres):

```json
"camera": { "business": "leer códigos de barras", "customer": "leer cupones" }
```

`business` es para las pantallas `team` y `merchant`, y `customer` para la de quien paga. SALE lo revisa al aprobar la ficha y cada comercio lo acepta al encender el módulo. Si cambias el motivo, el comercio lo vuelve a aceptar. Mientras no lo acepte, el marco se abre sin cámara.

Antes de abrirla, pídela con `sale:camera` y espera la respuesta. SALE la manda a tu pantalla con su origen: revisa que `event.source` sea `parent` y `event.origin` el de SALE.

```json
{ "type": "sale:camera", "allowed": true }
```

- En `team` y `merchant` contesta de inmediato: `true` si el comercio la aceptó.
- En `customer`, SALE le pregunta a la persona, con tu nombre, tu ícono y tu motivo, y recuerda lo que conteste en ese celular. Si dice que no, o si el comercio no la aceptó, contesta `false`.
- Para darte la cámara, SALE **vuelve a abrir tu pantalla** y te contesta `true` en cuanto mandas `sale:ready`. Guarda antes lo que la persona llevaba, por ejemplo en `sessionStorage`, para no hacerla empezar de nuevo.
- Con `allowed: true`, el navegador todavía puede preguntar o negarla: atrapa el error de `getUserMedia`. Pide solo video.
- Con `false`, ofrece otra salida, como escribir el código a mano.

## Cabeceras obligatorias

| Cabecera | Valor |
|---|---|
| `Content-Security-Policy` | Con `default-src 'self'` y `frame-ancestors` con **solo** el origen de la app que abre esa pantalla |
| `Cache-Control` | `no-store` |
| `Referrer-Policy` | `no-referrer` |

`customer` se abre desde SALE, `team` desde SALE Cobros y `merchant` desde SALE Negocio. Cada app tiene su propio origen.

El marco no deja abrir ventanas ni cambiar de página: solo scripts, formularios y el propio origen.

### Imágenes que no vienen de tu servidor

Con `default-src 'self'` la pantalla solo carga imágenes de tu propio origen: un `<img>` con `blob:` o `data:` no se ve.

Para enseñar la foto que la persona acaba de elegir, antes de subirla, dibújala en un `<canvas>`; no hace falta aflojar la política. Achícala: en iPhone un `<canvas>` de más de 16 millones de píxeles no dibuja, y una foto de un celular reciente pasa de eso.

```js
input.addEventListener("change", async () => {
  const bitmap = await createImageBitmap(input.files[0]).catch(() => null);
  if (!bitmap) return; // No es una imagen que el navegador sepa leer.
  const scale = Math.min(1, 1024 / Math.max(bitmap.width, bitmap.height));
  canvas.width = Math.round(bitmap.width * scale);
  canvas.height = Math.round(bitmap.height * scale);
  canvas.getContext("2d").drawImage(bitmap, 0, 0, canvas.width, canvas.height);
  bitmap.close();
});
```

Ponle `role="img"` y un `aria-label` al `<canvas>`, como el `alt` de una imagen.
