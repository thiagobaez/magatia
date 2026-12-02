-- Sistema de reservas de Magatia (panel en /api/admin/)
-- Fechas de estadía: texto AAAA-MM-DD. Momentos: texto RFC 3339 en UTC.
-- Montos: pesos enteros.

-- Fichas de huéspedes: se reutilizan si vuelven
CREATE TABLE IF NOT EXISTS huespedes (
  id       INTEGER PRIMARY KEY AUTOINCREMENT,
  nombre   TEXT NOT NULL,
  email    TEXT NOT NULL DEFAULT '',
  telefono TEXT NOT NULL DEFAULT '',
  dni      TEXT NOT NULL DEFAULT '',
  patente  TEXT NOT NULL DEFAULT '',
  notas    TEXT NOT NULL DEFAULT '',
  creado   TEXT NOT NULL DEFAULT ''
);

-- Reservas directas y bloqueos de fechas
CREATE TABLE IF NOT EXISTS reservas (
  id                   INTEGER PRIMARY KEY AUTOINCREMENT,
  tipo                 TEXT NOT NULL DEFAULT 'reserva',   -- reserva | bloqueo
  estado               TEXT NOT NULL DEFAULT 'pendiente', -- pendiente | confirmada | cancelada
  huesped_id           INTEGER NOT NULL DEFAULT 0,        -- 0: sin huésped (bloqueos)
  titulo               TEXT NOT NULL DEFAULT '',          -- motivo del bloqueo
  llegada              TEXT NOT NULL,
  salida               TEXT NOT NULL,                     -- día de salida: esa noche queda libre
  personas             INTEGER NOT NULL DEFAULT 0,
  precio               INTEGER NOT NULL DEFAULT 0,
  nota                 TEXT NOT NULL DEFAULT '',
  consulta_id          INTEGER NOT NULL DEFAULT 0,
  recordatorio_enviado TEXT NOT NULL DEFAULT '',
  resena_enviada       TEXT NOT NULL DEFAULT '',
  creada               TEXT NOT NULL DEFAULT '',
  actualizada          TEXT NOT NULL DEFAULT ''
);
CREATE INDEX IF NOT EXISTS reservas_salida ON reservas (salida);
CREATE INDEX IF NOT EXISTS reservas_huesped ON reservas (huesped_id);

-- Pagos de cada reserva (seña, saldo, extras)
CREATE TABLE IF NOT EXISTS pagos (
  id         INTEGER PRIMARY KEY AUTOINCREMENT,
  reserva_id INTEGER NOT NULL,
  fecha      TEXT NOT NULL,
  monto      INTEGER NOT NULL,
  concepto   TEXT NOT NULL DEFAULT '',
  creado     TEXT NOT NULL DEFAULT ''
);
CREATE INDEX IF NOT EXISTS pagos_reserva ON pagos (reserva_id);

-- Consultas que llegan por el formulario de la web
CREATE TABLE IF NOT EXISTS consultas (
  id         INTEGER PRIMARY KEY AUTOINCREMENT,
  creada     TEXT NOT NULL,
  nombre     TEXT NOT NULL,
  email      TEXT NOT NULL DEFAULT '',
  telefono   TEXT NOT NULL DEFAULT '',
  llegada    TEXT NOT NULL DEFAULT '',
  salida     TEXT NOT NULL DEFAULT '',
  personas   INTEGER NOT NULL DEFAULT 0,
  mensaje    TEXT NOT NULL DEFAULT '',
  estado     TEXT NOT NULL DEFAULT 'nueva',               -- nueva | convertida | archivada
  reserva_id INTEGER NOT NULL DEFAULT 0
);
CREATE INDEX IF NOT EXISTS consultas_estado ON consultas (estado, creada);

-- Historial de cambios y mails enviados
CREATE TABLE IF NOT EXISTS historial (
  id         INTEGER PRIMARY KEY AUTOINCREMENT,
  momento    TEXT NOT NULL,
  reserva_id INTEGER NOT NULL DEFAULT 0,
  accion     TEXT NOT NULL,
  detalle    TEXT NOT NULL DEFAULT ''
);
CREATE INDEX IF NOT EXISTS historial_reserva ON historial (reserva_id, momento);

-- Estadías de Airbnb vistas en su calendario, para las estadísticas
-- (el calendario de Airbnb solo muestra lo vigente; acá queda el registro)
CREATE TABLE IF NOT EXISTS airbnb_estadias (
  desde   TEXT NOT NULL,
  hasta   TEXT NOT NULL,
  detalle TEXT NOT NULL DEFAULT '',
  visto   TEXT NOT NULL,
  PRIMARY KEY (desde, hasta)
);

-- Ajustes del panel y estado interno (copia del calendario de Airbnb, avisos)
CREATE TABLE IF NOT EXISTS valores (
  clave       TEXT PRIMARY KEY,
  valor       TEXT NOT NULL,
  actualizado TEXT NOT NULL DEFAULT ''
);

-- Intentos de contraseña fallidos, para frenar ataques de fuerza bruta
CREATE TABLE IF NOT EXISTS intentos_login (
  ip      TEXT NOT NULL,
  momento INTEGER NOT NULL        -- Unix, segundos
);
CREATE INDEX IF NOT EXISTS intentos_login_ip ON intentos_login (ip, momento);
