-- Cómo se cobró cada pago y su comprobante (foto o PDF en R2). El comprobante
-- puede ser uno que subió el huésped por su link (invitacion_id) o uno que
-- cargó el dueño desde el panel.
ALTER TABLE pagos ADD COLUMN metodo TEXT NOT NULL DEFAULT '';           -- efectivo | transferencia | mercadopago | otro
ALTER TABLE pagos ADD COLUMN comprobante TEXT NOT NULL DEFAULT '';      -- clave del archivo en R2
ALTER TABLE pagos ADD COLUMN comprobante_tipo TEXT NOT NULL DEFAULT '';
ALTER TABLE pagos ADD COLUMN invitacion_id INTEGER NOT NULL DEFAULT 0;
