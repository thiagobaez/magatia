# Tarea: clave de Google Places para mostrar las reseñas de Magatia

Hola, Claude. Necesito que me ayudes a configurar Google Cloud desde mi navegador para que la web de mi alojamiento (www.magatia.com.ar) muestre automáticamente las reseñas de Google.

## Contexto

- La web está en GitHub, en el repositorio `thiagobaez/magatia`.
- Un workflow de GitHub Actions (`.github/workflows/google-reviews.yml`) consulta una vez por día la **Places API (New)** de Google y guarda las reseñas en `reviews.json`.
- Para eso necesita una **clave de API de Google** guardada como secreto de GitHub con el nombre `GOOGLE_PLACES_API_KEY`.
- El uso es mínimo: 1 consulta por día. Tiene que quedar dentro del uso gratuito mensual de Google (1.000 consultas gratis por mes para Place Details).
- La cuenta de Google Cloud está en el período de prueba. Cuando termine, la prueba no cobra sola: hay que pasar a cuenta paga a mano para que la API siga funcionando. Con los topes de este instructivo, el costo sigue siendo USD 0.

## Reglas importantes

1. **No completes datos de pago.** Si Google pide una tarjeta o datos de facturación, frená y pedime que los cargue yo. Avisame cuando llegues a ese paso y esperá a que te diga que terminé.
2. **No escribas la clave de API en el chat** ni la pegues en ningún lugar que no sea el secreto de GitHub del paso 7.
3. **No borres ni modifiques** proyectos, claves o configuraciones que ya existan en mi cuenta. Si ves algo que ya existe con el mismo nombre, preguntame antes.
4. Si algo no coincide con estos pasos (Google cambia sus pantallas seguido), describime qué ves y preguntame antes de improvisar.

## Pasos

### 1. Crear el proyecto
- Abrí https://console.cloud.google.com/
- En el selector de proyectos (arriba a la izquierda), creá un proyecto nuevo llamado **`magatia-web`**.
- Esperá a que se cree y seleccionalo.

### 2. Facturación
- Places API exige una cuenta de facturación vinculada, aunque el uso sea gratuito.
- Andá a **Facturación** (Billing). Si el proyecto no tiene una cuenta de facturación vinculada:
  - Si ya existe una cuenta de facturación en mi cuenta, mostrámela y preguntame si la vinculo.
  - Si no existe, **frená y pedime que la cree yo** (regla 1).

### 3. Activar la API correcta
- Andá a **APIs y servicios → Biblioteca**.
- Buscá **"Places API (New)"** (el servicio es `places.googleapis.com`).
- Ojo: **no** es la "Places API" vieja (legacy). Tiene que decir "(New)".
- Hacé clic en **Habilitar**.

### 4. Crear la clave de API
- Andá a **APIs y servicios → Credenciales → Crear credenciales → Clave de API**.
- Cuando se cree, entrá a editarla:
  - **Nombre:** `magatia-resenas-github`
  - **Restricciones de aplicación:** Ninguna (la usan los servidores de GitHub, que no tienen IP fija).
  - **Restricciones de API:** "Restringir clave" y elegí **solo "Places API (New)"**.
- Guardá.
- No me muestres la clave. Dejala copiada para el paso 7.

### 5. Ponerle un tope de uso (para que nunca cobre)
- Andá a **APIs y servicios → Places API (New) → Cuotas y límites del sistema** (Quotas).
- Buscá las cuotas **por día** de estos métodos y bajalas:
  - Place Details (GetPlace): **30 por día** (así nunca se superan las 1.000 consultas gratis por mes)
  - Text Search (SearchText): **20 por día**
- Si no encontrás exactamente esos nombres, mostrame la lista de cuotas que ves y te digo cuáles bajar.

### 6. Alerta de presupuesto
- Andá a **Facturación → Presupuestos y alertas → Crear presupuesto**.
- Nombre: `magatia-web`. Alcance: solo el proyecto `magatia-web`.
- Monto: **USD 1**, con alertas al 50 %, 90 % y 100 %, enviadas al administrador de facturación.
- Esto no frena el servicio: solo me avisa por mail si alguna vez hubiera un gasto.

### 7. Guardar la clave en GitHub
- Abrí https://github.com/thiagobaez/magatia/settings/secrets/actions
- **New repository secret**:
  - Name: `GOOGLE_PLACES_API_KEY`
  - Secret: pegá la clave del paso 4.
- **Add secret**.

### 8. Confirmame
Cuando termines, contame:
- El nombre del proyecto y si quedó vinculada la facturación.
- Que la API habilitada es "Places API (New)".
- Las cuotas que configuraste.
- Que el secreto `GOOGLE_PLACES_API_KEY` quedó creado en GitHub.

No corras el workflow todavía: lo hago yo cuando suba los cambios de la web.
