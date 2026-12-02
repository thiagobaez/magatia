-- Datos que el dueño le agrega a una reserva de Airbnb (Airbnb no comparte el
-- nombre del huésped en su calendario). La clave es el código de la reserva
-- (HM…) o, si Airbnb no lo manda, "desde_hasta".
CREATE TABLE IF NOT EXISTS airbnb_datos (
  clave       TEXT PRIMARY KEY,
  nombre      TEXT NOT NULL DEFAULT '',
  personas    INTEGER NOT NULL DEFAULT 0,
  telefono    TEXT NOT NULL DEFAULT '',
  nota        TEXT NOT NULL DEFAULT '',
  actualizada TEXT NOT NULL
);
