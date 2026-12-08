/* Panel de reservas de Magatia.
   Habla con el Worker en la misma carpeta que la página (panel.magatia.com.ar/
   en producción, localhost:8787/api/admin/ en la compu). Sin dependencias. */
'use strict';

(() => {
  const $ = (sel, root = document) => root.querySelector(sel);
  const $$ = (sel, root = document) => [...root.querySelectorAll(sel)];

  // Ningún dato empieza ni termina con espacios: se limpian al salir del campo
  // (antes que cualquier otro aviso de cambio lo lea)
  const BORDES = /^[\s\u200B-\u200D\u2060\uFEFF]+|[\s\u200B-\u200D\u2060\uFEFF]+$/g;
  document.addEventListener('change', (e) => {
    const c = e.target;
    if (!c.matches || !c.matches('textarea, input:is([type=text], [type=search], [type=email], [type=tel], [type=url], :not([type]))')) return;
    const limpio = c.value.replace(BORDES, '');
    if (limpio !== c.value) c.value = limpio;
  }, true);

  // Crea elementos sin usar innerHTML con datos (evita inyecciones)
  function el(tag, attrs = {}, ...hijos) {
    const e = document.createElement(tag);
    for (const [k, v] of Object.entries(attrs)) {
      if (v === undefined || v === null || v === false) continue;
      if (k === 'class') e.className = v;
      else if (k === 'text') e.textContent = v;
      else if (k.startsWith('on')) e.addEventListener(k.slice(2), v);
      else if (k === 'dataset') Object.assign(e.dataset, v);
      else e.setAttribute(k, v === true ? '' : v);
    }
    for (const h of hijos.flat()) {
      if (h === null || h === undefined || h === false) continue;
      e.append(h instanceof Node ? h : document.createTextNode(String(h)));
    }
    return e;
  }

  // "Cargando…" con la ruedita, para poner donde todavía no llegaron los datos
  const cargando = (texto = 'Cargando…') => el('p', { class: 'cargando', role: 'status' }, el('span', { class: 'girando', 'aria-hidden': 'true' }), texto);

  // Pone un botón en "Guardando…" mientras trabaja. Devuelve con qué volverlo a la normalidad.
  function ocupado(btn, texto) {
    if (!btn || !(btn instanceof HTMLElement)) return () => {};
    const antes = btn.textContent;
    btn.disabled = true;
    btn.classList.add('is-ocupado');
    btn.replaceChildren(el('span', { class: 'girando', 'aria-hidden': 'true' }), ...(texto ? [texto] : []));
    if (!texto) btn.setAttribute('aria-busy', 'true');
    return () => {
      btn.disabled = false;
      btn.classList.remove('is-ocupado');
      btn.removeAttribute('aria-busy');
      btn.textContent = antes;
    };
  }
  // La pantalla del logo con "Cargando…": aparece al abrir el panel y al
  // ingresar, y se va con un fundido cuando ya está todo listo
  function mostrarArranque() {
    const a = $('[data-arranque]');
    a.classList.remove('is-saliendo');
    a.hidden = false;
  }
  function terminarArranque() {
    const a = $('[data-arranque]');
    if (a.hidden) return;
    a.classList.add('is-saliendo');
    setTimeout(() => { a.hidden = true; a.classList.remove('is-saliendo'); }, 350);
  }

  const MAX_PERSONAS = 10; // como mucho, igual que el servidor
  const DIRECCION = 'Ituzaingó 836, La Paz, Entre Ríos';
  const MAPA = 'https://maps.app.goo.gl/3a1MSE8tu7v3yhep8';

  const estado = {
    resumen: null,
    reservas: [],
    airbnb: [],
    cargadoDesde: null,
    ajustes: null,
    consultas: [],
    mes: null,            // AAAA-MM-01 del mes que muestra el calendario
    anio: null,
    filtroReservas: 'proximas',
    tipoReservas: 'todas',
    filtroConsultas: 'nueva',
    destacarConsulta: null,
    // Editor de reserva
    editando: null,       // reserva que se está editando (o null si es nueva)
    tipo: 'reserva',
    huespedId: 0,
    consultaId: 0,
    forzar: false,
    volverAFicha: 0,      // reserva cuya ficha se abre al cerrar el formulario
  };

  // ---------------------------------------------------------------------------
  // API

  class ApiError extends Error {
    constructor(msg, status, data) { super(msg); this.status = status; this.data = data; }
  }

  // Carpeta de la página, sin la barra final: "" o "/api/admin"
  const BASE = location.pathname.replace(/\/[^/]*$/, '');

  async function api(method, path, body) {
    let res;
    try {
      res = await fetch(BASE + path, {
        method,
        credentials: 'same-origin',
        headers: body !== undefined ? { 'Content-Type': 'application/json' } : {},
        body: body !== undefined ? JSON.stringify(body) : undefined,
      });
    } catch {
      throw new ApiError('No hay conexión. Revisá internet y probá de nuevo.', 0, null);
    }
    let data = null;
    if (res.status !== 204) data = await res.json().catch(() => null);
    if (res.status === 401 && path !== '/ingresar') {
      mostrarLogin();
      throw new ApiError((data && data.error) || 'Tu sesión venció.', 401, data);
    }
    if (!res.ok) throw new ApiError((data && data.error) || 'Algo salió mal. Probá de nuevo.', res.status, data);
    return data;
  }

  // ---------------------------------------------------------------------------
  // Fechas y montos (las fechas son textos AAAA-MM-DD)

  const MESES = ['enero', 'febrero', 'marzo', 'abril', 'mayo', 'junio', 'julio', 'agosto', 'septiembre', 'octubre', 'noviembre', 'diciembre'];
  const MESES_CORTOS = ['ene', 'feb', 'mar', 'abr', 'may', 'jun', 'jul', 'ago', 'sep', 'oct', 'nov', 'dic'];
  const DIAS = ['domingo', 'lunes', 'martes', 'miércoles', 'jueves', 'viernes', 'sábado'];

  const aFecha = (s) => { const [y, m, d] = s.split('-').map(Number); return new Date(Date.UTC(y, m - 1, d)); };
  const aTexto = (d) => d.toISOString().slice(0, 10);
  const sumarDias = (s, n) => { const d = aFecha(s); d.setUTCDate(d.getUTCDate() + n); return aTexto(d); };
  const noches = (a, b) => (a && b && b > a) ? Math.round((aFecha(b) - aFecha(a)) / 864e5) : 0;
  const hoy = () => (estado.resumen && estado.resumen.hoy) || aTexto(new Date(Date.now() - 3 * 36e5));

  function fechaCorta(s) {
    if (!s) return '—';
    const d = aFecha(s);
    const anio = d.getUTCFullYear() !== aFecha(hoy()).getUTCFullYear() ? ` ${d.getUTCFullYear()}` : '';
    return `${d.getUTCDate()} ${MESES_CORTOS[d.getUTCMonth()]}${anio}`;
  }
  function fechaLarga(s) {
    const d = aFecha(s);
    return `${DIAS[d.getUTCDay()]} ${d.getUTCDate()} de ${MESES[d.getUTCMonth()]}`;
  }
  // Fecha de nacimiento (de AFIP), igual en todos lados: "1983-05-14" → "14/05/1983"
  const nacimientoTexto = (s) => s.split('-').reverse().join('/');
  function momento(rfc) {
    const d = new Date(rfc);
    if (isNaN(d)) return '';
    return d.toLocaleString('es-AR', { day: '2-digit', month: '2-digit', year: '2-digit', hour: '2-digit', minute: '2-digit' });
  }
  const formatoPesos = new Intl.NumberFormat('es-AR', { style: 'currency', currency: 'ARS', maximumFractionDigits: 0 });
  const pesos = (n) => formatoPesos.format(n || 0);
  const plural = (n, uno, varios) => `${n} ${n === 1 ? uno : varios}`;
  const saldo = (r) => Math.max((r.precio || 0) - (r.cobrado || 0), 0);
  const nombreDe = (r) => (r.huesped && r.huesped.nombre) || r.titulo || (r.tipo === 'bloqueo' ? 'Bloqueo' : 'Sin nombre');
  const ocupa = (r) => r.estado !== 'cancelada';
  const sePisan = (a1, b1, a2, b2) => a1 < b2 && a2 < b1;
  // Reservas de Airbnb: con el nombre que cargó el dueño, si hay
  const tituloAirbnb = (a) => (a.reserva && a.nombre ? `${a.nombre} (Airbnb)` : a.detalle);

  // ---------------------------------------------------------------------------
  // Teléfono con país (banderita + código). Se guarda como "+54 343 412-3456".

  // ISO del país y su código. Los que comparten código (+1, +7…) usan el primero.
  const PAISES = ('AR54 UY598 BR55 CL56 PY595 BO591 PE51 CO57 MX52 ES34 US1 ' +
    'AF93 AL355 DE49 AD376 AO244 AG1 SA966 DZ213 AM374 AW297 AU61 AT43 AZ994 BS1 BD880 BB1 BH973 BE32 BZ501 BJ229 ' +
    'BY375 BA387 BW267 BN673 BG359 BF226 BI257 BT975 CV238 KH855 CM237 CA1 QA974 TD235 CN86 CY357 KM269 CG242 CD243 ' +
    'KR82 CI225 CR506 HR385 CU53 CW599 DK45 DM1 DO1 EC593 EG20 SV503 AE971 ER291 SK421 SI386 EE372 SZ268 ET251 PH63 ' +
    'FI358 FJ679 FR33 GA241 GM220 GE995 GH233 GD1 GR30 GT502 GN224 GQ240 GW245 GY592 HT509 HN504 HK852 HU36 IN91 ID62 ' +
    'IQ964 IR98 IE353 IS354 IL972 IT39 JM1 JP81 JO962 KZ7 KE254 KG996 KW965 LA856 LS266 LV371 LB961 LR231 LY218 LI423 ' +
    'LT370 LU352 MO853 MK389 MG261 MY60 MW265 MV960 ML223 MT356 MA212 MU230 MR222 MD373 MC377 MN976 ME382 MZ258 MM95 ' +
    'NA264 NP977 NI505 NE227 NG234 NO47 NZ64 OM968 NL31 PK92 PA507 PG675 PL48 PT351 PR1 GB44 CF236 CZ420 RW250 RO40 ' +
    'RU7 SM378 LC1 SN221 RS381 SC248 SL232 SG65 SY963 SO252 LK94 ZA27 SD249 SE46 CH41 SR597 TH66 TW886 TZ255 TJ992 ' +
    'TG228 TT1 TN216 TM993 TR90 UA380 UG256 UZ998 VE58 VN84 YE967 ZM260 ZW263 PS970 GF594 GP590 MQ596 RE262 PF689')
    .split(' ').map((x) => ({ iso: x.slice(0, 2), codigo: x.slice(2) }));
  const PRIMEROS = 6; // Argentina y los vecinos van arriba de todo
  {
    let nombres = null;
    try { nombres = new Intl.DisplayNames(['es'], { type: 'region' }); } catch { /* navegador viejo */ }
    for (const p of PAISES) {
      p.nombre = (nombres && nombres.of(p.iso)) || p.iso;
      p.bandera = String.fromCodePoint(...[...p.iso].map((c) => 0x1F1E6 + c.charCodeAt(0) - 65));
    }
    const resto = PAISES.splice(PRIMEROS).sort((a, b) => a.nombre.localeCompare(b.nombre, 'es'));
    PAISES.push(...resto);
  }
  // Para leer "+1…" o "+7…": Estados Unidos y Rusia
  const PREFERIDOS = { 1: 'US', 7: 'RU' };
  const PAIS_DE_CODIGO = new Map();
  for (const p of PAISES) {
    if (!PAIS_DE_CODIGO.has(p.codigo) || PREFERIDOS[p.codigo] === p.iso) PAIS_DE_CODIGO.set(p.codigo, p);
  }
  const paisISO = (iso) => PAISES.find((p) => p.iso === iso) || PAISES[0];
  const conCodigo = (v) => /^(\+|00)/.test(v);

  // "+54 343 412-3456" → { iso: 'AR', numero: '343 412-3456' }. Sin "+", se toma como argentino.
  function separarTelefono(v) {
    v = String(v || '').trim();
    if (!conCodigo(v)) return { iso: 'AR', numero: v };
    const resto = v.replace(/^(\+|00)\s*/, '');
    const digitos = resto.replace(/\D/g, '');
    for (const largo of [3, 2, 1]) {
      const p = PAIS_DE_CODIGO.get(digitos.slice(0, largo));
      if (p) return { iso: p.iso, numero: resto.replace(new RegExp(`^${p.codigo.split('').join('[\\s-]*')}[\\s-]*`), '') };
    }
    return { iso: 'AR', numero: v };
  }

  function unirTelefono(iso, numero) {
    numero = String(numero || '').trim();
    if (!numero) return '';
    if (conCodigo(numero)) return numero; // ya lo escribieron con código de país
    return `+${paisISO(iso).codigo} ${numero}`;
  }

  // Convierte un <input type="tel"> en país + número. El input sigue
  // devolviendo y recibiendo el teléfono completo con .value, así el resto
  // del panel no se entera.
  const valorNativo = Object.getOwnPropertyDescriptor(HTMLInputElement.prototype, 'value');
  function campoTelefono(input) {
    const opciones = PAISES.map((p) => el('option', { value: p.iso, text: `${p.bandera} ${p.nombre} +${p.codigo}` }));
    opciones.splice(PRIMEROS, 0, el('option', { disabled: true, text: '──────────' }));
    const select = el('select', { class: 'tel__pais', 'aria-label': 'País del teléfono' }, opciones);
    const muestra = el('span', { class: 'tel__muestra', 'aria-hidden': 'true' });
    const pintar = () => {
      const p = paisISO(select.value);
      muestra.textContent = `${p.bandera} +${p.codigo}`;
      input.placeholder = p.iso === 'AR' ? '343 412-3456' : '';
    };
    const caja = el('div', { class: 'tel' }, el('div', { class: 'tel__caja' }, muestra, select));
    input.replaceWith(caja);
    caja.append(input);
    select.value = 'AR';
    pintar();
    select.addEventListener('change', () => { pintar(); input.focus(); });
    // Si pegan un número con +código, se acomoda el país solo
    input.addEventListener('change', () => {
      const v = valorNativo.get.call(input).trim();
      if (conCodigo(v)) input.value = v;
    });
    Object.defineProperty(input, 'value', {
      configurable: true,
      get: () => unirTelefono(select.value, valorNativo.get.call(input)),
      set: (v) => {
        const t = separarTelefono(v);
        select.value = t.iso;
        valorNativo.set.call(input, t.numero);
        pintar();
      },
    });
  }
  $$('input[type="tel"]').forEach(campoTelefono);

  // Link de WhatsApp. Sin código de país se toma como argentino
  // (igual que el Worker): saca el 0 y el 15 y agrega el 549.
  function linkWhatsApp(tel, texto) {
    const s = String(tel || '').trim();
    let d = s.replace(/\D/g, '');
    if (d.length < 8) return '';
    const internacional = conCodigo(s);
    d = d.replace(/^00/, '');
    const link = (n) => `https://wa.me/${n}` + (texto ? `?text=${encodeURIComponent(texto)}` : '');
    if (internacional && !d.startsWith('54')) return link(d);
    if (internacional) d = d.slice(2);
    if (d.length === 11 && d.startsWith('9')) d = d.slice(1); // ya traía el 9 de celular
    d = d.replace(/^0/, '');
    if (d.length === 12) {
      for (const i of [2, 3, 4]) {
        if (d.slice(i, i + 2) === '15') { d = d.slice(0, i) + d.slice(i + 2); break; }
      }
    }
    if (d.length === 10) return link('549' + d);
    return link(internacional ? '54' + d : d);
  }

  // ---------------------------------------------------------------------------
  // Aviso flotante

  let toastTimer;
  // Avisos: ✓ cuando algo salió bien, ! si falló, i para información
  function toast(msg, { error = false, info = false, link = null, ms = 9000 } = {}) {
    const t = $('[data-toast]');
    t.replaceChildren(el('span', { class: 'toast__icono', 'aria-hidden': 'true', text: error ? '!' : (info ? 'i' : '✓') }), el('span', { class: 'toast__texto', text: msg }));
    t.classList.toggle('is-info', info);
    if (link) t.append(el('a', { href: link.href, target: '_blank', rel: 'noopener', text: link.texto }));
    t.classList.toggle('is-error', error);
    t.hidden = false;
    subirToast();
    clearTimeout(toastTimer);
    toastTimer = setTimeout(() => {
      t.hidden = true;
      if (t.hidePopover) try { t.hidePopover(); } catch { /* ya estaba cerrado */ }
    }, link ? ms * 1.6 : ms);
  }

  // El aviso va en la capa de arriba de todo (popover), así se ve aunque haya
  // una ventana abierta. Cada ventana que se abre después lo vuelve a subir.
  function subirToast() {
    const t = $('[data-toast]');
    if (t.hidden || !t.showPopover) return;
    try {
      if (t.matches(':popover-open')) t.hidePopover();
      t.showPopover();
    } catch { /* navegador sin popover: queda como antes */ }
  }
  const abrirModal = HTMLDialogElement.prototype.showModal;
  HTMLDialogElement.prototype.showModal = function showModal() {
    abrirModal.call(this);
    subirToast();
  };

  // ---------------------------------------------------------------------------
  // Sesión y navegación

  function mostrarLogin() {
    $$('[data-vista]').forEach((v) => { v.hidden = v.dataset.vista !== 'login'; });
    $('[data-tabs]').hidden = true;
    $('[data-salir]').hidden = true;
    $('[data-nueva]').hidden = true;
    $('[data-estado-airbnb]').hidden = true;
    $$('dialog[open]').forEach((d) => d.close());
    document.body.classList.add('es-ingreso');
    terminarArranque();
    setTimeout(() => $('#password').focus(), 50);
  }

  // Ver la contraseña mientras se escribe (en el celular es fácil equivocarse)
  $('[data-ver-clave]').addEventListener('click', (e) => {
    const input = $('#password');
    const ver = input.type === 'password';
    input.type = ver ? 'text' : 'password';
    e.currentTarget.setAttribute('aria-label', ver ? 'Ocultar la contraseña' : 'Mostrar la contraseña');
    e.currentTarget.setAttribute('aria-pressed', String(ver));
    input.focus();
  });

  $('[data-login]').addEventListener('submit', async (e) => {
    e.preventDefault();
    const msg = $('[data-login-msg]');
    const btn = e.target.querySelector('button[type="submit"]');
    msg.textContent = '';
    const listo = ocupado(btn, ''); // solo la ruedita
    try {
      await api('POST', '/ingresar', { password: $('#password').value });
    } catch (err) {
      msg.textContent = err.message;
      listo();
      return;
    }
    $('#password').value = '';
    $('#password').type = 'password';
    $('[data-ver-clave]').setAttribute('aria-label', 'Mostrar la contraseña');
    $('[data-ver-clave]').setAttribute('aria-pressed', 'false');
    mostrarArranque();
    try {
      await iniciar();
    } catch (err) {
      mostrarLogin();
      msg.textContent = err.message;
    } finally {
      listo();
    }
  });

  $('[data-salir]').addEventListener('click', async () => {
    await api('POST', '/salir').catch(() => {});
    mostrarLogin();
  });

  async function iniciar() {
    await cargarResumen();
    $('[data-tabs]').hidden = false;
    $('[data-salir]').hidden = false;
    $('[data-nueva]').hidden = false;
    const h = aFecha(hoy());
    estado.mes = `${h.getUTCFullYear()}-${String(h.getUTCMonth() + 1).padStart(2, '0')}-01`;
    estado.anio = h.getUTCFullYear();
    await Promise.all([cargarReservas(), cargarAjustes()]);
    document.body.classList.remove('es-ingreso');
    ruta();
    terminarArranque();
  }

  async function cargarResumen() {
    estado.resumen = await api('GET', '/resumen');
    const r = estado.resumen;
    const badge = $('[data-badge-consultas]');
    badge.textContent = r.consultasNuevas;
    badge.hidden = !r.consultasNuevas;

    const ea = $('[data-estado-airbnb]');
    ea.hidden = false;
    ea.classList.remove('is-warn', 'is-error');
    const textos = {
      en_vivo: 'Airbnb al día',
      copia: 'Airbnb sin respuesta',
      sin_conexion: 'Airbnb sin conexión',
      sin_configurar: 'Airbnb sin conectar',
    };
    ea.textContent = textos[r.airbnb] || '';
    if (r.airbnb === 'copia' || r.airbnb === 'sin_configurar') ea.classList.add('is-warn');
    if (r.airbnb === 'sin_conexion') ea.classList.add('is-error');

    const falta = $('[data-falta]');
    if (r.faltaConfigurar && r.faltaConfigurar.length) {
      falta.replaceChildren(el('strong', { text: 'Falta configurar:' }), el('ul', {}, r.faltaConfigurar.map((f) => el('li', { text: f }))));
      falta.hidden = false;
    } else {
      falta.hidden = true;
    }
  }

  async function cargarReservas(desde) {
    const q = desde ? `?desde=${desde}` : '';
    const data = await api('GET', '/reservas' + q);
    estado.reservas = data.reservas;
    estado.airbnb = data.airbnb;
    estado.cargadoDesde = desde || sumarDias(hoy(), -62);
  }

  async function cargarAjustes() {
    estado.ajustes = await api('GET', '/ajustes');
  }

  const VISTAS = ['calendario', 'reservas', 'consultas', 'mas', 'huespedes', 'numeros', 'ajustes'];
  const EN_MAS = ['mas', 'huespedes', 'numeros', 'ajustes'];

  function ruta() {
    if (!estado.resumen) return;
    let h = decodeURIComponent(location.hash.slice(1)) || 'calendario';
    const m = h.match(/^consulta-(\d+)$/);
    if (m) {
      estado.destacarConsulta = Number(m[1]);
      h = 'consultas';
    }
    // Desde los mails: #reserva-ID abre esa reserva
    const mr = h.match(/^reserva-(\d+)$/);
    if (mr) {
      h = 'calendario';
      history.replaceState(null, '', '#calendario');
      setTimeout(() => abrirReserva(Number(mr[1])), 0);
    }
    if (!VISTAS.includes(h)) h = 'calendario';
    $$('[data-vista]').forEach((v) => { v.hidden = v.dataset.vista !== h; });
    // "Nueva reserva" solo donde se ven las reservas
    $('[data-nueva]').hidden = !['calendario', 'reservas'].includes(h);
    $$('[data-tab]').forEach((a) => {
      if (a.dataset.tab === h || (a.dataset.tab === 'mas' && EN_MAS.includes(h))) a.setAttribute('aria-current', 'page');
      else a.removeAttribute('aria-current');
    });
    const render = { calendario: renderCalendario, reservas: renderReservas, consultas: verConsultas, mas: () => {}, huespedes: verHuespedes, numeros: verNumeros, ajustes: renderAjustes }[h];
    Promise.resolve(render()).catch((err) => toast(err.message, { error: true }));
  }
  window.addEventListener('hashchange', ruta);

  // ---------------------------------------------------------------------------
  // Calendario

  // Todas las estadías (directas y de Airbnb) como eventos del calendario
  // En el calendario va "Laura Gómez +3": el nombre y cuántos vienen con ella
  const acompanantesDe = (personas) => (personas > 1 ? personas - 1 : 0);
  const nombreConMas = (e) => (e.mas ? `${e.nombre} +${e.mas}` : e.nombre);

  function eventos() {
    const out = [];
    for (const r of estado.reservas) {
      if (!ocupa(r)) continue;
      const clase = r.tipo === 'bloqueo' ? 'bloqueo' : (r.estado === 'pendiente' ? 'pendiente' : 'manual');
      const mas = r.tipo === 'bloqueo' ? 0 : acompanantesDe(r.personas);
      out.push({ clase, nombre: nombreDe(r), mas, desde: r.llegada, hasta: r.salida, reserva: r });
    }
    for (const a of estado.airbnb) {
      const nombre = a.reserva ? (a.nombre || 'Airbnb') : 'Bloqueado en Airbnb';
      out.push({ clase: a.reserva ? 'airbnb' : 'bloqueo', nombre, mas: a.reserva ? acompanantesDe(a.personas) : 0, desde: a.desde, hasta: a.hasta, airbnb: a });
    }
    return out;
  }

  // Las que ocupan la noche de ese día
  const eventosDelDia = (dia) => eventos().filter((e) => e.desde <= dia && dia < e.hasta);

  // Las del mes, cada una en un carril (fila) para que las barras sigan
  // derechas de un día al otro. Una que sale y otra que entra el mismo día
  // comparten carril: una termina a la mitad del día y la otra empieza ahí.
  function eventosDelMes(inicio, fin) {
    const evs = eventos()
      .filter((e) => e.desde < fin && e.hasta >= inicio)
      .sort((x, y) => x.desde.localeCompare(y.desde) || x.hasta.localeCompare(y.hasta));
    const carriles = [];
    for (const ev of evs) {
      let c = carriles.findIndex((libreDesde) => libreDesde <= ev.desde);
      if (c === -1) c = carriles.push(ev.hasta) - 1;
      else carriles[c] = ev.hasta;
      ev.carril = c;
    }
    return { evs, carriles: Math.min(carriles.length, 3) };
  }

  // Barras de un día: un carril por fila. El nombre va donde arranca la barra
  // (y al principio de cada semana) y se estira hasta donde llega en esa fila.
  function barrasDelDia(dia, evs, nCarriles, fin) {
    const dow = (aFecha(dia).getUTCDay() + 6) % 7; // 0 = lunes
    const restantes = Math.min(6 - dow, noches(dia, fin) - 1); // días a la derecha en esta fila
    const filas = [];
    for (let c = 0; c < nCarriles; c++) {
      const fila = el('div', { class: 'cal__carril' });
      for (const ev of evs) {
        if (ev.carril !== c || dia < ev.desde || dia > ev.hasta) continue;
        const ini = ev.desde === dia;
        const termina = ev.hasta === dia;
        // En los bordes del calendario la barra no se sale
        const bordes = `${dow === 0 ? ' sin-izq' : ''}${restantes === 0 ? ' sin-der' : ''}`;
        fila.append(el('span', { class: `cal__barra cal__barra--${ev.clase}${ini ? ' is-ini' : ''}${termina ? ' is-fin' : ''}${bordes}` }));
        if (termina || !(ini || dow === 0 || dia.endsWith('-01'))) continue;
        const k = noches(dia, ev.hasta);
        const enEstaFila = k <= restantes;
        const celdas = enEstaFila ? k : restantes + 1;
        const medio = (enEstaFila ? 50 : 0) - (ini ? 50 : 0);
        fila.append(el('span', {
          class: `cal__nombre cal__nombre--${ev.clase}`,
          style: `left: calc(${ini ? 50 : 0}% + 6px); width: calc(${celdas} * (100% + var(--paso)) + ${medio}% - 12px)`,
        }, el('span', { class: 'cal__quien', text: ev.nombre }), ev.mas ? el('span', { class: 'cal__mas', text: `+${ev.mas}` }) : null));
      }
      filas.push(fila);
    }
    return filas;
  }

  async function renderCalendario() {
    const inicio = estado.mes;
    if (inicio < estado.cargadoDesde) {
      $('[data-cal-titulo]').textContent = 'Cargando…';
      await cargarReservas(sumarDias(inicio, -1));
    }

    const d0 = aFecha(inicio);
    $('[data-cal-titulo]').textContent = `${MESES[d0.getUTCMonth()]} ${d0.getUTCFullYear()}`;
    const grid = $('[data-cal]');
    grid.replaceChildren(...['lun', 'mar', 'mié', 'jue', 'vie', 'sáb', 'dom'].map((d) => el('div', { class: 'cal__dow', text: d })));

    const offset = (d0.getUTCDay() + 6) % 7;
    for (let i = 0; i < offset; i++) grid.append(el('div', { class: 'cal__dia is-fuera', 'aria-hidden': 'true' }));

    const h = hoy();
    const d1 = aFecha(inicio);
    d1.setUTCMonth(d1.getUTCMonth() + 1);
    const fin = aTexto(d1);
    const mes = eventosDelMes(inicio, fin);
    for (let dia = inicio; dia < fin; dia = sumarDias(dia, 1)) {
      const evs = eventosDelDia(dia);
      const etiqueta = evs.length ? `${fechaLarga(dia)}: ${evs.map(nombreConMas).join(', ')}` : `${fechaLarga(dia)}: libre`;
      const celda = el('button', {
        type: 'button',
        class: `cal__dia${dia < h ? ' is-pasado' : ''}${dia === h ? ' is-hoy' : ''}`,
        'aria-label': etiqueta,
        onclick: () => clickDia(dia, evs),
      }, el('span', { class: 'cal__num', text: aFecha(dia).getUTCDate() }));
      celda.append(...barrasDelDia(dia, mes.evs, mes.carriles, fin));
      grid.append(celda);
    }
    renderProximos();
  }

  function clickDia(dia, evs) {
    const manual = evs.find((e) => e.reserva);
    if (manual) return abrirReserva(manual.reserva.id);
    const ab = evs.find((e) => e.airbnb);
    if (ab && ab.airbnb.reserva) return abrirAirbnb(ab.airbnb);
    if (ab) return toast(`${ab.airbnb.detalle}: del ${fechaCorta(ab.desde)} al ${fechaCorta(ab.hasta)}. Se maneja desde Airbnb.`, { info: true });
    nuevaReserva({ llegada: dia, salida: sumarDias(dia, 1) });
  }

  $$('[data-mes]').forEach((b) => b.addEventListener('click', () => {
    const d = aFecha(estado.mes);
    d.setUTCMonth(d.getUTCMonth() + Number(b.dataset.mes));
    estado.mes = aTexto(d);
    renderCalendario().catch((err) => toast(err.message, { error: true }));
  }));

  // Lista combinada (directas + Airbnb) para "Próximos movimientos" y "Reservas"
  function estadias() {
    const out = estado.reservas.map((r) => ({ r, desde: r.llegada, hasta: r.salida }));
    for (const a of estado.airbnb) out.push({ a, desde: a.desde, hasta: a.hasta });
    return out.sort((x, y) => x.desde.localeCompare(y.desde));
  }

  function itemEstadia({ r, a }) {
    if (a) {
      const sub = [`${fechaCorta(a.desde)} → ${fechaCorta(a.hasta)}`, plural(noches(a.desde, a.hasta), 'noche', 'noches')];
      if (a.personas) sub.push(plural(a.personas, 'persona', 'personas'));
      if (a.telefono) sub.push(a.telefono);
      else if (a.telefonoFinal) sub.push(`tel. termina en ${a.telefonoFinal}`);
      return el('li', {}, el('button', {
        type: 'button', class: 'item',
        onclick: () => (a.reserva ? abrirAirbnb(a) : toast(`${a.detalle}: se maneja desde Airbnb.`, { info: true })),
      },
      el('div', {},
        el('div', { class: 'item__titulo' }, a.reserva ? (a.nombre || a.detalle) : a.detalle, ' ', el('span', { class: `tag tag--${a.reserva ? 'airbnb' : 'bloqueo'}`, text: 'Airbnb' })),
        el('div', { class: 'item__sub', text: sub.join(', ') })),
      el('span', { class: 'item__flecha', 'aria-hidden': 'true', text: '›' })));
    }
    const tags = [];
    if (r.tipo === 'bloqueo') tags.push(el('span', { class: 'tag tag--bloqueo', text: 'Bloqueo' }));
    if (r.estado === 'pendiente') tags.push(el('span', { class: 'tag tag--pendiente', text: 'Pendiente' }));
    if (r.estado === 'cancelada') tags.push(el('span', { class: 'tag tag--cancelada', text: 'Cancelada' }));
    const sub = [`${fechaCorta(r.llegada)} → ${fechaCorta(r.salida)}`, plural(noches(r.llegada, r.salida), 'noche', 'noches')];
    if (r.personas) sub.push(plural(r.personas, 'persona', 'personas'));
    const falta = pendienteDe(r);
    return el('li', {}, el('button', { type: 'button', class: 'item', onclick: () => abrirReserva(r.id) },
      el('div', {},
        el('div', { class: 'item__titulo' }, nombreDe(r), ' ', tags),
        el('div', { class: 'item__sub', text: sub.join(', ') }),
        falta ? el('div', { class: `item__falta item__falta--${falta.tono}`, text: falta.texto }) : null),
      el('span', { class: 'item__flecha', 'aria-hidden': 'true', text: '›' })));
  }

  // Lo que falta de una reserva, para verlo en la lista sin abrirla (lo
  // mismo que dice arriba de su ficha, en pocas palabras)
  function pendienteDe(r) {
    if (r.tipo !== 'reserva' || r.estado === 'cancelada') return null;
    const falta = r.precio ? saldo(r) : 0;
    if (r.salida <= hoy()) return falta > 0 ? { tono: 'alerta', texto: `Falta cobrar ${pesos(falta)}` } : null;
    if (r.estado === 'pendiente') {
      if (r.linkEstado === 'comprobante') return { tono: 'accion', texto: 'Subió el comprobante: revisalo' };
      if (r.cobrado > 0) return { tono: 'accion', texto: `Pagó ${pesos(r.cobrado)}: falta confirmarla` };
      if (r.linkEstado === 'completado') return { tono: 'accion', texto: 'Completó sus datos: falta la seña' };
      if (r.linkEstado === 'enviado') return { tono: 'espera', texto: 'Esperando que complete el link' };
      return { tono: 'accion', texto: 'Falta pedirle los datos y la seña' };
    }
    if (!r.precio) return { tono: 'espera', texto: 'Falta cargar el precio' };
    if (falta > 0) return { tono: 'alerta', texto: r.cobrado ? `Falta el saldo: ${pesos(falta)}` : `Sin pagos: falta ${pesos(falta)}` };
    return { tono: 'ok', texto: 'Pagada' };
  }

  function renderProximos() {
    const h = hoy();
    const lista = estadias().filter(({ r, hasta }) => hasta >= h && (!r || ocupa(r))).slice(0, 8);
    const ul = $('[data-proximos]');
    ul.replaceChildren(...lista.map(itemEstadia));
    if (!lista.length) ul.append(el('li', { class: 'vacio', text: 'No hay reservas próximas.' }));
  }

  // ---------------------------------------------------------------------------
  // Lista de reservas

  async function renderReservas() {
    if (estado.filtroReservas !== 'proximas' && estado.cargadoDesde > '2000-01-01') {
      $('[data-lista-reservas]').replaceChildren(el('li', {}, cargando()));
      await cargarReservas('2000-01-01');
    }
    const h = hoy();
    let lista = estadias();
    if (estado.filtroReservas === 'proximas') lista = lista.filter(({ r, hasta }) => hasta >= h && (!r || ocupa(r)));
    if (estado.filtroReservas === 'pasadas') lista = lista.filter(({ r, hasta }) => hasta < h && (!r || ocupa(r))).reverse();
    if (estado.filtroReservas === 'canceladas') lista = lista.filter(({ r }) => r && !ocupa(r)).reverse();
    lista = filtrarPorTipo(lista);
    const ul = $('[data-lista-reservas]');
    ul.replaceChildren(...lista.map(itemEstadia));
    if (!lista.length) ul.append(el('li', { class: 'vacio', text: 'No hay reservas para mostrar.' }));
  }

  // Por tipo, según la etiqueta de cada una (las confirmadas no llevan). Solo
  // se ofrecen los tipos que hay en la lista, con cuántas son
  const TIPOS_RESERVA = [['pendiente', 'Pendientes'], ['confirmada', 'Confirmadas'], ['airbnb', 'Airbnb'], ['bloqueo', 'Bloqueos'], ['cancelada', 'Canceladas']];
  const tipoDe = ({ r, a }) => (a ? 'airbnb' : r.estado === 'cancelada' ? 'cancelada' : r.tipo === 'bloqueo' ? 'bloqueo' : r.estado);
  function filtrarPorTipo(lista) {
    const cuantas = new Map();
    for (const x of lista) cuantas.set(tipoDe(x), (cuantas.get(tipoDe(x)) || 0) + 1);
    const hay = TIPOS_RESERVA.filter(([t]) => cuantas.has(t));
    if (!cuantas.has(estado.tipoReservas)) estado.tipoReservas = 'todas';
    $('[data-tipo-caja]').hidden = hay.length < 2;
    const sel = $('[data-tipo-reservas]');
    sel.replaceChildren(...[['todas', 'Todas', lista.length], ...hay.map(([t, texto]) => [t, texto, cuantas.get(t)])].map(([t, texto, n]) =>
      el('option', { value: t, text: `${texto} (${n})` })));
    sel.value = estado.tipoReservas;
    return estado.tipoReservas === 'todas' ? lista : lista.filter((x) => tipoDe(x) === estado.tipoReservas);
  }
  $('[data-tipo-reservas]').addEventListener('change', (e) => {
    estado.tipoReservas = e.target.value;
    renderReservas().catch((err) => toast(err.message, { error: true }));
  });

  $('[data-filtro-reservas]').addEventListener('click', (e) => {
    const b = e.target.closest('button');
    if (!b) return;
    estado.filtroReservas = b.dataset.filtro;
    $$('button', e.currentTarget).forEach((x) => x.setAttribute('aria-pressed', String(x === b)));
    renderReservas().catch((err) => toast(err.message, { error: true }));
  });

  // ---------------------------------------------------------------------------
  // Consultas

  async function verConsultas() {
    if (!estado.consultas.length) $('[data-lista-consultas]').replaceChildren(cargando());
    const data = await api('GET', '/consultas');
    estado.consultas = data.consultas;
    if (estado.destacarConsulta) {
      const c = estado.consultas.find((x) => x.id === estado.destacarConsulta);
      if (c) {
        estado.filtroConsultas = c.estado;
        $$('[data-filtro-consultas] button').forEach((x) => x.setAttribute('aria-pressed', String(x.dataset.filtro === c.estado)));
      }
    }
    renderConsultas();
  }

  function disponibilidadConsulta(c) {
    if (!c.llegada || !c.salida) return null;
    const choques = [];
    for (const r of estado.reservas) if (ocupa(r) && sePisan(c.llegada, c.salida, r.llegada, r.salida)) choques.push(nombreDe(r));
    for (const a of estado.airbnb) if (sePisan(c.llegada, c.salida, a.desde, a.hasta)) choques.push(tituloAirbnb(a));
    return choques;
  }

  function renderConsultas() {
    const cont = $('[data-lista-consultas]');
    const lista = estado.consultas.filter((c) => c.estado === estado.filtroConsultas);
    cont.replaceChildren();
    if (!lista.length) {
      const textos = { nueva: 'No hay consultas sin responder.', convertida: 'Todavía no agendaste consultas.', archivada: 'No hay consultas archivadas.' };
      cont.append(el('p', { class: 'vacio', text: textos[estado.filtroConsultas] }));
      return;
    }
    const caja = el('div', { class: 'renglones' });
    cont.append(caja);
    for (const c of lista) {
      const fila = (k, ...v) => el('div', {}, el('dt', { text: k }), el('dd', {}, ...v));
      const nada = () => el('span', { class: 'dato__falta', text: 'No lo dijo' });
      const datos = [
        fila('Fechas', c.llegada
          ? `${fechaCorta(c.llegada)} → ${c.salida ? fechaCorta(c.salida) : '?'}${c.salida ? ` (${plural(noches(c.llegada, c.salida), 'noche', 'noches')})` : ''}`
          : nada()),
        fila('Personas', c.personas ? String(c.personas) : nada()),
        fila('Teléfono', c.telefono ? el('a', { href: `tel:${c.telefono.replace(/[^\d+]/g, '')}`, text: c.telefono }) : nada()),
        fila('Mail', c.email ? el('a', { href: `mailto:${c.email}?subject=${encodeURIComponent('Tu consulta en Magatia')}`, text: c.email }) : nada()),
      ];
      if (c.mensaje) datos.push(fila('Mensaje', el('span', { class: 'consulta__msg', text: c.mensaje })));
      datos.push(fila('Llegó', cuando(c.creada)));

      const disp = disponibilidadConsulta(c);
      let dispEl = null;
      if (disp && c.estado === 'nueva') {
        dispEl = disp.length
          ? el('p', { class: 'aviso aviso--error small', text: `Ojo: esas fechas ya están ocupadas (${disp.join(', ')}).` })
          : el('p', { class: 'consulta__libre', text: 'Esas fechas están libres.' });
      }

      const acciones = el('div', { class: 'acciones' });
      if (c.estado === 'nueva') {
        acciones.append(
          el('button', { type: 'button', class: 'btn btn--gold btn--sm', text: 'Confirmar reserva', onclick: () => desdeConsulta(c, 'confirmada') }),
          el('button', { type: 'button', class: 'btn btn--line btn--sm', text: 'Dejar pendiente', onclick: () => desdeConsulta(c, 'pendiente') }),
        );
        const wa = linkWhatsApp(c.telefono, `Hola ${primerNombre(c.nombre)}! Te escribo de Magatia por tu consulta${c.llegada ? ` para el ${fechaLarga(c.llegada)}` : ''}.`);
        if (wa) acciones.append(el('a', { class: 'btn btn--wa btn--sm', href: wa, target: '_blank', rel: 'noopener', text: 'WhatsApp' }));
        acciones.append(el('button', { type: 'button', class: 'btn btn--line btn--sm', text: 'Archivar', onclick: () => archivarConsulta(c, false) }));
      } else if (c.estado === 'convertida' && c.reservaId) {
        acciones.append(el('button', { type: 'button', class: 'btn btn--line btn--sm', text: 'Ver reserva', onclick: () => abrirReserva(c.reservaId) }));
      } else if (c.estado === 'archivada') {
        acciones.append(el('button', { type: 'button', class: 'btn btn--line btn--sm', text: 'Volver a sin responder', onclick: () => archivarConsulta(c, true) }));
      }

      const sub = [];
      if (c.llegada) sub.push(`${fechaCorta(c.llegada)}${c.salida ? ` → ${fechaCorta(c.salida)}` : ''}`);
      if (c.personas) sub.push(plural(c.personas, 'persona', 'personas'));
      const art = el('details', { class: 'renglon consulta', name: 'consultas', id: `consulta-${c.id}`, open: c.id === estado.destacarConsulta },
        el('summary', {},
          el('span', { class: 'renglon__txt' }, c.nombre, el('small', { text: sub.join(', ') || 'Sin fechas' })),
          el('span', { class: 'renglon__valor', text: haceCuanto(c.creada) })),
        el('div', { class: 'renglon__cuerpo' },
          el('dl', { class: 'datos consulta__datos' }, datos),
          dispEl,
          acciones));
      caja.append(art);
    }
    if (estado.destacarConsulta) {
      const d = document.getElementById(`consulta-${estado.destacarConsulta}`);
      if (d) d.scrollIntoView({ block: 'center' });
      estado.destacarConsulta = null;
    }
  }

  $('[data-filtro-consultas]').addEventListener('click', (e) => {
    const b = e.target.closest('button');
    if (!b) return;
    estado.filtroConsultas = b.dataset.filtro;
    $$('button', e.currentTarget).forEach((x) => x.setAttribute('aria-pressed', String(x === b)));
    renderConsultas();
  });

  async function archivarConsulta(c, restaurar) {
    try {
      await api('POST', `/consultas/${c.id}/archivar`, { restaurar });
      toast(restaurar ? 'La consulta volvió a sin responder.' : 'Consulta archivada.');
      await Promise.all([verConsultas(), cargarResumen()]);
    } catch (err) {
      toast(err.message, { error: true });
    }
  }

  function desdeConsulta(c, estadoReserva) {
    nuevaReserva({
      consultaId: c.id,
      estado: estadoReserva,
      llegada: c.llegada,
      salida: c.salida,
      personas: c.personas,
      huesped: { nombre: c.nombre, email: c.email, telefono: c.telefono },
      nota: c.mensaje ? `Consulta web: ${c.mensaje}` : '',
    });
  }

  const primerNombre = (n) => String(n || '').trim().split(/\s+/)[0] || '';

  // ---------------------------------------------------------------------------
  // Editor de reservas

  const dlg = $('[data-dialogo-reserva]');
  const form = $('[data-form-reserva]');
  const campo = (n) => form.elements[n];

  function setTipo(tipo) {
    estado.tipo = tipo;
    $$('[data-tipo]', dlg).forEach((b) => b.setAttribute('aria-pressed', String(b.dataset.tipo === tipo)));
    $$('[data-solo-reserva]', dlg).forEach((x) => { x.hidden = tipo !== 'reserva'; });
    $$('[data-solo-bloqueo]', dlg).forEach((x) => { x.hidden = tipo !== 'bloqueo'; });
    const ex = estado.editando;
    $('[data-dr-titulo]').textContent = ex
      ? (tipo === 'bloqueo' ? 'Bloqueo de fechas' : 'Editar reserva')
      : (tipo === 'bloqueo' ? 'Bloquear fechas' : 'Nueva reserva');
    actualizarAvisoMail();
    aplicarCarga();
    irAPaso(Math.min(estado.paso || 1, totalPasos()));
  }
  $$('[data-tipo]', dlg).forEach((b) => b.addEventListener('click', () => setTipo(b.dataset.tipo)));

  // Una reserva nueva se carga de a un paso: las fechas, quién viene y el
  // precio. Al corregir una que ya existe se ve todo junto.
  function totalPasos() {
    return estado.editando || estado.tipo === 'bloqueo' ? 1 : 3;
  }

  function irAPaso(n) {
    estado.paso = n;
    const todo = !!estado.editando;
    const total = totalPasos();
    $$('[data-paso]', dlg).forEach((x) => { x.hidden = !todo && Number(x.dataset.paso) !== n; });
    const pn = $('[data-paso-n]');
    pn.hidden = total === 1;
    pn.textContent = `Paso ${n} de ${total}`;
    $('[data-atras]').hidden = todo || n === 1;
    let txt = 'Siguiente';
    if (todo) txt = 'Guardar cambios';
    else if (n === total) txt = estado.tipo === 'bloqueo' ? 'Bloquear fechas' : 'Guardar reserva';
    $('[data-guardar]').textContent = txt;
    $('[data-error-reserva]').hidden = true;
    $('[data-choques]').hidden = true;
    actualizarAvisoMail();
    dlg.scrollTop = 0;
    $('.hoja__body', dlg).scrollTop = 0;
  }

  // Revisa lo que hace falta antes de pasar al siguiente paso (o de guardar)
  function pasoCompleto(n) {
    const err = $('[data-error-reserva]');
    err.hidden = true;
    const todo = !!estado.editando;
    const mal = (txt, c) => {
      err.textContent = txt;
      err.hidden = false;
      if (c) c.focus();
      return false;
    };
    if (todo || n === 1) {
      if (!campo('llegada').value || !campo('salida').value) return mal('Elegí el día que llega y el día que se va.', campo('llegada'));
      if (campo('salida').value <= campo('llegada').value) return mal('El día que se va tiene que ser después del día que llega.', campo('salida'));
    }
    if ((todo || n === 2) && estado.tipo === 'reserva') {
      filaR.leer();
      const problema = cargaHuesped()
        ? (estado.persona.nombre ? '' : 'Escribí el nombre del huésped.')
        : problemaPersona(estado.persona, 'del huésped', { docOpcional: true, sexoObligatorio: false });
      if (problema) return mal(problema, filaR.nombre.closest('.campo').hidden ? null : filaR.nombre);
      if (!Number(campo('personas').value)) return mal('Elegí cuántas personas vienen.', campo('personas'));
    }
    return true;
  }

  $('[data-atras]').addEventListener('click', () => irAPaso(Math.max(1, estado.paso - 1)));
  $('[data-cambiar-fechas]').addEventListener('click', () => {
    $('[data-choques]').hidden = true;
    irAPaso(1);
    campo('llegada').focus();
  });

  function limpiarEditor() {
    form.reset();
    estado.forzar = false;
    estado.huespedId = 0;
    estado.consultaId = 0;
    pintarPersonaR({});
    $('[data-choques]').hidden = true;
    $('[data-error-reserva]').hidden = true;
    $('[data-sugerencias]').hidden = true;
    $('[data-ficha-ayuda]').hidden = true;
    $('[data-ficha-extra]').open = false;
  }

  // El huésped de la reserva: los mismos campos que en el link
  let filaR = null;
  function pintarPersonaR(h) {
    estado.persona = { nombre: h.nombre || '', dni: h.dni || '', nacionalidad: h.nacionalidad || 'AR', tipoDoc: h.tipoDoc || '', sexo: h.sexo || '', verificado: !!h.verificado, nacimiento: h.nacimiento || '' };
    filaR = campoPersona(estado.persona, { id: 'r', docOpcional: true, alCambiarDoc: yaVino, conNombre: [$('[data-sugerencias]')] });
    filaR.nombre.addEventListener('input', sugerirFichas);
    $('[data-r-persona]').replaceChildren(filaR.caja);
    aplicarCarga();
  }

  // ¿Quién carga los datos? Si los carga el huésped, acá va solo su nombre y
  // su teléfono, y al guardar se arma el link
  const cargaHuesped = () => !estado.editando && estado.tipo === 'reserva' && campo('carga').value === 'huesped';
  function aplicarCarga() {
    const huesped = cargaHuesped();
    if (filaR) filaR.soloNombre(huesped);
    $$('[data-carga-yo]', dlg).forEach((x) => { x.hidden = huesped; });
  }
  $$('[name=carga]', dlg).forEach((x) => x.addEventListener('change', aplicarCarga));

  // ¿Ya vino antes con ese documento? Entonces es su misma ficha: se
  // completan los datos que falten
  async function yaVino(p) {
    const ayuda = $('[data-ficha-ayuda]');
    if (estado.huespedId || estado.editando) return;
    ayuda.hidden = true;
    if (!p.dni || (esAR(p) && !dniValido(p.dni))) return;
    try {
      const ex = await api('GET', `/expediente?clave=${encodeURIComponent(claveDe(p))}`);
      const x = ex.persona;
      for (const k of ['email', 'telefono']) if (!campo(k).value && x[k]) campo(k).value = x[k];
      if (!p.nombre) filaR.ponerNombre(x.nombre);
      ayuda.textContent = `★ Ya la conocemos: ${x.nombre}${x.veces ? `, vino ${vecesTexto(x.veces)}` : ''}. Esta reserva se suma a su ficha.`;
      ayuda.hidden = false;
      actualizarAvisoMail();
    } catch { /* no vino nunca */ }
  }

  function llenarHuesped(h) {
    campo('email').value = h.email || '';
    campo('telefono').value = h.telefono || '';
    campo('patente').value = h.patente || '';
    campo('notasHuesped').value = h.notas || '';
    estado.huespedId = h.id || 0;
    pintarPersonaR(h);
    const ayuda = $('[data-ficha-ayuda]');
    if (h.id) {
      ayuda.replaceChildren(
        `Ficha de ${h.nombre}${h.estadias ? ` (${plural(h.estadias, 'estadía', 'estadías')})` : ''}. Si cambiás sus datos se actualiza la ficha. `,
        el('a', { href: '#', text: 'Es otra persona', onclick: (e) => { e.preventDefault(); estado.huespedId = 0; ayuda.hidden = true; } }));
      ayuda.hidden = false;
      if (h.patente || h.notas) $('[data-ficha-extra]').open = true;
    }
  }

  function nuevaReserva(pre = {}) {
    estado.editando = null;
    limpiarEditor();
    estado.consultaId = pre.consultaId || 0;
    campo('llegada').value = pre.llegada || '';
    campo('salida').value = pre.salida || '';
    campo('estado').value = pre.estado || 'pendiente';
    campo('personas').value = String(pre.personas || 0);
    campo('nota').value = pre.nota || '';
    if (pre.huesped) llenarHuesped(pre.huesped);
    estado.volverAFicha = 0;
    mostrarSoloNueva(true);
    $('[data-eliminar]').hidden = true;
    estado.paso = 1;
    setTipo(pre.tipo || 'reserva');
    actualizarNoches();
    dlg.showModal();
  }

  // Formulario para corregir los datos de una reserva o un bloqueo. Al
  // guardar o cerrar se vuelve a la ficha de la reserva.
  function editarReserva(r, { volver = false } = {}) {
    estado.editando = r;
    limpiarEditor();
    estado.volverAFicha = volver ? r.id : 0;
    campo('llegada').value = r.llegada;
    campo('salida').value = r.salida;
    campo('estado').value = r.estado;
    campo('personas').value = String(r.personas || 0);
    campo('precio').value = r.precio || '';
    campo('nota').value = r.nota || '';
    campo('titulo').value = r.titulo || '';
    if (r.huesped) llenarHuesped(r.huesped);
    $('[data-ficha-ayuda]').hidden = true;
    mostrarSoloNueva(false);
    $('[data-eliminar]').hidden = false;
    estado.paso = 1;
    setTipo(r.tipo);
    actualizarNoches();
    if (!dlg.open) dlg.showModal();
  }

  function mostrarSoloNueva(nueva) {
    $$('[data-solo-nueva]', dlg).forEach((x) => { x.hidden = !nueva; });
  }

  // Al cerrar el formulario, si vino de una ficha (o se acaba de crear la
  // reserva), se abre la ficha
  dlg.addEventListener('close', () => {
    const id = estado.volverAFicha;
    const link = estado.pedirLink;
    estado.volverAFicha = 0;
    estado.pedirLink = false;
    // Si los datos los carga el huésped, se abre directamente el link
    if (id) abrirReserva(id).then(() => { if (link && ficha && ficha.r.id === id) abrirLink(); });
  });

  $$('[data-cerrar]').forEach((b) => b.addEventListener('click', () => b.closest('dialog').close()));
  $('[data-nueva]').addEventListener('click', () => nuevaReserva());

  function actualizarNoches() {
    const n = noches(campo('llegada').value, campo('salida').value);
    const p = $('[data-noches]');
    if (!n) { p.textContent = ''; return; }
    let txt = plural(n, 'noche', 'noches');
    const min = minimoPara(campo('llegada').value);
    if (estado.tipo === 'reserva' && n < min) txt += `. Ojo: el mínimo para esa fecha es de ${plural(min, 'noche', 'noches')} (podés guardarla igual).`;
    p.textContent = txt;
  }

  function minimoPara(llegada) {
    const a = estado.ajustes;
    if (!a) return 1;
    let min = a.minimoNoches || 1;
    for (const r of a.reglas || []) if (llegada >= r.desde && llegada <= r.hasta && r.noches > min) min = r.noches;
    return min;
  }

  campo('llegada').addEventListener('change', () => {
    const l = campo('llegada').value;
    if (l && (!campo('salida').value || campo('salida').value <= l)) campo('salida').value = sumarDias(l, Math.max(minimoPara(l), 1));
    actualizarNoches();
  });
  campo('salida').addEventListener('change', actualizarNoches);

  // Qué pasa si se guarda ya confirmada
  function actualizarAvisoMail() {
    const email = campo('email').value.trim();
    $('[data-confirmada-texto]').textContent = email
      ? `Le mandamos la confirmación a ${email}.`
      : 'No tiene mail: después avisale por WhatsApp.';
  }
  campo('email').addEventListener('input', actualizarAvisoMail);

  // Sugerencias de fichas existentes al escribir el nombre
  let buscarTimer;
  function sugerirFichas() {
    clearTimeout(buscarTimer);
    const q = filaR.nombre.value.trim();
    const ul = $('[data-sugerencias]');
    if (q.length < 2 || estado.editando) { ul.hidden = true; return; }
    buscarTimer = setTimeout(async () => {
      try {
        const { huespedes } = await api('GET', `/huespedes?q=${encodeURIComponent(q)}`);
        const lista = huespedes.slice(0, 6);
        ul.replaceChildren(...lista.map((h) => el('li', {}, el('button', {
          type: 'button',
          onclick: () => { llenarHuesped(h); ul.hidden = true; actualizarAvisoMail(); },
        }, el('b', { text: h.nombre }), el('span', { class: 'small muted', text: [h.email, h.telefono, h.estadias ? plural(h.estadias, 'estadía', 'estadías') : ''].filter(Boolean).map((x) => ` ${x}`).join(',') })))));
        ul.hidden = !lista.length;
      } catch { ul.hidden = true; }
    }, 250);
  }

  function datosReserva() {
    const tipo = estado.tipo;
    const body = {
      tipo,
      // El estado solo se elige al crearla; después se cambia desde la reserva
      estado: tipo === 'bloqueo' ? 'confirmada' : (estado.editando ? estado.editando.estado : campo('estado').value),
      llegada: campo('llegada').value,
      salida: campo('salida').value,
      nota: campo('nota').value,
      consultaId: estado.consultaId || undefined,
      forzar: estado.forzar,
    };
    if (tipo === 'bloqueo') {
      body.titulo = campo('titulo').value;
      if (estado.editando && estado.editando.estado === 'cancelada') body.estado = 'cancelada';
    } else {
      body.personas = Number(campo('personas').value) || 0;
      body.precio = Math.round(Number(campo('precio').value) || 0);
      filaR.leer();
      const p = estado.persona;
      body.huesped = {
        id: estado.huespedId || undefined,
        nombre: p.nombre,
        email: campo('email').value,
        telefono: campo('telefono').value,
        dni: p.dni,
        patente: campo('patente').value,
        notas: campo('notasHuesped').value,
        nacionalidad: p.nacionalidad,
        tipoDoc: p.tipoDoc,
        sexo: p.sexo,
      };
    }
    return body;
  }

  form.addEventListener('submit', async (e) => {
    e.preventDefault();
    // Si se acaba de escribir un documento, primero se termina de buscar
    if (estado.tipo === 'reserva' && (estado.paso === 2 || estado.editando) && !cargaHuesped()) await filaR.listo();
    if (!pasoCompleto(estado.paso)) return;
    // Antes de seguir, avisa si esas fechas ya están ocupadas
    if (!estado.editando && estado.paso === 1 && !estado.forzar) {
      const ch = disponibilidadConsulta({ llegada: campo('llegada').value, salida: campo('salida').value }) || [];
      if (ch.length) {
        $('[data-choques-lista]').replaceChildren(...ch.map((x) => el('li', { text: x })));
        $('[data-forzar]').textContent = 'Seguir igual';
        $('[data-choques]').hidden = false;
        return;
      }
    }
    if (estado.paso < totalPasos()) {
      irAPaso(estado.paso + 1);
      if (estado.paso === 2 && !estado.persona.nombre) setTimeout(() => filaR.foco(), 50);
      return;
    }
    await guardarReserva();
  });

  async function guardarReserva() {
    const err = $('[data-error-reserva]');
    err.hidden = true;
    $('[data-choques]').hidden = true;
    if (!estado.editando) {
      for (let n = 1; n <= totalPasos(); n++) {
        if (!pasoCompleto(n)) { const msg = err.textContent; irAPaso(n); err.textContent = msg; err.hidden = false; return; }
      }
    }
    const btn = $('[data-guardar]');
    const listo = ocupado(btn, 'Guardando…');
    try {
      const ex = estado.editando;
      const pedirLink = cargaHuesped();
      const res = ex ? await api('PUT', `/reservas/${ex.id}`, datosReserva()) : await api('POST', '/reservas', datosReserva());
      estado.volverAFicha = res.reserva.tipo === 'reserva' ? res.reserva.id : 0;
      estado.pedirLink = pedirLink && res.reserva.tipo === 'reserva';
      dlg.close();
      let base = ex ? 'Cambios guardados.' : (estado.tipo === 'bloqueo' ? 'Fechas bloqueadas.' : 'Reserva guardada.');
      const ahora = res.reserva.estado;
      if (res.reserva.tipo === 'reserva' && (!ex || ex.estado !== ahora)) {
        if (ahora === 'confirmada') base = 'Reserva confirmada.';
        if (ahora === 'cancelada') base = 'Reserva cancelada.';
      }
      avisarResultado(res, base);
      const eraConsulta = estado.consultaId;
      await Promise.all([cargarReservas(estado.cargadoDesde), cargarResumen()]);
      if (eraConsulta) location.hash = '#calendario';
      ruta();
    } catch (e2) {
      if (e2.status === 409 && e2.data && e2.data.choques) {
        $('[data-choques-lista]').replaceChildren(...e2.data.choques.map((c) =>
          el('li', { text: `${c.nombre} (${c.origen === 'airbnb' ? 'Airbnb' : 'directa'}), del ${fechaCorta(c.llegada)} al ${fechaCorta(c.salida)}` })));
        $('[data-forzar]').textContent = 'Guardar igual';
        $('[data-choques]').hidden = false;
        $('[data-choques]').scrollIntoView({ block: 'nearest' });
      } else {
        err.textContent = e2.message;
        err.hidden = false;
      }
    } finally {
      listo();
      estado.forzar = false;
    }
  }

  $('[data-forzar]').addEventListener('click', () => {
    estado.forzar = true;
    if (!estado.editando && estado.paso < totalPasos()) irAPaso(estado.paso + 1);
    else guardarReserva();
  });
  // Si cambian las fechas, se vuelven a revisar
  ['llegada', 'salida'].forEach((n) => campo(n).addEventListener('change', () => { estado.forzar = false; }));

  // Mensaje según lo que pasó con el mail al huésped
  function avisarResultado(res, base) {
    const r = res.reserva;
    const tel = r.huesped && r.huesped.telefono;
    if (res.mail === 'enviado') return toast(`${base} Le mandamos el mail a ${r.huesped.email}.`);
    if (res.mail === 'sin_mail' || res.mail === 'error') {
      const wa = tel ? linkWhatsApp(tel, mensajeWhatsApp(r, r.estado === 'cancelada' ? 'cancelacion' : 'confirmacion')) : '';
      const msg = res.mail === 'error' ? `${base} ${res.mailError}` : `${base} No tiene mail cargado.`;
      return toast(msg, { error: res.mail === 'error', link: wa ? { href: wa, texto: 'Avisar por WhatsApp' } : null });
    }
    toast(base);
  }

  $('[data-eliminar]').addEventListener('click', async () => {
    const r = estado.editando;
    if (!r) return;
    const msg = r.tipo === 'reserva' && r.estado === 'confirmada'
      ? '¿Eliminar esta reserva sin avisarle al huésped?\n\nUsalo solo para errores de carga. Para cancelarla y avisarle, cambiá el estado a Cancelada.'
      : '¿Eliminar definitivamente?';
    if (!confirm(msg)) return;
    try {
      await api('DELETE', `/reservas/${r.id}`);
      estado.volverAFicha = 0;
      dlg.close();
      toast('Eliminada.');
      await Promise.all([cargarReservas(estado.cargadoDesde), cargarResumen()]);
      ruta();
    } catch (err) {
      toast(err.message, { error: true });
    }
  });

  // ---------------------------------------------------------------------------
  // Ficha de la reserva: arriba qué hacer ahora y abajo todo separado en
  // pestañas (huésped, pagos, mensajes, historial).

  // "2 dic a las 13:17" (y el año si no es este)
  // "hoy 06:02", "ayer" o "5 dic": cuándo llegó algo, en pocas letras
  function haceCuanto(rfc) {
    const d = new Date(rfc);
    if (isNaN(d)) return '';
    const dia = (x) => x.toLocaleDateString('en-CA');
    const ayer = new Date(Date.now() - 864e5);
    if (dia(d) === dia(new Date())) return `hoy ${d.toLocaleTimeString('es-AR', { hour: '2-digit', minute: '2-digit', hour12: false })}`;
    if (dia(d) === dia(ayer)) return 'ayer';
    return `${d.getDate()} ${MESES_CORTOS[d.getMonth()]}`;
  }

  function cuando(rfc) {
    const d = new Date(rfc);
    if (isNaN(d)) return '';
    const anio = d.getFullYear() !== new Date().getFullYear() ? ` de ${d.getFullYear()}` : '';
    const hora = d.toLocaleTimeString('es-AR', { hour: '2-digit', minute: '2-digit', hour12: false });
    return `${d.getDate()} ${MESES_CORTOS[d.getMonth()]}${anio} a las ${hora}`;
  }

  const dlgF = $('[data-dialogo-ficha]');
  let ficha = null;      // { r: reserva, d: lo que devuelve GET /reservas/{id} }
  let solapa = null;     // sección de la ficha que está abierta

  const METODOS = { efectivo: 'Efectivo', transferencia: 'Transferencia', mercadopago: 'Mercado Pago', otro: 'Otro' };
  const ESTADOS = { pendiente: 'Pendiente', confirmada: 'Confirmada', cancelada: 'Cancelada' };
  const DIAS_CORTOS = ['dom', 'lun', 'mar', 'mié', 'jue', 'vie', 'sáb'];
  const redondearMil = (n) => Math.round(n / 1000) * 1000;

  function fechaMedia(s) {
    const d = aFecha(s);
    const anio = d.getUTCFullYear() !== aFecha(hoy()).getUTCFullYear() ? ` ${d.getUTCFullYear()}` : '';
    return `${DIAS_CORTOS[d.getUTCDay()]} ${d.getUTCDate()} ${MESES_CORTOS[d.getUTCMonth()]}${anio}`;
  }
  function cuandoLlega(r) {
    const dias = noches(hoy(), r.llegada);
    if (r.llegada === hoy()) return 'hoy';
    return dias === 1 ? 'mañana' : `en ${dias} días`;
  }

  // Abre una reserva: las directas en su ficha, los bloqueos en el formulario
  async function abrirReserva(id, { ver } = {}) {
    const recien = !dlgF.open;
    // Mientras llegan los datos se ve solo "Cargando…" (si es otra reserva)
    if (recien || !ficha || ficha.r.id !== id) fichaCargando(id);
    if (recien) dlgF.showModal();
    let data;
    try {
      data = await api('GET', `/reservas/${id}`);
    } catch (err) {
      dlgF.classList.remove('is-cargando');
      if (recien) dlgF.close();
      return toast(err.message, { error: true });
    }
    const r = data.reserva;
    if (r.tipo === 'bloqueo') {
      if (recien) dlgF.close();
      return editarReserva(r);
    }
    if (recien || (ficha && ficha.r.id !== r.id)) solapa = null;
    if (ver) solapa = ver;
    ficha = { r, d: data };
    renderFicha();
    dlgF.classList.remove('is-cargando');
    if (!dlgF.open) dlgF.showModal();
  }

  // La ficha vacía con "Cargando…" mientras llegan los datos
  function fichaCargando(id) {
    // El nombre ya se sabe por la lista; el resto se ve cuando llega
    const r = (estado.reservas || []).find((x) => x.id === id);
    $('[data-f-nombre]').textContent = r ? nombreDe(r) : '';
    $('[data-f-cargando]').replaceChildren(cargando('Cargando la reserva…'));
    dlgF.classList.add('is-cargando');
    $('[data-f-estado]').className = 'estado';
    $('[data-f-estado]').textContent = '';
    $('[data-f-llega]').replaceChildren('—');
    $('[data-f-sale]').replaceChildren('—');
    $('[data-f-datos]').textContent = '';
    $('[data-f-vuelve]').hidden = true;
    $('[data-f-ahora]').className = '';
    $('[data-f-ahora]').replaceChildren();
    $$('[data-panel]').forEach((x) => x.replaceChildren());
    $$('[data-valor]', dlgF).forEach((x) => { x.textContent = ''; });
    $$('[data-seccion]', dlgF).forEach((x) => { x.open = false; });
    $('[data-f-historial]').replaceChildren();
  }

  // Vuelve a leer la reserva abierta y actualiza el calendario y las listas
  async function refrescar(ver) {
    if (ficha) await abrirReserva(ficha.r.id, { ver });
    cargarReservas(estado.cargadoDesde).then(ruta).catch(() => {});
  }

  function infoFicha() {
    const { r, d } = ficha;
    const invs = d.invitaciones || [];
    const usados = new Set((r.pagos || []).map((p) => p.invitacionId).filter(Boolean));
    return {
      inv: invs.find((i) => !i.anulada) || null,
      conDatos: invs.find((i) => i.completada) || null,
      sueltos: invs.filter((i) => i.comprobanteSubido && !usados.has(i.id)), // comprobantes sin pago registrado
      sena: senaDe(r, invs),
    };
  }

  // La seña: la que se pidió en el link o, si no, el porcentaje de Ajustes
  function senaDe(r, invs) {
    const conSena = invs.find((i) => i.sena > 0);
    if (conSena) return conSena.sena;
    const pct = (estado.ajustes && estado.ajustes.senaPorcentaje) || 0;
    return r.precio && pct ? redondearMil((r.precio * pct) / 100) : 0;
  }

  function renderFicha() {
    const { r, d } = ficha;
    const info = infoFicha();
    const a = estado.ajustes || {};
    $('[data-f-nombre]').textContent = nombreDe(r);
    const est = $('[data-f-estado]');
    est.textContent = ESTADOS[r.estado] || r.estado;
    est.className = `estado estado--${r.estado}`;
    $('[data-f-llega]').replaceChildren(fechaMedia(r.llegada), a.horaEntrada ? el('small', { text: `desde las ${a.horaEntrada}` }) : '');
    $('[data-f-sale]').replaceChildren(fechaMedia(r.salida), a.horaSalida ? el('small', { text: `hasta las ${a.horaSalida}` }) : '');
    const datos = [plural(noches(r.llegada, r.salida), 'noche', 'noches')];
    if (r.personas) datos.push(plural(r.personas, 'persona', 'personas'));
    if (r.precio) datos.push(`total ${pesos(r.precio)}`);
    $('[data-f-datos]').textContent = datos.join(', ');
    // Si quien reservó ya vino antes, se ve apenas se abre la reserva
    const h0 = r.huesped || {};
    const vuelve = (d.antecedentes || []).find((a) => a.clave === claveDe(h0));
    const bv = $('[data-f-vuelve]');
    bv.hidden = !vuelve;
    if (vuelve) {
      bv.textContent = `★ Ya vino ${vecesTexto(vuelve.veces)}, la última en ${mesAnio(vuelve.ultima)}. Ver su historia`;
      bv.onclick = () => abrirExpediente(vuelve.clave);
    }

    renderAhora(r, d, info);
    renderPanelHuesped(r, d, info);
    renderPanelVienen(r, d);
    renderPanelPagos(r, info);
    renderPanelLink(r, d, info);
    renderPanelMensajes(r, d, info);
    renderPanelNotas(r, info);
    renderHistorial($('[data-f-historial]'), d.historial);
    valorSeccion('historial', d.historial.length ? plural(d.historial.length, 'cambio', 'cambios') : '');

    const cancelar = $('[data-f-cancelar]');
    cancelar.textContent = r.estado === 'cancelada' ? 'Volver a activarla' : 'Cancelar reserva';
    cancelar.className = `btn btn--sm ${r.estado === 'cancelada' ? 'btn--line' : 'btn--danger'}`;
    mostrarSolapa(solapa);
  }

  // "Ahora": lo próximo que hay que hacer con esta reserva, con su botón
  function renderAhora(r, d, info) {
    const paso = proximoPaso(r, d, info);
    const caja = $('[data-f-ahora]');
    caja.className = `ahora--${paso.tono}`;
    const botones = paso.botones.map((b) => (b.href
      ? el('a', { class: `btn btn--sm ${b.clase || 'btn--line'}`, href: b.href, target: '_blank', rel: 'noopener', text: b.texto })
      : el('button', { type: 'button', class: `btn btn--sm ${b.clase || 'btn--line'}`, text: b.texto, onclick: (e) => b.accion(e) })));
    caja.replaceChildren(
      el('p', { class: 'ahora__titulo', text: paso.titulo }),
      paso.texto ? el('p', { class: 'ahora__texto', text: paso.texto }) : null,
      botones.length ? el('div', { class: 'acciones' }, botones) : null);
  }

  function proximoPaso(r, d, info) {
    const h = hoy();
    const nombre = primerNombre(nombreDe(r)) || 'El huésped';
    const email = r.huesped && r.huesped.email;
    const tel = r.huesped && r.huesped.telefono;
    const btn = (texto, accion, clase) => ({ texto, accion, clase });
    const pagar = (que) => btn('Registrar pago', () => abrirPago(que), 'btn--gold');

    if (r.estado === 'cancelada') {
      return { tono: 'gris', titulo: 'Reserva cancelada', texto: 'Las fechas quedaron libres en la web y en Airbnb.', botones: [] };
    }
    if (r.salida <= h) {
      if (r.precio && saldo(r) > 0) {
        return { tono: 'alerta', titulo: `La estadía terminó y falta registrar ${pesos(saldo(r))}`, texto: 'Si ya te pagó, registralo para que las cuentas den bien.', botones: [pagar('Saldo')] };
      }
      return { tono: 'ok', titulo: 'Estadía terminada', texto: r.precio ? 'Quedó todo pagado.' : '', botones: [] };
    }
    if (r.llegada <= h) {
      const falta = r.precio && saldo(r) > 0;
      return {
        tono: falta ? 'accion' : 'ok',
        titulo: falta ? `Está en el departamento. Falta cobrar ${pesos(saldo(r))}` : `Está en el departamento hasta el ${fechaLarga(r.salida)}`,
        texto: falta ? `Se va el ${fechaLarga(r.salida)}.` : '',
        botones: falta ? [pagar('Saldo')] : [],
      };
    }

    if (r.estado === 'pendiente') {
      if (info.sueltos.length) {
        const i = info.sueltos[0];
        return {
          tono: 'accion',
          comprobante: true,
          titulo: `${nombre} subió el comprobante`,
          texto: 'Fijate que la plata haya entrado y registrá el pago. Ahí mismo podés confirmar la reserva.',
          botones: [
            { texto: 'Ver comprobante', href: `${BASE}/invitaciones/${i.id}/comprobante`, clase: 'btn--line' },
            btn('Registrar el pago', () => abrirPago('Seña', { inv: i }), 'btn--gold'),
          ],
        };
      }
      if (r.cobrado > 0) {
        return {
          tono: 'accion',
          titulo: `${nombre} ya pagó ${pesos(r.cobrado)}`,
          texto: email ? `Confirmá la reserva y le mandamos la confirmación a ${email}, con la dirección y los horarios.` : 'Confirmá la reserva. No tiene mail: después avisale por WhatsApp.',
          botones: [btn('Confirmar reserva', (e) => confirmarReserva(e), 'btn--gold')],
        };
      }
      if (info.inv && !info.inv.completada) {
        const por = { mail: 'mandaste por mail', whatsapp: 'armaste para WhatsApp' }[info.inv.enviadaPor] || 'armaste';
        const wa = linkWhatsApp(tel, d.mensajeLink);
        return {
          tono: 'espera',
          link: true,
          titulo: 'Esperando que complete el link',
          texto: `Se lo ${por} el ${cuando(info.inv.creada)}. Cuando lo complete te llega un mail.`,
          botones: [
            wa ? { texto: 'Mandárselo por WhatsApp', href: wa, clase: 'btn--wa' } : btn('Copiar el link', () => copiar(info.inv.link, 'Link copiado.')),
            btn('Ya me pagó la seña', () => abrirPago('Seña')),
          ],
        };
      }
      if (info.conDatos) {
        return {
          tono: 'accion',
          titulo: `${nombre} completó sus datos`,
          texto: info.sena ? `Falta la seña de ${pesos(info.sena)}. Cuando te la pague, registrala.` : 'Cuando te pague la seña, registrala.',
          botones: [btn('Registrar la seña', () => abrirPago('Seña'), 'btn--gold'), btn('Confirmar sin seña', (e) => confirmarReserva(e))],
        };
      }
      return {
        tono: 'accion',
        link: true,
        titulo: 'Pedile los datos y la seña',
        texto: `Le mandás un link y ${nombre} completa todo desde el celular.`,
        botones: [btn('Mandarle el link', abrirLink, 'btn--gold'), btn('Ya me pagó la seña', () => abrirPago('Seña'))],
      };
    }

    // Confirmada y por llegar
    const llega = cuandoLlega(r);
    if (!r.precio) {
      return { tono: 'ok', titulo: `Llega ${llega}`, texto: 'Cargá el precio total para llevar la cuenta de lo que pagó y lo que falta.', botones: [btn('Cargar el precio', editarDesdeFicha)] };
    }
    if (saldo(r) > 0) {
      const wa = linkWhatsApp(tel, mensajeWhatsApp(r, 'saldo'));
      return {
        tono: 'accion',
        titulo: `Falta cobrar ${pesos(saldo(r))}`,
        texto: `Llega ${llega}. ${r.cobrado ? `Ya pagó ${pesos(r.cobrado)}.` : 'Todavía no registraste ningún pago.'}`,
        botones: [pagar(r.cobrado ? 'Saldo' : 'Seña'), wa && r.cobrado ? { texto: 'Pedirle el saldo', href: wa, clase: 'btn--wa' } : null].filter(Boolean),
      };
    }
    const a = estado.ajustes || {};
    let texto = 'Está confirmada y pagada.';
    if (a.mailRecordatorio && email && !r.recordatorioEnviado) {
      const dia = sumarDias(r.llegada, -(a.diasRecordatorio || 2));
      if (dia > hoy()) texto += ` El ${fechaLarga(dia)} le llega solo el recordatorio con la dirección.`;
    }
    return { tono: 'ok', titulo: `Todo listo. Llega ${llega}`, texto, botones: [] };
  }

  // Secciones de la ficha: renglones que se abren de a uno
  function mostrarSolapa(nombre) {
    const d = nombre && $(`[data-seccion="${nombre}"]`, dlgF);
    solapa = d && !d.hidden ? nombre : null;
    $$('[data-seccion]', dlgF).forEach((x) => { x.open = x.dataset.seccion === solapa; });
  }
  $$('[data-seccion]', dlgF).forEach((x) => x.addEventListener('toggle', () => {
    if (x.open) solapa = x.dataset.seccion;
    else if (solapa === x.dataset.seccion) solapa = null;
  }));
  // El resumen que se ve a la derecha de cada renglón
  function valorSeccion(nombre, texto, tono = '') {
    const v = $(`[data-valor="${nombre}"]`, dlgF);
    v.textContent = texto;
    v.className = `renglon__valor${tono ? ` renglon__valor--${tono}` : ''}`;
  }
  const verSeccion = (nombre, ver) => { $(`[data-seccion="${nombre}"]`, dlgF).hidden = !ver; };

  async function copiar(texto, aviso) {
    try {
      await navigator.clipboard.writeText(texto);
      toast(aviso);
      return true;
    } catch {
      prompt('Copiá el link:', texto);
      return false;
    }
  }

  // --- Pestaña Huésped

  function renderPanelHuesped(r, d, info) {
    const h = r.huesped || {};
    const cont = $('[data-panel="huesped"]');
    const fila = (k, ...v) => el('div', {}, el('dt', { text: k }), el('dd', {}, ...v));
    const sinCargar = () => el('span', { class: 'dato__falta', text: 'Sin cargar' });
    const filas = [];
    filas.push(fila('Nombre', h.nombre || nombreDe(r), h.verificado ? el('span', { class: 'afip', text: 'según AFIP' }) : ''));
    const wa = h.telefono && linkWhatsApp(h.telefono);
    filas.push(fila('Teléfono', h.telefono ? el('a', { href: `tel:${h.telefono.replace(/[^\d+]/g, '')}`, text: h.telefono }) : sinCargar(),
      wa ? el('a', { class: 'dato__extra', href: wa, target: '_blank', rel: 'noopener', text: 'WhatsApp' }) : ''));
    filas.push(fila('Mail', h.email ? el('a', { href: `mailto:${h.email}`, text: h.email }) : sinCargar()));
    filas.push(fila('Documento', h.dni ? documentoTexto(h) : sinCargar()));
    if (h.nacimiento) filas.push(fila('Fecha de nacimiento', nacimientoTexto(h.nacimiento)));
    filas.push(fila('Patente', h.patente || sinCargar()));
    if (info.conDatos && info.conDatos.horaLlegada) filas.push(fila('Llega a las', info.conDatos.horaLlegada));
    if (info.conDatos && info.conDatos.normasAceptadas) filas.push(fila('Normas', `Las aceptó el ${cuando(info.conDatos.normasAceptadas)}`));

    const partes = [];
    partes.push(el('dl', { class: 'datos' }, filas));
    // Abajo de sus datos: modificarlos y, si corresponde, ver su ficha
    const yaVino = (d.antecedentes || []).some((a) => a.clave === claveDe(h));
    let verMas = null;
    if (r.estado !== 'cancelada' && r.llegada <= hoy()) {
      verMas = el('button', { type: 'button', class: 'btn-texto', text: 'Ver quién vino', onclick: () => abrirEstadia(r.id) });
    } else if (h.id && !yaVino) {
      verMas = el('button', { type: 'button', class: 'btn-texto', text: 'Ver su ficha', onclick: () => abrirExpediente(claveDe(h)) });
    }
    partes.push(el('div', { class: 'acciones datos__editar' },
      el('button', { type: 'button', class: 'btn btn--line btn--sm', text: 'Modificar datos', onclick: () => editarDesdeFicha({ huesped: true }) }),
      verMas));

    const falta = [];
    if (!h.telefono) falta.push('teléfono');
    if (!h.email) falta.push('mail');
    if (!h.dni) falta.push('documento');
    valorSeccion('huesped', falta.length ? `Falta ${falta.join(', ')}` : 'Completo', falta.length ? '' : 'ok');
    cont.replaceChildren(...partes);
  }

  // --- Quiénes vienen: quien reservó y sus acompañantes, con su documento
  function renderPanelVienen(r, d) {
    const h = r.huesped || {};
    const cont = $('[data-panel="vienen"]');
    const acomp = d.acompanantes || [];
    verSeccion('vienen', acomp.length || r.estado !== 'cancelada');
    const total = Math.max(r.personas || 0, 1 + acomp.length);
    const cargadas = (h.dni ? 1 : 0) + acomp.length;
    valorSeccion('vienen', `${cargadas} de ${total} con documento`, cargadas >= total ? 'ok' : '');
    const antes = new Map((d.antecedentes || []).map((a) => [a.clave, a]));
    const persona = (x, extra) => {
      const a = antes.get(claveDe(x));
      const cx = claveDe(x);
      return el('li', {}, cx ? el('button', { type: 'button', class: 'persona-x__nombre', text: x.nombre, onclick: () => abrirExpediente(cx) }) : el('b', { text: x.nombre }),
        x.dni ? `, ${documentoTexto(x)}` : ', sin documento', extra || '',
        x.verificado ? el('span', { class: 'afip', text: 'según AFIP' }) : '',
        a && extra === undefined ? el('button', { type: 'button', class: 'vuelve', text: `ya vino ${vecesTexto(a.veces)}`, onclick: () => abrirExpediente(a.clave) }) : '');
    };
    const partes = [el('ol', { class: 'personas' }, persona({ ...h, nombre: h.nombre || nombreDe(r) }, ' (reservó)'), acomp.map((x) => persona(x)))];
    if (r.estado !== 'cancelada') {
      partes.push(el('button', {
        type: 'button', class: cargadas < total ? 'btn btn--gold btn--sm' : 'btn btn--line btn--sm', style: 'margin-top:12px',
        text: cargadas < total ? 'Cargar los DNI de quienes vienen' : 'Cambiar quiénes vienen', onclick: abrirPersonas,
      }));
    }
    cont.replaceChildren(...partes);
  }

  // --- Link para el huésped (si el renglón de arriba ya lo ofrece, acá no se repite)
  function renderPanelLink(r, d, info) {
    const bloque = bloqueLink(r, d, info, Boolean(proximoPaso(r, d, info).link));
    verSeccion('link', Boolean(bloque));
    const inv = info.inv;
    if (inv) valorSeccion('link', inv.completada ? 'Lo completó' : 'Sin completar', inv.completada ? 'ok' : '');
    else valorSeccion('link', 'Sin mandar');
    $('[data-panel="link"]').replaceChildren(bloque || '');
  }

  // --- Notas: lo que comentó el huésped y lo que anotaste vos
  function renderPanelNotas(r, info) {
    const h = r.huesped || {};
    const partes = [];
    const nota = (titulo, texto) => partes.push(el('h3', { class: 'sub', text: titulo }), el('p', { class: 'cita', text: texto }));
    if (info.conDatos && info.conDatos.comentarios) nota('Lo que te comentó', info.conDatos.comentarios);
    if (h.notas) nota('Notas sobre el huésped', h.notas);
    if (r.nota) nota('Nota de la reserva', r.nota);
    verSeccion('notas', partes.length > 0);
    valorSeccion('notas', partes.length ? plural(partes.length / 2, 'nota', 'notas') : '');
    $('[data-panel="notas"]').replaceChildren(...partes);
  }

  // El link que completa el huésped: cómo está y qué se puede hacer
  function bloqueLink(r, d, info, enAhora) {
    const caja = el('div', {});
    const activa = r.estado !== 'cancelada' && r.llegada >= hoy();
    const inv = info.inv;
    if (!inv) {
      if (!activa || enAhora) return null;
      caja.append(el('p', { class: 'small', text: 'El huésped completa su DNI, los datos de quienes vienen, ve cómo pagar la seña y sube el comprobante. Vos lo ves todo acá.' }),
        el('button', { type: 'button', class: 'btn btn--line btn--sm', text: 'Mandarle el link', onclick: abrirLink }));
      return caja;
    }
    const pide = inv.secciones.map((x) => ({ acompanantes: 'acompañantes', pago: inv.sena ? `seña de ${pesos(inv.sena)}` : 'seña', comprobante: 'comprobante', normas: 'normas' }[x]));
    const por = { mail: 'Mandado por mail', whatsapp: 'Armado para WhatsApp' }[inv.enviadaPor] || 'Armado';
    caja.append(
      el('p', { class: inv.completada ? 'link-ok' : 'link-espera', text: inv.completada ? `✓ Lo completó el ${cuando(inv.completada)}` : 'Todavía no lo completó' }),
      el('p', { class: 'small muted', text: `${por} el ${cuando(inv.creada)}. Pide sus datos${pide.length ? `, ${pide.join(', ')}` : ''}. Al completarlo, la reserva ${inv.alCompletar === 'confirmar' ? 'se confirma sola' : 'queda pendiente'}.` }));
    const tel = r.huesped && r.huesped.telefono;
    const wa = linkWhatsApp(tel, d.mensajeLink) || `https://wa.me/?text=${encodeURIComponent(d.mensajeLink || inv.link)}`;
    caja.append(el('div', { class: 'acciones' },
      enAhora ? null : el('a', { class: 'btn btn--wa btn--sm', href: wa, target: '_blank', rel: 'noopener', text: 'Mandar por WhatsApp' }),
      enAhora && !linkWhatsApp(tel, d.mensajeLink) ? null : el('button', { type: 'button', class: 'btn btn--line btn--sm', text: 'Copiar link', onclick: () => copiar(inv.link, 'Link copiado.') }),
      activa ? el('button', { type: 'button', class: 'btn btn--line btn--sm', text: 'Mandar uno nuevo', onclick: abrirLink }) : null,
      el('button', {
        type: 'button', class: 'btn btn--danger btn--sm', text: 'Anular',
        onclick: async () => {
          if (!confirm('¿Anular el link? El huésped ya no va a poder usarlo.')) return;
          try { await api('DELETE', `/invitaciones/${inv.id}`); toast('Link anulado.'); refrescar(); } catch (err) { toast(err.message, { error: true }); }
        },
      })));
    return caja;
  }

  // --- Quiénes vienen: el documento de cada persona. Para los argentinos
  // alcanza con el DNI: el nombre se trae del padrón de AFIP.

  const esAR = (p) => !p.nacionalidad || p.nacionalidad === 'AR';
  const soloNumeros = (d) => String(d || '').replace(/[.\s-]/g, '');
  const dniValido = (d) => { const x = soloNumeros(d).replace(/^0+/, ''); return /^\d{6,8}$/.test(x) && !/^(\d)\1+$/.test(x); };
  // Un nombre tiene letras y no tiene números (devuelve qué está mal, o '')
  function problemaNombre(n) {
    if (/\d/.test(n)) return 'no puede tener números';
    if (/[^\p{L}\s'’.-]/u.test(n)) return 'tiene caracteres que no van en un nombre';
    if ((n.match(/\p{L}/gu) || []).length < 2) return 'es demasiado corto';
    return '';
  }
  const claveDocumento = (p) => `${p.nacionalidad || 'AR'}:${esAR(p) ? soloNumeros(p.dni).replace(/^0+/, '') : soloNumeros(p.dni).toUpperCase()}`;
  const conPuntos = (d) => soloNumeros(d).replace(/\B(?=(\d{3})+(?!\d))/g, '.');
  function documentoTexto(p) {
    if (!p.dni) return '';
    if (esAR(p)) return dniValido(p.dni) ? `DNI ${conPuntos(p.dni)}` : p.dni;
    return `${p.tipoDoc === 'cedula' ? 'Documento' : 'Pasaporte'} ${p.dni} (${paisISO(p.nacionalidad).nombre})`;
  }

  // Busca quién tiene un DNI. Devuelve { opciones: [{ sexo, nombre }] } (una
  // persona o, en documentos viejos, dos de distinto sexo), { noEsta: true }
  // si no está, o null si AFIP no responde. Cuál es, lo dice quienEs().
  const nombresBuscados = new Map();
  async function nombreDeAFIP(dni) {
    dni = soloNumeros(dni).replace(/^0+/, '');
    if (nombresBuscados.has(dni)) return nombresBuscados.get(dni);
    const promesa = api('POST', '/padron', { dnis: [dni] }).then((r) => {
      if (!r.disponible) return null;
      const x = r.resultados[0];
      return x.opciones && x.opciones.length ? { opciones: x.opciones } : { noEsta: true };
    }).catch(() => null);
    nombresBuscados.set(dni, promesa);
    const res = await promesa;
    if (res === null) nombresBuscados.delete(dni); // se vuelve a probar la próxima
    return res;
  }

  // La persona con ese DNI y ese sexo: { nombre, sexo }, { elegir: true } si
  // son dos y falta el sexo, o { otroSexo } si el número es de una persona del
  // otro sexo (seguramente el DNI está mal escrito)
  function quienEs(opciones, sexo) {
    if (opciones.length === 1) {
      const o = opciones[0];
      return sexo && o.sexo && o.sexo !== sexo ? { otroSexo: o.sexo } : o;
    }
    if (!sexo) return { elegir: true };
    return opciones.find((o) => o.sexo === sexo) || { elegir: true };
  }
  const sexoTexto = (sexo) => (sexo === 'F' ? 'femenino' : 'masculino');

  // Femenino / Masculino, para cuando un número de documento es de dos personas
  function elegirSexo(opciones, elegido, alElegir) {
    return el('div', { class: 'segmento segmento--chico segmento--sexo', role: 'group', 'aria-label': 'Sexo' },
      ...['F', 'M'].map((sexo) => {
        const o = opciones.find((x) => x.sexo === sexo);
        return el('button', { type: 'button', text: sexo === 'F' ? 'Femenino' : 'Masculino', 'aria-pressed': String(elegido === sexo), onclick: () => alElegir(o) });
      }));
  }

  const dlgPe = $('[data-dialogo-personas]');
  const formPe = $('[data-form-personas]');
  let pe = []; // personas en la ventana

  function abrirPersonas() {
    const { r, d } = ficha;
    const h = r.huesped || {};
    pe = [{ nombre: h.nombre || '', dni: h.dni || '', nacionalidad: h.nacionalidad || 'AR', tipoDoc: h.tipoDoc || '', sexo: h.sexo || '', verificado: !!h.verificado, nacimiento: h.nacimiento || '' }];
    for (const a of d.acompanantes || []) pe.push({ ...a, nacionalidad: a.nacionalidad || 'AR', verificado: !!a.verificado });
    while (pe.length < Math.min(r.personas || 1, MAX_PERSONAS)) pe.push({ nombre: '', dni: '', nacionalidad: 'AR', tipoDoc: '', sexo: '' });
    $('[data-pe-ayuda]').textContent = 'De cada persona, elegí su nacionalidad, poné su DNI y elegí su sexo: el nombre se completa solo con el de AFIP.';
    $('[data-pe-error]').hidden = true;
    pasoPe('lista');
    pintarPe();
    dlgPe.showModal();
  }

  function opcionesPais() {
    const ops = PAISES.map((p) => el('option', { value: p.iso, text: `${p.bandera} ${p.nombre}` }));
    ops.splice(PRIMEROS, 0, el('option', { disabled: true, text: '──────────' }));
    return ops;
  }

  let filasPe = [];
  function pintarPe() {
    filasPe = pe.map((p, n) => campoPersona(p, {
      id: `pe-${n}`,
      titulo: n === 0 ? 'Quien reservó' : `Persona ${n + 1}`,
      quitar: n > 0 ? () => { leerPe(); pe.splice(n, 1); pintarPe(); } : null,
    }));
    $('[data-pe-lista]').replaceChildren(...filasPe.map((f) => f.caja));
    $('[data-pe-agregar]').hidden = pe.length >= MAX_PERSONAS;
  }

  // Una persona, igual que en el link del huésped: nacionalidad, documento
  // (DNI si es argentino; si no, pasaporte o documento de su país), sexo y
  // nombre. Con un DNI se busca el nombre en AFIP; si no está, se escribe.
  // p se mantiene al día con lo que se escribe. Opciones:
  //   id: prefijo único para los campos
  //   titulo, quitar: encabezado y botón para sacarla de la lista
  //   docOpcional: se puede dejar sin documento (entonces el nombre se escribe)
  //   alCambiarDoc(p): después de buscar un documento nuevo
  //   conNombre: elementos que van debajo del campo del nombre
  function campoPersona(p, { id: pre, titulo = '', quitar = null, docOpcional = false, alCambiarDoc = null, conNombre = [] } = {}) {
    const id = (c) => `${pre}-${c}`;
    let soloNombre = false; // cuando los datos los completa el huésped en el link
    const oblig = docOpcional ? '' : 'obligatorio';
    p.nacionalidad = p.nacionalidad || 'AR';
    const nac = el('select', { id: id('nac') }, opcionesPais());
    nac.value = p.nacionalidad;
    const dni = el('input', { id: id('dni'), type: 'text', inputmode: 'numeric', maxlength: 12, autocomplete: 'off', placeholder: '30123456', value: esAR(p) ? p.dni || '' : '' });
    const tipo = el('select', { id: id('tipo') }, el('option', { value: 'pasaporte', text: 'Pasaporte' }), el('option', { value: 'cedula', text: 'Documento de su país' }));
    tipo.value = p.tipoDoc === 'cedula' ? 'cedula' : 'pasaporte';
    const doc = el('input', { id: id('doc'), type: 'text', maxlength: 20, autocomplete: 'off', value: esAR(p) ? '' : p.dni || '', style: 'text-transform:uppercase' });
    const nombre = el('input', { id: id('nombre'), type: 'text', maxlength: 80, autocomplete: 'off', value: p.nombre || '' });
    const nombreCampo = el('div', { class: 'campo', style: 'position:relative' }, el('label', { class: 'obligatorio', for: id('nombre'), text: 'Nombre y apellido' }), nombre, ...conNombre);
    const afip = el('p', { class: 'persona__afip' });
    const filaAR = el('div', { class: 'campo' }, el('label', { class: oblig, for: id('dni'), text: 'DNI' }), dni);
    const filaTipo = el('div', { class: 'campo' }, el('label', { class: oblig, for: id('tipo'), text: 'Documento' }), tipo);
    const filaDoc = el('div', { class: 'campo' }, el('label', { class: oblig, for: id('doc'), text: 'Número' }), doc);
    // Sexo. Si el DNI es de dos personas (documentos viejos), dice cuál
    const sexo = el('div', { class: 'segmento segmento--chico segmento--sexo', role: 'group', 'aria-labelledby': id('sexo') },
      ...[['F', 'Femenino'], ['M', 'Masculino']].map(([valor, texto]) => el('button', {
        type: 'button', text: texto,
        onclick: () => {
          p.sexo = valor;
          if (p.opciones) aplicarAFIP();
          ver();
        },
      })));
    // Con lo que dijo AFIP y el sexo elegido: el nombre, si es esa persona
    const aplicarAFIP = () => {
      const q = quienEs(p.opciones, p.sexo);
      p.otroSexo = q.otroSexo || '';
      p.elegir = !!q.elegir;
      if (q.nombre) {
        // Si no se había elegido el sexo y AFIP lo sabe, queda puesto
        if (!p.sexo && q.sexo) p.sexo = q.sexo;
        p.nombre = q.nombre;
        p.nacimiento = q.nacimiento || '';
        p.verificado = true;
      } else if (p.verificado) {
        p.nombre = '';
        p.nacimiento = '';
        p.verificado = false;
      }
      nombre.value = p.nombre;
    };
    const filaNac = el('div', { class: 'fila fila--2' }, el('div', { class: 'campo' }, el('label', { class: 'obligatorio', for: id('nac'), text: 'Nacionalidad' }), nac), filaAR, filaTipo);
    const filaSexo = el('div', { class: 'campo' }, el('span', { class: `etiqueta ${oblig}`, id: id('sexo'), text: 'Sexo' }), sexo);
    const caja = el('div', { class: 'persona' },
      titulo || quitar ? el('div', { class: 'persona__head' }, el('b', { text: titulo }), quitar ? el('button', { type: 'button', class: 'btn-texto persona__quitar', text: 'Quitar', onclick: quitar }) : null) : null,
      filaNac, filaDoc, filaSexo, afip, nombreCampo);

    // Qué se ve: argentino con nombre de AFIP, argentino sin encontrar, o de otro país
    const ver = () => {
      filaNac.hidden = soloNombre;
      filaSexo.hidden = soloNombre;
      if (soloNombre) { filaDoc.hidden = true; afip.hidden = true; nombreCampo.hidden = false; return; }
      const ar = esAR(p);
      filaAR.hidden = !ar;
      filaTipo.hidden = ar;
      filaDoc.hidden = ar;
      sexo.querySelectorAll('button').forEach((b, i) => b.setAttribute('aria-pressed', String(p.sexo === (i === 0 ? 'F' : 'M'))));
      if (!ar) { afip.hidden = true; nombreCampo.hidden = false; return; }
      if (p.elegir) {
        // El número es de dos personas de distinto sexo: el sexo dice cuál
        afip.textContent = 'Con ese DNI hay dos personas en AFIP: elegí el sexo.';
        afip.hidden = false;
        nombreCampo.hidden = true;
      } else if (p.otroSexo) {
        afip.textContent = `En AFIP ese DNI es de sexo ${sexoTexto(p.otroSexo)}. Revisá el DNI o el sexo, o escribí el nombre:`;
        afip.hidden = false;
        nombreCampo.hidden = false;
      } else if (p.verificado && p.nombre) {
        afip.replaceChildren(el('span', { class: 'afip', text: 'según AFIP' }), ' ', el('b', { text: p.nombre }),
          p.nacimiento ? el('span', { class: 'persona__nac', text: `Fecha de nacimiento: ${nacimientoTexto(p.nacimiento)}` }) : '');
        afip.hidden = false;
        nombreCampo.hidden = true;
      } else if (p.buscando) {
        afip.replaceChildren(cargando('Buscando en AFIP…'));
        afip.hidden = false;
        nombreCampo.hidden = true;
      } else {
        afip.hidden = !p.noEsta;
        afip.textContent = p.noEsta ? 'Ese DNI no está en AFIP. Revisalo, o escribí el nombre:' : '';
        // Sin DNI todavía: el nombre se escribe (si se puede dejar sin documento)
        // o se completa con AFIP al poner el DNI
        nombreCampo.hidden = !p.noEsta && !p.sinAFIP && !(p.nombre && !p.verificado && p.dni) && !(docOpcional && !dniValido(p.dni));
      }
    };

    // Busca el DNI en AFIP (una vez por número)
    let buscado = esAR(p) && p.verificado ? p.dni : null;
    let busqueda = null;
    const buscar = () => {
      buscado = p.dni;
      p.verificado = false;
      p.nacimiento = '';
      p.noEsta = false;
      p.sinAFIP = false;
      p.opciones = null;
      p.elegir = false;
      p.otroSexo = '';
      if (!esAR(p) || !dniValido(p.dni)) { ver(); busqueda = alCambiarDoc ? alCambiarDoc(p) : null; return busqueda; }
      p.buscando = true;
      ver();
      busqueda = (async () => {
        const r = await nombreDeAFIP(p.dni);
        p.buscando = false;
        if (r && r.opciones) {
          p.opciones = r.opciones;
          aplicarAFIP();
        } else if (r) p.noEsta = true; else p.sinAFIP = true;
        ver();
        if (alCambiarDoc) await alCambiarDoc(p);
      })();
      return busqueda;
    };
    // Lee lo escrito en p
    const leer = () => {
      p.nacionalidad = nac.value;
      if (esAR(p)) {
        p.dni = soloNumeros(dni.value).replace(/^0+/, '');
        p.tipoDoc = p.dni ? 'dni' : '';
      } else {
        p.dni = doc.value.trim().toUpperCase();
        p.tipoDoc = p.dni ? tipo.value : '';
        p.verificado = false;
      }
      if (!(esAR(p) && p.verificado)) p.nombre = nombre.value.trim();
    };
    nac.addEventListener('change', () => { leer(); p.verificado = false; buscar(); });
    dni.addEventListener('change', () => { leer(); buscar(); });
    doc.addEventListener('change', () => { leer(); buscar(); });
    tipo.addEventListener('change', leer);
    nombre.addEventListener('input', () => { p.nombre = nombre.value; });
    ver();
    return {
      caja, nombre, leer, ver,
      // Cuando se termina de buscar el documento que está escrito
      listo: async () => {
        leer();
        if (p.dni !== buscado) await buscar(); else await busqueda;
        leer();
      },
      // Para cambiar el nombre desde afuera
      ponerNombre: (n) => { p.nombre = n; nombre.value = n; ver(); },
      // Solo el nombre: el resto lo completa el huésped en el link
      soloNombre: (si) => { soloNombre = si; ver(); },
      foco: () => (esAR(p) ? dni : doc).focus(),
    };
  }

  // Revisa el documento y el nombre de una persona ya leída. Devuelve qué está
  // mal (o ''). de: "del huésped", "de la persona 2"…
  function problemaPersona(p, de, { docOpcional = false, sexoObligatorio = true } = {}) {
    if (sexoObligatorio && !p.sexo) return `Elegí el sexo ${de}.`;
    if (esAR(p) && p.dni && !dniValido(p.dni)) return `Revisá el DNI ${de}.`;
    if (esAR(p) && !p.dni && !docOpcional) return `Falta el DNI ${de}.`;
    if (!esAR(p) && p.dni && p.dni.length < 6) return `Revisá el número de documento ${de}.`;
    if (!esAR(p) && !p.dni && !docOpcional) return `Falta el número de documento ${de}.`;
    if (!p.nombre) return `Escribí el nombre y apellido ${de}.`;
    if (!(esAR(p) && p.verificado) && problemaNombre(p.nombre)) return `Revisá el nombre ${de}: ${problemaNombre(p.nombre)}.`;
    return '';
  }

  function leerPe() {
    filasPe.forEach((f) => f.leer());
  }

  // La ventana tiene dos pasos: la lista de personas y, si ahora son más, el precio
  let personasNuevas = 0;
  function pasoPe(cual) {
    $('[data-pe-paso-lista]').hidden = cual !== 'lista';
    $('[data-pe-paso-precio]').hidden = cual !== 'precio';
    $('[data-pe-error]').hidden = true;
    $('.hoja__body', dlgPe).scrollTop = 0;
  }
  $('[data-pe-volver]').addEventListener('click', () => {
    if (!$('[data-pe-paso-precio]').hidden) pasoPe('lista');
    else dlgPe.close();
  });

  $('[data-pe-agregar]').addEventListener('click', () => {
    leerPe();
    pe.push({ nombre: '', dni: '', nacionalidad: 'AR', tipoDoc: '', sexo: '' });
    pintarPe();
    filasPe[pe.length - 1].foco();
  });

  formPe.addEventListener('submit', async (e) => {
    e.preventDefault();
    await Promise.all(filasPe.map((f) => f.listo()));
    const err = $('[data-pe-error]');
    err.hidden = true;
    const quien = (n) => (n === 0 ? 'quien reservó' : `la persona ${n + 1}`);
    const mal = (msg) => { err.textContent = msg; err.hidden = false; };
    // Las filas vacías de acompañantes no se guardan
    const lista = pe.filter((p, n) => n === 0 || p.dni || p.nombre);
    for (const [n, p] of lista.entries()) {
      const problema = problemaPersona(p, `de ${quien(n)}`);
      if (problema) return mal(problema);
      const igual = lista.slice(0, n).findIndex((o) => claveDocumento(o) === claveDocumento(p));
      if (igual >= 0) return mal(`${quien(n)[0].toUpperCase()}${quien(n).slice(1)} tiene el mismo documento que ${quien(igual)}: cada persona va una sola vez.`);
    }
    const limpia = (p) => ({ nombre: p.nombre, dni: p.dni, nacionalidad: p.nacionalidad, tipoDoc: p.tipoDoc, sexo: p.sexo });
    const body = { titular: limpia(lista[0]), acompanantes: lista.slice(1).map(limpia) };
    const r = ficha.r;
    // ¿Ahora son más que los de la reserva? Antes de guardar, el precio
    if (lista.length > (r.personas || 0)) {
      if ($('[data-pe-paso-precio]').hidden) {
        personasNuevas = lista.length;
        $('[data-pe-precio-texto]').textContent = r.personas
          ? `Ahora son ${personasNuevas} personas y la reserva era para ${r.personas}. Si cobrás más, poné el precio nuevo; si no, dejalo como está.`
          : `Son ${personasNuevas} personas. Si cambia el precio, ponelo acá; si no, dejalo como está.`;
        $('[data-pe-precio]').value = r.precio || '';
        const email = r.huesped && r.huesped.email;
        $('[data-pe-precio-aviso]').textContent = r.estado === 'confirmada' && email ? `Si cambia, le avisamos por mail a ${email}.` : '';
        pasoPe('precio');
        $('[data-pe-precio]').focus();
        return;
      }
      body.personas = lista.length;
      body.precio = Math.round(Number($('[data-pe-precio]').value) || 0);
    }
    const listo = ocupado($('[data-pe-guardar]'), 'Guardando…');
    try {
      const out = await api('PUT', `/reservas/${r.id}/personas`, body);
      dlgPe.close();
      const cambio = body.personas && (out.reserva.precio !== r.precio);
      let msg = 'Listo, guardamos quiénes vienen.';
      if (cambio) msg = `Listo: ${body.personas} personas, total ${pesos(out.reserva.precio)}.`;
      else if (body.personas && body.personas !== r.personas) msg = `Listo: ahora son ${body.personas} personas.`;
      if (out.mail === 'enviado') msg += ` Le avisamos a ${r.huesped.email}.`;
      toast(msg, { error: out.mail === 'error' });
      refrescar('vienen');
    } catch (e2) {
      mal(e2.message);
    } finally {
      listo();
    }
  });

  // --- Pestaña Pagos

  function renderPanelPagos(r, info) {
    const cont = $('[data-panel="pagos"]');
    const partes = [];
    if (!r.precio) valorSeccion('pagos', r.cobrado ? `Pagó ${pesos(r.cobrado)}` : 'Sin precio');
    else if (saldo(r)) valorSeccion('pagos', `Falta ${pesos(saldo(r))}`, r.estado === 'cancelada' ? '' : 'falta');
    else valorSeccion('pagos', 'Pagada', 'ok');
    const nombre = primerNombre(nombreDe(r)) || 'El huésped';
    if (r.precio) {
      const fila = (k, v, clase = '') => el('div', {}, el('dt', { text: k }), el('dd', { class: clase, text: v }));
      const filas = [fila('Total', pesos(r.precio)), fila('Pagó', pesos(r.cobrado)),
        fila('Falta', saldo(r) ? pesos(saldo(r)) : 'Nada', saldo(r) ? 'dato--falta' : 'dato--ok')];
      if (info.sena && r.estado !== 'cancelada') {
        filas.push(fila('Seña', (r.cobrado || 0) >= info.sena ? `${pesos(info.sena)}, pagada` : `${pesos(info.sena)}, sin pagar`));
      }
      partes.push(el('dl', { class: 'datos' }, filas));
    } else {
      partes.push(el('p', { class: 'muted', text: 'No cargaste el precio total, así que no podemos calcular cuánto falta.' }),
        el('button', { type: 'button', class: 'btn btn--line btn--sm', text: 'Cargar el precio', onclick: () => editarDesdeFicha() }));
    }

    // Si la caja "Ahora" ya muestra el comprobante, acá no se repite
    const enAhora = Boolean(proximoPaso(r, ficha.d, info).comprobante);
    for (const i of enAhora ? [] : info.sueltos) {
      partes.push(el('div', { class: 'aviso aviso--info comprobante-suelto' },
        el('p', { text: `${nombre} subió un comprobante el ${cuando(i.comprobanteSubido)}. Todavía no registraste ese pago.` }),
        el('div', { class: 'acciones' },
          el('a', { class: 'btn btn--line btn--sm', href: `${BASE}/invitaciones/${i.id}/comprobante`, target: '_blank', rel: 'noopener', text: 'Ver comprobante' }),
          el('button', { type: 'button', class: 'btn btn--gold btn--sm', text: 'Registrar este pago', onclick: () => abrirPago(r.cobrado ? 'Saldo' : 'Seña', { inv: i }) }))));
    }

    const pagos = r.pagos || [];
    partes.push(el('h3', { class: 'sub', text: 'Pagos registrados' }));
    if (!pagos.length) partes.push(el('p', { class: 'muted', text: 'Todavía no registraste pagos.' }));
    else {
      partes.push(el('ul', { class: 'pagos-lista' }, pagos.map((p) => {
        const detalle = [fechaMedia(p.fecha), METODOS[p.metodo] || 'Sin forma de pago'].join(', ');
        const archivo = el('input', { type: 'file', accept: 'image/*,application/pdf', class: 'archivo__input', 'aria-label': `Agregar comprobante del pago de ${pesos(p.monto)}` });
        archivo.addEventListener('change', async () => {
          if (!archivo.files[0]) return;
          archivo.parentElement.lastChild.textContent = 'Subiendo…';
          try {
            await subirComprobantePago(p.id, archivo.files[0]);
            toast('Comprobante guardado.');
            refrescar('pagos');
          } catch (err) { toast(err.message, { error: true }); }
        });
        return el('li', {},
          el('div', { class: 'pago__info' },
            el('div', {}, el('b', { class: 'pago__monto', text: pesos(p.monto) }), p.concepto ? el('span', { class: 'pago__concepto', text: p.concepto }) : ''),
            el('div', { class: 'small muted', text: detalle })),
          el('div', { class: 'pago__acciones' },
            p.comprobanteTipo
              ? el('a', { class: 'enlace', href: `${BASE}/pagos/${p.id}/comprobante`, target: '_blank', rel: 'noopener', text: 'Comprobante' })
              : el('label', { class: 'enlace archivo' }, archivo, 'Agregar comprobante'),
            el('button', { type: 'button', class: 'enlace enlace--rojo', text: 'Quitar', onclick: () => quitarPago(p) })));
      })));
      const porMetodo = {};
      for (const p of pagos) porMetodo[p.metodo || ''] = (porMetodo[p.metodo || ''] || 0) + p.monto;
      const claves = Object.keys(porMetodo);
      if (claves.length > 1) partes.push(el('p', { class: 'small muted', text: claves.map((k) => `${METODOS[k] || 'Sin dato'}: ${pesos(porMetodo[k])}`).join('. ') + '.' }));
    }
    if (r.estado !== 'cancelada') {
      partes.push(el('button', { type: 'button', class: 'btn btn--line btn--ancho', text: 'Registrar un pago', onclick: () => abrirPago(r.cobrado ? 'Saldo' : 'Seña', { elegir: true }) }));
      if (r.estado === 'confirmada' && r.huesped && r.huesped.email) partes.push(el('p', { class: 'ayuda', text: `Cada pago que registrás le llega a ${r.huesped.email} como recibo.` }));
    }
    cont.replaceChildren(...partes);
  }

  async function quitarPago(p) {
    if (!confirm(`¿Quitar el pago de ${pesos(p.monto)} del ${fechaCorta(p.fecha)}?`)) return;
    try {
      const res = await api('DELETE', `/pagos/${p.id}`);
      avisarResultado(res, 'Pago quitado.');
      refrescar('pagos');
    } catch (err) {
      toast(err.message, { error: true });
    }
  }

  // Sube la foto o el PDF del comprobante. Las fotos grandes se achican antes.
  async function subirComprobantePago(id, archivo) {
    const datos = await achicarImagen(archivo);
    let res;
    try {
      res = await fetch(`${BASE}/pagos/${id}/comprobante`, { method: 'POST', credentials: 'same-origin', headers: { 'Content-Type': 'application/octet-stream' }, body: datos });
    } catch {
      throw new ApiError('No hay conexión. Revisá internet y probá de nuevo.', 0, null);
    }
    if (!res.ok) {
      const data = await res.json().catch(() => null);
      throw new ApiError((data && data.error) || 'No se pudo guardar el comprobante.', res.status, data);
    }
  }

  async function achicarImagen(archivo) {
    if (!/^image\/(jpeg|png|webp)$/.test(archivo.type) || archivo.size < 1.5e6) return archivo;
    try {
      const img = await createImageBitmap(archivo);
      const escala = Math.min(1, 2000 / Math.max(img.width, img.height));
      const c = document.createElement('canvas');
      c.width = Math.round(img.width * escala);
      c.height = Math.round(img.height * escala);
      c.getContext('2d').drawImage(img, 0, 0, c.width, c.height);
      const blob = await new Promise((ok) => c.toBlob(ok, 'image/jpeg', 0.85));
      return blob || archivo;
    } catch {
      return archivo;
    }
  }

  // --- Pestaña Mensajes

  function renderPanelMensajes(r, d, info) {
    const cont = $('[data-panel="mensajes"]');
    const h = r.huesped || {};
    const partes = [];
    if (!linkWhatsApp(h.telefono)) {
      partes.push(el('p', { class: 'muted', text: 'Cargá su teléfono para escribirle por WhatsApp con los mensajes ya armados.' }),
        el('button', { type: 'button', class: 'btn btn--line btn--sm', text: 'Cargar teléfono', onclick: () => editarDesdeFicha({ huesped: true }) }));
    } else {
      const mensajes = [];
      if (info.inv && !info.inv.completada && d.mensajeLink) mensajes.push(['El link para completar sus datos', d.mensajeLink]);
      if (r.estado === 'cancelada') mensajes.push(['Avisar que se canceló', mensajeWhatsApp(r, 'cancelacion')]);
      else {
        if (r.estado === 'confirmada') mensajes.push(['Confirmación', mensajeWhatsApp(r, 'confirmacion')]);
        if (r.estado === 'confirmada' && saldo(r) > 0) mensajes.push(['Pedir el saldo', mensajeWhatsApp(r, 'saldo')]);
        mensajes.push(['Recordatorio de la llegada', mensajeWhatsApp(r, 'recordatorio')]);
      }
      partes.push(el('p', { class: 'ayuda', text: 'Tocá uno y se abre WhatsApp con el mensaje escrito, para revisarlo y mandarlo.' }));
      partes.push(el('div', { class: 'renglones renglones--dentro' }, mensajes.map(([titulo, texto]) =>
        el('a', { class: 'renglon', href: linkWhatsApp(h.telefono, texto), target: '_blank', rel: 'noopener' },
          el('span', { class: 'renglon__txt' }, titulo, el('small', { class: 'renglon__corto', text: texto }))))));
    }
    const a = estado.ajustes || {};
    partes.push(el('h3', { class: 'sub', text: 'Mails' }));
    partes.push(el('p', { class: 'small', text: h.email
      ? `Los mails le llegan solos a ${h.email}: la confirmación, cada pago${a.mailRecordatorio ? ', el recordatorio' : ''} y cualquier cambio.`
      : 'No tiene mail cargado: los avisos se los tenés que mandar por WhatsApp.' }));
    cont.replaceChildren(...partes);
  }

  // --- Acciones de la ficha

  // Desde "Modificar datos" del huésped, el formulario se abre en sus datos
  function editarDesdeFicha({ huesped = false } = {}) {
    const r = ficha.r;
    dlgF.close();
    editarReserva(r, { volver: true });
    if (huesped) {
      $('[data-ficha-extra]').open = true;
      requestAnimationFrame(() => $('[data-paso="2"]', dlg).scrollIntoView({ block: 'start' }));
    }
  }
  $('[data-f-editar]').addEventListener('click', () => editarDesdeFicha());

  // Cambia el estado sin tocar el resto de los datos
  function cambiarEstado(r, nuevo) {
    const body = {
      tipo: r.tipo, estado: nuevo, llegada: r.llegada, salida: r.salida, personas: r.personas || 0,
      precio: r.precio || 0, nota: r.nota || '', titulo: r.titulo || '',
      huesped: r.huesped ? { ...r.huesped } : undefined,
    };
    return api('PUT', `/reservas/${r.id}`, body);
  }

  function errorDeEstado(err) {
    if (err.status === 409 && err.data && err.data.choques) {
      return toast(`No se puede: esas fechas ya están ocupadas (${err.data.choques.map((c) => c.nombre).join(', ')}).`, { error: true });
    }
    toast(err.message, { error: true });
  }

  async function confirmarReserva(e) {
    const r = ficha.r;
    const email = r.huesped && r.huesped.email;
    if (!confirm(`¿Confirmar la reserva de ${nombreDe(r)}?\n\n${email ? `Le mandamos la confirmación a ${email}.` : 'No tiene mail: después avisale por WhatsApp.'}`)) return;
    const listo = ocupado(e && e.currentTarget, 'Confirmando…');
    try {
      avisarResultado(await cambiarEstado(r, 'confirmada'), 'Reserva confirmada.');
      await refrescar();
    } catch (err) { listo(); errorDeEstado(err); }
  }

  $('[data-f-cancelar]').addEventListener('click', async (e) => {
    const r = ficha.r;
    const boton = e.currentTarget;
    if (r.estado === 'cancelada') {
      if (!confirm('¿Volver a activar la reserva? Queda pendiente y las fechas se vuelven a ocupar.')) return;
      const listo = ocupado(boton, 'Activando…');
      try {
        await cambiarEstado(r, 'pendiente');
        toast('La reserva volvió a estar activa. Quedó pendiente.');
        await refrescar();
      } catch (err) { errorDeEstado(err); }
      listo();
      return;
    }
    const email = r.huesped && r.huesped.email;
    const aviso = r.estado === 'confirmada' && email ? ` Le avisamos a ${email}.` : '';
    if (!confirm(`¿Cancelar la reserva de ${nombreDe(r)}?\n\nLas fechas quedan libres.${aviso}`)) return;
    const listo = ocupado(boton, 'Cancelando…');
    try {
      avisarResultado(await cambiarEstado(r, 'cancelada'), 'Reserva cancelada.');
      await refrescar();
    } catch (err) { errorDeEstado(err); }
    listo();
  });

  // ---------------------------------------------------------------------------
  // Registrar un pago

  const dlgP = $('[data-dialogo-pago]');
  const formP = $('[data-form-pago]');
  let pagoNuevo = { que: 'Seña', metodo: 'transferencia', inv: null, archivo: null };

  function abrirPago(que = 'Seña', { inv = null, elegir = false } = {}) {
    const { r } = ficha;
    const info = infoFicha();
    pagoNuevo = { que, metodo: 'transferencia', inv: inv || info.sueltos[0] || null, archivo: null };
    formP.reset();
    $('[data-p-fecha]').value = hoy();
    $('[data-p-fecha]').max = hoy();
    $('[data-p-archivo-texto]').textContent = 'Adjuntar foto o PDF';
    $('[data-p-error]').hidden = true;
    const email = r.huesped && r.huesped.email;
    const confirmar = $('[data-p-confirmar]');
    confirmar.hidden = r.estado !== 'pendiente';
    $('[data-p-confirmar-texto]').textContent = email ? `Confirmar la reserva y mandarle la confirmación a ${email}` : 'Confirmar la reserva';
    $('[data-p-aviso]').textContent = r.estado === 'confirmada' && email ? `Le mandamos el recibo por mail a ${email}.` : '';
    if (pagoNuevo.inv) {
      $('[data-p-usar-texto]').textContent = `Usar el comprobante que subió ${primerNombre(nombreDe(r))} el ${cuando(pagoNuevo.inv.comprobanteSubido)}`;
      $('[data-p-usar-check]').checked = true;
    }
    $('[data-p-que-campo]').hidden = !elegir;
    $('#dp-titulo').textContent = elegir ? 'Registrar un pago' : (que === 'Saldo' ? 'Registrar el saldo' : 'Registrar la seña');
    elegirQue(que);
    elegirMetodo('transferencia');
    dlgP.showModal();
    setTimeout(() => $('[data-p-monto]').focus(), 50);
  }

  function elegirQue(que) {
    const { r } = ficha;
    const info = infoFicha();
    pagoNuevo.que = que;
    $$('[data-que]').forEach((b) => b.setAttribute('aria-pressed', String(b.dataset.que === que)));
    $('[data-p-concepto-campo]').hidden = que !== '';
    let monto = 0;
    let ayuda = '';
    if (que === 'Seña') {
      monto = Math.max(info.sena - (r.cobrado || 0), 0);
      if (info.sena) ayuda = `La seña es de ${pesos(info.sena)}.`;
    } else if (que === 'Saldo') {
      monto = saldo(r);
      if (r.precio) ayuda = `Falta pagar ${pesos(saldo(r))}.`;
    }
    $('[data-p-monto]').value = monto || '';
    $('[data-p-sugerido]').textContent = ayuda;
    $('[data-p-confirmar-check]').checked = que === 'Seña';
  }
  $('[data-p-que]').addEventListener('click', (e) => {
    const b = e.target.closest('[data-que]');
    if (b) elegirQue(b.dataset.que);
  });

  function elegirMetodo(m) {
    pagoNuevo.metodo = m;
    $$('[data-metodo]').forEach((b) => b.setAttribute('aria-pressed', String(b.dataset.metodo === m)));
    // En efectivo no hay comprobante del huésped para usar
    $('[data-p-usar]').hidden = !pagoNuevo.inv || m === 'efectivo';
    actualizarAdjuntar();
  }
  $('[data-p-metodo]').addEventListener('click', (e) => {
    const b = e.target.closest('[data-metodo]');
    if (b) elegirMetodo(b.dataset.metodo);
  });

  const usaComprobanteDelHuesped = () => !$('[data-p-usar]').hidden && $('[data-p-usar-check]').checked;
  function actualizarAdjuntar() {
    $('[data-p-adjuntar]').hidden = usaComprobanteDelHuesped();
  }
  $('[data-p-usar-check]').addEventListener('change', actualizarAdjuntar);
  $('[data-p-archivo]').addEventListener('change', (e) => {
    pagoNuevo.archivo = e.target.files[0] || null;
    $('[data-p-archivo-texto]').textContent = pagoNuevo.archivo ? `✓ ${pagoNuevo.archivo.name}` : 'Adjuntar foto o PDF';
  });

  formP.addEventListener('submit', async (e) => {
    e.preventDefault();
    const r = ficha.r;
    const err = $('[data-p-error]');
    err.hidden = true;
    const monto = Math.round(Number($('[data-p-monto]').value));
    if (!monto || monto <= 0) {
      err.textContent = 'Poné el monto que pagó.';
      err.hidden = false;
      $('[data-p-monto]').focus();
      return;
    }
    const usar = usaComprobanteDelHuesped();
    const body = {
      monto,
      fecha: $('[data-p-fecha]').value || hoy(),
      concepto: pagoNuevo.que || $('[data-p-concepto]').value.trim() || 'Otro',
      metodo: pagoNuevo.metodo,
      invitacionId: usar ? pagoNuevo.inv.id : undefined,
    };
    const confirmar = r.estado === 'pendiente' && $('[data-p-confirmar-check]').checked;
    const listo = ocupado($('[data-p-guardar]'), pagoNuevo.archivo ? 'Subiendo…' : 'Registrando…');
    try {
      const res = await api('POST', `/reservas/${r.id}/pagos`, body);
      let problema = '';
      if (pagoNuevo.archivo && !usar) {
        const nuevo = res.reserva.pagos.reduce((x, y) => (y.id > x.id ? y : x));
        try { await subirComprobantePago(nuevo.id, pagoNuevo.archivo); } catch (e2) { problema = ` Pero el comprobante no se guardó: ${e2.message}`; }
      }
      dlgP.close();
      if (confirmar) {
        try {
          avisarResultado(await cambiarEstado(res.reserva, 'confirmada'), `Pago de ${pesos(monto)} registrado y reserva confirmada.${problema}`);
        } catch (e3) {
          toast(`Pago registrado, pero no se pudo confirmar: ${e3.message}`, { error: true });
        }
      } else if (problema) {
        toast(`Pago registrado.${problema}`, { error: true });
      } else {
        avisarResultado(res, `Pago de ${pesos(monto)} registrado.`);
      }
      refrescar('pagos');
    } catch (e2) {
      err.textContent = e2.message;
      err.hidden = false;
    } finally {
      listo();
    }
  });

  // ---------------------------------------------------------------------------
  // Link para que el huésped complete sus datos

  const dlgL = $('[data-dialogo-link]');
  const formL = $('[data-form-link]');

  function guardarPreferencia(clave, valor) {
    try { localStorage.setItem(`magatia-link-${clave}`, JSON.stringify(valor)); } catch { /* sin almacenamiento */ }
  }
  function preferencia(clave, porDefecto) {
    try { const v = localStorage.getItem(`magatia-link-${clave}`); return v === null ? porDefecto : JSON.parse(v); } catch { return porDefecto; }
  }

  function abrirLink() {
    const { r, d } = ficha;
    const a = estado.ajustes || {};
    const nombre = primerNombre(nombreDe(r)) || 'el huésped';
    $('[data-l-titulo]').textContent = `Link para ${nombre}`;
    $('[data-l-intro]').textContent = `En el link, ${nombre} va a:`;
    const elegidas = preferencia('secciones', ['acompanantes', 'pago', 'comprobante', 'normas']);
    const sinBanco = !a.pagoAlias && !a.pagoCbu;
    const sinNormas = !a.normas;
    for (const c of $$('[data-l-sec]')) {
      const sec = c.dataset.lSec;
      const falta = (sec === 'pago' && sinBanco) || (sec === 'normas' && sinNormas);
      c.disabled = falta;
      c.checked = !falta && elegidas.includes(sec);
      c.closest('.opcion').classList.toggle('is-off', falta);
    }
    const otros = (r.personas || 0) - 1;
    $('[data-l-acomp-texto]').textContent = otros > 0 ? `Nombre y DNI de las otras ${plural(otros, 'persona', 'personas')}` : 'Nombre y DNI de cada acompañante';
    $('[data-l-pago-texto]').textContent = sinBanco ? 'Primero cargá el alias o el CBU en Ajustes' : `Le mostramos ${a.pagoAlias ? `el alias ${a.pagoAlias}` : 'el CBU'} y el monto`;
    const cantNormas = (a.normas || '').split('\n').filter((x) => x.trim()).length;
    $('[data-l-normas-texto]').textContent = sinNormas ? 'Primero cargalas en Ajustes' : `${plural(cantNormas, 'norma', 'normas')} de Ajustes`;
    $('[data-l-sena]').value = senaDe(r, d.invitaciones || []) || '';
    const al = preferencia('al', 'pendiente');
    formL.elements.alCompletar.value = al;
    $('[data-l-mail-campo]').hidden = true;
    $('[data-l-mail]').value = '';
    $('[data-l-error]').hidden = true;
    verOpcionesLink(false);
    $('[data-l-armar]').hidden = false;
    $('[data-l-listo]').hidden = true;
    $('[data-l-botones]').hidden = false;
    $('[data-l-fin]').hidden = true;
    actualizarLink();
    dlgL.showModal();
  }

  function actualizarLink() {
    $('[data-l-sena-campo]').hidden = !$('[data-l-sec="pago"]').checked;
    const r = ficha.r;
    const otros = (r.personas || 0) - 1;
    const sena = Number($('[data-l-sena]').value) || 0;
    const tiene = (sec) => $(`[data-l-sec="${sec}"]`).checked;
    const items = ['Completar su nombre, DNI, teléfono y mail'];
    if (tiene('acompanantes')) items.push(otros > 0 ? `Poner el nombre y DNI de las otras ${plural(otros, 'persona', 'personas')}` : 'Poner el nombre y DNI de quienes vienen');
    if (tiene('pago')) items.push(sena ? `Ver cómo pagar la seña de ${pesos(sena)}` : 'Ver cómo pagar la seña');
    if (tiene('comprobante')) items.push('Subir el comprobante');
    if (tiene('normas')) items.push('Aceptar las normas de la casa');
    $('[data-l-lista]').replaceChildren(...items.map((t) => el('li', { text: t })));
    $('[data-l-al-texto]').textContent = formL.elements.alCompletar.value === 'confirmar'
      ? 'Cuando lo complete, la reserva se confirma sola.'
      : 'Cuando lo complete, te avisamos y la confirmás vos.';
  }

  // Las opciones del link se ven solo si las quiere cambiar
  function verOpcionesLink(ver) {
    $('[data-l-resumen]').hidden = ver;
    $('[data-l-opciones]').hidden = !ver;
    $('[data-l-botones]').hidden = ver;
    if (!ver) actualizarLink();
  }
  $('[data-l-cambiar]').addEventListener('click', () => verOpcionesLink(true));
  $('[data-l-ok]').addEventListener('click', () => verOpcionesLink(false));
  $('[data-l-sena]').addEventListener('input', actualizarLink);
  $$('[data-l-sec]').forEach((c) => c.addEventListener('change', actualizarLink));
  formL.addEventListener('submit', (e) => e.preventDefault());

  $('[data-l-botones]').addEventListener('click', async (e) => {
    const b = e.target.closest('[data-l-enviar]');
    if (!b) return;
    const por = b.dataset.lEnviar;
    const r = ficha.r;
    const err = $('[data-l-error]');
    err.hidden = true;
    const email = (r.huesped && r.huesped.email) || $('[data-l-mail]').value.trim();
    if (por === 'mail' && !email) {
      $('[data-l-mail-campo]').hidden = false;
      err.textContent = 'No tiene mail cargado. Escribilo arriba y tocá de nuevo "Mandar por mail", o mandáselo por WhatsApp.';
      err.hidden = false;
      $('[data-l-mail]').focus();
      return;
    }
    const secciones = $$('[data-l-sec]').filter((c) => c.checked).map((c) => c.dataset.lSec);
    const body = {
      secciones,
      sena: secciones.includes('pago') ? Number($('[data-l-sena]').value) || 0 : 0,
      alCompletar: formL.elements.alCompletar.value,
      enviarPor: por,
      email: por === 'mail' || !(r.huesped && r.huesped.email) ? email : '',
    };
    $$('[data-l-enviar]').forEach((x) => { x.disabled = true; });
    const listo = ocupado(b, por === 'mail' ? 'Mandando…' : 'Armando el link…');
    try {
      const out = await api('POST', `/reservas/${r.id}/invitacion`, body);
      guardarPreferencia('secciones', secciones);
      guardarPreferencia('al', body.alCompletar);
      await mostrarLinkListo(por, out, email);
      refrescar();
    } catch (e2) {
      err.textContent = e2.message;
      err.hidden = false;
    } finally {
      listo();
      $$('[data-l-enviar]').forEach((x) => { x.disabled = false; });
    }
  });

  async function mostrarLinkListo(por, out, email) {
    const r = ficha.r;
    const link = out.invitacion.link;
    const caja = $('[data-l-listo]');
    const partes = [];
    const ok = (titulo, texto) => el('div', { class: 'listo' }, el('span', { class: 'listo__tick', 'aria-hidden': 'true', text: '✓' }), el('div', {}, el('h3', { text: titulo }), texto ? el('p', { text: texto }) : null));
    if (por === 'whatsapp') {
      const wa = linkWhatsApp(r.huesped && r.huesped.telefono, out.mensaje) || `https://wa.me/?text=${encodeURIComponent(out.mensaje)}`;
      partes.push(ok('Link listo', 'Tocá el botón: se abre WhatsApp con el mensaje y las indicaciones ya escritas. Revisalo y mandalo.'),
        el('a', { class: 'btn btn--wa btn--ancho', href: wa, target: '_blank', rel: 'noopener', text: 'Abrir WhatsApp' }));
    } else if (por === 'mail') {
      partes.push(out.mail === 'enviado'
        ? ok(`Se lo mandamos a ${email}`, 'Le llega un mail con el link y las indicaciones. Cuando lo complete, te avisamos.')
        : el('p', { class: 'aviso aviso--error', text: out.mailError || 'No se pudo mandar el mail. Copiá el link y mandalo por WhatsApp.' }));
    } else {
      let copiado = false;
      try { await navigator.clipboard.writeText(link); copiado = true; } catch { /* sin permiso */ }
      partes.push(ok(copiado ? 'Link copiado' : 'Link listo', copiado ? 'Pegalo en el chat con el huésped.' : 'Copialo con el botón de abajo.'));
    }
    partes.push(el('div', { class: 'campo link-copia' },
      el('label', { for: 'l-link', text: 'El link' }),
      el('div', { class: 'acciones acciones--fila' },
        el('input', { id: 'l-link', type: 'text', readonly: true, value: link }),
        el('button', { type: 'button', class: 'btn btn--line btn--sm', text: 'Copiar', onclick: () => copiar(link, 'Link copiado.') }))));
    caja.replaceChildren(...partes);
    $('[data-l-armar]').hidden = true;
    caja.hidden = false;
    $('[data-l-botones]').hidden = true;
    $('[data-l-fin]').hidden = false;
    toast(por === 'mail' && out.mail === 'enviado' ? `Link mandado por mail a ${email}.` : 'Link listo.', { error: por === 'mail' && out.mail !== 'enviado' });
  }

  // WhatsApp con el mensaje armado
  function mensajeWhatsApp(r, tipo) {
    const a = estado.ajustes || {};
    const nombre = primerNombre(nombreDe(r));
    const n = noches(r.llegada, r.salida);
    const cobro = r.precio
      ? ` Total: ${pesos(r.precio)}.${r.cobrado ? ` Pagado: ${pesos(r.cobrado)}.` : ''}${saldo(r) ? ` Saldo: ${pesos(saldo(r))}.` : ''}`
      : '';
    const horarios = [a.horaEntrada ? `la entrada es desde las ${a.horaEntrada}` : '', a.horaSalida ? `la salida hasta las ${a.horaSalida}` : ''].filter(Boolean).join(' y ');
    switch (tipo) {
      case 'confirmacion':
        return `Hola ${nombre}! Te confirmo la reserva en Magatia del ${fechaLarga(r.llegada)} al ${fechaLarga(r.salida)} (${plural(n, 'noche', 'noches')}${r.personas ? `, ${plural(r.personas, 'persona', 'personas')}` : ''}).${cobro} La dirección es ${DIRECCION}.${horarios ? ` ${horarios[0].toUpperCase()}${horarios.slice(1)}.` : ''} Cualquier cosa me escribís. ¡Te esperamos!`;
      case 'recordatorio':
        return `Hola ${nombre}! Te recuerdo que te esperamos el ${fechaLarga(r.llegada)}${a.horaEntrada ? ` desde las ${a.horaEntrada}` : ''} en ${DIRECCION}. Cómo llegar: ${MAPA}${a.indicaciones ? `\n\n${a.indicaciones}` : ''}`;
      case 'saldo':
        return `Hola ${nombre}! Te escribo por el saldo de tu reserva del ${fechaLarga(r.llegada)}: quedan ${pesos(saldo(r))}. Avisame cuando lo puedas abonar. ¡Gracias!`;
      case 'cancelacion':
        return `Hola ${nombre}! Te aviso que la reserva en Magatia del ${fechaLarga(r.llegada)} al ${fechaLarga(r.salida)} quedó cancelada. Cualquier cosa me escribís.`;
      default:
        return '';
    }
  }

  function renderHistorial(ul, eventos) {
    ul.replaceChildren(...eventos.map((ev) => el('li', {},
      el('time', { datetime: ev.momento, text: momento(ev.momento) }),
      el('span', {}, el('b', { text: ev.accion }), ev.detalle ? `: ${ev.detalle}` : ''))));
    if (!eventos.length) ul.append(el('li', { class: 'vacio', text: 'Sin movimientos.' }));
  }

  // ---------------------------------------------------------------------------
  // Huéspedes

  let huespedTimer;
  // Huéspedes: todos los que se alojaron, hayan reservado o venido de acompañantes
  async function verHuespedes() {
    const q = $('[data-buscar-huesped]').value.trim();
    const tb = $('[data-lista-huespedes]');
    const vacio = $('[data-huespedes-vacio]');
    vacio.hidden = true;
    tb.replaceChildren(el('tr', {}, el('td', { colspan: '6' }, cargando(q ? 'Buscando…' : 'Cargando…'))));
    const { personas } = await api('GET', `/personas?q=${encodeURIComponent(q)}`);
    const celda = (v) => el('td', {}, v || el('span', { class: 'dato__falta', text: '—' }));
    // Un renglón por persona; al tocarlo se abre su ficha
    tb.replaceChildren(...personas.map((p) => el('tr', { onclick: () => abrirExpediente(p.clave) },
      el('th', { scope: 'row' }, el('button', { type: 'button', class: 'tabla__abrir', text: p.nombre, onclick: (e) => { e.stopPropagation(); abrirExpediente(p.clave); } })),
      celda(p.dni ? documentoTexto(p) : ''),
      celda(p.nacimiento ? nacimientoTexto(p.nacimiento) : ''),
      celda(p.telefono),
      celda(p.email),
      el('td', {}, el('button', {
        type: 'button', class: 'btn-texto', text: 'Editar', 'aria-label': `Modificar los datos de ${p.nombre}`,
        onclick: (e) => { e.stopPropagation(); abrirHuesped(p); },
      })))));
    vacio.textContent = q ? 'No encontramos a nadie con esa búsqueda.' : 'Todavía no hay huéspedes. Se agregan solos al cargar reservas.';
    vacio.hidden = personas.length > 0;
  }

  const vecesTexto = (n) => (n === 1 ? '1 vez' : `${n} veces`);
  // Cuántas veces vino: lo mismo en la planilla y en su ficha
  const vinoTexto = (p) => (p.veces ? vecesTexto(p.veces) : 'Todavía no');
  const mesAnio = (s) => { const d = aFecha(s); return `${MESES[d.getUTCMonth()]} ${d.getUTCFullYear()}`; };

  // La clave de una persona: su documento o, si no tiene, su ficha
  function claveDe(p) {
    if (p.dni) {
      const nac = p.nacionalidad || 'AR';
      const doc = nac === 'AR' && dniValido(p.dni) ? soloNumeros(p.dni).replace(/^0+/, '') : soloNumeros(p.dni).toUpperCase().trim();
      return `doc:${nac}:${doc}`;
    }
    return p.id ? `h:${p.id}` : '';
  }

  // --- Expedientes: de una persona y de una estadía, en la misma ventana. Se
  // pasa de una a la otra y "Volver" lleva a la anterior.
  const dlgX = $('[data-dialogo-expediente]');
  let pilaX = []; // vistas abiertas: { tipo: 'persona', clave } o { tipo: 'estadia', id }
  let personaX = null;

  function abrirExpediente(clave) {
    pilaX = [{ tipo: 'persona', clave }];
    mostrarX();
  }
  function abrirEstadia(id) {
    pilaX = [{ tipo: 'estadia', id }];
    mostrarX();
  }
  function irX(vista) {
    pilaX.push(vista);
    mostrarX();
  }
  $('[data-x-volver]').addEventListener('click', () => { pilaX.pop(); mostrarX(); });
  dlgX.addEventListener('close', () => { pilaX = []; });

  async function mostrarX() {
    const v = pilaX[pilaX.length - 1];
    $('[data-x-volver]').hidden = pilaX.length < 2;
    $('[data-x-nombre]').textContent = 'Cargando…';
    $('[data-x-cuerpo]').replaceChildren(cargando());
    $('[data-x-pie]').replaceChildren();
    $('[data-x-pie]').hidden = true;
    if (!dlgX.open) dlgX.showModal();
    try {
      if (v.tipo === 'persona') pintarPersonaX(await api('GET', `/expediente?clave=${encodeURIComponent(v.clave)}`));
      else pintarEstadiaX(await api('GET', `/reservas/${v.id}`));
    } catch (err) {
      $('[data-x-nombre]').textContent = 'No se pudo abrir';
      $('[data-x-cuerpo]').replaceChildren(el('p', { class: 'aviso aviso--error', text: err.message }));
    }
    $('.hoja__body', dlgX).scrollTop = 0;
  }

  const filaX = (k, ...v) => el('div', {}, el('dt', { text: k }), el('dd', {}, ...v));
  const nacionalidadTexto = (p) => { const x = paisISO(p.nacionalidad || 'AR'); return `${x.bandera} ${x.nombre}`; };

  // Una persona: nombre, nacionalidad, cuántas veces vino y sus estadías
  function pintarPersonaX(ex) {
    const p = ex.persona;
    personaX = p;
    $('[data-x-nombre]').textContent = p.nombre;
    // Siempre los mismos datos; lo que no se cargó (por ejemplo, el mail de
    // un acompañante) aparece con un guion
    const filas = [filaX('Nacionalidad', nacionalidadTexto(p)), filaX('Documento', p.dni ? documentoTexto(p) : '—'),
      filaX('Fecha de nacimiento', p.nacimiento ? nacimientoTexto(p.nacimiento) : '—')];
    if (p.telefono) {
      const wa = linkWhatsApp(p.telefono);
      filas.push(filaX('Teléfono', el('a', { href: `tel:${p.telefono.replace(/[^\d+]/g, '')}`, text: p.telefono }),
        wa ? el('a', { class: 'dato__extra', href: wa, target: '_blank', rel: 'noopener', text: 'WhatsApp' }) : ''));
    } else {
      filas.push(filaX('Teléfono', '—'));
    }
    filas.push(filaX('Mail', p.email ? el('a', { href: `mailto:${p.email}`, text: p.email }) : '—'));
    filas.push(filaX('Patente', p.patente || '—'));
    filas.push(filaX('Notas', p.notas || '—'));
    filas.push(filaX('Vino', vinoTexto(p)));
    const estadias = ex.estadias.map((e) => {
      const tags = [];
      if (e.estado === 'cancelada') tags.push(el('span', { class: 'tag tag--cancelada', text: 'Cancelada' }));
      else if (!e.vino) tags.push(el('span', { class: 'tag tag--cancelada', text: 'No vino' }));
      else if (e.llegada > hoy()) tags.push(el('span', { class: 'tag tag--pendiente', text: 'Próxima' }));
      return el('li', {}, el('button', { type: 'button', class: 'item', onclick: () => irX({ tipo: 'estadia', id: e.reservaId }) },
        el('div', {},
          el('div', { class: 'item__titulo' }, `${fechaCorta(e.llegada)} → ${fechaCorta(e.salida)}`, ' ', ...tags),
          el('div', { class: 'item__sub', text: e.reservo ? 'Hizo la reserva' : `Vino con ${e.titular}` })),
        el('span', { class: 'item__flecha', 'aria-hidden': 'true', text: '›' })));
    });
    $('[data-x-cuerpo]').replaceChildren(
      el('dl', { class: 'datos' }, filas),
      el('h3', { class: 'sub', text: 'Sus estadías' }),
      el('ul', { class: 'lista' }, estadias));
    $('[data-x-pie]').append(el('button', {
      type: 'button', class: 'btn btn--line', text: 'Modificar datos',
      onclick: () => {
        dlgX.close();
        abrirHuesped(p, (clave) => abrirExpediente(clave));
      },
    }));
    $('[data-x-pie]').hidden = false;
  }

  // Una estadía: cómo está, quién la reservó (con su contacto) y quiénes vinieron
  function pintarEstadiaX(d) {
    const r = d.reserva;
    const h = r.huesped || {};
    const h0 = hoy();
    $('[data-x-nombre]').textContent = `${fechaCorta(r.llegada)} → ${fechaCorta(r.salida)}`;
    let estadoTexto = ESTADOS[r.estado] || r.estado;
    if (r.estado !== 'cancelada') {
      if (r.salida <= h0) estadoTexto = 'Terminada';
      else if (r.llegada <= h0) estadoTexto = 'En el departamento ahora';
      else estadoTexto += `, llega ${cuandoLlega(r)}`;
    }
    const empezo = r.estado !== 'cancelada' && r.llegada <= h0;
    const filas = [filaX('Estado', estadoTexto), filaX('Noches', String(noches(r.llegada, r.salida)))];
    filas.push(filaX('Reservó', h.nombre || nombreDe(r)));
    if (h.telefono) {
      const wa = linkWhatsApp(h.telefono);
      filas.push(filaX('Teléfono', el('a', { href: `tel:${h.telefono.replace(/[^\d+]/g, '')}`, text: h.telefono }),
        wa ? el('a', { class: 'dato__extra', href: wa, target: '_blank', rel: 'noopener', text: 'WhatsApp' }) : ''));
    }
    if (h.email) filas.push(filaX('Mail', el('a', { href: `mailto:${h.email}`, text: h.email })));

    const personas = [{ ...h, rol: 'Hizo la reserva', noVino: r.titularNoVino }];
    for (const a of d.acompanantes || []) personas.push({ ...a, rol: 'Acompañante' });
    const lista = personas.filter((p) => p.nombre).map((p) => {
      const clave = claveDe(p);
      const sub = [p.rol, p.dni ? `${documentoTexto(p)}` : '', p.nacionalidad && p.nacionalidad !== 'AR' ? nacionalidadTexto(p) : ''].filter(Boolean).join(', ');
      const nombre = clave
        ? el('button', { type: 'button', class: 'persona-x__nombre', text: p.nombre, onclick: () => irX({ tipo: 'persona', clave }) })
        : el('b', { text: p.nombre });
      // Solo cuando la estadía ya empezó se marca quién vino
      const asistencia = empezo && clave ? el('div', { class: 'segmento segmento--chico', role: 'group', 'aria-label': `¿${p.nombre} vino?` },
        ...[['Vino', true], ['No vino', false]].map(([txt, vino]) => el('button', {
          type: 'button', 'aria-pressed': String(!p.noVino === vino), text: txt,
          onclick: async (e) => {
            if (!p.noVino === vino) return;
            const grupo = e.target.parentElement;
            try {
              await api('PUT', `/reservas/${r.id}/asistencia`, { clave, vino });
              p.noVino = !vino;
              $$('button', grupo).forEach((b, i) => b.setAttribute('aria-pressed', String(i === (vino ? 0 : 1))));
              toast(vino ? `Listo: ${primerNombre(p.nombre)} vino.` : `Listo: ${primerNombre(p.nombre)} no vino.`);
            } catch (err) { toast(err.message, { error: true }); }
          },
        }))) : (p.noVino ? el('span', { class: 'tag tag--cancelada', text: 'No vino' }) : '');
      return el('li', { class: 'persona-x' }, el('div', {}, nombre, el('div', { class: 'item__sub', text: sub })), asistencia);
    });

    $('[data-x-cuerpo]').replaceChildren(
      el('dl', { class: 'datos' }, filas),
      el('h3', { class: 'sub', text: empezo ? 'Quiénes vinieron' : 'Quiénes vienen' }),
      empezo ? el('p', { class: 'small muted', text: 'Si alguien no vino, marcalo.' }) : '',
      el('ul', { class: 'lista' }, lista.length ? lista : [el('li', { class: 'vacio', text: 'Todavía no se cargaron las personas.' })]));
    $('[data-x-pie]').append(el('button', {
      type: 'button', class: 'btn btn--dark', text: 'Abrir la reserva',
      onclick: () => { dlgX.close(); abrirReserva(r.id); },
    }));
    $('[data-x-pie]').hidden = false;
  }
  $('[data-buscar-huesped]').addEventListener('input', () => {
    clearTimeout(huespedTimer);
    huespedTimer = setTimeout(() => verHuespedes().catch((err) => toast(err.message, { error: true })), 250);
  });

  const dlgH = $('[data-dialogo-huesped]');
  const formH = $('[data-form-huesped]');
  let huespedActual = null;

  // Modificar los datos de una persona (desde Huéspedes o desde su ficha).
  // Todos tienen los mismos datos, hayan reservado o venido de acompañante.
  // alGuardar recibe la clave nueva (cambia si se corrige el documento).
  function abrirHuesped(p, alGuardar) {
    huespedActual = { clave: p.clave, alGuardar, persona: { nombre: p.nombre || '', dni: p.dni || '', nacionalidad: p.nacionalidad || 'AR', tipoDoc: p.tipoDoc || '', sexo: p.sexo || '', verificado: !!p.verificado, nacimiento: p.nacimiento || '' } };
    huespedActual.fila = campoPersona(huespedActual.persona, { id: 'h', docOpcional: true });
    $('[data-h-persona]').replaceChildren(huespedActual.fila.caja);
    for (const k of ['email', 'telefono', 'patente', 'notas']) formH.elements[k].value = p[k] || '';
    $('[data-error-huesped]').hidden = true;
    dlgH.showModal();
  }

  formH.addEventListener('submit', async (e) => {
    e.preventDefault();
    const p = huespedActual;
    const x = $('[data-error-huesped]');
    x.hidden = true;
    const listo = ocupado(e.submitter || formH.querySelector('[type=submit]'), 'Guardando…');
    try {
      await p.fila.listo();
      const d = p.persona;
      const problema = problemaPersona(d, 'de esta persona', { docOpcional: true, sexoObligatorio: false });
      if (problema) throw new Error(problema);
      const body = { clave: p.clave, nacionalidad: d.nacionalidad, tipoDoc: d.tipoDoc, sexo: d.sexo, nombre: d.nombre, dni: d.dni };
      for (const k of ['email', 'telefono', 'patente', 'notas']) body[k] = formH.elements[k].value;
      const out = await api('PUT', '/personas', body);
      dlgH.close();
      toast('Datos guardados.');
      cargarReservas(estado.cargadoDesde).catch(() => {});
      if (!$('[data-vista="huespedes"]').hidden) verHuespedes().catch(() => {});
      if (p.alGuardar) p.alGuardar(out.clave);
    } catch (err) {
      x.textContent = err.message;
      x.hidden = false;
    }
    listo();
  });

  // ---------------------------------------------------------------------------
  // Reserva de Airbnb: datos que agrega el dueño

  const dlgA = $('[data-dialogo-airbnb]');
  const formA2 = $('[data-form-airbnb]');
  let airbnbActual = null;

  function abrirAirbnb(a) {
    airbnbActual = a;
    $('[data-da-titulo]').textContent = a.nombre || 'Reserva de Airbnb';
    $('[data-da-fechas]').textContent = `Del ${fechaLarga(a.desde)} al ${fechaLarga(a.hasta)}, ${plural(noches(a.desde, a.hasta), 'noche', 'noches')}.`;
    const info = [];
    if (a.codigo) info.push(`Código ${a.codigo}`);
    if (a.telefonoFinal) info.push(`teléfono que termina en ${a.telefonoFinal}`);
    $('[data-da-airbnb]').textContent = info.length ? `Airbnb: ${info.join(', ')}.` : '';
    formA2.elements.nombre.value = a.nombre || '';
    formA2.elements.personas.value = String(a.personas || 0);
    formA2.elements.telefono.value = a.telefono || '';
    formA2.elements.nota.value = a.nota || '';
    $('[data-error-airbnb]').hidden = true;
    const acciones = [];
    if (a.link) acciones.push(el('a', { class: 'btn btn--line btn--sm', href: a.link, target: '_blank', rel: 'noopener', text: 'Ver en Airbnb' }));
    const wa = linkWhatsApp(a.telefono);
    if (wa) acciones.push(el('a', { class: 'btn btn--wa btn--sm', href: wa, target: '_blank', rel: 'noopener', text: 'WhatsApp' }));
    $('[data-acciones-airbnb]').replaceChildren(...acciones);
    dlgA.showModal();
  }

  formA2.addEventListener('submit', async (e) => {
    e.preventDefault();
    const f = formA2.elements;
    if (!Number(f.personas.value)) {
      const p = $('[data-error-airbnb]');
      p.textContent = 'Elegí cuántas personas vienen.';
      p.hidden = false;
      f.personas.focus();
      return;
    }
    const body = { nombre: f.nombre.value, personas: Number(f.personas.value) || 0, telefono: f.telefono.value, nota: f.nota.value };
    const listo = ocupado(e.submitter || formA2.querySelector('[type=submit]'), 'Guardando…');
    try {
      await api('PUT', `/airbnb/${encodeURIComponent(airbnbActual.clave)}`, body);
      dlgA.close();
      toast('Datos guardados.');
      await cargarReservas(estado.cargadoDesde);
      ruta();
    } catch (err) {
      const p = $('[data-error-airbnb]');
      p.textContent = err.message;
      p.hidden = false;
    }
    listo();
  });

  // ---------------------------------------------------------------------------
  // Números

  async function verNumeros() {
    $('[data-anio]').textContent = estado.anio;
    $('[data-kpis]').replaceChildren(cargando());
    $('[data-tabla-meses]').replaceChildren();
    $('[data-tabla-total]').replaceChildren();
    const [st, hist] = await Promise.all([api('GET', `/estadisticas?anio=${estado.anio}`), api('GET', '/historial')]);
    const pct = (x) => `${Math.round(x * 100)}%`;
    const t = st.total;
    const kpi = (etq, valor, detalle) => el('div', {}, el('dt', { text: etq }), el('dd', {}, valor, detalle ? el('small', { text: detalle }) : ''));
    const kpis = [
      kpi('Ocupación', pct(t.ocupacion)),
      kpi('Noches vendidas', String(t.directas + t.airbnb), `${plural(t.directas, 'directa', 'directas')}, ${t.airbnb} de Airbnb`),
      kpi('Ingresos', pesos(t.ingresos), 'de reservas directas'),
      kpi('Por cobrar', pesos(st.saldoPendiente), plural(st.conSaldo, 'reserva', 'reservas')),
    ];
    const fila = (m, tag = 'td') => el('tr', {},
      el(tag, { text: m.nombre }),
      el(tag, {}, el('span', { class: 'barra' }, el('i', { style: `width:${Math.round(m.ocupacion * 100)}%` })), pct(m.ocupacion)),
      el(tag, { text: m.directas }), el(tag, { text: m.airbnb }), el(tag, { text: m.bloqueadas }),
      el(tag, { text: m.ingresos ? pesos(m.ingresos) : '—' }), el(tag, { text: m.cobrado ? pesos(m.cobrado) : '—' }));
    const pm = st.porMetodo || {};
    const nombresMetodo = { transferencia: 'transferencia', efectivo: 'efectivo', mercadopago: 'Mercado Pago', otro: 'otras formas', '': 'sin forma de pago cargada' };
    const partesMetodo = Object.keys(nombresMetodo).filter((k) => pm[k]).map((k) => `${pesos(pm[k])} por ${nombresMetodo[k]}`);
    if (partesMetodo.length) kpis.push(kpi('Cobrado', partesMetodo.join(', ')));
    $('[data-kpis]').replaceChildren(...kpis);
    $('[data-tabla-meses]').replaceChildren(...st.meses.map((m) => fila(m)));
    $('[data-tabla-total]').replaceChildren(fila(t));
    $('[data-nota-numeros]').textContent = 'Directas, Airbnb y bloqueadas son noches. Los ingresos son solo de reservas directas confirmadas (Airbnb no comparte precios en su calendario) y se reparten por noche. '
      + (st.desdeAirbnb ? `Las estadías de Airbnb se registran desde el ${fechaCorta(st.desdeAirbnb)}.` : 'Las estadías de Airbnb se empiezan a registrar desde que se conecta el calendario.');
    renderHistorial($('[data-historial]'), hist.historial);
  }
  $$('[data-anio-mover]').forEach((b) => b.addEventListener('click', () => {
    estado.anio += Number(b.dataset.anioMover);
    verNumeros().catch((err) => toast(err.message, { error: true }));
  }));

  // ---------------------------------------------------------------------------
  // Ajustes

  const formA = $('[data-ajustes]');
  // Si falta algo en una parte cerrada, se abre para que se vea
  formA.addEventListener('invalid', (e) => {
    const d = e.target.closest('details');
    if (d) d.open = true;
  }, true);

  function filaRegla(r = {}) {
    const fila = el('div', { class: 'fila fila--3', style: 'align-items:end' },
      el('div', { class: 'campo' }, el('label', { class: 'obligatorio', text: 'Llegadas desde' }), el('input', { type: 'date', value: r.desde || '', 'data-r': 'desde', required: true })),
      el('div', { class: 'campo' }, el('label', { class: 'obligatorio', text: 'Hasta' }), el('input', { type: 'date', value: r.hasta || '', 'data-r': 'hasta', required: true })),
      el('div', { class: 'campo', style: 'display:flex;gap:8px;align-items:end' },
        el('div', { style: 'flex:1' }, el('label', { class: 'obligatorio', text: 'Noches' }), el('input', { type: 'number', min: '1', max: '30', value: r.noches || 2, 'data-r': 'noches', required: true })),
        el('button', { type: 'button', class: 'btn btn--danger btn--icon', 'aria-label': 'Quitar temporada', text: '×', onclick: () => fila.remove() })));
    return fila;
  }

  async function estadoAFIP() {
    const p = $('[data-arca-estado]');
    p.textContent = 'Cargando…';
    try {
      const r = await api('GET', '/arca');
      p.textContent = {
        ok: 'Funciona: al poner un DNI argentino, el nombre se completa solo con el del padrón de AFIP.',
        sin_configurar: 'Todavía no está conectado: mientras tanto, los nombres se escriben a mano. Para conectarlo hace falta el certificado de AFIP (la guía está en el README del proyecto).',
        error: 'AFIP no está respondiendo. Mientras tanto, los nombres se escriben a mano.',
      }[r.estado] || '';
    } catch (err) {
      p.textContent = err.message;
    }
  }
  $('[data-card-arca]').addEventListener('toggle', (e) => { if (e.target.open) estadoAFIP(); });

  function renderAjustes() {
    const a = estado.ajustes;
    const r = estado.resumen;
    formA.elements.horaEntrada.value = a.horaEntrada || '';
    formA.elements.horaSalida.value = a.horaSalida || '';
    formA.elements.indicaciones.value = a.indicaciones || '';
    formA.elements.minimoNoches.value = a.minimoNoches || 1;
    formA.elements.diasRecordatorio.value = a.diasRecordatorio || 2;
    formA.elements.linkResena.value = a.linkResena || '';
    for (const k of ['mailRecordatorio', 'mailResena', 'mailResumen', 'mailAvisoAirbnb']) formA.elements[k].checked = !!a[k];
    for (const k of ['pagoAlias', 'pagoCbu', 'pagoTitular', 'pagoBanco', 'normas']) formA.elements[k].value = a[k] || '';
    formA.elements.senaPorcentaje.value = a.senaPorcentaje ?? 30;
    $('[data-reglas]').replaceChildren(...(a.reglas || []).map(filaRegla));

    const textos = {
      en_vivo: 'El calendario de Airbnb se está leyendo bien.',
      copia: 'Airbnb no respondió en la última lectura: se usa la última copia buena.',
      sin_conexion: 'No se pudo leer nunca el calendario de Airbnb. Revisá el link (AIRBNB_ICAL_URL).',
      sin_configurar: 'Falta cargar el link de exportación del calendario de Airbnb (AIRBNB_ICAL_URL).',
    };
    $('[data-airbnb-detalle]').textContent = `${textos[r.airbnb] || ''}${r.actualizado ? ` Última lectura: ${momento(r.actualizado)}.` : ''}`;
    $('[data-link-export]').hidden = !r.exportar;
    $('[data-link-export-input]').value = r.exportar || '';
  }

  $('[data-agregar-regla]').addEventListener('click', () => $('[data-reglas]').append(filaRegla()));

  formA.addEventListener('submit', async (e) => {
    e.preventDefault();
    const msg = $('[data-ajustes-msg]');
    const f = formA.elements;
    const body = {
      horaEntrada: f.horaEntrada.value,
      horaSalida: f.horaSalida.value,
      indicaciones: f.indicaciones.value,
      minimoNoches: Number(f.minimoNoches.value) || 1,
      diasRecordatorio: Number(f.diasRecordatorio.value) || 2,
      linkResena: f.linkResena.value,
      mailRecordatorio: f.mailRecordatorio.checked,
      mailResena: f.mailResena.checked,
      mailResumen: f.mailResumen.checked,
      mailAvisoAirbnb: f.mailAvisoAirbnb.checked,
      pagoAlias: f.pagoAlias.value,
      pagoCbu: f.pagoCbu.value,
      pagoTitular: f.pagoTitular.value,
      pagoBanco: f.pagoBanco.value,
      senaPorcentaje: Number(f.senaPorcentaje.value) || 0,
      normas: f.normas.value,
      reglas: $$('[data-reglas] > .fila').map((fila) => ({
        desde: $('[data-r="desde"]', fila).value,
        hasta: $('[data-r="hasta"]', fila).value,
        noches: Number($('[data-r="noches"]', fila).value) || 1,
      })),
    };
    msg.textContent = '';
    const listo = ocupado(e.submitter || formA.querySelector('[type=submit]'), 'Guardando…');
    try {
      estado.ajustes = await api('PUT', '/ajustes', body);
      toast('Ajustes guardados.');
      await cargarResumen();
    } catch (err) {
      msg.textContent = err.message;
    }
    listo();
  });

  $('[data-copiar]').addEventListener('click', async () => {
    const input = $('[data-link-export-input]');
    try {
      await navigator.clipboard.writeText(input.value);
      toast('Link copiado.');
    } catch {
      input.select();
      toast('Seleccioná el link y copialo.');
    }
  });

  // Instalar como app
  let pedidoInstalar = null;
  window.addEventListener('beforeinstallprompt', (e) => {
    e.preventDefault();
    pedidoInstalar = e;
    $('[data-instalar]').hidden = false;
  });
  $('[data-instalar]').addEventListener('click', async () => {
    if (!pedidoInstalar) return;
    pedidoInstalar.prompt();
    await pedidoInstalar.userChoice.catch(() => {});
    pedidoInstalar = null;
    $('[data-instalar]').hidden = true;
  });
  $('[data-year]').textContent = String(new Date().getFullYear());

  if ('serviceWorker' in navigator) {
    navigator.serviceWorker.register('sw.js', { scope: './' }).catch(() => {});
  }

  // ---------------------------------------------------------------------------

  iniciar().catch((err) => {
    if (err.status !== 401) {
      mostrarLogin();
      $('[data-login-msg]').textContent = err.message;
    }
  });
})();
