package reservas

import (
	"context"
	"errors"
	"net/http"
	"sort"
	"strconv"
	"strings"
)

// Expediente de una persona: todas las veces que se alojó, como titular de la
// reserva o como acompañante, con quién vino y sus datos. A una persona se la
// reconoce por su documento (nacionalidad y número); al titular sin documento,
// por su ficha.

// claveDoc identifica a una persona por su documento: "doc:AR:30123456".
func claveDoc(nacionalidad, dni string) string {
	if dni = strings.TrimSpace(dni); dni == "" {
		return ""
	}
	if nacionalidad == "" {
		nacionalidad = "AR"
	}
	if esArgentino(nacionalidad) {
		if d := dniArgentino(dni); d != "" {
			dni = d
		}
	}
	// Sin puntos, espacios ni guiones, igual que docSQL: "15.888.999-K" es
	// el mismo documento que "15888999K"
	dni = strings.NewReplacer(".", "", " ", "", "-", "").Replace(dni)
	return "doc:" + nacionalidad + ":" + strings.ToUpper(dni)
}

func claveDe(h Huesped) string {
	if c := claveDoc(h.Nacionalidad, h.DNI); c != "" {
		return c
	}
	return "h:" + strconv.FormatInt(h.ID, 10)
}

// El documento sin puntos ni espacios, para comparar en SQL
const docSQL = `UPPER(REPLACE(REPLACE(REPLACE(%s, '.', ''), ' ', ''), '-', ''))`

func docCol(col string) string { return strings.ReplaceAll(docSQL, "%s", col) }

// PersonaResumen es una persona en la búsqueda.
type PersonaResumen struct {
	Clave        string `json:"clave"`
	Nombre       string `json:"nombre"`
	DNI          string `json:"dni,omitempty"`
	Nacionalidad string `json:"nacionalidad,omitempty"`
	TipoDoc      string `json:"tipoDoc,omitempty"`
	Email        string `json:"email,omitempty"`
	Telefono     string `json:"telefono,omitempty"`
	Patente      string `json:"patente,omitempty"`
	Notas        string `json:"notas,omitempty"`
	Verificado   string `json:"verificado,omitempty"`
	Nacimiento   string `json:"nacimiento,omitempty"`
	HuespedID    int64  `json:"huespedId,omitempty"` // su ficha, si alguna vez reservó
	Veces        int    `json:"veces"`               // estadías que ya empezaron (no canceladas)
	Ultima       string `json:"ultima,omitempty"`    // llegada de la última que ya empezó
	Proxima      string `json:"proxima,omitempty"`   // llegada de la próxima
	Reservo      bool   `json:"reservo"`             // alguna vez fue el titular
}

// EstadiaPersona es una estadía del expediente.
type EstadiaPersona struct {
	ReservaID int64    `json:"reservaId"`
	Llegada   string   `json:"llegada"`
	Salida    string   `json:"salida"`
	Estado    string   `json:"estado"`
	Noches    int      `json:"noches"`
	Reservo   bool     `json:"reservo"` // true: era el titular
	Vino      bool     `json:"vino"`    // false si se marcó que no vino
	Titular   string   `json:"titular"` // quién reservó
	Con       []string `json:"con"`     // los demás que vinieron
	Precio    int64    `json:"precio,omitempty"`
}

// Expediente es todo lo que se sabe de una persona.
type Expediente struct {
	Persona  PersonaResumen   `json:"persona"`
	Estadias []EstadiaPersona `json:"estadias"`
	Noches   int              `json:"noches"`
	Gastado  int64            `json:"gastado"` // lo cobrado en las reservas que hizo
}

// apariciones devuelve las reservas donde está la persona, y si era el titular.
func (d DB) apariciones(ctx context.Context, clave string) (map[int64]bool, error) {
	out := map[int64]bool{}
	if id, ok := strings.CutPrefix(clave, "h:"); ok {
		rows, err := d.SQL.QueryContext(ctx, `SELECT id FROM reservas WHERE huesped_id = ? AND tipo = 'reserva'`, id)
		if err != nil {
			return nil, err
		}
		defer rows.Close()
		for rows.Next() {
			var rid int64
			if err := rows.Scan(&rid); err != nil {
				return nil, err
			}
			out[rid] = true
		}
		return out, rows.Err()
	}
	partes := strings.SplitN(strings.TrimPrefix(clave, "doc:"), ":", 2)
	if len(partes) != 2 || !strings.HasPrefix(clave, "doc:") {
		return nil, errNoExiste
	}
	nac, doc := partes[0], partes[1]
	consultas := []struct {
		sql     string
		titular bool
	}{
		{`SELECT r.id FROM reservas r JOIN huespedes h ON h.id = r.huesped_id
			WHERE r.tipo = 'reserva' AND ` + docCol("h.dni") + ` = ? AND COALESCE(NULLIF(h.nacionalidad, ''), 'AR') = ?`, true},
		{`SELECT a.reserva_id FROM acompanantes a WHERE ` + docCol("a.dni") + ` = ? AND COALESCE(NULLIF(a.nacionalidad, ''), 'AR') = ?`, false},
	}
	for _, q := range consultas {
		rows, err := d.SQL.QueryContext(ctx, q.sql, doc, nac)
		if err != nil {
			return nil, err
		}
		for rows.Next() {
			var rid int64
			if err := rows.Scan(&rid); err != nil {
				rows.Close()
				return nil, err
			}
			if q.titular || !out[rid] {
				out[rid] = q.titular
			}
		}
		rows.Close()
	}
	return out, nil
}

// expediente arma el expediente de la persona. hoy separa lo que ya pasó de
// lo que viene.
func (d DB) expediente(ctx context.Context, clave, hoy string) (Expediente, error) {
	ex := Expediente{Estadias: []EstadiaPersona{}}
	ex.Persona.Clave = clave
	ap, err := d.apariciones(ctx, clave)
	if err != nil {
		return ex, err
	}
	if len(ap) == 0 {
		return ex, errNoExiste
	}
	// Los datos de la persona: de cada dato, el más nuevo que haya (si una
	// vez dejó el teléfono y otra el mail, quedan los dos)
	var ultimaComoTitular, ultimaComoAcomp string
	type fichaEn struct {
		llegada string
		h       Huesped
	}
	var fichas []fichaEn
	for rid, titular := range ap {
		r, err := d.Reserva(ctx, rid)
		if errors.Is(err, errNoExiste) {
			continue
		}
		if err != nil {
			return ex, err
		}
		acomp, err := d.Acompanantes(ctx, rid)
		if err != nil {
			return ex, err
		}
		e := EstadiaPersona{ReservaID: r.ID, Llegada: r.Llegada, Salida: r.Salida, Estado: r.Estado, Noches: r.Noches(),
			Reservo: titular, Titular: r.Nombre(), Con: []string{}, Vino: !(titular && r.TitularNoVino)}
		if titular {
			e.Precio = r.Precio
		}
		if !titular {
			e.Con = append(e.Con, r.Nombre())
		}
		for _, a := range acomp {
			if titular || claveDoc(a.Nacionalidad, a.DNI) != clave {
				e.Con = append(e.Con, a.Nombre)
			} else if e.Vino = !a.NoVino; r.Llegada >= ultimaComoAcomp {
				// Sus datos de esa estadía
				ultimaComoAcomp = r.Llegada
				if ultimaComoTitular == "" {
					ex.Persona.Nombre, ex.Persona.DNI, ex.Persona.Nacionalidad = a.Nombre, a.DNI, a.Nacionalidad
					ex.Persona.TipoDoc, ex.Persona.Verificado, ex.Persona.Nacimiento = a.TipoDoc, a.Verificado, a.Nacimiento
				}
			}
		}
		if titular && r.Huesped != nil {
			fichas = append(fichas, fichaEn{r.Llegada, *r.Huesped})
			if r.Llegada >= ultimaComoTitular {
				ultimaComoTitular = r.Llegada
				h := r.Huesped
				ex.Persona.Nombre, ex.Persona.DNI, ex.Persona.Nacionalidad, ex.Persona.TipoDoc = h.Nombre, h.DNI, h.Nacionalidad, h.TipoDoc
				ex.Persona.Verificado, ex.Persona.Nacimiento, ex.Persona.HuespedID = h.Verificado, h.Nacimiento, h.ID
			}
		}
		if titular {
			ex.Persona.Reservo = true
			ex.Gastado += r.Cobrado
		}
		switch {
		case r.Estado == EstadoCancelada || !e.Vino:
		case r.Llegada <= hoy:
			ex.Persona.Veces++
			ex.Noches += e.Noches
			if r.Llegada > ex.Persona.Ultima {
				ex.Persona.Ultima = r.Llegada
			}
		case ex.Persona.Proxima == "" || r.Llegada < ex.Persona.Proxima:
			ex.Persona.Proxima = r.Llegada
		}
		ex.Estadias = append(ex.Estadias, e)
	}
	sort.Slice(ex.Estadias, func(i, j int) bool { return ex.Estadias[i].Llegada > ex.Estadias[j].Llegada })
	sort.Slice(fichas, func(i, j int) bool { return fichas[i].llegada > fichas[j].llegada })
	// Su ficha por documento (la tiene aunque solo haya venido de acompañante,
	// si se le cargaron datos): de ahí, lo que falte
	if f, err := d.fichaPorDocumento(ctx, clave); err == nil {
		fichas = append(fichas, fichaEn{"", f})
		if ex.Persona.HuespedID == 0 {
			ex.Persona.HuespedID = f.ID
		}
	} else if !errors.Is(err, errNoExiste) {
		return ex, err
	}
	for _, f := range fichas {
		for _, c := range []struct {
			dst *string
			src string
		}{{&ex.Persona.Email, f.h.Email}, {&ex.Persona.Telefono, f.h.Telefono}, {&ex.Persona.Patente, f.h.Patente}, {&ex.Persona.Notas, f.h.Notas}} {
			if *c.dst == "" {
				*c.dst = c.src
			}
		}
	}
	return ex, nil
}

// buscarPersonas busca por nombre, documento, mail, teléfono o patente, entre
// los titulares y los acompañantes. Sin texto, lista a todos.
func (d DB) buscarPersonas(ctx context.Context, q, hoy string, limite int) ([]PersonaResumen, error) {
	claves := []string{}
	vistas := map[string]bool{}
	agregar := func(c string) {
		if c != "" && !vistas[c] {
			vistas[c] = true
			claves = append(claves, c)
		}
	}
	hs, err := d.Huespedes(ctx, q, limite)
	if err != nil {
		return nil, err
	}
	for _, h := range hs {
		agregar(claveDe(h))
	}
	like := "%" + strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`).Replace(strings.TrimSpace(q)) + "%"
	soloDoc := "%" + strings.ToUpper(strings.NewReplacer(".", "", " ", "", "-", "").Replace(strings.TrimSpace(q))) + "%"
	rows, err := d.SQL.QueryContext(ctx, `SELECT DISTINCT nacionalidad, dni FROM acompanantes WHERE dni != ''
		AND (nombre LIKE ? ESCAPE '\' OR `+docCol("dni")+` LIKE ?) ORDER BY nombre COLLATE NOCASE LIMIT ?`, like, soloDoc, limite)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var nac, dni string
		if err := rows.Scan(&nac, &dni); err != nil {
			rows.Close()
			return nil, err
		}
		agregar(claveDoc(nac, dni))
	}
	rows.Close()

	out := []PersonaResumen{}
	for _, c := range claves {
		if len(out) == limite {
			break
		}
		ex, err := d.expediente(ctx, c, hoy)
		if errors.Is(err, errNoExiste) {
			// Ficha sin reservas: igual se muestra
			if id, ok := strings.CutPrefix(c, "h:"); ok {
				for _, h := range hs {
					if strconv.FormatInt(h.ID, 10) == id {
						out = append(out, PersonaResumen{Clave: c, Nombre: h.Nombre, Email: h.Email, Telefono: h.Telefono,
							Nacimiento: h.Nacimiento, HuespedID: h.ID})
					}
				}
			}
			continue
		}
		if err != nil {
			return nil, err
		}
		out = append(out, ex.Persona)
	}
	sort.SliceStable(out, func(i, j int) bool { return strings.ToLower(out[i].Nombre) < strings.ToLower(out[j].Nombre) })
	return out, nil
}

// Antecedente: alguien de la reserva que ya se alojó antes.
type Antecedente struct {
	Clave  string `json:"clave"`
	Nombre string `json:"nombre"`
	Veces  int    `json:"veces"`  // estadías anteriores (no canceladas)
	Ultima string `json:"ultima"` // llegada de la última anterior
}

// antecedentes dice quiénes de la reserva ya vinieron antes (estadías que
// empezaron antes que esta y antes de hoy).
func (d DB) antecedentes(ctx context.Context, r Reserva, acomp []Acompanante, hoy string) []Antecedente {
	out := []Antecedente{}
	type persona struct{ clave, nombre string }
	ps := []persona{}
	if r.Huesped != nil {
		ps = append(ps, persona{claveDe(*r.Huesped), r.Huesped.Nombre})
	}
	for _, a := range acomp {
		if c := claveDoc(a.Nacionalidad, a.DNI); c != "" {
			ps = append(ps, persona{c, a.Nombre})
		}
	}
	for _, p := range ps {
		ap, err := d.apariciones(ctx, p.clave)
		if err != nil {
			continue
		}
		a := Antecedente{Clave: p.clave, Nombre: p.nombre}
		for rid := range ap {
			if rid == r.ID {
				continue
			}
			otra, err := d.Reserva(ctx, rid)
			if err != nil || otra.Estado == EstadoCancelada || otra.Llegada >= r.Llegada || otra.Llegada > hoy || !d.vino(ctx, otra, p.clave) {
				continue
			}
			a.Veces++
			if otra.Llegada > a.Ultima {
				a.Ultima = otra.Llegada
			}
		}
		if a.Veces > 0 {
			out = append(out, a)
		}
	}
	return out
}

// vino dice si la persona vino en esa reserva (nadie la marcó como ausente).
func (d DB) vino(ctx context.Context, r Reserva, clave string) bool {
	if r.Huesped != nil && claveDe(*r.Huesped) == clave {
		return !r.TitularNoVino
	}
	acomp, err := d.Acompanantes(ctx, r.ID)
	if err != nil {
		return true
	}
	for _, a := range acomp {
		if claveDoc(a.Nacionalidad, a.DNI) == clave {
			return !a.NoVino
		}
	}
	return true
}

// ---------------------------------------------------------------------------
// Rutas del panel

// marcarAsistencia atiende PUT /api/admin/reservas/{id}/asistencia: si una
// persona de la reserva vino o no.
func (s *Server) marcarAsistencia(w http.ResponseWriter, r *http.Request, _ Config, db DB) {
	id, ok := idDe(w, r)
	if !ok {
		return
	}
	var in struct {
		Clave string `json:"clave"`
		Vino  bool   `json:"vino"`
	}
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
		errorDB(w, "asistencia", err)
		return
	}
	if res.Estado == EstadoCancelada || res.Llegada > s.hoy() {
		writeJSON(w, http.StatusBadRequest, apiError{"Quién vino se marca cuando la estadía ya empezó."})
		return
	}
	nombre := ""
	if res.Huesped != nil && claveDe(*res.Huesped) == in.Clave {
		nombre = res.Huesped.Nombre
		_, err = db.SQL.ExecContext(ctx, `UPDATE reservas SET titular_no_vino = ? WHERE id = ?`, !in.Vino, id)
	} else {
		acomp, err2 := db.Acompanantes(ctx, id)
		if err2 != nil {
			errorDB(w, "asistencia", err2)
			return
		}
		for _, a := range acomp {
			if claveDoc(a.Nacionalidad, a.DNI) == in.Clave {
				nombre = a.Nombre
				_, err = db.SQL.ExecContext(ctx, `UPDATE acompanantes SET no_vino = ? WHERE reserva_id = ? AND dni = ? AND nacionalidad = ?`,
					!in.Vino, id, a.DNI, a.Nacionalidad)
			}
		}
	}
	if err != nil {
		errorDB(w, "asistencia", err)
		return
	}
	if nombre == "" {
		writeJSON(w, http.StatusNotFound, apiError{"Esa persona no está en la reserva."})
		return
	}
	detalle := nombre + " vino"
	if !in.Vino {
		detalle = nombre + " no vino"
	}
	s.registrar(ctx, db, id, "Asistencia", detalle)
	w.WriteHeader(http.StatusNoContent)
}

// listarPersonas atiende GET /api/admin/personas?q=
func (s *Server) listarPersonas(w http.ResponseWriter, r *http.Request, _ Config, db DB) {
	ps, err := db.buscarPersonas(r.Context(), r.URL.Query().Get("q"), s.hoy(), 60)
	if err != nil {
		errorDB(w, "personas", err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"personas": ps})
}

// verExpediente atiende GET /api/admin/expediente?clave=
func (s *Server) verExpediente(w http.ResponseWriter, r *http.Request, _ Config, db DB) {
	clave := r.URL.Query().Get("clave")
	if len(clave) > 60 || (!strings.HasPrefix(clave, "doc:") && !strings.HasPrefix(clave, "h:")) {
		writeJSON(w, http.StatusBadRequest, apiError{"Persona no válida."})
		return
	}
	ex, err := db.expediente(r.Context(), clave, s.hoy())
	if errors.Is(err, errNoExiste) {
		writeJSON(w, http.StatusNotFound, apiError{"No encontramos a esa persona."})
		return
	}
	if err != nil {
		errorDB(w, "expediente", err)
		return
	}
	writeJSON(w, http.StatusOK, ex)
}

// editarPersona atiende PUT /api/admin/personas: corrige los datos de una
// persona desde Huéspedes: su ficha (nombre, contacto, documento, patente y
// notas). En las reservas donde vino de
// acompañante se corrigen su nombre y su documento, para que siga siendo la
// misma persona en todos lados. Todos tienen los mismos datos: quien solo vino
// de acompañante tiene su ficha desde que se le cargan. No se borra nada:
// ninguna reserva queda sin su huésped.
func (s *Server) editarPersona(w http.ResponseWriter, r *http.Request, cfg Config, db DB) {
	ctx := r.Context()
	var in struct {
		Clave string `json:"clave"`
		Huesped
	}
	if !leerJSON(w, r, &in) {
		return
	}
	clave := in.Clave
	if len(clave) > 60 || (!strings.HasPrefix(clave, "doc:") && !strings.HasPrefix(clave, "h:")) {
		writeJSON(w, http.StatusBadRequest, apiError{"Persona no válida."})
		return
	}
	ap, err := db.apariciones(ctx, clave)
	if err == nil && len(ap) == 0 {
		err = errNoExiste
	}
	if errors.Is(err, errNoExiste) {
		writeJSON(w, http.StatusNotFound, apiError{"No encontramos a esa persona."})
		return
	}
	if err != nil {
		errorDB(w, "editar persona", err)
		return
	}

	// Su ficha, si alguna vez reservó
	var ficha Huesped
	if id, ok := strings.CutPrefix(clave, "h:"); ok {
		n, _ := strconv.ParseInt(id, 10, 64)
		ficha, err = db.Huesped(ctx, n)
	} else {
		ficha, err = db.fichaPorDocumento(ctx, clave)
	}
	if err != nil && !errors.Is(err, errNoExiste) {
		errorDB(w, "editar persona", err)
		return
	}
	tieneFicha := err == nil

	nuevo := in.Huesped
	if nuevo.Sexo == "" {
		nuevo.Sexo = ficha.Sexo
	}
	if msg := limpiarHuesped(&nuevo); msg != "" {
		writeJSON(w, http.StatusBadRequest, apiError{strings.Replace(msg, "del huésped", "de esta persona", 1)})
		return
	}
	comoAcomp := false
	for _, titular := range ap {
		comoAcomp = comoAcomp || !titular
	}
	if comoAcomp && nuevo.DNI == "" {
		writeJSON(w, http.StatusBadRequest, apiError{"Falta el documento: con él la reconocemos en las reservas donde vino de acompañante."})
		return
	}
	// El nuevo documento no puede ser el de otra persona de la misma reserva
	if nueva := claveDoc(nuevo.Nacionalidad, nuevo.DNI); nueva != "" && nueva != clave {
		otras, err := db.apariciones(ctx, nueva)
		if err != nil && !errors.Is(err, errNoExiste) {
			errorDB(w, "editar persona", err)
			return
		}
		for rid := range otras {
			if _, esta := ap[rid]; esta {
				writeJSON(w, http.StatusBadRequest, apiError{"Ese documento ya es de otra persona que vino en la misma reserva."})
				return
			}
		}
	}
	var antes *Huesped
	if tieneFicha {
		nuevo.ID = ficha.ID
		antes = &ficha
	}
	s.padronAlHuesped(ctx, cfg, db, &nuevo, antes)

	// Su ficha guarda todos sus datos; quien solo vino de acompañante la tiene
	// desde ahora (si después reserva, se usa esa misma)
	var actual *Huesped
	if tieneFicha {
		actual = &ficha
	}
	if nuevo, err = db.guardarFicha(ctx, actual, nuevo, true, 0, s.now()); err != nil {
		errorDB(w, "editar persona", err)
		return
	}
	// Donde vino de acompañante (se la reconoce por su documento de antes)
	if partes := strings.SplitN(strings.TrimPrefix(clave, "doc:"), ":", 2); strings.HasPrefix(clave, "doc:") && len(partes) == 2 {
		q := `UPDATE acompanantes SET nombre = ?, verificado = ?`
		args := []any{nuevo.Nombre, nuevo.Verificado}
		// La fecha de nacimiento de ARCA (si no respondió y es el mismo documento, queda la que había)
		if nuevo.Nacimiento != "" || claveDoc(nuevo.Nacionalidad, nuevo.DNI) != clave {
			q += `, nacimiento = ?`
			args = append(args, nuevo.Nacimiento)
		}
		if nuevo.DNI != "" {
			q += `, dni = ?, nacionalidad = ?, tipo_doc = ?`
			args = append(args, nuevo.DNI, nuevo.Nacionalidad, nuevo.TipoDoc)
		}
		q += ` WHERE ` + docCol("dni") + ` = ? AND COALESCE(NULLIF(nacionalidad, ''), 'AR') = ?`
		args = append(args, partes[1], partes[0])
		if _, err := db.SQL.ExecContext(ctx, q, args...); err != nil {
			errorDB(w, "editar persona", err)
			return
		}
	}
	s.registrar(ctx, db, 0, "Datos corregidos", nuevo.Nombre)

	nuevaClave := claveDoc(nuevo.Nacionalidad, nuevo.DNI)
	if nuevaClave == "" {
		nuevaClave = "h:" + strconv.FormatInt(nuevo.ID, 10)
	}
	writeJSON(w, http.StatusOK, map[string]string{"clave": nuevaClave, "nombre": nuevo.Nombre})
}
