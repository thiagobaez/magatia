/* Magatia — interacciones de la página */

/* Pantalla de carga: espera a que las fotos de la página estén descargadas y
   decodificadas antes de mostrar el sitio. */
(function initPreloader() {
  const preloader = document.querySelector('.preloader');
  if (!preloader) return;
  const bar = preloader.querySelector('[data-preloader-progress]');

  // Esperar "load" solo garantiza los bytes; decode() evita que la primera
  // imagen se pinte borrosa o a medias.
  const decoded = (img) => (img.decode ? img.decode().catch(() => {}) : Promise.resolve());
  const whenReady = (img) => new Promise((resolve) => {
    if (img.complete && img.naturalWidth) { decoded(img).then(resolve); return; }
    img.addEventListener('load', () => decoded(img).then(resolve), { once: true });
    img.addEventListener('error', resolve, { once: true });
  });

  // Solo las imágenes con una foto asignada: una <img> sin src nunca termina de
  // cargar y dejaba la barra esperando hasta el límite de 30 s.
  const all = [...document.images].filter((img) => !preloader.contains(img) && img.getAttribute('src'));

  // Las fotos grandes del visor se descargan después, sin frenar la entrada al sitio
  const preloadViewer = () => {
    document.querySelectorAll('.gallery__all li').forEach((li) => {
      const img = new Image();
      img.decoding = 'async';
      img.src = li.dataset.src;
    });
  };
  document.addEventListener('preloader:done', preloadViewer, { once: true });

  let loaded = 0;
  const step = () => { bar.style.width = `${(++loaded / Math.max(all.length, 1)) * 100}%`; };

  const start = performance.now();
  let finished = false;
  const finish = () => {
    if (finished) return;
    finished = true;
    bar.style.width = '100%';
    setTimeout(() => {
      preloader.classList.add('is-done');
      document.documentElement.classList.remove('is-loading');
      document.dispatchEvent(new Event('preloader:done'));
      setTimeout(() => preloader.remove(), 600);
    }, Math.max(0, 900 - (performance.now() - start)));
  };

  Promise.all(all.map((img) => whenReady(img).then(step))).then(finish);
  // Por si una conexión muy lenta tarda demasiado: se muestra igual a los 30 s
  setTimeout(finish, 30000);
})();

document.addEventListener('DOMContentLoaded', () => {
  initHeader();
  initMenu();
  initGallery();
  initWhatsAppButton();
  initReviews();
  initAvailability();
  initContactForm();
  initConsent();

  const year = document.querySelector('[data-year]');
  if (year) year.textContent = new Date().getFullYear();
});

/* Header: transparente sobre la foto, sólido al bajar */
function initHeader() {
  const header = document.querySelector('.site-header');
  const update = () => header.classList.toggle('is-solid', window.scrollY > 40);
  update();
  window.addEventListener('scroll', update, { passive: true });
}

/* Menú del celular */
function initMenu() {
  const header = document.querySelector('.site-header');
  const toggle = document.querySelector('.menu-toggle');
  const menu = document.getElementById('menu');

  const setOpen = (open) => {
    header.classList.toggle('is-open', open);
    toggle.setAttribute('aria-expanded', String(open));
    toggle.setAttribute('aria-label', open ? 'Cerrar menú' : 'Abrir menú');
  };

  toggle.addEventListener('click', () => setOpen(!header.classList.contains('is-open')));
  menu.querySelectorAll('a').forEach((a) => a.addEventListener('click', () => setOpen(false)));
  document.addEventListener('keydown', (e) => {
    if (e.key === 'Escape' && header.classList.contains('is-open')) {
      setOpen(false);
      toggle.focus();
    }
  });
  window.matchMedia('(min-width: 960px)').addEventListener('change', () => setOpen(false));
}

/* Galería y visor de fotos */
function initGallery() {
  const dialog = document.querySelector('.lightbox');
  if (!dialog) return;

  const photos = [...document.querySelectorAll('.gallery__all li')].map((li) => ({
    src: li.dataset.src,
    alt: li.dataset.alt,
  }));
  const img = dialog.querySelector('.lightbox__img');
  const alt = dialog.querySelector('.lightbox__alt');
  const count = dialog.querySelector('.lightbox__count');
  let current = 0;

  const show = (index) => {
    current = (index + photos.length) % photos.length;
    const photo = photos[current];
    img.src = photo.src;
    img.alt = photo.alt;
    alt.textContent = photo.alt;
    count.textContent = `${current + 1} de ${photos.length}`;
    // Precargar la siguiente
    new Image().src = photos[(current + 1) % photos.length].src;
  };

  document.querySelectorAll('[data-open]').forEach((btn) => {
    btn.addEventListener('click', () => {
      show(Number(btn.dataset.open));
      dialog.showModal();
    });
  });

  dialog.querySelector('.lightbox__close').addEventListener('click', () => dialog.close());
  dialog.querySelector('.lightbox__prev').addEventListener('click', () => show(current - 1));
  dialog.querySelector('.lightbox__next').addEventListener('click', () => show(current + 1));

  // Cerrar al tocar fuera de la foto
  dialog.addEventListener('click', (e) => {
    if (e.target === dialog || e.target.classList.contains('lightbox__figure')) dialog.close();
  });

  dialog.addEventListener('keydown', (e) => {
    if (e.key === 'ArrowRight') show(current + 1);
    if (e.key === 'ArrowLeft') show(current - 1);
  });

  // Deslizar con el dedo en el celular
  let startX = null;
  dialog.addEventListener('touchstart', (e) => { startX = e.touches[0].clientX; }, { passive: true });
  dialog.addEventListener('touchend', (e) => {
    if (startX === null) return;
    const dx = e.changedTouches[0].clientX - startX;
    if (Math.abs(dx) > 50) show(current + (dx < 0 ? 1 : -1));
    startX = null;
  });
}

/* El botón flotante se oculta sobre la portada y en la zona de contacto */
function initWhatsAppButton() {
  const button = document.querySelector('.wa-float');
  const zones = ['.hero', '#contacto', '.site-footer']
    .map((s) => document.querySelector(s))
    .filter(Boolean);
  if (!button || !('IntersectionObserver' in window)) return;

  const visible = new Set();
  const observer = new IntersectionObserver((entries) => {
    entries.forEach((entry) => {
      if (entry.isIntersecting) visible.add(entry.target);
      else visible.delete(entry.target);
    });
    button.classList.toggle('is-hidden', visible.size > 0);
  }, { threshold: 0.15 });

  zones.forEach((zone) => observer.observe(zone));
}

/* Aviso de cookies: Google Analytics solo se activa si la persona acepta */
function initConsent() {
  const banner = document.querySelector('[data-consent]');
  if (!banner) return;
  const KEY = 'magatia-consent';

  let saved = null;
  try { saved = localStorage.getItem(KEY); } catch {}

  const show = () => {
    banner.hidden = false;
    document.body.classList.add('has-consent');
  };
  const hide = () => {
    banner.hidden = true;
    document.body.classList.remove('has-consent');
  };

  if (!saved || location.hash === '#cookies') {
    // Esperar a que termine la pantalla de carga para no taparla
    if (document.documentElement.classList.contains('is-loading')) {
      document.addEventListener('preloader:done', show, { once: true });
    } else {
      show();
    }
  }

  banner.querySelectorAll('[data-consent-choice]').forEach((btn) => {
    btn.addEventListener('click', () => {
      const choice = btn.dataset.consentChoice;
      try { localStorage.setItem(KEY, choice); } catch {}
      if (typeof gtag === 'function') gtag('consent', 'update', { analytics_storage: choice });
      hide();
    });
  });

  document.querySelectorAll('[data-consent-open]').forEach((link) => {
    link.addEventListener('click', (e) => {
      e.preventDefault();
      show();
      banner.querySelector('[data-consent-choice="granted"]').focus();
    });
  });
}

/* Disponibilidad: fechas ocupadas.
   El Worker las lee en el momento (worker/reservas). Si no responde, el
   calendario no se muestra y el formulario funciona igual. */
const availability = {
  busy: [],      // rangos { desde, hasta }: la noche de "hasta" queda libre
  today: '',
  minNights: 1,
  rules: [],     // { desde, hasta, noches }: mínimo según la fecha de llegada
  loaded: false,

  isBusyNight(day) {
    return this.busy.some((r) => r.desde <= day && day < r.hasta);
  },
  minFor(arrival) {
    let min = this.minNights;
    for (const r of this.rules) if (arrival >= r.desde && arrival <= r.hasta && r.noches > min) min = r.noches;
    return Math.max(min, 1);
  },
  // Devuelve un mensaje si las fechas no se pueden consultar, o ''
  check(arrival, departure) {
    if (!this.loaded || !arrival || !departure || departure <= arrival) return '';
    if (this.busy.some((r) => arrival < r.hasta && r.desde < departure)) {
      return 'Esas fechas ya están ocupadas. Fijate en el calendario de disponibilidad y elegí otras.';
    }
    const nights = dayDiff(arrival, departure);
    const min = this.minFor(arrival);
    if (nights < min) return `Para esa fecha la estadía mínima es de ${min} noches.`;
    return '';
  },
};

const toDate = (s) => { const [y, m, d] = s.split('-').map(Number); return new Date(Date.UTC(y, m - 1, d)); };
const toISO = (d) => d.toISOString().slice(0, 10);
const addDays = (s, n) => { const d = toDate(s); d.setUTCDate(d.getUTCDate() + n); return toISO(d); };
const dayDiff = (a, b) => Math.round((toDate(b) - toDate(a)) / 864e5);

function initAvailability() {
  const box = document.querySelector('[data-availability]');
  const form = document.querySelector('[data-contact-form]');
  if (!box || !form) return;

  const grid = box.querySelector('[data-availability-grid]');
  const monthLabel = box.querySelector('[data-availability-month]');
  const hint = box.querySelector('[data-availability-hint]');
  const prev = box.querySelector('[data-availability-prev]');
  const next = box.querySelector('[data-availability-next]');
  const clear = box.querySelector('[data-availability-clear]');
  const hintText = hint.textContent;
  const MONTHS = ['enero', 'febrero', 'marzo', 'abril', 'mayo', 'junio', 'julio', 'agosto', 'septiembre', 'octubre', 'noviembre', 'diciembre'];
  const DAYS = ['domingo', 'lunes', 'martes', 'miércoles', 'jueves', 'viernes', 'sábado'];

  const local = ['localhost', '127.0.0.1'].includes(location.hostname);
  const endpoint = local ? 'http://localhost:8787/api/disponibilidad' : '/api/disponibilidad';

  let month = '';           // AAAA-MM-01 que se muestra
  let maxMonth = '';        // no más de 18 meses adelante
  let arrival = '';
  let departure = '';

  const say = (msg, isError = false) => {
    hint.textContent = msg || hintText;
    hint.classList.toggle('is-error', isError);
  };

  const fillForm = () => {
    form.elements.llegada.value = arrival;
    form.elements.salida.value = departure;
    form.elements.llegada.dispatchEvent(new Event('change'));
    if (departure) form.elements.salida.value = departure;
  };

  // Con la llegada elegida: hasta qué día se puede salir (el primer día
  // ocupado, porque esa noche ya no es nuestra) y desde cuál (mínimo de noches)
  const lastDeparture = () => {
    for (let d = arrival, i = 0; i < 400; d = addDays(d, 1), i++) if (availability.isBusyNight(d)) return d;
    return '9999-12-31';
  };
  const firstDeparture = () => addDays(arrival, availability.minFor(arrival));

  const setArrival = (day) => {
    arrival = day;
    departure = '';
    fillForm();
    say(`Llegada el ${longDate(day)}. Ahora elegí el día de salida.`);
    render();
  };

  const pick = (day) => {
    const choosingDeparture = arrival && !departure && day > arrival;
    if (!choosingDeparture) {
      if (availability.isBusyNight(day)) return say('Ese día ya está reservado. Elegí otro día de llegada.', true);
      return setArrival(day);
    }
    if (day > lastDeparture()) {
      // Pasa por noches reservadas: se toma como una nueva llegada
      if (availability.isBusyNight(day)) return say(`Desde el ${longDate(lastDeparture())} ya está reservado. Elegí una salida anterior.`, true);
      return setArrival(day);
    }
    if (day < firstDeparture()) {
      const min = availability.minFor(arrival);
      return say(`Para esa fecha la estadía mínima es de ${min} noches.`, true);
    }
    departure = day;
    fillForm();
    const n = dayDiff(arrival, departure);
    say(`Del ${longDate(arrival)} al ${longDate(departure)}, ${n} ${n === 1 ? 'noche' : 'noches'}. Ya quedó en el formulario.`);
    render();
  };

  const longDate = (s) => { const d = toDate(s); return `${DAYS[d.getUTCDay()]} ${d.getUTCDate()} de ${MONTHS[d.getUTCMonth()]}`; };

  function render() {
    const first = toDate(month);
    monthLabel.textContent = `${MONTHS[first.getUTCMonth()]} ${first.getUTCFullYear()}`;
    prev.disabled = month <= availability.today.slice(0, 8) + '01';
    next.disabled = month >= maxMonth;

    grid.replaceChildren(...['lu', 'ma', 'mi', 'ju', 'vi', 'sá', 'do'].map((d) => {
      const e = document.createElement('span');
      e.className = 'availability__dow';
      e.textContent = d;
      e.setAttribute('aria-hidden', 'true');
      return e;
    }));
    const offset = (first.getUTCDay() + 6) % 7;
    for (let i = 0; i < offset; i++) grid.append(document.createElement('span'));

    const choosing = arrival && !departure;
    const maxDep = choosing ? lastDeparture() : '';
    const minDep = choosing ? firstDeparture() : '';
    for (let day = month; day.slice(0, 7) === month.slice(0, 7); day = addDays(day, 1)) {
      const b = document.createElement('button');
      b.type = 'button';
      b.className = 'availability__day';
      const num = document.createElement('span');
      num.textContent = toDate(day).getUTCDate();
      b.append(num);
      const past = day < availability.today;
      // Mientras se elige la salida, el primer día reservado sí sirve para salir
      const busy = availability.isBusyNight(day) && !(choosing && day === maxDep);
      let state = 'libre';
      if (past) { b.classList.add('is-past'); b.disabled = true; state = 'pasado'; }
      else if (busy) { b.classList.add('is-busy'); state = 'reservado'; }
      else if (choosing && day > arrival && (day < minDep || day > maxDep)) b.classList.add('is-off');
      if (day === availability.today) b.classList.add('is-today');
      if (day === arrival || day === departure) {
        b.classList.add('is-selected');
        b.setAttribute('aria-pressed', 'true');
        state = day === arrival ? 'llegada' : 'salida';
      }
      if (departure) {
        if (day === arrival) b.classList.add('is-start');
        else if (day === departure) b.classList.add('is-end');
        else if (day > arrival && day < departure) b.classList.add('is-range');
      }
      b.setAttribute('aria-label', `${longDate(day)}, ${state}`);
      if (!past) b.addEventListener('click', () => pick(day));
      grid.append(b);
    }
    clear.hidden = !arrival;
  }

  const moveMonth = (n) => {
    const d = toDate(month);
    month = toISO(new Date(Date.UTC(d.getUTCFullYear(), d.getUTCMonth() + n, 1)));
    render();
  };
  prev.addEventListener('click', () => moveMonth(-1));
  next.addEventListener('click', () => moveMonth(1));
  clear.addEventListener('click', () => {
    arrival = '';
    departure = '';
    fillForm();
    say('');
    render();
  });

  // Si escriben las fechas a mano, el calendario las muestra
  const syncFromForm = () => {
    arrival = form.elements.llegada.value;
    departure = form.elements.salida.value > arrival ? form.elements.salida.value : '';
    if (arrival && arrival.slice(0, 7) !== month.slice(0, 7) && arrival >= availability.today) month = arrival.slice(0, 8) + '01';
    const problem = availability.check(arrival, departure);
    say(problem, !!problem);
    render();
  };

  fetch(endpoint, { headers: { Accept: 'application/json' } })
    .then((res) => (res.ok ? res.json() : Promise.reject(new Error(res.status))))
    .then((data) => {
      availability.busy = Array.isArray(data.ocupado) ? data.ocupado : [];
      availability.today = data.hoy;
      availability.minNights = data.minimoNoches || 1;
      availability.rules = Array.isArray(data.reglas) ? data.reglas : [];
      availability.loaded = true;
      month = data.hoy.slice(0, 8) + '01';
      const last = toDate(month);
      last.setUTCMonth(last.getUTCMonth() + 18);
      maxMonth = toISO(last);
      form.elements.llegada.addEventListener('change', syncFromForm);
      form.elements.salida.addEventListener('change', syncFromForm);
      render();
      box.hidden = false;
    })
    .catch(() => { /* sin disponibilidad: el formulario sigue funcionando */ });
}

/* Formulario de contacto: lo procesa el Worker de Cloudflare (carpeta worker/) */
function initContactForm() {
  const form = document.querySelector('[data-contact-form]');
  if (!form) return;

  const status = form.querySelector('[data-form-status]');
  const submit = form.querySelector('.form__submit');
  const llegada = form.elements.llegada;
  const salida = form.elements.salida;

  // Para probar en la computadora con `npm run dev` dentro de worker/
  const local = ['localhost', '127.0.0.1'].includes(location.hostname);
  const endpoint = local ? 'http://localhost:8787/api/contacto' : form.action;

  // Fechas: no se puede elegir el pasado, y la salida va después de la llegada
  const today = new Date();
  today.setMinutes(today.getMinutes() - today.getTimezoneOffset());
  llegada.min = today.toISOString().slice(0, 10);
  salida.min = llegada.min;
  llegada.addEventListener('change', () => {
    if (!llegada.value) return;
    const next = new Date(llegada.value);
    next.setDate(next.getDate() + 1);
    salida.min = next.toISOString().slice(0, 10);
    if (salida.value && salida.value < salida.min) salida.value = '';
  });

  const say = (msg, isError = false) => {
    status.textContent = msg;
    status.classList.toggle('is-error', isError);
  };

  const done = (email) => {
    form.innerHTML = '';
    const box = document.createElement('div');
    box.className = 'form__done';
    box.innerHTML = '<i class="fa-solid fa-circle-check" aria-hidden="true"></i><h3>Recibimos tu consulta</h3><p></p>';
    box.querySelector('p').textContent = email
      ? `Te respondemos a ${email} con el precio y la disponibilidad. Si no lo ves, revisá la carpeta de spam.`
      : 'Te respondemos por mail con el precio y la disponibilidad.';
    form.append(box);
    box.setAttribute('tabindex', '-1');
    box.focus();
  };

  // Si se envió sin JavaScript, el Worker vuelve con ?consulta=enviado|error
  const result = new URLSearchParams(location.search).get('consulta');
  if (result === 'enviado') done();
  if (result === 'error') say('No pudimos enviar tu consulta. Probá de nuevo o escribinos por WhatsApp.', true);

  form.addEventListener('submit', async (e) => {
    e.preventDefault();
    say('');

    if (!llegada.value && !form.elements.mensaje.value.trim()) {
      say('Contanos tus fechas o dejanos un mensaje.', true);
      llegada.focus();
      return;
    }
    if (llegada.value && salida.value && salida.value <= llegada.value) {
      say('La salida tiene que ser después de la llegada.', true);
      salida.focus();
      return;
    }
    const problemaFechas = availability.check(llegada.value, salida.value);
    if (problemaFechas) {
      say(problemaFechas, true);
      llegada.focus();
      return;
    }
    const token = form.elements['cf-turnstile-response'];
    if (!token || !token.value) {
      say('Esperá a que termine la verificación de seguridad y volvé a enviar.', true);
      return;
    }

    submit.disabled = true;
    submit.textContent = 'Enviando…';

    try {
      const res = await fetch(endpoint, {
        method: 'POST',
        body: new FormData(form),
        headers: { Accept: 'application/json' },
      });
      const data = await res.json().catch(() => ({}));
      if (res.ok && data.ok) {
        if (typeof gtag === 'function') gtag('event', 'generate_lead', { method: 'formulario' });
        done(form.elements.email.value);
        return;
      }
      say(data.error || 'No pudimos enviar tu consulta. Probá de nuevo o escribinos por WhatsApp.', true);
    } catch {
      say('No hay conexión. Revisá tu internet o escribinos por WhatsApp.', true);
    }

    if (window.turnstile) window.turnstile.reset(form.querySelector('.cf-turnstile'));
    submit.disabled = false;
    submit.textContent = 'Enviar consulta';
  });
}

/* Reseñas de Google: se leen de reviews.json, que actualiza
   automáticamente el workflow .github/workflows/google-reviews.yml */
async function initReviews() {
  const list = document.querySelector('[data-reviews-list]');
  if (!list) return;

  let data;
  try {
    const res = await fetch('reviews.json', { cache: 'no-cache' });
    if (!res.ok) return;
    data = await res.json();
  } catch {
    return; // Sin datos: queda visible la invitación a dejar una reseña
  }

  if (data.googleMapsUri) {
    document.querySelector('[data-reviews-link]').href = data.googleMapsUri;
  }

  if (typeof data.rating === 'number' && data.userRatingCount) {
    document.querySelector('[data-reviews-score]').textContent =
      data.rating.toLocaleString('es-AR', { minimumFractionDigits: 1, maximumFractionDigits: 1 });
    document.querySelector('[data-reviews-stars]').textContent = starsFor(data.rating);
    document.querySelector('[data-reviews-count]').textContent =
      `${data.userRatingCount} ${data.userRatingCount === 1 ? 'reseña' : 'reseñas'} en Google`;
    document.querySelector('[data-reviews-summary]').hidden = false;
  }

  const reviews = (data.reviews || []).filter((r) => r.text && r.rating >= 4);
  if (!reviews.length) return;

  reviews.forEach((r) => list.appendChild(renderReview(r)));
  document.querySelector('[data-reviews-empty]').hidden = true;
  initCarousel(document.querySelector('[data-carousel]'));
}

function initCarousel(carousel) {
  carousel.hidden = false;
  const track = carousel.querySelector('.reviews__list');
  const prev = carousel.querySelector('[data-carousel-prev]');
  const next = carousel.querySelector('[data-carousel-next]');
  const nav = carousel.querySelector('.carousel__nav');

  const step = () => {
    const card = track.querySelector('.review');
    const gap = parseFloat(getComputedStyle(track).columnGap) || 0;
    return card ? card.offsetWidth + gap : track.clientWidth;
  };

  const update = () => {
    const max = track.scrollWidth - track.clientWidth;
    nav.hidden = max <= 1; // todas las reseñas entran: no hacen falta flechas
    prev.disabled = track.scrollLeft <= 1;
    next.disabled = track.scrollLeft >= max - 1;
  };

  prev.addEventListener('click', () => track.scrollBy({ left: -step() }));
  next.addEventListener('click', () => track.scrollBy({ left: step() }));
  track.addEventListener('scroll', update, { passive: true });
  window.addEventListener('resize', update);
  update();
}

function starsFor(rating) {
  const full = Math.round(rating);
  return '★'.repeat(full) + '☆'.repeat(5 - full);
}

function renderReview(r) {
  const li = document.createElement('li');
  li.className = 'review';

  const stars = document.createElement('span');
  stars.className = 'stars';
  stars.textContent = starsFor(r.rating);
  stars.setAttribute('aria-label', `${r.rating} de 5 estrellas`);

  const text = document.createElement('p');
  text.className = 'review__text';
  text.textContent = r.text;

  li.append(stars, text);

  if (r.text.length > 280) {
    const more = document.createElement('button');
    more.type = 'button';
    more.className = 'link-btn review__more';
    more.textContent = 'Leer más';
    more.addEventListener('click', () => {
      const expanded = li.classList.toggle('is-expanded');
      more.textContent = expanded ? 'Leer menos' : 'Leer más';
    });
    li.append(more);
  }

  const author = document.createElement('div');
  author.className = 'review__author';
  if (r.photo) {
    const avatar = document.createElement('img');
    avatar.src = r.photo;
    avatar.alt = '';
    avatar.loading = 'lazy';
    avatar.referrerPolicy = 'no-referrer';
    author.append(avatar);
  }
  const meta = document.createElement('div');
  const name = document.createElement(r.authorUri ? 'a' : 'span');
  name.textContent = r.author || 'Huésped';
  if (r.authorUri) {
    name.href = r.authorUri;
    name.target = '_blank';
    name.rel = 'noopener';
  }
  const when = document.createElement('span');
  when.className = 'review__when';
  when.textContent = r.when ? `${r.when}, en Google` : 'En Google';
  meta.append(name, when);
  author.append(meta);
  li.append(author);

  return li;
}

/* Ningún dato empieza ni termina con espacios: se limpian al salir del campo. */
(function sinEspaciosEnLosBordes() {
  const BORDES = /^[\s\u200B-\u200D\u2060\uFEFF]+|[\s\u200B-\u200D\u2060\uFEFF]+$/g;
  document.addEventListener('change', (e) => {
    const c = e.target;
    if (!c.matches || !c.matches('textarea, input:is([type=text], [type=search], [type=email], [type=tel], [type=url], :not([type]))')) return;
    const limpio = c.value.replace(BORDES, '');
    if (limpio !== c.value) c.value = limpio;
  }, true);
})();
