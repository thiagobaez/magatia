-- Fecha de nacimiento de cada persona (AAAA-MM-DD), tomada del padrón de ARCA
-- junto con el nombre.
ALTER TABLE huespedes ADD COLUMN nacimiento TEXT NOT NULL DEFAULT '';
ALTER TABLE acompanantes ADD COLUMN nacimiento TEXT NOT NULL DEFAULT '';

-- Lo consultado antes no traía la fecha: se vuelve a consultar
DELETE FROM padron;
