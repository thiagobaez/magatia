package reservas

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"strings"
	"time"
)

// DB guarda todo en D1 (SQLite). El esquema está en worker/migrations.
// D1 no tiene transacciones desde Go: cada operación es una sola sentencia
// o una serie que, si se corta, deja los datos igual de válidos.
type DB struct{ SQL *sql.DB }

var errNoExiste = errors.New("no existe")

const reservaCols = `r.id, r.tipo, r.estado, r.huesped_id, r.titulo, r.llegada, r.salida, r.personas,
	r.precio, r.nota, r.consulta_id, r.recordatorio_enviado, r.resena_enviada, r.creada, r.actualizada, r.titular_no_vino,
	COALESCE((SELECT SUM(p.monto) FROM pagos p WHERE p.reserva_id = r.id), 0),
	COALESCE(h.nombre, ''), COALESCE(h.email, ''), COALESCE(h.telefono, ''), COALESCE(h.dni, ''),
	COALESCE(h.patente, ''), COALESCE(h.notas, ''), COALESCE(h.nacionalidad, ''), COALESCE(h.tipo_doc, ''),
	COALESCE(h.verificado, ''), COALESCE(h.sexo, ''), COALESCE(h.nacimiento, '')`

const reservaFrom = ` FROM reservas r LEFT JOIN huespedes h ON h.id = r.huesped_id `

type scanner interface{ Scan(...any) error }

func scanReserva(s scanner) (Reserva, error) {
	var r Reserva
	var h Huesped
	err := s.Scan(&r.ID, &r.Tipo, &r.Estado, &r.HuespedID, &r.Titulo, &r.Llegada, &r.Salida, &r.Personas,
		&r.Precio, &r.Nota, &r.ConsultaID, &r.Recordatorio, &r.Resena, &r.Creada, &r.Actualizada, &r.TitularNoVino,
		&r.Cobrado, &h.Nombre, &h.Email, &h.Telefono, &h.DNI, &h.Patente, &h.Notas, &h.Nacionalidad, &h.TipoDoc,
		&h.Verificado, &h.Sexo, &h.Nacimiento)
	if err != nil {
		return r, err
	}
	if r.HuespedID != 0 {
		h.ID = r.HuespedID
		r.Huesped = &h
	}
	return r, nil
}

// Reservas devuelve las reservas y bloqueos con salida posterior a desde,
// ordenadas por llegada. Las canceladas solo si se piden.
func (d DB) Reservas(ctx context.Context, desde string, conCanceladas bool) ([]Reserva, error) {
	q := `SELECT ` + reservaCols + reservaFrom + ` WHERE r.salida > ?`
	if !conCanceladas {
		q += ` AND r.estado != 'cancelada'`
	}
	q += ` ORDER BY r.llegada, r.id`
	return d.listaReservas(ctx, q, desde)
}

// ReservasEntre devuelve las reservas que tienen alguna noche entre desde y hasta.
func (d DB) ReservasEntre(ctx context.Context, desde, hasta string) ([]Reserva, error) {
	q := `SELECT ` + reservaCols + reservaFrom +
		` WHERE r.salida > ? AND r.llegada < ? AND r.estado != 'cancelada' ORDER BY r.llegada, r.id`
	return d.listaReservas(ctx, q, desde, hasta)
}

func (d DB) listaReservas(ctx context.Context, q string, args ...any) ([]Reserva, error) {
	rows, err := d.SQL.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Reserva
	for rows.Next() {
		r, err := scanReserva(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// EstadoLinks dice en qué quedó el link de cada reserva que termina después
// de desde: "comprobante" si el huésped subió uno que todavía no se registró
// como pago; si no, "completado" o "enviado" según el último link sin anular.
func (d DB) EstadoLinks(ctx context.Context, desde string) (map[int64]string, error) {
	rows, err := d.SQL.QueryContext(ctx, `SELECT i.reserva_id, i.anulada != '', i.completada != '',
		i.comprobante_subido != '' AND NOT EXISTS (SELECT 1 FROM pagos p WHERE p.invitacion_id = i.id)
		FROM invitaciones i JOIN reservas r ON r.id = i.reserva_id
		WHERE r.salida > ? ORDER BY i.id`, desde)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[int64]string{}
	for rows.Next() {
		var id int64
		var anulada, completada, suelto bool
		if err := rows.Scan(&id, &anulada, &completada, &suelto); err != nil {
			return nil, err
		}
		switch {
		case suelto:
			out[id] = "comprobante"
		case anulada || out[id] == "comprobante":
		case completada:
			out[id] = "completado"
		default:
			out[id] = "enviado"
		}
	}
	return out, rows.Err()
}

// Reserva devuelve una reserva con sus pagos.
func (d DB) Reserva(ctx context.Context, id int64) (Reserva, error) {
	r, err := scanReserva(d.SQL.QueryRowContext(ctx, `SELECT `+reservaCols+reservaFrom+` WHERE r.id = ?`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return r, errNoExiste
	}
	if err != nil {
		return r, err
	}
	r.Pagos, err = d.Pagos(ctx, id)
	return r, err
}

// CrearReserva guarda la reserva (y su huésped si es nuevo) y completa el ID.
func (d DB) CrearReserva(ctx context.Context, r *Reserva, ahora time.Time) error {
	if err := d.guardarHuespedDe(ctx, r, ahora); err != nil {
		return err
	}
	momento := ahora.UTC().Format(time.RFC3339)
	r.Creada, r.Actualizada = momento, momento
	res, err := d.SQL.ExecContext(ctx, `INSERT INTO reservas
		(tipo, estado, huesped_id, titulo, llegada, salida, personas, precio, nota, consulta_id, creada, actualizada)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		r.Tipo, r.Estado, r.HuespedID, r.Titulo, r.Llegada, r.Salida, r.Personas, r.Precio, r.Nota,
		r.ConsultaID, r.Creada, r.Actualizada)
	if err != nil {
		return err
	}
	r.ID, err = res.LastInsertId()
	return err
}

// ActualizarReserva guarda los cambios de una reserva existente.
func (d DB) ActualizarReserva(ctx context.Context, r *Reserva, ahora time.Time) error {
	if err := d.guardarHuespedDe(ctx, r, ahora); err != nil {
		return err
	}
	r.Actualizada = ahora.UTC().Format(time.RFC3339)
	res, err := d.SQL.ExecContext(ctx, `UPDATE reservas SET tipo = ?, estado = ?, huesped_id = ?, titulo = ?,
		llegada = ?, salida = ?, personas = ?, precio = ?, nota = ?, actualizada = ? WHERE id = ?`,
		r.Tipo, r.Estado, r.HuespedID, r.Titulo, r.Llegada, r.Salida, r.Personas, r.Precio, r.Nota,
		r.Actualizada, r.ID)
	if err != nil {
		return err
	}
	if n, err := res.RowsAffected(); err == nil && n == 0 {
		return errNoExiste
	}
	return nil
}

// guardarHuespedDe crea o actualiza la ficha del huésped de la reserva.
func (d DB) guardarHuespedDe(ctx context.Context, r *Reserva, ahora time.Time) error {
	if r.Huesped == nil {
		r.HuespedID = 0
		return nil
	}
	if err := d.GuardarHuesped(ctx, r.Huesped, ahora); err != nil {
		return err
	}
	r.HuespedID = r.Huesped.ID
	return nil
}

// BorrarReserva elimina una reserva y sus pagos.
func (d DB) BorrarReserva(ctx context.Context, id int64) (bool, error) {
	res, err := d.SQL.ExecContext(ctx, `DELETE FROM reservas WHERE id = ?`, id)
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	if err != nil || n == 0 {
		return false, err
	}
	for _, q := range []string{`DELETE FROM pagos WHERE reserva_id = ?`, `DELETE FROM invitaciones WHERE reserva_id = ?`,
		`DELETE FROM acompanantes WHERE reserva_id = ?`} {
		if _, err := d.SQL.ExecContext(ctx, q, id); err != nil {
			return true, err
		}
	}
	return true, nil
}

// MarcarEnviado anota cuándo se mandó el recordatorio o el pedido de reseña.
func (d DB) MarcarEnviado(ctx context.Context, id int64, campo string, cuando time.Time) error {
	if campo != "recordatorio_enviado" && campo != "resena_enviada" {
		return errors.New("campo no válido")
	}
	_, err := d.SQL.ExecContext(ctx, `UPDATE reservas SET `+campo+` = ? WHERE id = ?`, cuando.UTC().Format(time.RFC3339), id)
	return err
}

// ---------------------------------------------------------------------------
// Huéspedes

// GuardarHuesped crea la ficha (si ID es 0) o la actualiza.
func (d DB) GuardarHuesped(ctx context.Context, h *Huesped, ahora time.Time) error {
	if h.ID != 0 {
		res, err := d.SQL.ExecContext(ctx, `UPDATE huespedes SET nombre = ?, email = ?, telefono = ?, dni = ?,
			patente = ?, notas = ?, nacionalidad = ?, tipo_doc = ?, verificado = ?, sexo = ?, nacimiento = ? WHERE id = ?`,
			h.Nombre, h.Email, h.Telefono, h.DNI, h.Patente, h.Notas, h.Nacionalidad, h.TipoDoc, h.Verificado, h.Sexo, h.Nacimiento, h.ID)
		if err != nil {
			return err
		}
		if n, err := res.RowsAffected(); err == nil && n > 0 {
			return nil
		}
		// La ficha ya no existe: se crea de nuevo
	}
	h.Creado = ahora.UTC().Format(time.RFC3339)
	res, err := d.SQL.ExecContext(ctx, `INSERT INTO huespedes (nombre, email, telefono, dni, patente, notas, creado,
		nacionalidad, tipo_doc, verificado, sexo, nacimiento) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		h.Nombre, h.Email, h.Telefono, h.DNI, h.Patente, h.Notas, h.Creado, h.Nacionalidad, h.TipoDoc, h.Verificado, h.Sexo, h.Nacimiento)
	if err != nil {
		return err
	}
	h.ID, err = res.LastInsertId()
	return err
}

// Huespedes busca fichas por nombre, mail, teléfono, DNI o patente.
func (d DB) Huespedes(ctx context.Context, buscar string, limite int) ([]Huesped, error) {
	q := `SELECT h.id, h.nombre, h.email, h.telefono, h.dni, h.patente, h.notas, h.creado, h.nacionalidad, h.tipo_doc, h.verificado, h.sexo, h.nacimiento,
		(SELECT COUNT(*) FROM reservas r WHERE r.huesped_id = h.id AND r.estado != 'cancelada')
		FROM huespedes h`
	var args []any
	if buscar = strings.TrimSpace(buscar); buscar != "" {
		like := "%" + strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`).Replace(buscar) + "%"
		q += ` WHERE h.nombre LIKE ? ESCAPE '\' OR h.email LIKE ? ESCAPE '\' OR h.telefono LIKE ? ESCAPE '\'
			OR h.dni LIKE ? ESCAPE '\' OR h.patente LIKE ? ESCAPE '\' OR ` + docCol("h.dni") + ` LIKE ?`
		soloDoc := "%" + strings.ToUpper(strings.NewReplacer(".", "", " ", "", "-", "").Replace(buscar)) + "%"
		args = append(args, like, like, like, like, like, soloDoc)
	}
	q += ` ORDER BY h.nombre COLLATE NOCASE LIMIT ?`
	args = append(args, limite)

	rows, err := d.SQL.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Huesped
	for rows.Next() {
		var h Huesped
		if err := rows.Scan(&h.ID, &h.Nombre, &h.Email, &h.Telefono, &h.DNI, &h.Patente, &h.Notas, &h.Creado,
			&h.Nacionalidad, &h.TipoDoc, &h.Verificado, &h.Sexo, &h.Nacimiento, &h.Estadias); err != nil {
			return nil, err
		}
		out = append(out, h)
	}
	return out, rows.Err()
}

// ReservasDeHuesped devuelve todas las estadías de una persona.
func (d DB) ReservasDeHuesped(ctx context.Context, id int64) ([]Reserva, error) {
	return d.listaReservas(ctx, `SELECT `+reservaCols+reservaFrom+` WHERE r.huesped_id = ? ORDER BY r.llegada DESC`, id)
}

// ---------------------------------------------------------------------------
// Pagos

func (d DB) Pagos(ctx context.Context, reservaID int64) ([]Pago, error) {
	rows, err := d.SQL.QueryContext(ctx, `SELECT id, reserva_id, fecha, monto, concepto, metodo, comprobante, comprobante_tipo, invitacion_id, creado
		FROM pagos WHERE reserva_id = ? ORDER BY fecha, id`, reservaID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Pago
	for rows.Next() {
		var p Pago
		if err := rows.Scan(&p.ID, &p.ReservaID, &p.Fecha, &p.Monto, &p.Concepto, &p.Metodo, &p.Comprobante, &p.ComprobanteTipo, &p.InvitacionID, &p.Creado); err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

func (d DB) AgregarPago(ctx context.Context, p *Pago, ahora time.Time) error {
	p.Creado = ahora.UTC().Format(time.RFC3339)
	res, err := d.SQL.ExecContext(ctx, `INSERT INTO pagos (reserva_id, fecha, monto, concepto, metodo,
		comprobante, comprobante_tipo, invitacion_id, creado) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		p.ReservaID, p.Fecha, p.Monto, p.Concepto, p.Metodo, p.Comprobante, p.ComprobanteTipo, p.InvitacionID, p.Creado)
	if err != nil {
		return err
	}
	p.ID, err = res.LastInsertId()
	return err
}

// Pago devuelve un pago.
func (d DB) Pago(ctx context.Context, id int64) (Pago, error) {
	var p Pago
	err := d.SQL.QueryRowContext(ctx, `SELECT id, reserva_id, fecha, monto, concepto, metodo, comprobante,
		comprobante_tipo, invitacion_id, creado FROM pagos WHERE id = ?`, id).
		Scan(&p.ID, &p.ReservaID, &p.Fecha, &p.Monto, &p.Concepto, &p.Metodo, &p.Comprobante, &p.ComprobanteTipo, &p.InvitacionID, &p.Creado)
	if errors.Is(err, sql.ErrNoRows) {
		return p, errNoExiste
	}
	return p, err
}

// BorrarPago elimina un pago y devuelve cuál era.
func (d DB) BorrarPago(ctx context.Context, id int64) (Pago, error) {
	p, err := d.Pago(ctx, id)
	if err != nil {
		return p, err
	}
	_, err = d.SQL.ExecContext(ctx, `DELETE FROM pagos WHERE id = ?`, id)
	return p, err
}

// GuardarComprobantePago anota el archivo del comprobante de un pago.
func (d DB) GuardarComprobantePago(ctx context.Context, id int64, clave, tipo string) error {
	_, err := d.SQL.ExecContext(ctx, `UPDATE pagos SET comprobante = ?, comprobante_tipo = ?, invitacion_id = 0 WHERE id = ?`,
		clave, tipo, id)
	return err
}

// PagosEntre devuelve los pagos con fecha entre desde y hasta (inclusive).
func (d DB) PagosEntre(ctx context.Context, desde, hasta string) ([]Pago, error) {
	rows, err := d.SQL.QueryContext(ctx, `SELECT p.id, p.reserva_id, p.fecha, p.monto, p.concepto, p.metodo, p.comprobante,
		p.comprobante_tipo, p.invitacion_id, p.creado FROM pagos p JOIN reservas r ON r.id = p.reserva_id
		WHERE p.fecha >= ? AND p.fecha <= ? ORDER BY p.fecha`, desde, hasta)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Pago
	for rows.Next() {
		var p Pago
		if err := rows.Scan(&p.ID, &p.ReservaID, &p.Fecha, &p.Monto, &p.Concepto, &p.Metodo, &p.Comprobante, &p.ComprobanteTipo, &p.InvitacionID, &p.Creado); err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

// ---------------------------------------------------------------------------
// Consultas

func (d DB) GuardarConsulta(ctx context.Context, c *Consulta) error {
	if c.Estado == "" {
		c.Estado = "nueva"
	}
	res, err := d.SQL.ExecContext(ctx, `INSERT INTO consultas
		(creada, nombre, email, telefono, llegada, salida, personas, mensaje, estado)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		c.Creada, c.Nombre, c.Email, c.Telefono, c.Llegada, c.Salida, c.Personas, c.Mensaje, c.Estado)
	if err != nil {
		return err
	}
	c.ID, err = res.LastInsertId()
	return err
}

// Consultas devuelve las últimas consultas; con estado "" trae todas.
func (d DB) Consultas(ctx context.Context, estado string, limite int) ([]Consulta, error) {
	q := `SELECT id, creada, nombre, email, telefono, llegada, salida, personas, mensaje, estado, reserva_id FROM consultas`
	var args []any
	if estado != "" {
		q += ` WHERE estado = ?`
		args = append(args, estado)
	}
	q += ` ORDER BY creada DESC, id DESC LIMIT ?`
	args = append(args, limite)
	rows, err := d.SQL.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Consulta
	for rows.Next() {
		var c Consulta
		if err := rows.Scan(&c.ID, &c.Creada, &c.Nombre, &c.Email, &c.Telefono, &c.Llegada, &c.Salida,
			&c.Personas, &c.Mensaje, &c.Estado, &c.ReservaID); err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

func (d DB) CambiarConsulta(ctx context.Context, id int64, estado string, reservaID int64) (bool, error) {
	res, err := d.SQL.ExecContext(ctx, `UPDATE consultas SET estado = ?, reserva_id = ? WHERE id = ?`, estado, reservaID, id)
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	return n > 0, err
}

func (d DB) ConsultasNuevas(ctx context.Context) (int, error) {
	var n int
	err := d.SQL.QueryRowContext(ctx, `SELECT COUNT(*) FROM consultas WHERE estado = 'nueva'`).Scan(&n)
	return n, err
}

// ---------------------------------------------------------------------------
// Historial

func (d DB) Registrar(ctx context.Context, reservaID int64, accion, detalle string, ahora time.Time) error {
	_, err := d.SQL.ExecContext(ctx, `INSERT INTO historial (momento, reserva_id, accion, detalle) VALUES (?, ?, ?, ?)`,
		ahora.UTC().Format(time.RFC3339), reservaID, accion, detalle)
	return err
}

// Historial devuelve los últimos eventos; con reservaID 0 trae los de todas.
func (d DB) Historial(ctx context.Context, reservaID int64, limite int) ([]Evento, error) {
	q := `SELECT id, momento, reserva_id, accion, detalle FROM historial`
	var args []any
	if reservaID != 0 {
		q += ` WHERE reserva_id = ?`
		args = append(args, reservaID)
	}
	q += ` ORDER BY id DESC LIMIT ?`
	args = append(args, limite)
	rows, err := d.SQL.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Evento
	for rows.Next() {
		var e Evento
		if err := rows.Scan(&e.ID, &e.Momento, &e.ReservaID, &e.Accion, &e.Detalle); err != nil {
			return nil, err
		}
		out = append(out, e)
	}
	return out, rows.Err()
}

// ---------------------------------------------------------------------------
// Estadías de Airbnb (para estadísticas)

// GuardarEstadiasAirbnb anota las reservas que muestra hoy el calendario de Airbnb.
func (d DB) GuardarEstadiasAirbnb(ctx context.Context, rangos []Rango, ahora time.Time) error {
	visto := ahora.UTC().Format(time.RFC3339)
	for _, r := range rangos {
		if !esReservaAirbnb(r.Detalle) {
			continue
		}
		if _, err := d.SQL.ExecContext(ctx, `INSERT INTO airbnb_estadias (desde, hasta, detalle, visto) VALUES (?, ?, ?, ?)
			ON CONFLICT(desde, hasta) DO UPDATE SET detalle = excluded.detalle, visto = excluded.visto`,
			r.Desde, r.Hasta, r.Detalle, visto); err != nil {
			return err
		}
	}
	return nil
}

// QuitarEstadiasAirbnbDesde borra las estadías futuras que Airbnb ya no muestra
// (cancelaciones). Las pasadas quedan para las estadísticas.
func (d DB) QuitarEstadiasAirbnbDesde(ctx context.Context, hoy string, vigentes []Rango) error {
	rows, err := d.SQL.QueryContext(ctx, `SELECT desde, hasta FROM airbnb_estadias WHERE desde >= ?`, hoy)
	if err != nil {
		return err
	}
	var borrar [][2]string
	for rows.Next() {
		var desde, hasta string
		if err := rows.Scan(&desde, &hasta); err != nil {
			rows.Close()
			return err
		}
		sigue := false
		for _, v := range vigentes {
			if v.Desde == desde && v.Hasta == hasta && esReservaAirbnb(v.Detalle) {
				sigue = true
				break
			}
		}
		if !sigue {
			borrar = append(borrar, [2]string{desde, hasta})
		}
	}
	rows.Close()
	for _, b := range borrar {
		if _, err := d.SQL.ExecContext(ctx, `DELETE FROM airbnb_estadias WHERE desde = ? AND hasta = ?`, b[0], b[1]); err != nil {
			return err
		}
	}
	return nil
}

func (d DB) EstadiasAirbnb(ctx context.Context, desde, hasta string) ([]Rango, error) {
	rows, err := d.SQL.QueryContext(ctx, `SELECT desde, hasta, detalle FROM airbnb_estadias
		WHERE hasta > ? AND desde < ? ORDER BY desde`, desde, hasta)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Rango
	for rows.Next() {
		r := Rango{Origen: "airbnb"}
		if err := rows.Scan(&r.Desde, &r.Hasta, &r.Detalle); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// ---------------------------------------------------------------------------
// Valores: ajustes y estado interno

func (d DB) Valor(ctx context.Context, clave string) (string, time.Time, bool, error) {
	var valor, actualizado string
	err := d.SQL.QueryRowContext(ctx, `SELECT valor, actualizado FROM valores WHERE clave = ?`, clave).Scan(&valor, &actualizado)
	if errors.Is(err, sql.ErrNoRows) {
		return "", time.Time{}, false, nil
	}
	if err != nil {
		return "", time.Time{}, false, err
	}
	t, _ := time.Parse(time.RFC3339, actualizado)
	return valor, t, true, nil
}

func (d DB) GuardarValor(ctx context.Context, clave, valor string, cuando time.Time) error {
	_, err := d.SQL.ExecContext(ctx, `INSERT INTO valores (clave, valor, actualizado) VALUES (?, ?, ?)
		ON CONFLICT(clave) DO UPDATE SET valor = excluded.valor, actualizado = excluded.actualizado`,
		clave, valor, cuando.UTC().Format(time.RFC3339))
	return err
}

func (d DB) Ajustes(ctx context.Context) (Ajustes, error) {
	a := AjustesIniciales()
	v, _, ok, err := d.Valor(ctx, "ajustes")
	if err != nil || !ok {
		return a, err
	}
	if err := json.Unmarshal([]byte(v), &a); err != nil {
		return AjustesIniciales(), nil
	}
	if a.Reglas == nil {
		a.Reglas = []ReglaMinimo{}
	}
	return a, nil
}

func (d DB) GuardarAjustes(ctx context.Context, a Ajustes, ahora time.Time) error {
	b, err := json.Marshal(a)
	if err != nil {
		return err
	}
	return d.GuardarValor(ctx, "ajustes", string(b), ahora)
}

// ---------------------------------------------------------------------------
// Intentos de ingreso al panel

func (d DB) IntentosFallidos(ctx context.Context, ip string, desde time.Time) (int, error) {
	var n int
	err := d.SQL.QueryRowContext(ctx,
		`SELECT COUNT(*) FROM intentos_login WHERE ip = ? AND momento >= ?`, ip, desde.Unix()).Scan(&n)
	return n, err
}

func (d DB) RegistrarFallo(ctx context.Context, ip string, cuando time.Time) error {
	// De paso se borran los intentos viejos para que la tabla no crezca
	if _, err := d.SQL.ExecContext(ctx, `DELETE FROM intentos_login WHERE momento < ?`, cuando.Add(-24*time.Hour).Unix()); err != nil {
		return err
	}
	_, err := d.SQL.ExecContext(ctx, `INSERT INTO intentos_login (ip, momento) VALUES (?, ?)`, ip, cuando.Unix())
	return err
}

// UsosRecientes cuenta los usos anotados de clave desde ese momento.
func (d DB) UsosRecientes(ctx context.Context, clave string, desde time.Time) (int, error) {
	var n int
	err := d.SQL.QueryRowContext(ctx, `SELECT COUNT(*) FROM limites WHERE clave = ? AND momento >= ?`, clave, desde.Unix()).Scan(&n)
	return n, err
}

// AnotarUso guarda un uso de clave (y borra los de hace más de dos días).
func (d DB) AnotarUso(ctx context.Context, clave string, cuando time.Time) error {
	if _, err := d.SQL.ExecContext(ctx, `DELETE FROM limites WHERE momento < ?`, cuando.Add(-48*time.Hour).Unix()); err != nil {
		return err
	}
	_, err := d.SQL.ExecContext(ctx, `INSERT INTO limites (clave, momento) VALUES (?, ?)`, clave, cuando.Unix())
	return err
}

// LimpiarRegistros borra lo que se guarda por poco tiempo (como dice la
// política de privacidad): las IP anotadas para los límites y los ingresos
// fallidos, a las 48 horas, y los nombres consultados en el padrón, al día.
func (d DB) LimpiarRegistros(ctx context.Context, ahora time.Time) error {
	antes := ahora.Add(-48 * time.Hour).Unix()
	for _, q := range []struct {
		sql string
		arg any
	}{
		{`DELETE FROM limites WHERE momento < ?`, antes},
		{`DELETE FROM intentos_login WHERE momento < ?`, antes},
		{`DELETE FROM padron WHERE consultado < ?`, ahora.Add(-24 * time.Hour).UTC().Format(time.RFC3339)},
	} {
		if _, err := d.SQL.ExecContext(ctx, q.sql, q.arg); err != nil {
			return err
		}
	}
	return nil
}

func (d DB) LimpiarFallos(ctx context.Context, ip string) error {
	_, err := d.SQL.ExecContext(ctx, `DELETE FROM intentos_login WHERE ip = ?`, ip)
	return err
}

// esReservaAirbnb distingue una reserva real de un día bloqueado en Airbnb.
func esReservaAirbnb(detalle string) bool {
	return strings.EqualFold(strings.TrimSpace(detalle), "reserved")
}
