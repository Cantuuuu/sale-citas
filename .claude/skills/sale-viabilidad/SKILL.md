---
name: sale-viabilidad
description: Úsala antes de planear o construir un módulo de SALE, o una función nueva para uno. Revisa si la idea cabe en lo que SALE permite, con qué pantallas y eventos, y qué habría que pedir o cambiar. Frases como "quiero un módulo que…", "¿se puede hacer…?", "agrégale que…".
---

# sale-viabilidad

Contesta **si se puede, cómo y qué no**, antes de escribir código. No construye nada.

1. **Entiende la idea.** Si no está claro quién la usa, en qué momento del pago o qué gana el comercio, pregúntalo. Una pregunta a la vez, con opciones.
2. **Pártela en necesidades** de una línea cada una: «el cliente elige una mesa», «el dueño ve cuánto vendió».
3. **Busca cada una** en [capabilities.md](../../../kit/contract/capabilities.md). Lee también [screens.md](../../../kit/contract/screens.md) y [events.md](../../../kit/contract/events.md) si las usa. No supongas: lo que no está en esa tabla no existe.
   Revisa también la idea completa contra [legal.md](../../../kit/contract/legal.md): lo que ahí dice "No se puede" SALE no lo aprueba, y lo que dice "Depende" solo si se cumple lo que pide.
4. **Entrega esto**, en el idioma y las palabras de la persona, sin tecnicismos:

| Necesidad | ¿Se puede? | Cómo |
|---|---|---|

Y después, solo lo que aplique:

- **Veredicto:** se puede · se puede con cambios · no se puede. Si algo no se puede, propón lo más parecido que sí.
- **Qué tendría:** pantallas (cliente, equipo, dueño), eventos y datos que guardaría.
- **Qué dice la ley:** cada parte de la idea que choque con legal.md, con su fuente, y qué la haría cumplir. Recalca que, si no cumple, SALE no la aprueba. Aclara que no es asesoría legal y que ante la duda se pregunta a sale@crucerlabs.com.
- **Qué pasa por revisión de SALE:** `all_payments`, `payer_purpose` y `external_services`. Todo módulo entra "No verificado": lo ven el negocio de quien lo hace y los que SALE asigne. Cada cambio de ficha lo aprueba SALE, y lo que pida de más lo acepta cada comercio. El nombre no puede parecer de un banco, de un medio de pago ni de SALE.
- **Qué falta en SALE:** si la idea depende de algo que no existe, dilo. No lo simules ni le busques la vuelta.

5. Si la persona quiere seguir, continúa con **dev-spec** y pásale esta tabla tal cual.

**Nunca:** proponer que el módulo cobre, pida celular, tarjeta o contraseñas, conozca a quien paga por otro medio, o cargue en su pantalla algo de otro sitio.
