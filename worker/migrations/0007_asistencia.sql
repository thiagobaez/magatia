-- Quién no vino: por defecto todos los de la reserva vinieron; desde el
-- expediente de la estadía se marca a quien no vino.
ALTER TABLE reservas ADD COLUMN titular_no_vino INTEGER NOT NULL DEFAULT 0;
ALTER TABLE acompanantes ADD COLUMN no_vino INTEGER NOT NULL DEFAULT 0;
