/* Link de reserva: el huésped pone el documento de cada persona y confirma los
   nombres, sus datos de contacto, ve cómo pagar la seña, sube el comprobante y
   acepta las normas. El código del link va después del "#"
   (no viaja en el pedido de la página) y el Worker responde en /api/invitacion. */
(() => {
  'use strict';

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
      else if (k === 'value') e.value = v;
      else if (k.startsWith('on')) e.addEventListener(k.slice(2), v);
      else e.setAttribute(k, v === true ? '' : v);
    }
    for (const h of hijos.flat()) {
      if (h === null || h === undefined || h === false) continue;
      e.append(h instanceof Node ? h : document.createTextNode(String(h)));
    }
    return e;
  }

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


  // ---------------------------------------------------------------------------
  // Datos de la reserva

  const token = location.hash.slice(1);
  const local = ['localhost', '127.0.0.1'].includes(location.hostname);
  const API = `${local ? 'http://localhost:8787' : ''}/api/invitacion/${encodeURIComponent(token)}`;

  const MESES = ['enero', 'febrero', 'marzo', 'abril', 'mayo', 'junio', 'julio', 'agosto', 'septiembre', 'octubre', 'noviembre', 'diciembre'];
  const DIAS = ['domingo', 'lunes', 'martes', 'miércoles', 'jueves', 'viernes', 'sábado'];
  const aFecha = (s) => { const [y, m, d] = s.split('-').map(Number); return new Date(Date.UTC(y, m - 1, d)); };
  const fechaLarga = (s) => { const d = aFecha(s); return `${DIAS[d.getUTCDay()]} ${d.getUTCDate()} de ${MESES[d.getUTCMonth()]}`; };
  const pesos = (n) => `$ ${Number(n).toLocaleString('es-AR')}`;
  const plural = (n, uno, varios) => `${n} ${n === 1 ? uno : varios}`;
  const momento = (iso) => {
    const d = new Date(iso);
    return `${d.getDate()} de ${MESES[d.getMonth()]} a las ${String(d.getHours()).padStart(2, '0')}:${String(d.getMinutes()).padStart(2, '0')}`;
  };

  const form = $('[data-form]');
  let vista = null;

  async function pedir(metodo, ruta, cuerpo, tipo) {
    let res;
    try {
      res = await fetch(API + ruta, {
        method: metodo,
        headers: cuerpo === undefined ? {} : { 'Content-Type': tipo || 'application/json' },
        body: cuerpo === undefined ? undefined : (tipo ? cuerpo : JSON.stringify(cuerpo)),
      });
    } catch {
      throw new Error('No hay conexión. Revisá internet y probá de nuevo.');
    }
    const data = await res.json().catch(() => null);
    if (!res.ok) {
      const err = new Error((data && data.error) || 'Algo salió mal. Probá de nuevo.');
      err.status = res.status;
      throw err;
    }
    return data;
  }

  function problema(msg) {
    $('[data-cargando]').hidden = true;
    $('[data-reserva]').hidden = true;
    $('[data-problema-texto]').textContent = msg;
    $('[data-problema]').hidden = false;
  }

  const tiene = (sec) => vista.secciones.includes(sec);

  // Un error se muestra al lado del campo que hay que corregir: la pantalla va
  // hasta ahí y el cursor queda en el campo (en el celular, el botón de abajo
  // queda lejos del campo y el aviso no se veía)
  function sacarAvisos() {
    $$('.booking__error[data-junto]').forEach((x) => x.remove());
    $$('[aria-invalid="true"]').forEach((x) => x.removeAttribute('aria-invalid'));
  }
  function avisarEn(control, msg) {
    sacarAvisos();
    const lugar = control.closest('.field, .booking__check, .booking__sexo') || control;
    const aviso = el('p', { class: 'booking__error booking__error--junto', role: 'alert', 'data-junto': '', text: msg });
    lugar.after(aviso);
    if (control.matches('input, select, textarea')) control.setAttribute('aria-invalid', 'true');
    lugar.scrollIntoView({ behavior: 'smooth', block: 'center' });
    control.focus({ preventScroll: true });
    // Se va apenas lo corrigen
    const limpiar = () => { aviso.remove(); control.removeAttribute('aria-invalid'); };
    lugar.addEventListener('input', limpiar, { once: true });
    // Los botones de sexo no escriben nada: alcanza con tocar uno
    if (lugar.matches('.booking__sexo')) lugar.addEventListener('click', limpiar, { once: true });
  }

  // Personas: el titular primero. Para los argentinos alcanza con el DNI: el
  // nombre lo completa el Worker y se confirma en el paso 2.
  let personas = [];
  let disponible = false; // si se pudieron buscar los nombres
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
  const conPuntos = (d) => soloNumeros(d).replace(/\B(?=(\d{3})+(?!\d))/g, '.');
  // Fecha de nacimiento: "1983-05-14" → "14/05/1983"
  const fechaNacimiento = (s) => s.split('-').reverse().join('/');
  // Nombre, documento y, abajo, la fecha de nacimiento (si se sabe)
  const datosPersona = (p) => [el('strong', { text: p.nombre }), el('span', { text: documento(p) }),
    p.nacimiento ? el('span', { text: `Fecha de nacimiento: ${fechaNacimiento(p.nacimiento)}` }) : null];
  const documento = (p) => (esAR(p)
    ? `DNI ${conPuntos(p.dni)}`
    : `${p.tipoDoc === 'cedula' ? 'Documento' : 'Pasaporte'} ${p.dni}${p.nacionalidad ? ` (${paisISO(p.nacionalidad).nombre})` : ''}`);
  const quien = (n) => (n === 0 ? 'la persona 1 (vos)' : `la persona ${n + 1}`);

  function etapa(nombre) {
    $$('[data-etapa]').forEach((x) => { x.hidden = x.dataset.etapa !== nombre; });
    const top = form.getBoundingClientRect().top + window.scrollY - 110;
    if (window.scrollY > top) window.scrollTo({ top, behavior: 'smooth' });
  }

  // inicial: al abrir el link se llenan los campos y se elige el paso.
  // Después de enviar o de subir el comprobante no se toca lo que escribieron.
  function pintar({ inicial = false } = {}) {
    const v = vista;
    $('[data-cargando]').hidden = true;
    $('[data-reserva]').hidden = false;

    const nombre = (v.nombre || '').trim().split(/\s+/)[0];
    $('[data-bajada]').textContent = v.estado === 'confirmada'
      ? `${nombre ? `${nombre}, tu` : 'Tu'} reserva está confirmada. Completá o revisá tus datos antes de llegar.`
      : `${nombre ? `Hola ${nombre}, completá` : 'Completá'} estos datos para dejar lista tu estadía. Te lleva unos minutos.`;

    $('[data-llegada]').textContent = fechaLarga(v.llegada);
    $('[data-salida]').textContent = fechaLarga(v.salida);
    $('[data-llegada-nota]').textContent = v.horaEntrada ? `Desde las ${v.horaEntrada}` : '';
    $('[data-salida-nota]').textContent = v.horaSalida ? `Hasta las ${v.horaSalida}` : '';
    const datos = [['Noches', v.noches]];
    if (v.personas) datos.push(['Personas', v.personas]);
    if (v.precio) datos.push(['Total', pesos(v.precio)]);
    if (tiene('pago') && v.sena) datos.push(['Seña', pesos(v.sena)]);
    $('[data-datos]').replaceChildren(...datos.map(([k, x]) => el('div', {}, el('dt', { text: k }), el('dd', { text: x }))));

    const f = form.elements;
    if (inicial) {
      f.telefono.value = v.telefono || '';
      f.email.value = v.email || '';
      f.patente.value = v.patente || '';
      f.horaLlegada.value = v.horaLlegada || '';
      f.comentarios.value = v.comentarios || '';
    }

    for (const sec of ['pago', 'comprobante', 'normas']) $(`[data-paso="${sec}"]`).hidden = !tiene(sec);
    if (tiene('pago')) pintarPago();
    if (tiene('comprobante')) pintarComprobante();
    if (tiene('normas')) {
      $('[data-normas]').replaceChildren(...v.normas.map((n) => el('li', { text: n })));
      if (inicial) f.aceptaNormas.checked = v.normasAceptadas;
    }

    if (inicial) {
      personasDeVista();
      pintarResumenPersonas();
      // La primera vez se empieza por los documentos; si ya los mandó, por el resumen
      if (v.completada && personas.every((p) => p.dni && p.nombre)) etapa('resto');
      else { pintarPersonas(); etapa('personas'); }
    }

    $('[data-enviar]').textContent = v.completada ? 'Guardar cambios' : 'Enviar mis datos';
    const aviso = $('[data-aviso]');
    let texto = v.aviso || '';
    if (!texto && v.completada) texto = 'Ya recibimos tus datos. Si necesitás corregir algo, cambialo acá y guardá.';
    if (!texto && v.alCompletar === 'confirmar' && v.estado === 'pendiente') texto = 'Cuando envíes tus datos, la reserva queda confirmada.';
    aviso.replaceChildren(...(v.aviso ? [el('span', { class: 'booking__tick', 'aria-hidden': 'true', text: '✓' })] : []), el('span', { text: texto }));
    aviso.hidden = !texto;
    aviso.classList.toggle('is-ok', !!v.aviso);
  }

  // Las personas que ya están cargadas en la reserva
  function personasDeVista() {
    const v = vista;
    personas = [{ nombre: v.nombre || '', dni: v.dni || '', nacionalidad: v.nacionalidad || 'AR', tipoDoc: v.tipoDoc || '', sexo: v.sexo || '', verificado: v.verificado, nacimiento: v.nacimiento || '' }];
    if (tiene('acompanantes')) {
      for (const a of v.acompanantes) personas.push({ ...a, nacionalidad: a.nacionalidad || 'AR', verificado: !!a.verificado });
      const total = v.personas > 0 ? v.personas : personas.length;
      while (personas.length < total) personas.push({ nombre: '', dni: '', nacionalidad: 'AR', tipoDoc: '', sexo: '' });
      personas.length = Math.max(1, Math.min(personas.length, total));
    }
  }

  // --- Paso 1: el documento de cada persona

  function opcionesPais() {
    const ops = PAISES.map((p) => el('option', { value: p.iso, text: `${p.bandera} ${p.nombre}` }));
    ops.splice(PRIMEROS, 0, el('option', { disabled: true, text: '──────────' }));
    return ops;
  }

  function filaPersona(p, n) {
    const id = (c) => `b-p${n}-${c}`;
    const nac = el('select', { id: id('nac'), 'data-p': 'nacionalidad' }, opcionesPais());
    nac.value = p.nacionalidad || 'AR';
    const tipo = el('select', { id: id('tipo'), 'data-p': 'tipoDoc' },
      el('option', { value: 'pasaporte', text: 'Pasaporte' }), el('option', { value: 'cedula', text: 'Documento de su país' }));
    tipo.value = p.tipoDoc === 'cedula' ? 'cedula' : 'pasaporte';
    const quitable = vista.personas === 0 && n > 0;
    // Sexo: femenino o masculino, se elige tocando uno (queda marcado)
    const sexo = el('div', { class: 'booking__sexo', role: 'group', 'aria-labelledby': id('sexo'), 'data-p': 'sexo' },
      ...[['F', 'Femenino'], ['M', 'Masculino']].map(([valor, texto]) => el('button', {
        type: 'button', class: 'booking__sexo-op', text: texto, 'data-sexo': valor, 'aria-pressed': String(p.sexo === valor),
        onclick: (e) => e.target.parentElement.querySelectorAll('button').forEach((b) => b.setAttribute('aria-pressed', String(b === e.target))),
      })));
    const fila = el('div', { class: 'booking__person' },
      el('div', { class: 'booking__person-head' }, n === 0 ? 'Persona 1 (vos)' : `Persona ${n + 1}`,
        quitable ? el('button', { type: 'button', class: 'booking__remove', text: 'Quitar', onclick: () => { leerPersonas(); personas.splice(n, 1); pintarPersonas(); } }) : null),
      el('div', { class: 'form__row' },
        el('div', { class: 'field' }, el('label', { class: 'obligatorio', for: id('nac'), text: 'Nacionalidad' }), nac),
        el('div', { class: 'field', 'data-ar': '' }, el('label', { class: 'obligatorio', for: id('dni'), text: 'DNI' }),
          el('input', { id: id('dni'), type: 'text', inputmode: 'numeric', maxlength: 12, autocomplete: 'off', placeholder: '30123456', value: esAR(p) ? p.dni : '', 'data-p': 'dniAR' })),
        el('div', { class: 'field', 'data-ext': '' }, el('label', { class: 'obligatorio', for: id('tipo'), text: 'Documento' }), tipo)),
      el('div', { class: 'form__row', 'data-ext': '' },
        el('div', { class: 'field' }, el('label', { class: 'obligatorio', for: id('doc'), text: 'Número' }),
          el('input', { id: id('doc'), type: 'text', maxlength: 20, autocomplete: 'off', class: 'booking__upper', value: esAR(p) ? '' : p.dni, 'data-p': 'dniExt' })),
        el('div', { class: 'field' }, el('label', { class: 'obligatorio', for: id('nombre'), text: 'Nombre y apellido' }),
          el('input', { id: id('nombre'), type: 'text', maxlength: 80, autocomplete: 'off', value: esAR(p) ? '' : p.nombre, 'data-p': 'nombre' }))),
      el('div', { class: 'field' }, el('span', { class: 'booking__field-label obligatorio', id: id('sexo'), text: 'Sexo' }), sexo));
    const ver = () => {
      const ar = nac.value === 'AR';
      $$('[data-ar]', fila).forEach((x) => { x.hidden = !ar; });
      $$('[data-ext]', fila).forEach((x) => { x.hidden = ar; });
    };
    nac.addEventListener('change', ver);
    ver();
    return fila;
  }

  function pintarPersonas() {
    const v = vista;
    $('[data-personas-ayuda]').textContent = v.padron
      ? 'De cada persona, elegí su nacionalidad, poné su DNI y elegí su sexo: el nombre lo completamos nosotros.'
      : 'De cada persona, elegí su nacionalidad, poné su documento y elegí su sexo.';
    $('[data-personas]').replaceChildren(...personas.map(filaPersona));
    $('[data-agregar-persona]').hidden = !tiene('acompanantes') || v.personas > 0 || personas.length >= 10; // como mucho 10 personas, igual que el servidor
  }

  // Lee lo que escribieron en las filas del paso 1
  function leerPersonas() {
    $$('[data-personas] .booking__person').forEach((fila, n) => {
      const p = personas[n];
      const nac = $('[data-p="nacionalidad"]', fila).value;
      // El DNI va sin puntos ni ceros adelante: 05.927.214 y 5927214 son el mismo
      const dni = nac === 'AR' ? soloNumeros($('[data-p="dniAR"]', fila).value).replace(/^0+/, '') : $('[data-p="dniExt"]', fila).value.trim().toUpperCase();
      const elegido = fila.querySelector('[data-p="sexo"] [aria-pressed="true"]');
      const sexo = elegido ? elegido.dataset.sexo : '';
      if (nac !== p.nacionalidad || dni !== p.dni || sexo !== p.sexo) { p.verificado = false; p.nacimiento = ''; }
      p.sexo = sexo;
      if (nac === 'AR' && (p.nacionalidad !== 'AR' || dni !== p.dni)) p.nombre = '';
      p.nacionalidad = nac;
      p.dni = dni;
      p.tipoDoc = nac === 'AR' ? 'dni' : $('[data-p="tipoDoc"]', fila).value;
      if (nac !== 'AR') p.nombre = $('[data-p="nombre"]', fila).value.trim();
    });
  }

  $('[data-agregar-persona]').addEventListener('click', () => {
    leerPersonas();
    personas.push({ nombre: '', dni: '', nacionalidad: 'AR', tipoDoc: '', sexo: '' });
    pintarPersonas();
    $('[data-personas] .booking__person:last-child [data-p="dniAR"]').focus();
  });

  $('[data-continuar]').addEventListener('click', async () => {
    leerPersonas();
    const error = $('[data-error-personas]');
    error.hidden = true;
    sacarAvisos();
    const mal = (msg) => { error.textContent = msg; error.hidden = false; };
    // El error va al lado del campo de esa persona
    const filas = $$('[data-personas] .booking__person');
    const malEn = (n, campo, msg) => {
      const c = filas[n] && $(campo, filas[n]);
      return c ? avisarEn(c, msg) : mal(msg);
    };
    const doc = (p) => (esAR(p) ? '[data-p="dniAR"]' : '[data-p="dniExt"]');
    for (const [n, p] of personas.entries()) {
      if (esAR(p) && !dniValido(p.dni)) return malEn(n, doc(p), p.dni ? `Revisá el DNI de ${quien(n)}.` : `Falta el DNI de ${quien(n)}.`);
      if (!esAR(p) && !/^[A-Z0-9][A-Z0-9 .-]{4,18}[A-Z0-9]$/.test(p.dni)) return malEn(n, doc(p), `Revisá el número de documento de ${quien(n)}.`);
      if (!esAR(p) && !p.nombre) return malEn(n, '[data-p="nombre"]', `Escribí el nombre y apellido de ${quien(n)}.`);
      if (!esAR(p) && problemaNombre(p.nombre)) return malEn(n, '[data-p="nombre"]', `Revisá el nombre de ${quien(n)}: ${problemaNombre(p.nombre)}.`);
      if (!p.sexo) return malEn(n, '[data-p="sexo"] button', `Elegí el sexo de ${quien(n)}.`);
      const igual = personas.slice(0, n).findIndex((o) => o.dni === p.dni && o.nacionalidad === p.nacionalidad);
      if (igual >= 0) return malEn(n, doc(p), `${quien(n)[0].toUpperCase()}${quien(n).slice(1)} tiene el mismo documento que ${quien(igual)}: cada persona va una sola vez.`);
    }
    // Se buscan los nombres de los argentinos que falten
    const buscar = personas.filter((p) => esAR(p) && !p.verificado);
    disponible = vista.padron;
    if (buscar.length && disponible) {
      const boton = $('[data-continuar]');
      boton.disabled = true;
      boton.textContent = 'Buscando los nombres…';
      try {
        // Con el sexo también se sabe quién es cuando un número viejo es de dos personas
        const r = await pedir('POST', '/padron', { dnis: buscar.map((p) => p.dni), sexos: buscar.map((p) => p.sexo) });
        disponible = r.disponible;
        r.resultados.forEach((x, i) => {
          if (x.encontrado) { buscar[i].nombre = x.nombre; buscar[i].nacimiento = x.nacimiento || ''; buscar[i].verificado = true; }
          buscar[i].noCoincide = !!x.noCoincide; // el número es de una persona del otro sexo
        });
      } catch (err) {
        if (err.status === 429) { boton.disabled = false; boton.textContent = 'Continuar'; return mal(err.message); }
        disponible = false;
      }
      boton.disabled = false;
      boton.textContent = 'Continuar';
    }
    pintarConfirmar();
    etapa('confirmar');
  });

  // --- Paso 2: confirmar los nombres

  function pintarConfirmar() {
    const faltan = personas.filter((p) => !p.verificado && esAR(p)).length;
    let ayuda = 'Revisá que los nombres y los documentos sean correctos.';
    if (faltan) ayuda = 'Revisá los nombres. Si falta alguno, escribilo.';
    $('[data-confirmar-ayuda]').textContent = ayuda;
    $('[data-error-confirmar]').hidden = true;
    $('[data-confirmar]').replaceChildren(...personas.map((p, n) => {
      if (p.verificado || !esAR(p)) {
        return el('li', {}, ...datosPersona(p));
      }
      let aviso = `${documento(p)}. Nombre y apellido:`;
      if (vista.padron && disponible) aviso = `No encontramos el nombre del ${documento(p)}. Si el DNI está bien, escribí su nombre y apellido:`;
      if (p.noCoincide) aviso = `El ${documento(p)} no es de sexo ${p.sexo === 'F' ? 'femenino' : 'masculino'}. Tocá "Corregir" para revisar el DNI o el sexo, o escribí su nombre y apellido:`;
      return el('li', {},
        el('label', { class: 'obligatorio', for: `b-c${n}`, text: aviso }),
        el('input', { id: `b-c${n}`, type: 'text', maxlength: 80, autocomplete: 'off', value: p.nombre, 'data-c': n, class: 'booking__name' }));
    }));
  }

  $('[data-corregir]').addEventListener('click', () => { pintarPersonas(); etapa('personas'); });

  $('[data-correcto]').addEventListener('click', () => {
    const error = $('[data-error-confirmar]');
    for (const input of $$('[data-confirmar] [data-c]')) {
      const n = Number(input.dataset.c);
      personas[n].nombre = input.value.trim().replace(/\s+/g, ' ');
      const problema = personas[n].nombre ? problemaNombre(personas[n].nombre) : '';
      if (!personas[n].nombre || problema) {
        error.hidden = true;
        avisarEn(input, problema ? `Revisá el nombre de ${quien(n)}: ${problema}.` : `Escribí el nombre y apellido de ${quien(n)}.`);
        return;
      }
    }
    pintarResumenPersonas();
    etapa('resto');
  });

  // --- Paso 3: el resto. Arriba, quiénes vienen

  function pintarResumenPersonas() {
    $('[data-resumen-personas]').replaceChildren(...personas.map((p) => el('li', {}, ...datosPersona(p))));
  }

  $('[data-cambiar-personas]').addEventListener('click', () => { pintarPersonas(); etapa('personas'); });

  // Seña: datos para transferir, cada uno con su botón de copiar
  function pintarPago() {
    const v = vista;
    $('[data-pago-ayuda]').textContent = v.sena
      ? 'Transferí la seña a esta cuenta. Después subí el comprobante acá abajo.'
      : 'Transferí la seña a esta cuenta.';
    if (!tiene('comprobante')) $('[data-pago-ayuda]').textContent = 'Transferí la seña a esta cuenta y mandanos el comprobante por WhatsApp.';
    const filas = [];
    if (v.sena) filas.push(['Monto', pesos(v.sena), String(v.sena), true]);
    for (const [k, campo] of [['Alias', 'alias'], ['CBU / CVU', 'cbu'], ['Titular', 'titular'], ['Banco', 'banco']]) {
      if (v.pago[campo]) filas.push([k, v.pago[campo], v.pago[campo], false]);
    }
    $('[data-banco]').replaceChildren(...filas.map(([k, texto, copiar, monto]) => el('div', { class: monto ? 'is-amount' : '' },
      el('div', {}, el('dt', { text: k }), el('dd', { text: texto })),
      k === 'Titular' || k === 'Banco' ? null : el('button', {
        type: 'button', class: 'booking__copy', text: 'Copiar',
        onclick: async (e) => {
          try { await navigator.clipboard.writeText(copiar); e.target.textContent = 'Copiado'; } catch { e.target.textContent = 'Copialo a mano'; }
          setTimeout(() => { e.target.textContent = 'Copiar'; }, 2000);
        },
      }))));
  }

  // Comprobante: se sube apenas lo eligen
  function pintarComprobante() {
    const estado = $('[data-comprobante-estado]');
    if (vista.comprobante) {
      estado.replaceChildren(el('span', { class: 'booking__done', text: `Recibimos el comprobante el ${momento(vista.comprobante)}.` }), ' Si te equivocaste, podés subir otro.');
      $('[data-archivo-texto]').textContent = 'Subir otro archivo';
    } else {
      estado.textContent = 'Subí una foto, una captura o el PDF del comprobante.';
      $('[data-archivo-texto]').textContent = 'Elegir archivo';
    }
  }

  // Fotos grandes: se achican antes de subir (las de celular pesan mucho)
  async function achicar(archivo) {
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

  $('[data-archivo]').addEventListener('change', async (e) => {
    const archivo = e.target.files[0];
    const error = $('[data-error-archivo]');
    error.hidden = true;
    if (!archivo) return;
    if (archivo.size > 10 * 1024 * 1024 && !/^image\//.test(archivo.type)) {
      error.textContent = 'El archivo es muy grande (máximo 10 MB). Probá con una captura de pantalla.';
      error.hidden = false;
      return;
    }
    const texto = $('[data-archivo-texto]');
    texto.textContent = 'Subiendo…';
    try {
      const cuerpo = await achicar(archivo);
      vista = await pedir('POST', '/comprobante', cuerpo, cuerpo.type || 'application/octet-stream');
      pintar();
      const aviso = $('[data-aviso]');
      window.scrollTo({ top: aviso.getBoundingClientRect().top + window.scrollY - 110, behavior: 'smooth' });
    } catch (err) {
      error.textContent = err.message;
      error.hidden = false;
      pintarComprobante();
    }
    e.target.value = '';
  });

  form.addEventListener('submit', async (e) => {
    e.preventDefault();
    const f = form.elements;
    const error = $('[data-error]');
    error.hidden = true;
    sacarAvisos();
    // Lo más común se revisa acá, al lado de cada campo (el Worker lo vuelve a revisar)
    const digitos = (f.telefono.value.match(/\d/g) || []).length;
    if (digitos < 8) return avisarEn(f.telefono, digitos ? 'Revisá tu teléfono: poné el código de área.' : 'Falta tu teléfono.');
    const mail = f.email.value.trim();
    if (!/^[^\s@<>,;:"()[\]\\]+@[^\s@<>,;:"()[\]\\]+\.[^\s@<>,;:"()[\]\\]{2,}$/.test(mail)) {
      return avisarEn(f.email, mail ? 'Revisá tu mail: no parece válido.' : 'Falta tu mail.');
    }
    if (tiene('normas') && !f.aceptaNormas.checked) return avisarEn(f.aceptaNormas, 'Para seguir, leé y aceptá las normas de la casa.');
    const [titular, ...acomp] = personas;
    const cuerpo = {
      nombre: titular.nombre,
      dni: titular.dni,
      nacionalidad: titular.nacionalidad,
      tipoDoc: titular.tipoDoc,
      sexo: titular.sexo,
      telefono: f.telefono.value,
      email: f.email.value,
      patente: f.patente.value,
      horaLlegada: f.horaLlegada.value,
      comentarios: f.comentarios.value,
      aceptaNormas: tiene('normas') ? f.aceptaNormas.checked : false,
      acompanantes: tiene('acompanantes') ? acomp.map((p) => ({ nombre: p.nombre, dni: p.dni, nacionalidad: p.nacionalidad, tipoDoc: p.tipoDoc, sexo: p.sexo })) : [],
    };
    const boton = $('[data-enviar]');
    boton.disabled = true;
    boton.textContent = 'Enviando…';
    try {
      vista = await pedir('POST', '', cuerpo);
      personasDeVista();
      pintarResumenPersonas();
      pintar();
      // Que se vea el cartel de "Listo" (queda arriba del formulario)
      const aviso = $('[data-aviso]');
      window.scrollTo({ top: aviso.getBoundingClientRect().top + window.scrollY - 110, behavior: 'smooth' });
    } catch (err) {
      error.textContent = err.message;
      error.hidden = false;
      boton.textContent = vista.completada ? 'Guardar cambios' : 'Enviar mis datos';
    }
    boton.disabled = false;
  });

  // Agendar la estadía en el calendario del celular (un archivo .ics). No
  // lleva el link: el calendario puede sincronizarse con otros servicios.
  $('[data-agendar]').addEventListener('click', () => {
    const v = vista;
    if (!v) return;
    const dia = (s) => s.replace(/-/g, '');
    const hora = (h) => (/^\d{2}:\d{2}$/.test(h || '') ? `T${h.replace(':', '')}00` : '');
    const conHoras = hora(v.horaEntrada) && hora(v.horaSalida);
    const ahora = new Date().toISOString().replace(/[-:]/g, '').replace(/\.\d+/, '');
    const notas = [
      v.horaEntrada && `Entrada desde las ${v.horaEntrada}`,
      v.horaSalida && `Salida hasta las ${v.horaSalida}`,
      'WhatsApp: +54 9 3437 44-9165',
    ].filter(Boolean).join('\\n');
    const ics = [
      'BEGIN:VCALENDAR', 'VERSION:2.0', 'PRODID:-//Magatia//Reserva//ES', 'CALSCALE:GREGORIAN', 'BEGIN:VEVENT',
      `UID:${dia(v.llegada)}-${Math.random().toString(36).slice(2)}@magatia.com.ar`,
      `DTSTAMP:${ahora}`,
      conHoras ? `DTSTART:${dia(v.llegada)}${hora(v.horaEntrada)}` : `DTSTART;VALUE=DATE:${dia(v.llegada)}`,
      conHoras ? `DTEND:${dia(v.salida)}${hora(v.horaSalida)}` : `DTEND;VALUE=DATE:${dia(v.salida)}`,
      'SUMMARY:Estadía en Magatia',
      'LOCATION:Ituzaingó 836\\, La Paz\\, Entre Ríos',
      `DESCRIPTION:${notas}`,
      'END:VEVENT', 'END:VCALENDAR', '',
    ].join('\r\n');
    const url = URL.createObjectURL(new Blob([ics], { type: 'text/calendar;charset=utf-8' }));
    const a = el('a', { href: url, download: 'estadia-magatia.ics' });
    document.body.append(a);
    a.click();
    a.remove();
    setTimeout(() => URL.revokeObjectURL(url), 1000);
  });

  $('[data-year]').textContent = String(new Date().getFullYear());

  // Pantalla de carga (la misma del inicio): la barra avanza mientras el
  // servidor responde y se completa cuando llegan los datos de la reserva.
  const carga = (() => {
    const pantalla = $('.preloader');
    const barra = pantalla && pantalla.querySelector('[data-preloader-progress]');
    const inicio = performance.now();
    let avance = 0.15;
    const mover = () => { if (barra) barra.style.width = `${avance * 100}%`; };
    mover();
    // Se acerca al 90 % cada vez más despacio, sin llegar nunca solo al final
    const reloj = setInterval(() => { avance += (0.9 - avance) * 0.12; mover(); }, 250);
    return {
      terminar() {
        clearInterval(reloj);
        avance = 1;
        mover();
        setTimeout(() => {
          if (pantalla) pantalla.classList.add('is-done');
          document.documentElement.classList.remove('is-loading');
          if (pantalla) setTimeout(() => pantalla.remove(), 600);
        }, Math.max(300, 900 - (performance.now() - inicio)));
      },
    };
  })();

  if (!/^[A-Za-z0-9_-]{32}$/.test(token)) {
    problema('Este link no es válido. Revisá que esté completo o escribinos y te mandamos uno nuevo.');
    carga.terminar();
  } else {
    pedir('GET', '')
      .then((v) => { vista = v; pintar({ inicial: true }); })
      .catch((err) => problema(err.message))
      .finally(() => carga.terminar());
  }
})();
