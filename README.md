# 🏡 Magatia - Alojamiento en La Paz, Entre Ríos

Este repositorio contiene la página web oficial de **Magatia**, un alojamiento turístico ubicado en La Paz, Entre Ríos (Argentina).

El sitio está hecho en **HTML, CSS y JavaScript**, sin dependencias de compilación, y está publicado en:
👉 [www.magatia.com.ar](https://www.magatia.com.ar)

---

## 🗂️ Estructura

| Archivo | Qué es |
|---|---|
| `index.html` | La página principal |
| `privacidad.html` | Política de privacidad y cookies (Ley 25.326) |
| `terminos.html` | Términos y condiciones |
| `style.css` | Estilos (colores y tipografías definidos arriba de todo, en `:root`) |
| `script.js` | Menú del celular, visor de fotos, botón de WhatsApp, reseñas y calendario de disponibilidad |
| `reviews.json` | Reseñas de Google que muestra la página (se actualiza solo) |
| `src/` | Fotos originales y logos |
| `src/web/` | Fotos optimizadas en WebP que usa la página |
| `scripts/fetch-reviews.mjs` | Descarga las reseñas de Google |
| `.github/workflows/google-reviews.yml` | Corre el script anterior todos los días |
| `worker/` | Backend en Go (Cloudflare Worker): formulario de contacto, reservas y panel |
| `docs/` | Guías de configuración |

## ⭐ Reseñas de Google

La sección de reseñas lee `reviews.json`. Un workflow de GitHub Actions lo actualiza todos los días con la API de Google Places, así la clave nunca queda expuesta en la página.

Para activarlo (hay una guía paso a paso para hacerlo con Claude en Chrome en `docs/claude-chrome-google-cloud.md`):

1. En [Google Cloud Console](https://console.cloud.google.com/), creá un proyecto, activá **Places API (New)** y creá una clave de API (restringila a esa API).
2. En GitHub: **Settings → Secrets and variables → Actions → New repository secret**, con el nombre `GOOGLE_PLACES_API_KEY` y la clave como valor.
3. En la pestaña **Actions**, abrí "Actualizar reseñas de Google" y tocá **Run workflow** para la primera carga.

Opcional: guardá el ID del lugar como variable `GOOGLE_PLACE_ID` (el workflow lo muestra en su primera corrida) para saltear la búsqueda por nombre.

Mientras no haya reseñas cargadas, la sección muestra la invitación a dejar una reseña.

## ✉️ Formulario de contacto (Go en Cloudflare Workers + Turnstile + Resend)

El formulario envía la consulta a un Worker de Cloudflare escrito en **Go** (`worker/`, compilado a WebAssembly con [workers-go](https://github.com/syumai/workers-go)), que verifica el captcha de Turnstile y manda el mail con [Resend](https://resend.com) a la dirección configurada en `MAIL_TO` (`consultas@magatia.com.ar`). Al responder ese mail, la respuesta le llega directo al huésped.

- `worker/main.go`: conecta el handler con el runtime de Cloudflare.
- `worker/contacto/`: recibe y valida la consulta, verifica Turnstile y envía con Resend.
- `worker/contacto/templates/consulta.html`: plantilla del mail, con el mismo diseño que la página.
- `worker/wrangler.toml`: destinatario (`MAIL_TO`), remitente (`MAIL_FROM`) y dominios permitidos.

Requisitos para compilar: Go 1.24 o superior y Node.js (para `wrangler`).

El Worker atiende `www.magatia.com.ar/api/*`, así que la página y el formulario quedan en el mismo dominio.

**1. Resend**
- En Resend: **Domains → Add Domain**, agregá `magatia.com.ar` y cargá en Cloudflare DNS los registros que te indica (Resend puede hacerlo solo si lo conectás con Cloudflare).
- En **API Keys**, creá una clave con permiso **Sending access**.
- El remitente es `no-reply@magatia.com.ar` (las respuestas de los huéspedes van a `consultas@magatia.com.ar`). Para usar otro, cambiá `MAIL_FROM` en `worker/wrangler.toml`.

**2. Turnstile**
- En el panel de Cloudflare: **Turnstile → Add widget**, con los dominios `magatia.com.ar` y `www.magatia.com.ar` y modo **Managed**.
- La **Site Key** va en `index.html`, en el atributo `data-sitekey` del formulario.

**3. Cargar las claves en el Worker** (desde tu terminal, así no quedan escritas en ningún lado)

```bash
cd worker
npx wrangler secret put TURNSTILE_SECRET_KEY   # pegá la Secret Key de Turnstile
npx wrangler secret put RESEND_API_KEY         # pegá la clave de Resend (re_...)
```

**Publicar cambios del Worker:** `cd worker && npx wrangler deploy` (compila Go a WebAssembly y lo sube).

**Probar en tu computadora:** copiá `worker/.dev.vars.example` como `worker/.dev.vars`, corré `npm run dev` dentro de `worker/` y, en otra terminal, `python3 -m http.server 8000` en la raíz. El formulario en `localhost` apunta solo al Worker local. Las pruebas automáticas se corren con `go test ./...` dentro de `worker/`.

## 📅 Reservas, disponibilidad y panel

El mismo Worker junta las reservas de **Airbnb** con las **directas** (las que llegan por WhatsApp o por el formulario) y las muestra en un solo lugar:

- **Calendario en la web** (sección de contacto): consulta `/api/disponibilidad` en cada visita. El Worker lee en ese momento el calendario de Airbnb y le suma las reservas directas. Solo muestra días libres u ocupados, nunca nombres. Si Airbnb no responde, usa la última copia que pudo leer.
- **Panel** en [panel.magatia.com.ar](https://panel.magatia.com.ar/), con contraseña. Desde ahí:
  - Calendario con todo junto, reservas directas (pendientes o confirmadas), bloqueos de fechas y fichas de huéspedes.
  - **Ficha de cada reserva:** arriba, qué hay que hacer ahora con su botón; abajo, en pestañas, el huésped, los pagos y los mensajes de WhatsApp. El historial queda plegado al pie.
  - **Nueva reserva de a un paso:** fechas (avisa si están ocupadas), quién viene y precio. Ajustes y las secciones que se usan poco (Huéspedes, Números) están en "Más".
  - **Pagos:** cada pago con su forma (efectivo, transferencia, Mercado Pago) y su comprobante, el que subió el huésped o una foto que se carga desde el panel. Al registrar la seña se puede confirmar la reserva en el mismo paso.
  - Reservas de Airbnb con botón **Ver en Airbnb** y el final del teléfono. Airbnb no comparte el nombre del huésped: se le puede cargar nombre, personas, teléfono y una nota, que se ven en el calendario y en el resumen del día.
  - Los teléfonos se cargan con país (banderita y código, Argentina por defecto).
  - **Huéspedes y expedientes:** se busca a cualquier persona que se alojó (por nombre, DNI, pasaporte, mail o teléfono), haya reservado o venido de acompañante. Su expediente muestra nombre, nacionalidad, documento, cuántas veces vino y sus estadías. Cada estadía tiene el suyo: cómo está, quién reservó (con su contacto) y quiénes vinieron, donde se marca a quien no vino. Al abrir una reserva, si quien reservó ya vino antes, aparece "Ya vino" con el link a su historia.
  - **Quiénes vienen:** desde la reserva se cargan el DNI y la nacionalidad de todas las personas. Con un DNI argentino el nombre se completa solo con el del padrón de ARCA (también en la reserva y en la ficha), y queda marcado "según AFIP". Si ARCA no lo encuentra o no responde, el nombre se escribe a mano.
  - **Controles para no cargar datos errados:** el mismo documento no puede estar dos veces en una reserva ni una persona en dos reservas que se pisan; no se aceptan DNI inventados (11111111) ni nombres con números; si se agregan más personas que las de la reserva se pregunta el precio (y si estaba confirmada, al huésped le llega el aviso); no se puede bajar la cantidad de personas por debajo de las cargadas ni el precio por debajo de lo pagado; la seña o el saldo no pueden superar lo que falta, ni un pago tener fecha futura; quién vino se marca cuando la estadía ya empezó.
  - **Link para el huésped:** desde cada reserva se arma un link (`magatia.com.ar/reserva#código`). El huésped pone el DNI y la nacionalidad de cada persona; para los argentinos el nombre se busca en el padrón de ARCA y lo confirma antes de seguir (los de otro país ponen pasaporte o documento y el nombre). Después completa teléfono y mail, ve cómo pagar la seña, sube el comprobante y acepta las normas. Se elige qué pide cada link, si al completarlo la reserva se confirma sola y si se manda por mail o WhatsApp. Los comprobantes quedan en R2 (bucket `magatia-archivos`).
  - Las consultas del formulario quedan guardadas: con **Confirmar reserva** se agendan con los datos ya cargados. El mail de cada consulta trae un link directo.
  - Botones de WhatsApp con el mensaje armado (confirmación, recordatorio, saldo).
  - Números por mes (ocupación, noches, ingresos, cobrado), exportar a Excel e historial de cambios.
  - Ajustes: horarios, indicaciones de llegada, mínimo de noches por temporada y mails automáticos.
  - Se puede instalar en el celular como app ("Agregar a la pantalla de inicio").
- **Mails al huésped** (solo si tiene mail; salen de `no-reply@` y le llegan solo al huésped): confirmación, cambios de fechas/personas/precio, pagos, cancelación, recordatorio antes de llegar y pedido de reseña después de la salida.
- **Mails para vos**: resumen del día a las 8 cuando hay llegadas, salidas o consultas, y aviso si el calendario de Airbnb deja de responder por más de 3 horas.
- **Airbnb bloquea tus reservas directas** importando el link `/api/calendario/<EXPORT_TOKEN>.ics` (está en Ajustes del panel). Airbnb lo relee cada algunas horas: si confirmás una reserva para dentro de poco, bloqueala también a mano en Airbnb.

Código: `worker/reservas/` (lógica, mails y panel en `worker/reservas/panel/`), esquema de la base en `worker/migrations/`.

**Puesta en marcha (una sola vez)**

```bash
cd worker
npx wrangler d1 create magatia-reservas          # copiá el database_id que devuelve en wrangler.toml
npx wrangler d1 migrations apply magatia-reservas --remote
npx wrangler secret put ADMIN_PASSWORD           # contraseña del panel (mínimo 12 caracteres)
npx wrangler secret put AIRBNB_ICAL_URL          # Airbnb: Calendario, Disponibilidad, Conectar calendarios, Exportar
npx wrangler secret put EXPORT_TOKEN             # texto al azar, por ejemplo el resultado de: openssl rand -hex 16
npx wrangler deploy
```

Después, en el panel: completá los horarios en **Ajustes** y copiá el link para Airbnb (Calendario, Disponibilidad, Conectar calendarios, Importar calendario).

**Nombres desde el DNI (padrón de ARCA)**

El Worker consulta el servicio *Consulta a Padrón Alcance 13* (`ws_sr_padron_a13`) con un certificado digital de una CUIT. Hasta que esté configurado, los nombres se escriben a mano. Se hace una sola vez, con la clave fiscal nivel 3 de esa CUIT:

1. En tu compu, creá la clave y el pedido de certificado (cambiá `XXXXXXXXXXX` por la CUIT, sin guiones):
   ```bash
   openssl genrsa -out arca.key 2048
   openssl req -new -key arca.key -subj "/C=AR/O=Magatia/CN=magatia-panel/serialNumber=CUIT XXXXXXXXXXX" -out arca.csr
   ```
2. En [arca.gob.ar](https://www.arca.gob.ar) con clave fiscal: **Administración de Certificados Digitales** (si no aparece, adherilo en *Administrador de Relaciones de Clave Fiscal*, *Adherir servicio*). Agregá un alias (`magatia-panel`), subí `arca.csr` y descargá el certificado: guardalo como `arca.crt`.
3. En **Administrador de Relaciones de Clave Fiscal**, *Nueva relación*: buscá el servicio *Consulta a Padrón Alcance 13* (`ws_sr_padron_a13`) y como representante elegí el alias `magatia-panel`.
4. Cargá los secretos (la CUIT también es un secreto: el repositorio es público):
   ```bash
   cd worker
   npx wrangler secret put ARCA_CUIT              # la CUIT, sin guiones
   npx wrangler secret put ARCA_CERT < arca.crt
   npx wrangler secret put ARCA_KEY < arca.key
   ```
5. Guardá `arca.key` en un lugar seguro, fuera del repositorio (no lo subas nunca), y borrá `arca.csr`.
6. En el panel: **Más, Ajustes, Nombres desde el DNI (AFIP)** tiene que decir que funciona.

El certificado vence a los 2 años: se renueva repitiendo los pasos 2 y 4 con el mismo `arca.key`.

**Probar en tu computadora:** `npx wrangler d1 migrations apply magatia-reservas --local` una vez, y después `npm run dev`. El panel queda en http://localhost:8787/api/admin/ con la contraseña de `.dev.vars`.

## 🔄 Cambios en estilos o JavaScript

Los navegadores guardan `style.css` y `script.js` hasta 4 horas. Cuando los modifiques, cambiá el número de versión (`?v=...`) en las etiquetas que los cargan en `index.html`, `privacidad.html` y `terminos.html`, así todos reciben la versión nueva.

## 🖼️ Fotos

Las fotos originales están en `src/`. La página usa versiones optimizadas en WebP, en `src/web/`, que se ven igual de bien pero pesan mucho menos:

- `N-1200.webp`: fotos de la página y de la galería (1200 px del lado más largo).
- `N-2048.webp`: fotos del visor (2048 px).
- `hero-1280.webp` y `hero-2560.webp`: la portada, para celular y para pantallas grandes.
- `og-canoa.jpg`: la imagen que aparece al compartir el link en redes y WhatsApp.

Al abrir el sitio, una pantalla de carga con el logo espera a que estén listas las fotos de la página. Las del visor se descargan después, en segundo plano.

Para sumar una foto nueva a la galería, generá sus dos versiones (`N-1200.webp` y `N-2048.webp`, calidad 82 a 84) en `src/web/` y agregala a la grilla y a la lista `gallery__all` de `index.html`.

## 💻 Probar en tu computadora

```bash
python3 -m http.server 8000
```

Y abrí http://localhost:8000 (las reseñas no cargan si abrís el archivo directamente con doble clic).

---

## ℹ️ Información

- 📍 Dirección: Ituzaingó 836, La Paz, Entre Ríos (3190)
- 📞 Teléfono/WhatsApp: +54 9 3437 44-9165
- 🌐 Redes sociales:
  - [Facebook](https://www.facebook.com/magatialp)
  - [Instagram](https://www.instagram.com/magatialp)
  - [Airbnb](https://www.airbnb.com.ar/rooms/1080392060215179410)

---

## 📜 Derechos

© 2025 **Magatia**.
Todos los derechos reservados.
La reproducción parcial o total del contenido de este sitio sin autorización previa está prohibida.
