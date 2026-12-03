-- Sexo de cada persona (F o M): en los documentos viejos, el mismo número
-- puede ser de un varón y de una mujer, y con esto se sabe cuál es.
ALTER TABLE huespedes ADD COLUMN sexo TEXT NOT NULL DEFAULT '';
ALTER TABLE acompanantes ADD COLUMN sexo TEXT NOT NULL DEFAULT '';
