package reservas

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log"
	"net/http"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

// Personas de una reserva: el titular (la ficha del huésped) y quienes vienen
// con él. De cada una se guarda la nacionalidad y el documento. Para los
// argentinos el documento es el DNI y el nombre se toma del padrón de ARCA;
// para el resto, pasaporte o documento de su país y el nombre que escriban.

// Tipos de documento.
const (
	DocDNI       = "dni"
	DocPasaporte = "pasaporte"
	DocCedula    = "cedula" // documento de identidad de otro país
)

const maxPersonas = 10

func esArgentino(nacionalidad string) bool { return nacionalidad == "" || nacionalidad == "AR" }

// limpiarDocumento normaliza la nacionalidad, el tipo y el número de
// documento. Si obligatorio es false, el documento puede quedar vacío.
func limpiarDocumento(nacionalidad, tipo, doc *string, obligatorio bool) string {
	*nacionalidad = strings.ToUpper(strings.TrimSpace(*nacionalidad))
	*tipo = strings.ToLower(strings.TrimSpace(*tipo))
	*doc = strings.TrimSpace(*doc)
	// Sin nacionalidad (fichas viejas, el formulario del panel) un documento
	// que no es un DNI se guarda tal cual: puede ser un pasaporte
	if *nacionalidad == "" && !obligatorio && *doc != "" && dniArgentino(*doc) == "" {
		*tipo = ""
		if !dniRe.MatchString(*doc) {
			return "Revisá el DNI o pasaporte."
		}
		return ""
	}
	if *nacionalidad != "" && (len(*nacionalidad) != 2 || strings.Trim(*nacionalidad, "ABCDEFGHIJKLMNOPQRSTUVWXYZ") != "") {
		return "Revisá la nacionalidad."
	}
	if *nacionalidad == "" {
		*nacionalidad = "AR"
	}
	if *doc == "" {
		if obligatorio {
			if esArgentino(*nacionalidad) {
				return "Falta el DNI."
			}
			return "Falta el número de documento."
		}
		*tipo = ""
		return ""
	}
	if esArgentino(*nacionalidad) {
		*tipo = DocDNI
		if d := dniArgentino(*doc); d != "" && !todosIguales(d) {
			*doc = d
			return ""
		}
		return "Revisá el DNI: tiene que tener entre 6 y 8 números."
	}
	if *tipo != DocPasaporte && *tipo != DocCedula {
		*tipo = DocPasaporte
	}
	*doc = strings.ToUpper(*doc)
	if !dniRe.MatchString(*doc) {
		return "Revisá el número de documento."
	}
	return ""
}

// sexoValido: "F" (femenino), "M" (masculino) o "" (no se sabe: personas cargadas
// antes de que se pidiera).
func sexoValido(s string) bool { return s == "" || s == "F" || s == "M" }

// nombreDelPadron busca en ARCA el nombre de un argentino con DNI. Si lo
// encuentra, lo pone en nombre, su fecha de nacimiento en nacimiento y anota
// cuándo en verificado. Si el número es de un varón y de una mujer, el sexo
// dice cuál. La fecha de nacimiento solo sale de ARCA.
func (s *Server) nombreDelPadron(ctx context.Context, cfg Config, db DB, nacionalidad, dni, sexo string, nombre, verificado, nacimiento *string) {
	*verificado, *nacimiento = "", ""
	if !esArgentino(nacionalidad) || dniArgentino(dni) == "" {
		return
	}
	d, err := s.buscarEnPadron(ctx, cfg, db, dni)
	if err != nil && !errors.Is(err, errPadronNoDisponible) {
		log.Printf("padrón: %v", err)
	}
	switch {
	case d.nombreElegido(sexo) != "":
		// La persona con ese número y ese sexo (si es del otro sexo, no es
		// ella: queda el nombre que escribieron, sin verificar)
		*nombre = d.nombreElegido(sexo)
		*nacimiento = d.nacimientoElegido(sexo)
	case d.dosPersonas() && sexo == "":
		// Sin el sexo, vale el nombre que eligieron si es uno de los dos. Si
		// escribieron otro, queda el que escribieron.
		elegido, sx := "", ""
		for x, n := range d.PorSexo {
			if strings.EqualFold(strings.Join(strings.Fields(*nombre), " "), n) {
				elegido, sx = n, x
			}
		}
		if elegido == "" {
			return
		}
		*nombre = elegido
		*nacimiento = d.NacPorSexo[sx]
	default:
		return
	}
	*verificado = s.now().UTC().Format(time.RFC3339)
}

// padronAlHuesped: si al huésped se le cargó un DNI argentino, su nombre pasa
// a ser el del padrón. Si el DNI no cambió y el nombre ya era el del padrón,
// no se vuelve a consultar.
func (s *Server) padronAlHuesped(ctx context.Context, cfg Config, db DB, h, antes *Huesped) {
	if h == nil {
		return
	}
	if antes != nil && antes.Verificado != "" && antes.Nacimiento != "" && antes.DNI == h.DNI && antes.Nacionalidad == h.Nacionalidad && antes.Nombre == h.Nombre && antes.Sexo == h.Sexo {
		h.Verificado, h.Nacimiento = antes.Verificado, antes.Nacimiento
		return
	}
	s.nombreDelPadron(ctx, cfg, db, h.Nacionalidad, h.DNI, h.Sexo, &h.Nombre, &h.Verificado, &h.Nacimiento)
	if h.Nacimiento == "" && antes != nil && mismaPersona(antes.Nacionalidad, antes.DNI, antes.Sexo, h.Nacionalidad, h.DNI, h.Sexo) {
		h.Nacimiento = antes.Nacimiento // ARCA no respondió: la fecha no cambia
	}
}

// mismaPersona: mismo documento y mismo sexo (en los documentos viejos, el
// mismo número puede ser de un varón y de una mujer). Su fecha de nacimiento
// sigue valiendo aunque ARCA no responda.
func mismaPersona(nac1, doc1, sexo1, nac2, doc2, sexo2 string) bool {
	c := claveDoc(nac1, doc1)
	return c != "" && c == claveDoc(nac2, doc2) && sexo1 == sexo2
}

// limpiarPersona revisa una persona (titular o acompañante) que llega del
// panel o del link. El nombre se revisa después de buscarla en el padrón.
func limpiarPersona(p *Acompanante, quien string) string {
	p.Nombre = strings.TrimSpace(p.Nombre)
	if limpiarDocumento(&p.Nacionalidad, &p.TipoDoc, &p.DNI, true) == "" {
		return ""
	}
	doc := "el documento"
	if esArgentino(p.Nacionalidad) {
		doc = "el DNI"
	}
	if p.DNI == "" {
		return "Falta " + doc + " de " + quien + "."
	}
	return "Revisá " + doc + " de " + quien + "."
}

func nombreValido(p Acompanante, quien string) string {
	if p.Nombre == "" {
		return "Escribí el nombre y apellido de " + quien + "."
	}
	if utf8.RuneCountInString(p.Nombre) > 80 {
		return "El nombre de " + quien + " es demasiado largo."
	}
	if msg := revisarNombre(p.Nombre); msg != "" {
		return "Revisá el nombre de " + quien + ": " + msg
	}
	return ""
}

// revisarNombre: un nombre tiene letras y no tiene números ni símbolos raros.
func revisarNombre(n string) string {
	letras := 0
	for _, c := range n {
		switch {
		case unicode.IsLetter(c):
			letras++
		case unicode.IsDigit(c):
			return "no puede tener números."
		case c == ' ' || c == '\'' || c == '’' || c == '-' || c == '.':
		default:
			return "tiene caracteres que no van en un nombre."
		}
	}
	if letras < 2 {
		return "es demasiado corto."
	}
	return ""
}

// todosIguales: "11111111" no es un DNI.
func todosIguales(d string) bool {
	return strings.Count(d, d[:1]) == len(d)
}

// completarPersonas busca en el padrón a cada persona argentina y revisa que
// todas tengan nombre. quien(n) dice cómo nombrar a la persona n en los errores.
func (s *Server) completarPersonas(ctx context.Context, cfg Config, db DB, ps []*Acompanante, quien func(int) string) string {
	for n, p := range ps {
		if msg := limpiarPersona(p, quien(n)); msg != "" {
			return msg
		}
		if p.Sexo == "" || !sexoValido(p.Sexo) {
			return "Elegí el sexo de " + quien(n) + "."
		}
	}
	for n, p := range ps {
		p.Nombre = strings.Join(strings.Fields(p.Nombre), " ")
		for m := range n {
			if claveDoc(ps[m].Nacionalidad, ps[m].DNI) == claveDoc(p.Nacionalidad, p.DNI) {
				return fmt.Sprintf("Hay dos personas con el mismo documento (%s): cada persona va una sola vez.", documentoTexto(p.Nacionalidad, p.TipoDoc, p.DNI))
			}
		}
	}
	for n, p := range ps {
		s.nombreDelPadron(ctx, cfg, db, p.Nacionalidad, p.DNI, p.Sexo, &p.Nombre, &p.Verificado, &p.Nacimiento)
		if msg := nombreValido(*p, quien(n)); msg != "" {
			return msg
		}
	}
	return ""
}

// documentoTexto: "DNI 30.123.456", "Pasaporte AB123456 (UY)".
func documentoTexto(nacionalidad, tipo, doc string) string {
	if doc == "" {
		return ""
	}
	if esArgentino(nacionalidad) {
		if d := dniArgentino(doc); d != "" {
			return "DNI " + conPuntos(d)
		}
		return doc
	}
	nombre := "Pasaporte"
	if tipo == DocCedula {
		nombre = "Documento"
	}
	return fmt.Sprintf("%s %s (%s)", nombre, doc, nacionalidad)
}

// conPuntos: "30123456" → "30.123.456".
func conPuntos(d string) string {
	var b strings.Builder
	for n, c := range d {
		if n > 0 && (len(d)-n)%3 == 0 {
			b.WriteByte('.')
		}
		b.WriteRune(c)
	}
	return b.String()
}

func (p Acompanante) texto() string {
	t := p.Nombre
	if d := documentoTexto(p.Nacionalidad, p.TipoDoc, p.DNI); d != "" {
		t += ", " + d
	}
	if p.Nacimiento != "" {
		t += ", fecha de nacimiento " + fechaNacimiento(p.Nacimiento)
	}
	return t
}

// fechaNacimiento: "1983-05-14" → "14/05/1983".
func fechaNacimiento(s string) string {
	if len(s) != 10 {
		return s
	}
	return s[8:10] + "/" + s[5:7] + "/" + s[0:4]
}

// ---------------------------------------------------------------------------
// Panel: cargar o corregir las personas de una reserva

type entradaPersonas struct {
	Titular      Acompanante   `json:"titular"`
	Acompanantes []Acompanante `json:"acompanantes"`
	// Si ahora vienen más (o menos) personas, el panel manda la cantidad y
	// el precio que corresponde (puede ser el mismo)
	Personas *int   `json:"personas,omitempty"`
	Precio   *int64 `json:"precio,omitempty"`
}

func (s *Server) guardarPersonas(w http.ResponseWriter, r *http.Request, cfg Config, db DB) {
	id, ok := idDe(w, r)
	if !ok {
		return
	}
	var in entradaPersonas
	if !leerJSON(w, r, &in) {
		return
	}
	ctx := r.Context()
	res, err := db.Reserva(ctx, id)
	if errors.Is(err, errNoExiste) {
		writeJSON(w, http.StatusNotFound, apiError{"Esa reserva ya no existe."})
		return
	}
	if err != nil {
		errorDB(w, "personas", err)
		return
	}
	if res.Tipo != TipoReserva {
		writeJSON(w, http.StatusBadRequest, apiError{"Los bloqueos no tienen personas."})
		return
	}
	if len(in.Acompanantes) > maxPersonas-1 {
		writeJSON(w, http.StatusBadRequest, apiError{fmt.Sprintf("Como mucho %d personas.", maxPersonas)})
		return
	}
	ps := []*Acompanante{&in.Titular}
	for n := range in.Acompanantes {
		ps = append(ps, &in.Acompanantes[n])
	}
	quien := func(n int) string {
		if n == 0 {
			return "quien reservó"
		}
		return fmt.Sprintf("la persona %d", n+1)
	}
	switch {
	case in.Personas == nil && res.Personas > 0 && len(ps) > res.Personas:
		writeJSON(w, http.StatusBadRequest, apiError{fmt.Sprintf("La reserva es para %d y cargaste %d personas: confirmá la cantidad y el precio.", res.Personas, len(ps))})
		return
	case in.Personas != nil && (*in.Personas < len(ps) || *in.Personas > maxPersonas):
		writeJSON(w, http.StatusBadRequest, apiError{fmt.Sprintf("La cantidad de personas tiene que ser entre %d y %d.", len(ps), maxPersonas)})
		return
	case in.Precio != nil && (*in.Precio < 0 || *in.Precio > 100_000_000):
		writeJSON(w, http.StatusBadRequest, apiError{"Revisá el precio."})
		return
	}
	if msg := s.completarPersonas(ctx, cfg, db, ps, quien); msg != "" {
		writeJSON(w, http.StatusBadRequest, apiError{msg})
		return
	}
	if msg := db.enOtraReserva(ctx, res, ps); msg != "" {
		writeJSON(w, http.StatusBadRequest, apiError{msg})
		return
	}

	// El titular: su ficha (si ese documento ya tiene una, es esa; el panel
	// corrige, así que la ficha actual pasa a ser la de ese documento)
	h := Huesped{}
	if res.Huesped != nil {
		h = *res.Huesped
	}
	antes := h.Nombre
	h.Nombre, h.DNI, h.Nacionalidad, h.TipoDoc, h.Verificado = in.Titular.Nombre, in.Titular.DNI, in.Titular.Nacionalidad, in.Titular.TipoDoc, in.Titular.Verificado
	nac := in.Titular.Nacimiento
	if nac == "" && mismaPersona(h.Nacionalidad, h.DNI, h.Sexo, in.Titular.Nacionalidad, in.Titular.DNI, in.Titular.Sexo) {
		nac = h.Nacimiento // ARCA no respondió: la fecha no cambia
	}
	h.Sexo, h.Nacimiento = in.Titular.Sexo, nac
	now := s.now()
	h, err = db.guardarFicha(ctx, res.Huesped, h, true, res.ID, now)
	if err != nil {
		errorDB(w, "personas", err)
		return
	}
	if err := db.GuardarAcompanantes(ctx, res.ID, in.Acompanantes); err != nil {
		errorDB(w, "personas", err)
		return
	}
	detalle := fmt.Sprintf("Datos de %s", plural(len(ps), "persona", "personas"))
	if antes != "" && antes != h.Nombre {
		detalle += fmt.Sprintf(". El nombre pasó de %q a %q", antes, h.Nombre)
	}
	s.registrar(ctx, db, res.ID, "Personas", detalle)

	// Cantidad de personas y precio
	if in.Personas != nil || in.Precio != nil {
		personas, precio := res.Personas, res.Precio
		if in.Personas != nil {
			personas = *in.Personas
		}
		if in.Precio != nil {
			precio = *in.Precio
		}
		if personas != res.Personas || precio != res.Precio {
			if _, err := db.SQL.ExecContext(ctx, `UPDATE reservas SET personas = ?, precio = ?, actualizada = ? WHERE id = ?`,
				personas, precio, now.UTC().Format(time.RFC3339), res.ID); err != nil {
				errorDB(w, "personas", err)
				return
			}
		}
	}
	final, err := db.Reserva(ctx, res.ID)
	if err != nil {
		final = res
	}
	out := map[string]any{"reserva": final}
	if final.Personas != res.Personas || final.Precio != res.Precio {
		cambios := []string{}
		if final.Personas != res.Personas {
			cambios = append(cambios, fmt.Sprintf("personas: %d → %d", res.Personas, final.Personas))
		}
		if final.Precio != res.Precio {
			cambios = append(cambios, fmt.Sprintf("precio: %s → %s", pesos(res.Precio), pesos(final.Precio)))
		}
		s.registrar(ctx, db, res.ID, "Modificada", strings.Join(cambios, "; "))
		// Si ya estaba confirmada, al huésped le llega el aviso del cambio
		if final.Estado == EstadoConfirmada && len(cambiosReserva(res, final)) > 0 {
			ajustes, _ := db.Ajustes(ctx)
			out["mail"], out["mailError"] = s.avisarHuesped(ctx, cfg, db, final, mailModificada(res, final, ajustes, cfg))
		}
	}
	acomp, _ := db.Acompanantes(ctx, res.ID)
	out["acompanantes"] = acomp
	writeJSON(w, http.StatusOK, out)
}

// ---------------------------------------------------------------------------
// Una persona, una ficha: la ficha se reconoce por el documento. Si alguien
// vuelve (o vino antes como acompañante y ahora reserva), se usa su misma
// ficha y se le suman los datos nuevos, sin borrar los que ya tenía.

const huespedCols = `id, nombre, email, telefono, dni, patente, notas, creado, nacionalidad, tipo_doc, verificado, sexo, nacimiento`

func scanHuesped(s scanner) (Huesped, error) {
	var h Huesped
	err := s.Scan(&h.ID, &h.Nombre, &h.Email, &h.Telefono, &h.DNI, &h.Patente, &h.Notas, &h.Creado, &h.Nacionalidad, &h.TipoDoc, &h.Verificado, &h.Sexo, &h.Nacimiento)
	if errors.Is(err, sql.ErrNoRows) {
		return h, errNoExiste
	}
	return h, err
}

// Huesped busca una ficha por su ID.
func (d DB) Huesped(ctx context.Context, id int64) (Huesped, error) {
	return scanHuesped(d.SQL.QueryRowContext(ctx, `SELECT `+huespedCols+` FROM huespedes WHERE id = ?`, id))
}

// fichaPorDocumento busca la ficha de esa persona (la más vieja, si hubiera
// repetidas de antes).
func (d DB) fichaPorDocumento(ctx context.Context, clave string) (Huesped, error) {
	partes := strings.SplitN(strings.TrimPrefix(clave, "doc:"), ":", 2)
	if len(partes) != 2 {
		return Huesped{}, errNoExiste
	}
	return scanHuesped(d.SQL.QueryRowContext(ctx, `SELECT `+huespedCols+` FROM huespedes
		WHERE `+docCol("dni")+` = ? AND COALESCE(NULLIF(nacionalidad, ''), 'AR') = ? ORDER BY id LIMIT 1`, partes[1], partes[0]))
}

// mezclarFicha suma los datos nuevos a una ficha: lo que viene vacío no borra
// lo que había. Las notas se juntan.
func mezclarFicha(base, nuevo Huesped) Huesped {
	m := base
	for _, c := range []struct {
		dst *string
		src string
	}{
		{&m.Nombre, nuevo.Nombre}, {&m.Email, nuevo.Email}, {&m.Telefono, nuevo.Telefono}, {&m.DNI, nuevo.DNI},
		{&m.Patente, nuevo.Patente}, {&m.Nacionalidad, nuevo.Nacionalidad}, {&m.TipoDoc, nuevo.TipoDoc}, {&m.Sexo, nuevo.Sexo},
	} {
		if c.src != "" {
			*c.dst = c.src
		}
	}
	if nuevo.DNI != "" {
		// el nombre es (o no) el del padrón para ese documento
		m.Verificado = nuevo.Verificado
		// la fecha de nacimiento es la de ARCA (si no respondió, queda la que había)
		if nuevo.Nacimiento != "" || !mismaPersona(base.Nacionalidad, base.DNI, base.Sexo, m.Nacionalidad, m.DNI, m.Sexo) {
			m.Nacimiento = nuevo.Nacimiento
		}
	}
	switch {
	case nuevo.Notas == "" || nuevo.Notas == base.Notas:
	case base.Notas == "":
		m.Notas = nuevo.Notas
	default:
		m.Notas = base.Notas + "\n" + nuevo.Notas
	}
	return m
}

// fichaDeReserva: la ficha que el panel eligió para la reserva (o nil).
func (d DB) fichaElegida(ctx context.Context, h *Huesped, antes *Huesped) *Huesped {
	if h == nil || h.ID == 0 {
		return nil
	}
	if antes != nil && antes.ID == h.ID {
		return antes
	}
	if f, err := d.Huesped(ctx, h.ID); err == nil {
		return &f
	}
	return nil
}

// fichaSobra: una ficha sin reservas no sirve más, salvo que sea de alguien
// que vino de acompañante (ahí están su teléfono, su mail y sus notas) y no
// haya otra ficha con su documento.
var fichaSobra = `NOT EXISTS (SELECT 1 FROM reservas WHERE huesped_id = huespedes.id)
	AND (huespedes.dni = ''
		OR NOT EXISTS (SELECT 1 FROM acompanantes a WHERE ` + docCol("a.dni") + ` = ` + docCol("huespedes.dni") + `
			AND COALESCE(NULLIF(a.nacionalidad, ''), 'AR') = COALESCE(NULLIF(huespedes.nacionalidad, ''), 'AR'))
		OR EXISTS (SELECT 1 FROM huespedes o WHERE o.id != huespedes.id AND ` + docCol("o.dni") + ` = ` + docCol("huespedes.dni") + `
			AND COALESCE(NULLIF(o.nacionalidad, ''), 'AR') = COALESCE(NULLIF(huespedes.nacionalidad, ''), 'AR')))`

// borrarFichaSinReservas borra una ficha que quedó sin ninguna reserva.
func (d DB) borrarFichaSinReservas(ctx context.Context, id int64) {
	if id == 0 {
		return
	}
	if _, err := d.SQL.ExecContext(ctx, `DELETE FROM huespedes WHERE id = ? AND `+fichaSobra, id); err != nil {
		log.Printf("borrar ficha sin reservas: %v", err)
	}
}

// guardarFicha guarda los datos de una persona en la ficha que corresponde y
// la devuelve con su ID.
//
//   - actual: la ficha que tiene hoy la reserva, o la que se está editando (puede ser nil).
//   - corrige: true cuando se edita esa ficha desde el panel (cambiarle el DNI
//     es corregirlo); false cuando el DNI lo pone el huésped (si no coincide
//     con el de la ficha, es otra persona y no se toca la ficha de nadie).
//   - reservaID: si no es 0, la reserva pasa a esa ficha.
//
// Si el documento ya es de otra ficha, se usa esa (sumando los datos). La
// ficha que queda sin reservas, se borra.
func (d DB) guardarFicha(ctx context.Context, actual *Huesped, nuevo Huesped, corrige bool, reservaID int64, ahora time.Time) (Huesped, error) {
	clave := claveDoc(nuevo.Nacionalidad, nuevo.DNI)
	final := nuevo
	final.ID = 0
	if actual != nil {
		final.ID = actual.ID
		if !corrige {
			final = mezclarFicha(*actual, nuevo)
		}
	}
	mover := false // pasar todas las reservas de la ficha actual a la de su documento
	if clave != "" {
		claveActual := ""
		if actual != nil && actual.DNI != "" {
			claveActual = claveDoc(actual.Nacionalidad, actual.DNI)
		}
		existente, err := d.fichaPorDocumento(ctx, clave)
		switch {
		case err != nil && !errors.Is(err, errNoExiste):
			return nuevo, err
		case err == nil && (actual == nil || existente.ID != actual.ID):
			// La persona ya tiene su ficha: se le suman los datos
			final = mezclarFicha(existente, nuevo)
			// Era la misma persona (ficha repetida o corrección del DNI): todas sus reservas pasan
			mover = actual != nil && (corrige || claveActual == clave)
		case errors.Is(err, errNoExiste) && actual != nil && !corrige && claveActual != "" && claveActual != clave:
			// El huésped puso un documento que no es el de la ficha: es otra persona
			final = nuevo
			final.ID = 0
		}
	}
	if err := d.GuardarHuesped(ctx, &final, ahora); err != nil {
		return final, err
	}
	if actual != nil && actual.ID != final.ID {
		if mover {
			if _, err := d.SQL.ExecContext(ctx, `UPDATE reservas SET huesped_id = ? WHERE huesped_id = ?`, final.ID, actual.ID); err != nil {
				return final, err
			}
		}
		if reservaID != 0 {
			if err := d.AsignarHuesped(ctx, reservaID, final.ID); err != nil {
				return final, err
			}
		}
		// La ficha que quedó sin reservas no sirve más
		if _, err := d.SQL.ExecContext(ctx, `DELETE FROM huespedes WHERE id = ? AND `+fichaSobra, actual.ID); err != nil {
			return final, err
		}
	} else if reservaID != 0 {
		if err := d.AsignarHuesped(ctx, reservaID, final.ID); err != nil {
			return final, err
		}
	}
	return final, nil
}

// enOtraReserva: una persona no puede estar en dos reservas que se pisan
// (por ejemplo, si se guardó una reserva encima de otra).
func (d DB) enOtraReserva(ctx context.Context, res Reserva, ps []*Acompanante) string {
	for _, p := range ps {
		ap, err := d.apariciones(ctx, claveDoc(p.Nacionalidad, p.DNI))
		if err != nil {
			continue
		}
		for rid := range ap {
			if rid == res.ID {
				continue
			}
			otra, err := d.Reserva(ctx, rid)
			if err != nil || otra.Estado == EstadoCancelada || !SePisa(res.Llegada, res.Salida, Rango{Desde: otra.Llegada, Hasta: otra.Salida}) {
				continue
			}
			return fmt.Sprintf("%s ya está en otra reserva en esas fechas (%s, del %s al %s).", p.Nombre, otra.Nombre(), fechaCorta(otra.Llegada), fechaCorta(otra.Salida))
		}
	}
	return ""
}
