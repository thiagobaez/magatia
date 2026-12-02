/* Panel de reservas de Magatia.
   Habla con el Worker en la misma carpeta que la página (panel.magatia.com.ar/
   en producción, localhost:8787/api/admin/ en la compu). Sin dependencias. */
'use strict';

(() => {
  const $ = (sel, root = document) => root.querySelector(sel);
  const $$ = (sel, root = document) => [...root.querySelectorAll(sel)];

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
    filtroConsultas: 'nueva',
    destacarConsulta: null,
    // Editor de reserva
    editando: null,       // reserva que se está editando (o null si es nueva)
    tipo: 'reserva',
    huespedId: 0,
    consultaId: 0,
    forzar: false,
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
    clearTimeout(toastTimer);
    toastTimer = setTimeout(() => { t.hidden = true; }, link ? ms * 1.6 : ms);
  }

  // ---------------------------------------------------------------------------
  // Sesión y navegación

  function mostrarLogin() {
    $$('[data-vista]').forEach((v) => { v.hidden = v.dataset.vista !== 'login'; });
    $('[data-tabs]').hidden = true;
    $('[data-salir]').hidden = true;
    $('[data-nueva]').hidden = true;
    $('[data-estado-airbnb]').hidden = true;
    $$('dialog[open]').forEach((d) => d.close());
    setTimeout(() => $('#password').focus(), 50);
  }

  $('[data-login]').addEventListener('submit', async (e) => {
    e.preventDefault();
    const msg = $('[data-login-msg]');
    const btn = e.target.querySelector('button');
    msg.textContent = '';
    btn.disabled = true;
    try {
      await api('POST', '/ingresar', { password: $('#password').value });
      $('#password').value = '';
      await iniciar();
    } catch (err) {
      msg.textContent = err.message;
    } finally {
      btn.disabled = false;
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
    ruta();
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

  const VISTAS = ['calendario', 'reservas', 'consultas', 'huespedes', 'numeros', 'ajustes'];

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
    $$('[data-tab]').forEach((a) => {
      if (a.dataset.tab === h) a.setAttribute('aria-current', 'page');
      else a.removeAttribute('aria-current');
    });
    const render = { calendario: renderCalendario, reservas: renderReservas, consultas: verConsultas, huespedes: verHuespedes, numeros: verNumeros, ajustes: renderAjustes }[h];
    Promise.resolve(render()).catch((err) => toast(err.message, { error: true }));
  }
  window.addEventListener('hashchange', ruta);

  // ---------------------------------------------------------------------------
  // Calendario

  // Todas las estadías (directas y de Airbnb) como eventos del calendario
  function eventos() {
    const out = [];
    for (const r of estado.reservas) {
      if (!ocupa(r)) continue;
      const clase = r.tipo === 'bloqueo' ? 'bloqueo' : (r.estado === 'pendiente' ? 'pendiente' : 'manual');
      out.push({ clase, nombre: nombreDe(r), desde: r.llegada, hasta: r.salida, reserva: r });
    }
    for (const a of estado.airbnb) {
      const nombre = a.reserva ? (a.nombre || 'Airbnb') : 'Bloqueado en Airbnb';
      out.push({ clase: a.reserva ? 'airbnb' : 'bloqueo', nombre, desde: a.desde, hasta: a.hasta, airbnb: a });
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
          text: ev.nombre,
        }));
      }
      filas.push(fila);
    }
    return filas;
  }

  async function renderCalendario() {
    const inicio = estado.mes;
    if (inicio < estado.cargadoDesde) await cargarReservas(sumarDias(inicio, -1));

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
      const etiqueta = evs.length ? `${fechaLarga(dia)}: ${evs.map((e) => e.nombre).join(', ')}` : `${fechaLarga(dia)}: libre`;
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
      el('div', { class: 'item__lado' })));
    }
    const tags = [];
    if (r.tipo === 'bloqueo') tags.push(el('span', { class: 'tag tag--bloqueo', text: 'Bloqueo' }));
    else tags.push(el('span', { class: 'tag tag--manual', text: 'Directa' }));
    if (r.estado === 'pendiente') tags.push(el('span', { class: 'tag tag--pendiente', text: 'Pendiente' }));
    if (r.estado === 'cancelada') tags.push(el('span', { class: 'tag tag--cancelada', text: 'Cancelada' }));
    const sub = [`${fechaCorta(r.llegada)} → ${fechaCorta(r.salida)}`, plural(noches(r.llegada, r.salida), 'noche', 'noches')];
    if (r.personas) sub.push(plural(r.personas, 'persona', 'personas'));
    const lado = [];
    if (r.tipo === 'reserva' && r.estado !== 'cancelada' && saldo(r) > 0) lado.push(el('span', { class: 'tag tag--saldo', text: `Saldo ${pesos(saldo(r))}` }));
    return el('li', {}, el('button', { type: 'button', class: 'item', onclick: () => abrirReserva(r.id) },
      el('div', {},
        el('div', { class: 'item__titulo' }, nombreDe(r), ' ', tags),
        el('div', { class: 'item__sub', text: sub.join(', ') })),
      el('div', { class: 'item__lado' }, lado)));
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
    if (estado.filtroReservas !== 'proximas' && estado.cargadoDesde > '2000-01-01') await cargarReservas('2000-01-01');
    const h = hoy();
    let lista = estadias();
    if (estado.filtroReservas === 'proximas') lista = lista.filter(({ r, hasta }) => hasta >= h && (!r || ocupa(r)));
    if (estado.filtroReservas === 'pasadas') lista = lista.filter(({ r, hasta }) => hasta < h && (!r || ocupa(r))).reverse();
    if (estado.filtroReservas === 'canceladas') lista = lista.filter(({ r }) => r && !ocupa(r)).reverse();
    const ul = $('[data-lista-reservas]');
    ul.replaceChildren(...lista.map(itemEstadia));
    if (!lista.length) ul.append(el('li', { class: 'vacio', text: 'No hay reservas para mostrar.' }));
  }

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
    for (const c of lista) {
      const datos = [];
      if (c.llegada) datos.push(el('span', {}, el('b', { text: 'Fechas: ' }), `${fechaCorta(c.llegada)} → ${c.salida ? fechaCorta(c.salida) : '?'}${c.salida ? `, ${plural(noches(c.llegada, c.salida), 'noche', 'noches')}` : ''}`));
      if (c.personas) datos.push(el('span', {}, el('b', { text: 'Personas: ' }), String(c.personas)));
      if (c.email) datos.push(el('a', { href: `mailto:${c.email}?subject=${encodeURIComponent('Tu consulta en Magatia')}`, text: c.email }));
      if (c.telefono) datos.push(el('a', { href: `tel:${c.telefono.replace(/[^\d+]/g, '')}`, text: c.telefono }));

      const disp = disponibilidadConsulta(c);
      let dispEl = null;
      if (disp && c.estado === 'nueva') {
        dispEl = disp.length
          ? el('p', { class: 'aviso aviso--error small', text: `Ojo: esas fechas ya están ocupadas (${disp.join(', ')}).` })
          : el('p', { class: 'small', style: 'color:var(--verde);font-weight:600;margin:4px 0', text: 'Esas fechas están libres.' });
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

      const art = el('article', { class: `consulta${c.id === estado.destacarConsulta ? ' is-destacada' : ''}`, id: `consulta-${c.id}` },
        el('div', { class: 'consulta__head' }, el('h3', { text: c.nombre }), el('span', { class: 'small muted', text: momento(c.creada) })),
        el('div', { class: 'consulta__datos' }, datos),
        c.mensaje ? el('p', { class: 'consulta__msg', text: c.mensaje }) : null,
        dispEl,
        acciones);
      cont.append(art);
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
    campo('nombre').required = tipo === 'reserva';
    const ex = estado.editando;
    $('[data-dr-titulo]').textContent = ex
      ? (tipo === 'bloqueo' ? 'Bloqueo de fechas' : nombreDe(ex))
      : (tipo === 'bloqueo' ? 'Bloquear fechas' : 'Nueva reserva');
    actualizarAvisoMail();
  }
  $$('[data-tipo]', dlg).forEach((b) => b.addEventListener('click', () => setTipo(b.dataset.tipo)));

  function limpiarEditor() {
    form.reset();
    estado.forzar = false;
    estado.huespedId = 0;
    estado.consultaId = 0;
    $('[data-choques]').hidden = true;
    $('[data-error-reserva]').hidden = true;
    $('[data-sugerencias]').hidden = true;
    $('[data-ficha-ayuda]').hidden = true;
    $('[data-ficha-extra]').open = false;
  }

  function llenarHuesped(h) {
    campo('nombre').value = h.nombre || '';
    campo('email').value = h.email || '';
    campo('telefono').value = h.telefono || '';
    campo('dni').value = h.dni || '';
    campo('patente').value = h.patente || '';
    campo('notasHuesped').value = h.notas || '';
    estado.huespedId = h.id || 0;
    const ayuda = $('[data-ficha-ayuda]');
    if (h.id) {
      ayuda.replaceChildren(
        `Ficha de ${h.nombre}${h.estadias ? ` (${plural(h.estadias, 'estadía', 'estadías')})` : ''}. Si cambiás sus datos se actualiza la ficha. `,
        el('a', { href: '#', text: 'Es otra persona', onclick: (e) => { e.preventDefault(); estado.huespedId = 0; ayuda.hidden = true; } }));
      ayuda.hidden = false;
      if (h.dni || h.patente || h.notas) $('[data-ficha-extra]').open = true;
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
    $('[data-solo-existente]').hidden = true;
    $('[data-eliminar]').hidden = true;
    $('[data-guardar]').textContent = 'Guardar';
    setTipo(pre.tipo || 'reserva');
    actualizarNoches();
    dlg.showModal();
    if (!pre.huesped) setTimeout(() => (pre.llegada ? campo('nombre') : campo('nombre')).focus(), 50);
  }

  async function abrirReserva(id) {
    let data;
    try {
      data = await api('GET', `/reservas/${id}`);
    } catch (err) {
      return toast(err.message, { error: true });
    }
    const r = data.reserva;
    estado.editando = r;
    limpiarEditor();
    campo('llegada').value = r.llegada;
    campo('salida').value = r.salida;
    campo('estado').value = r.estado;
    campo('personas').value = String(r.personas || 0);
    campo('precio').value = r.precio || '';
    campo('nota').value = r.nota || '';
    campo('titulo').value = r.titulo || '';
    if (r.huesped) llenarHuesped(r.huesped);
    $('[data-ficha-ayuda]').hidden = true;
    $('[data-solo-existente]').hidden = false;
    $('[data-eliminar]').hidden = false;
    $('[data-guardar]').textContent = 'Guardar cambios';
    setTipo(r.tipo);
    actualizarNoches();
    renderCobros(r);
    renderLink(r, data);
    renderWhatsApp(r);
    renderHistorial($('[data-historial-reserva]'), data.historial);
    $('[data-p-fecha]').value = hoy();
    if (!dlg.open) dlg.showModal();
  }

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

  function actualizarAvisoMail() {
    const p = $('[data-aviso-mail]');
    if (estado.tipo !== 'reserva') { p.hidden = true; return; }
    const email = campo('email').value.trim();
    const nuevo = campo('estado').value;
    const antes = estado.editando ? estado.editando.estado : null;
    let txt = '';
    if (nuevo === 'pendiente') txt = 'Pendiente: las fechas quedan bloqueadas en la web y en Airbnb, pero al huésped no le llega nada todavía.';
    else if (nuevo === 'confirmada' && antes !== 'confirmada') txt = email ? `Al guardar, le mandamos la confirmación a ${email}.` : 'No tiene mail: después de guardar, avisale por WhatsApp.';
    else if (nuevo === 'confirmada') txt = email ? `Si cambiás fechas, personas o precio, le avisamos a ${email}.` : 'No tiene mail: si cambiás algo, avisale por WhatsApp.';
    else if (nuevo === 'cancelada' && antes === 'confirmada') txt = email ? `Al guardar, le avisamos a ${email} que la reserva se canceló. Las fechas quedan libres.` : 'Las fechas quedan libres. No tiene mail: avisale por WhatsApp.';
    else if (nuevo === 'cancelada') txt = 'Las fechas quedan libres.';
    p.textContent = txt;
    p.hidden = !txt;
  }
  campo('estado').addEventListener('change', actualizarAvisoMail);
  campo('email').addEventListener('input', actualizarAvisoMail);

  // Sugerencias de fichas existentes al escribir el nombre
  let buscarTimer;
  campo('nombre').addEventListener('input', () => {
    clearTimeout(buscarTimer);
    const q = campo('nombre').value.trim();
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
  });

  function datosReserva() {
    const tipo = estado.tipo;
    const body = {
      tipo,
      estado: tipo === 'bloqueo' ? 'confirmada' : campo('estado').value,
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
      body.huesped = {
        id: estado.huespedId || undefined,
        nombre: campo('nombre').value,
        email: campo('email').value,
        telefono: campo('telefono').value,
        dni: campo('dni').value,
        patente: campo('patente').value,
        notas: campo('notasHuesped').value,
      };
    }
    return body;
  }

  form.addEventListener('submit', async (e) => {
    e.preventDefault();
    await guardarReserva();
  });

  async function guardarReserva() {
    const err = $('[data-error-reserva]');
    err.hidden = true;
    $('[data-choques]').hidden = true;
    if (!campo('llegada').value || !campo('salida').value) {
      err.textContent = 'Completá la llegada y la salida.';
      err.hidden = false;
      return;
    }
    if (estado.tipo === 'reserva' && !campo('nombre').value.trim()) {
      err.textContent = 'Poné el nombre del huésped.';
      err.hidden = false;
      campo('nombre').focus();
      return;
    }
    const btn = $('[data-guardar]');
    btn.disabled = true;
    try {
      const ex = estado.editando;
      const res = ex ? await api('PUT', `/reservas/${ex.id}`, datosReserva()) : await api('POST', '/reservas', datosReserva());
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
        $('[data-choques]').hidden = false;
        $('[data-choques]').scrollIntoView({ block: 'nearest' });
      } else {
        err.textContent = e2.message;
        err.hidden = false;
      }
    } finally {
      btn.disabled = false;
      estado.forzar = false;
    }
  }

  $('[data-forzar]').addEventListener('click', () => {
    estado.forzar = true;
    guardarReserva();
  });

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
      dlg.close();
      toast('Eliminada.');
      await Promise.all([cargarReservas(estado.cargadoDesde), cargarResumen()]);
      ruta();
    } catch (err) {
      toast(err.message, { error: true });
    }
  });

  // Cobros
  function renderCobros(r) {
    const sec = $('[data-seccion-pagos]');
    sec.hidden = r.tipo !== 'reserva';
    if (sec.hidden) return;
    $('[data-cobro]').replaceChildren(
      el('div', {}, el('span', { text: 'Total' }), el('b', { text: r.precio ? pesos(r.precio) : '—' })),
      el('div', {}, el('span', { text: 'Pagado' }), el('b', { text: pesos(r.cobrado) })),
      el('div', {}, el('span', { text: 'Saldo' }), el('b', { text: r.precio ? pesos(saldo(r)) : '—', style: saldo(r) > 0 ? 'color:var(--rojo)' : '' })));
    const ul = $('[data-pagos]');
    ul.replaceChildren(...(r.pagos || []).map((p) => el('li', {},
      el('span', {}, el('b', { text: pesos(p.monto) }), ` ${fechaCorta(p.fecha)}${p.concepto ? `, ${p.concepto}` : ''}`),
      el('button', { type: 'button', class: 'btn btn--danger btn--sm', 'aria-label': `Quitar pago de ${pesos(p.monto)}`, text: 'Quitar', onclick: () => quitarPago(p) }))));
  }

  $('[data-agregar-pago]').addEventListener('click', async () => {
    const r = estado.editando;
    const monto = Math.round(Number($('[data-p-monto]').value));
    if (!monto || monto <= 0) return toast('Poné el monto del pago.', { error: true });
    try {
      const res = await api('POST', `/reservas/${r.id}/pagos`, { monto, fecha: $('[data-p-fecha]').value || hoy(), concepto: $('[data-p-concepto]').value });
      $('[data-p-monto]').value = '';
      $('[data-p-concepto]').value = '';
      avisarResultado(res, 'Pago registrado.');
      await abrirReserva(r.id);
      cargarReservas(estado.cargadoDesde).then(ruta).catch(() => {});
    } catch (err) {
      toast(err.message, { error: true });
    }
  });

  async function quitarPago(p) {
    if (!confirm(`¿Quitar el pago de ${pesos(p.monto)}?`)) return;
    try {
      const res = await api('DELETE', `/pagos/${p.id}`);
      avisarResultado(res, 'Pago quitado.');
      await abrirReserva(estado.editando.id);
      cargarReservas(estado.cargadoDesde).then(ruta).catch(() => {});
    } catch (err) {
      toast(err.message, { error: true });
    }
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

  function renderWhatsApp(r) {
    const sec = $('[data-seccion-whatsapp]');
    const tel = r.huesped && r.huesped.telefono;
    sec.hidden = r.tipo !== 'reserva' || !linkWhatsApp(tel);
    if (sec.hidden) return;
    const botones = [];
    const b = (texto, tipo) => el('a', { class: 'btn btn--wa btn--sm', href: linkWhatsApp(tel, mensajeWhatsApp(r, tipo)), target: '_blank', rel: 'noopener', text: texto });
    if (r.estado === 'cancelada') botones.push(b('Avisar la cancelación', 'cancelacion'));
    else {
      botones.push(b('Confirmación', 'confirmacion'), b('Recordatorio', 'recordatorio'));
      if (saldo(r) > 0) botones.push(b('Pedir el saldo', 'saldo'));
    }
    botones.push(el('a', { class: 'btn btn--line btn--sm', href: linkWhatsApp(tel), target: '_blank', rel: 'noopener', text: 'Chat vacío' }));
    $('[data-botones-wa]').replaceChildren(...botones);
  }

  // ---------------------------------------------------------------------------
  // Link para el huésped

  const SECCIONES_LINK = { acompanantes: 'acompañantes', pago: 'seña', comprobante: 'comprobante', normas: 'normas' };
  let linkReserva = null;

  function guardarPreferencia(clave, valor) {
    try { localStorage.setItem(`magatia-link-${clave}`, JSON.stringify(valor)); } catch { /* sin almacenamiento */ }
  }
  function preferencia(clave, porDefecto) {
    try { const v = localStorage.getItem(`magatia-link-${clave}`); return v === null ? porDefecto : JSON.parse(v); } catch { return porDefecto; }
  }

  function renderLink(r, data) {
    linkReserva = r;
    const sec = $('[data-seccion-link]');
    const cont = $('[data-link-estado]');
    $('[data-link-armar]').hidden = true;
    const activa = r.tipo === 'reserva' && r.estado !== 'cancelada';
    const invs = data.invitaciones || [];
    const inv = invs.find((i) => !i.anulada);
    const conDatos = invs.find((i) => i.completada);
    const conComprobante = invs.find((i) => i.comprobanteSubido);
    sec.hidden = !activa && !conDatos && !conComprobante;
    if (sec.hidden) return;

    const partes = [];
    if (inv) {
      const pide = inv.secciones.map((x) => (x === 'pago' && inv.sena ? `seña de ${pesos(inv.sena)}` : SECCIONES_LINK[x]));
      const por = { mail: ', mandado por mail', whatsapp: ', para mandar por WhatsApp' }[inv.enviadaPor] || '';
      partes.push(el('p', { class: 'small', text: `Creado el ${momento(inv.creada)}${por}. Pide sus datos${pide.length ? `, ${pide.join(', ')}` : ''}. Al completarlo, la reserva ${inv.alCompletar === 'confirmar' ? 'se confirma sola' : 'queda pendiente'}.` }));
      partes.push(inv.completada
        ? el('p', { class: 'link-ok', text: `Completado el ${momento(inv.completada)}` })
        : el('p', { class: 'link-espera', text: 'Todavía no lo completó' }));
    }

    // Lo que mandó el huésped (de este link o de uno anterior)
    const datos = [];
    if (conDatos && conDatos.horaLlegada) datos.push(['Llega a las', conDatos.horaLlegada]);
    if (conDatos && conDatos.normasAceptadas) datos.push(['Normas', `aceptadas el ${momento(conDatos.normasAceptadas)}`]);
    for (const [n, a] of (data.acompanantes || []).entries()) datos.push([`Persona ${n + 2}`, `${a.nombre}, DNI ${a.dni}`]);
    if (conDatos && conDatos.comentarios) datos.push(['Comentarios', conDatos.comentarios]);
    if (datos.length) partes.push(el('ul', { class: 'link-datos' }, datos.map(([k, v]) => el('li', {}, el('b', { text: `${k}: ` }), v))));
    if (conComprobante) {
      partes.push(el('p', { class: 'small' }, `Subió el comprobante el ${momento(conComprobante.comprobanteSubido)} · `,
        el('a', { href: `${BASE}/invitaciones/${conComprobante.id}/comprobante`, target: '_blank', rel: 'noopener', text: 'Ver comprobante' })));
    }

    const botones = [];
    if (inv) {
      botones.push(el('button', {
        type: 'button', class: 'btn btn--line btn--sm', text: 'Copiar link',
        onclick: async () => { try { await navigator.clipboard.writeText(inv.link); toast('Link copiado.'); } catch { prompt('Copiá el link:', inv.link); } },
      }));
      const tel = r.huesped && r.huesped.telefono;
      botones.push(el('a', { class: 'btn btn--wa btn--sm', href: linkWhatsApp(tel, data.mensajeLink) || `https://wa.me/?text=${encodeURIComponent(data.mensajeLink || inv.link)}`, target: '_blank', rel: 'noopener', text: 'Mandar por WhatsApp' }));
    }
    if (activa && r.llegada >= hoy()) {
      botones.push(el('button', { type: 'button', class: `btn ${inv ? 'btn--line' : 'btn--gold'} btn--sm`, text: inv ? 'Armar otro' : 'Armar link para el huésped', onclick: () => abrirArmarLink(r) }));
    }
    if (inv) {
      botones.push(el('button', {
        type: 'button', class: 'btn btn--danger btn--sm', text: 'Anular',
        onclick: async () => {
          if (!confirm('¿Anular el link? El huésped ya no va a poder usarlo.')) return;
          try { await api('DELETE', `/invitaciones/${inv.id}`); toast('Link anulado.'); abrirReserva(r.id); } catch (err) { toast(err.message, { error: true }); }
        },
      }));
    }
    if (!inv && !activa) partes.push(el('p', { class: 'small muted', text: 'La reserva está cancelada: no se puede armar un link.' }));
    else if (!inv && r.llegada < hoy()) partes.push(el('p', { class: 'small muted', text: 'La reserva ya empezó: no se puede armar un link.' }));
    if (botones.length) partes.push(el('div', { class: 'acciones' }, botones));
    cont.replaceChildren(...partes);
  }

  function abrirArmarLink(r) {
    const caja = $('[data-link-armar]');
    const secciones = preferencia('secciones', ['acompanantes', 'pago', 'comprobante', 'normas']);
    $$('[data-lk-sec]').forEach((c) => { c.checked = secciones.includes(c.dataset.lkSec); });
    const pct = (estado.ajustes && estado.ajustes.senaPorcentaje) || 0;
    $('[data-lk-sena]').value = r.precio && pct ? Math.round((r.precio * pct) / 100 / 1000) * 1000 : '';
    $('[data-lk-al]').value = preferencia('al', 'pendiente');
    const mail = (r.huesped && r.huesped.email) || '';
    $('[data-lk-mail]').value = mail;
    $('[data-lk-por]').value = mail ? 'mail' : 'whatsapp';
    $('[data-lk-error]').hidden = true;
    actualizarArmar();
    caja.hidden = false;
    const acciones = $('[data-link-estado] .acciones');
    if (acciones) acciones.hidden = true;
    caja.scrollIntoView({ behavior: 'smooth', block: 'nearest' });
  }

  function actualizarArmar() {
    $('[data-lk-sena-campo]').hidden = !$('[data-lk-sec="pago"]').checked;
    $('[data-lk-mail-campo]').hidden = $('[data-lk-por]').value !== 'mail';
  }
  $$('[data-lk-sec]').forEach((c) => c.addEventListener('change', actualizarArmar));
  $('[data-lk-por]').addEventListener('change', actualizarArmar);
  $('[data-lk-cancelar]').addEventListener('click', () => {
    $('[data-link-armar]').hidden = true;
    const acciones = $('[data-link-estado] .acciones');
    if (acciones) acciones.hidden = false;
  });
  // Enter en estos campos no guarda la reserva
  $$('[data-link-armar] input').forEach((i) => i.addEventListener('keydown', (e) => { if (e.key === 'Enter') e.preventDefault(); }));

  $('[data-lk-crear]').addEventListener('click', async () => {
    const r = linkReserva;
    const secciones = $$('[data-lk-sec]').filter((c) => c.checked).map((c) => c.dataset.lkSec);
    const body = {
      secciones,
      sena: secciones.includes('pago') ? Number($('[data-lk-sena]').value) || 0 : 0,
      alCompletar: $('[data-lk-al]').value,
      enviarPor: $('[data-lk-por]').value,
      email: $('[data-lk-mail]').value,
    };
    const boton = $('[data-lk-crear]');
    boton.disabled = true;
    try {
      const out = await api('POST', `/reservas/${r.id}/invitacion`, body);
      guardarPreferencia('secciones', secciones);
      guardarPreferencia('al', body.alCompletar);
      if (body.enviarPor === 'mail' && out.mail === 'enviado') toast(`Link mandado por mail a ${body.email}.`);
      else if (out.mailError) toast(out.mailError, { error: true });
      else if (body.enviarPor === 'whatsapp') toast('Link creado. Tocá "Mandar por WhatsApp" para enviarlo.');
      else toast('Link creado. Copialo y mandáselo.');
      await abrirReserva(r.id);
    } catch (err) {
      const p = $('[data-lk-error]');
      p.textContent = err.message;
      p.hidden = false;
    }
    boton.disabled = false;
  });

  function renderHistorial(ul, eventos) {
    ul.replaceChildren(...eventos.map((ev) => el('li', {},
      el('time', { datetime: ev.momento, text: momento(ev.momento) }),
      el('span', {}, el('b', { text: ev.accion }), ev.detalle ? `: ${ev.detalle}` : ''))));
    if (!eventos.length) ul.append(el('li', { class: 'vacio', text: 'Sin movimientos.' }));
  }

  // ---------------------------------------------------------------------------
  // Huéspedes

  let huespedTimer;
  async function verHuespedes() {
    const q = $('[data-buscar-huesped]').value.trim();
    const { huespedes } = await api('GET', `/huespedes?q=${encodeURIComponent(q)}`);
    const ul = $('[data-lista-huespedes]');
    ul.replaceChildren(...huespedes.map((h) => el('li', {}, el('button', { type: 'button', class: 'item', onclick: () => abrirHuesped(h) },
      el('div', {},
        el('div', { class: 'item__titulo', text: h.nombre }),
        el('div', { class: 'item__sub', text: [h.email, h.telefono, h.patente].filter(Boolean).join(', ') || 'Sin datos de contacto' })),
      el('div', { class: 'item__lado' }, el('span', { class: 'small muted', text: plural(h.estadias || 0, 'estadía', 'estadías') }))))));
    if (!huespedes.length) ul.append(el('li', { class: 'vacio', text: q ? 'No encontramos a nadie con esa búsqueda.' : 'Todavía no hay huéspedes. Se agregan solos al cargar reservas.' }));
  }
  $('[data-buscar-huesped]').addEventListener('input', () => {
    clearTimeout(huespedTimer);
    huespedTimer = setTimeout(() => verHuespedes().catch((err) => toast(err.message, { error: true })), 250);
  });

  const dlgH = $('[data-dialogo-huesped]');
  const formH = $('[data-form-huesped]');
  let huespedActual = null;

  async function abrirHuesped(h) {
    huespedActual = h;
    for (const k of ['nombre', 'email', 'telefono', 'dni', 'patente', 'notas']) formH.elements[k].value = h[k] || '';
    $('[data-error-huesped]').hidden = true;
    const wa = linkWhatsApp(h.telefono);
    $('[data-wa-huesped]').replaceChildren(...(wa ? [el('a', { class: 'btn btn--wa btn--sm', href: wa, target: '_blank', rel: 'noopener', text: 'WhatsApp' })] : []));
    const ul = $('[data-estadias]');
    ul.replaceChildren(el('li', { class: 'vacio', text: 'Cargando…' }));
    dlgH.showModal();
    try {
      const { reservas } = await api('GET', `/huespedes/${h.id}`);
      ul.replaceChildren(...reservas.map((r) => itemEstadia({ r })));
      if (!reservas.length) ul.replaceChildren(el('li', { class: 'vacio', text: 'Sin estadías.' }));
    } catch (err) {
      ul.replaceChildren(el('li', { class: 'vacio', text: err.message }));
    }
  }

  formH.addEventListener('submit', async (e) => {
    e.preventDefault();
    const body = {};
    for (const k of ['nombre', 'email', 'telefono', 'dni', 'patente', 'notas']) body[k] = formH.elements[k].value;
    try {
      await api('PUT', `/huespedes/${huespedActual.id}`, body);
      dlgH.close();
      toast('Ficha guardada.');
      await Promise.all([verHuespedes(), cargarReservas(estado.cargadoDesde)]);
    } catch (err) {
      const p = $('[data-error-huesped]');
      p.textContent = err.message;
      p.hidden = false;
    }
  });
  // Al abrir una estadía desde la ficha, se cierra la ficha
  $('[data-estadias]').addEventListener('click', (e) => { if (e.target.closest('.item')) dlgH.close(); });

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
    const body = { nombre: f.nombre.value, personas: Number(f.personas.value) || 0, telefono: f.telefono.value, nota: f.nota.value };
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
  });

  // ---------------------------------------------------------------------------
  // Números

  async function verNumeros() {
    $('[data-anio]').textContent = estado.anio;
    const [st, hist] = await Promise.all([api('GET', `/estadisticas?anio=${estado.anio}`), api('GET', '/historial')]);
    const pct = (x) => `${Math.round(x * 100)}%`;
    const t = st.total;
    const kpi = (valor, etq) => el('div', { class: 'kpi' }, el('div', { class: 'kpi__valor', text: valor }), el('div', { class: 'kpi__etq', text: etq }));
    $('[data-kpis]').replaceChildren(
      kpi(pct(t.ocupacion), 'Ocupación del año'),
      kpi(String(t.directas + t.airbnb), `Noches vendidas (${plural(t.directas, 'directa', 'directas')}, ${t.airbnb} de Airbnb)`),
      kpi(pesos(t.ingresos), 'Ingresos de reservas directas'),
      kpi(pesos(st.saldoPendiente), `Por cobrar (${plural(st.conSaldo, 'reserva', 'reservas')})`));
    const fila = (m, tag = 'td') => el('tr', {},
      el(tag, { text: m.nombre }),
      el(tag, {}, el('span', { class: 'barra' }, el('i', { style: `width:${Math.round(m.ocupacion * 100)}%` })), pct(m.ocupacion)),
      el(tag, { text: m.directas }), el(tag, { text: m.airbnb }), el(tag, { text: m.bloqueadas }),
      el(tag, { text: m.ingresos ? pesos(m.ingresos) : '—' }), el(tag, { text: m.cobrado ? pesos(m.cobrado) : '—' }));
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

  function filaRegla(r = {}) {
    const fila = el('div', { class: 'fila fila--3', style: 'align-items:end' },
      el('div', { class: 'campo' }, el('label', { text: 'Llegadas desde' }), el('input', { type: 'date', value: r.desde || '', 'data-r': 'desde', required: true })),
      el('div', { class: 'campo' }, el('label', { text: 'Hasta' }), el('input', { type: 'date', value: r.hasta || '', 'data-r': 'hasta', required: true })),
      el('div', { class: 'campo', style: 'display:flex;gap:8px;align-items:end' },
        el('div', { style: 'flex:1' }, el('label', { text: 'Noches' }), el('input', { type: 'number', min: '1', max: '30', value: r.noches || 2, 'data-r': 'noches', required: true })),
        el('button', { type: 'button', class: 'btn btn--danger btn--icon', 'aria-label': 'Quitar temporada', text: '×', onclick: () => fila.remove() })));
    return fila;
  }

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
    msg.textContent = 'Guardando…';
    try {
      estado.ajustes = await api('PUT', '/ajustes', body);
      msg.textContent = '';
      toast('Ajustes guardados.');
      await cargarResumen();
    } catch (err) {
      msg.textContent = err.message;
    }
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
