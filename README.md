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
| `script.js` | Menú del celular, visor de fotos, botón de WhatsApp y reseñas |
| `reviews.json` | Reseñas de Google que muestra la página (se actualiza solo) |
| `src/` | Fotos originales y logos |
| `src/web/` | Fotos optimizadas en WebP que usa la página |
| `scripts/fetch-reviews.mjs` | Descarga las reseñas de Google |
| `.github/workflows/google-reviews.yml` | Corre el script anterior todos los días |
| `worker/` | Backend del formulario de contacto, en Go (Cloudflare Worker) |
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
- El remitente es `web@magatia.com.ar`. Para usar otro, cambiá `MAIL_FROM` en `worker/wrangler.toml`.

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

## 🔄 Cambios en estilos o JavaScript

Los navegadores guardan `style.css` y `script.js` hasta 4 horas. Cuando los modifiques, cambiá el número de versión (`?v=...`) en las etiquetas que los cargan en `index.html`, `privacidad.html` y `terminos.html`, así todos reciben la versión nueva.

## 🖼️ Fotos

Las fotos originales están en `src/`. La página usa versiones optimizadas en WebP, en `src/web/`, que se ven igual de bien pero pesan mucho menos:

- `N-1200.webp`: fotos de la página y de la galería (1200 px del lado más largo).
- `N-2048.webp`: fotos del visor (2048 px).
- `hero-1280.webp` y `hero-2560.webp`: la portada, para celular y para pantallas grandes.
- `og.jpg`: la imagen que aparece al compartir el link en redes y WhatsApp.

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
