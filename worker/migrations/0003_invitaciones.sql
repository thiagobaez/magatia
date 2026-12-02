-- Link de reserva: el dueño le manda al huésped un link con un código al azar
-- para que complete sus datos, vea cómo pagar la seña, suba el comprobante y
-- acepte las normas. Una reserva puede tener varios links; solo vale el último
-- que no esté anulado.
CREATE TABLE IF NOT EXISTS invitaciones (
  id                 INTEGER PRIMARY KEY AUTOINCREMENT,
  reserva_id         INTEGER NOT NULL,
  token              TEXT NOT NULL UNIQUE,
  secciones          TEXT NOT NULL DEFAULT '',          -- acompanantes,pago,comprobante,normas
  al_completar       TEXT NOT NULL DEFAULT 'pendiente', -- pendiente | confirmar
  sena               INTEGER NOT NULL DEFAULT 0,
  enviada_por        TEXT NOT NULL DEFAULT '',          -- mail | whatsapp | ''
  creada             TEXT NOT NULL,
  anulada            TEXT NOT NULL DEFAULT '',
  completada         TEXT NOT NULL DEFAULT '',
  actualizada        TEXT NOT NULL DEFAULT '',
  hora_llegada       TEXT NOT NULL DEFAULT '',
  comentarios        TEXT NOT NULL DEFAULT '',
  normas_aceptadas   TEXT NOT NULL DEFAULT '',
  comprobante        TEXT NOT NULL DEFAULT '',          -- clave del archivo en R2
  comprobante_tipo   TEXT NOT NULL DEFAULT '',
  comprobante_subido TEXT NOT NULL DEFAULT ''
);
CREATE INDEX IF NOT EXISTS invitaciones_reserva ON invitaciones (reserva_id);

-- Personas que vienen con el titular de la reserva
CREATE TABLE IF NOT EXISTS acompanantes (
  id         INTEGER PRIMARY KEY AUTOINCREMENT,
  reserva_id INTEGER NOT NULL,
  orden      INTEGER NOT NULL,
  nombre     TEXT NOT NULL,
  dni        TEXT NOT NULL DEFAULT ''
);
CREATE INDEX IF NOT EXISTS acompanantes_reserva ON acompanantes (reserva_id);
