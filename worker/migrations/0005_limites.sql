-- Límites de uso de las páginas públicas (link del huésped): cada uso queda
-- anotado un rato para frenar a quien prueba links al azar o manda el mismo
-- formulario o archivo muchas veces.
CREATE TABLE IF NOT EXISTS limites (
  clave   TEXT NOT NULL,      -- qué se cuenta y de quién: "link-malo:1.2.3.4", "envio:15"…
  momento INTEGER NOT NULL    -- Unix, segundos
);
CREATE INDEX IF NOT EXISTS limites_clave ON limites (clave, momento);
