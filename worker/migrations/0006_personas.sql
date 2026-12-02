-- Nacionalidad y documento de cada persona de la reserva, y si el nombre se
-- tomó del padrón de ARCA (cuándo).
ALTER TABLE huespedes ADD COLUMN nacionalidad TEXT NOT NULL DEFAULT '';
ALTER TABLE huespedes ADD COLUMN tipo_doc TEXT NOT NULL DEFAULT '';
ALTER TABLE huespedes ADD COLUMN verificado TEXT NOT NULL DEFAULT '';
ALTER TABLE acompanantes ADD COLUMN nacionalidad TEXT NOT NULL DEFAULT '';
ALTER TABLE acompanantes ADD COLUMN tipo_doc TEXT NOT NULL DEFAULT '';
ALTER TABLE acompanantes ADD COLUMN verificado TEXT NOT NULL DEFAULT '';

-- Ticket de acceso a ARCA (dura 12 horas: ARCA no da otro mientras siga vigente)
CREATE TABLE IF NOT EXISTS arca_tickets (
  servicio TEXT PRIMARY KEY,
  token    TEXT NOT NULL,
  sign     TEXT NOT NULL,
  vence    TEXT NOT NULL
);

-- Nombres consultados en el padrón durante el último día (se borran solos)
CREATE TABLE IF NOT EXISTS padron (
  dni        TEXT PRIMARY KEY,
  nombre     TEXT NOT NULL,
  consultado TEXT NOT NULL
);
