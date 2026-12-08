package reservas

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"strings"
	"time"
	"unicode/utf8"
)

// Airbnb no comparte el nombre del huésped en su calendario: solo las fechas,
// el link de la reserva (con su código HM…) y los últimos 4 números del
// teléfono. El dueño puede agregarle a cada reserva nombre, personas,
// teléfono y una nota, que quedan guardados en D1 con el código como clave.

// DatosAirbnb es lo que el dueño le agrega a una reserva de Airbnb.
type DatosAirbnb struct {
	Nombre   string `json:"nombre"`
	Personas int    `json:"personas"`
	Telefono string `json:"telefono"`
	Nota     string `json:"nota"`
}

func (d DatosAirbnb) vacio() bool {
	return d.Nombre == "" && d.Personas == 0 && d.Telefono == "" && d.Nota == ""
}

// EstadiaAirbnb es una reserva o un bloqueo de Airbnb como lo ve el panel.
type EstadiaAirbnb struct {
	Desde         string `json:"desde"`
	Hasta         string `json:"hasta"`
	Detalle       string `json:"detalle"` // "Reserva de Airbnb" o "Bloqueado en Airbnb"
	Reserva       bool   `json:"reserva"`
	Clave         string `json:"clave"`
	Codigo        string `json:"codigo,omitempty"`
	Link          string `json:"link,omitempty"`
	TelefonoFinal string `json:"telefonoFinal,omitempty"` // últimos 4 números
	DatosAirbnb
}

// Titulo para listas y avisos: el nombre que cargó el dueño o el genérico.
func (e EstadiaAirbnb) Titulo() string {
	if e.Nombre != "" {
		return e.Nombre + " (Airbnb)"
	}
	return e.Detalle
}

const linkReservaAirbnb = "https://www.airbnb.com/hosting/reservations/details/"

// datosDeICal saca el código de la reserva y el final del teléfono de la
// descripción que pone Airbnb, por ejemplo:
//
//	Reservation URL: https://www.airbnb.com/hosting/reservations/details/HMABC12345
//	Phone Number (Last 4 Digits): 1234
func datosDeICal(desc string) (codigo, final string) {
	if _, resto, ok := strings.Cut(desc, "/reservations/details/"); ok {
		n := 0
		for n < len(resto) && n < 20 && esAlfanumerico(resto[n]) {
			n++
		}
		if n >= 6 {
			codigo = resto[:n]
		}
	}
	if _, resto, ok := strings.Cut(strings.ToLower(desc), "last 4 digits"); ok {
		resto = strings.TrimLeft(resto, "): ")
		if len(resto) >= 4 && esNumero(resto[:4]) {
			final = resto[:4]
		}
	}
	return codigo, final
}

func esAlfanumerico(c byte) bool {
	return c >= 'A' && c <= 'Z' || c >= 'a' && c <= 'z' || c >= '0' && c <= '9'
}

func esNumero(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return s != ""
}

// claveValida acepta códigos de Airbnb y claves "AAAA-MM-DD_AAAA-MM-DD".
func claveValida(c string) bool {
	if c == "" || len(c) > 40 {
		return false
	}
	for i := 0; i < len(c); i++ {
		if !esAlfanumerico(c[i]) && c[i] != '-' && c[i] != '_' {
			return false
		}
	}
	return true
}

// estadiasAirbnb arma la lista del panel con lo que mandó Airbnb y lo que
// agregó el dueño. Solo incluye las que terminan después de "desde".
func (s *Server) estadiasAirbnb(ctx context.Context, db DB, rangos []Rango, desde string) []EstadiaAirbnb {
	datos, err := db.DatosAirbnb(ctx)
	if err != nil {
		log.Printf("datos de airbnb: %v", err)
	}
	out := []EstadiaAirbnb{}
	for _, a := range rangos {
		if a.Hasta <= desde {
			continue
		}
		e := EstadiaAirbnb{Desde: a.Desde, Hasta: a.Hasta, Detalle: nombreAirbnb(a.Detalle), Reserva: esReservaAirbnb(a.Detalle)}
		if e.Reserva {
			e.Codigo, e.TelefonoFinal = datosDeICal(a.Descripcion)
			if e.Codigo != "" {
				e.Link = linkReservaAirbnb + e.Codigo
				e.Clave = e.Codigo
			} else {
				e.Clave = a.Desde + "_" + a.Hasta
			}
			e.DatosAirbnb = datos[e.Clave]
		}
		out = append(out, e)
	}
	return out
}

// ---------------------------------------------------------------------------
// Base de datos

// DatosAirbnb devuelve todo lo cargado, por clave. Son pocas filas.
func (d DB) DatosAirbnb(ctx context.Context) (map[string]DatosAirbnb, error) {
	rows, err := d.SQL.QueryContext(ctx, `SELECT clave, nombre, personas, telefono, nota FROM airbnb_datos`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]DatosAirbnb{}
	for rows.Next() {
		var clave string
		var x DatosAirbnb
		if err := rows.Scan(&clave, &x.Nombre, &x.Personas, &x.Telefono, &x.Nota); err != nil {
			return nil, err
		}
		out[clave] = x
	}
	return out, rows.Err()
}

// GuardarDatosAirbnb guarda (o borra, si viene vacío) lo cargado para una reserva.
func (d DB) GuardarDatosAirbnb(ctx context.Context, clave string, x DatosAirbnb, ahora time.Time) error {
	var err error
	if x.vacio() {
		_, err = d.SQL.ExecContext(ctx, `DELETE FROM airbnb_datos WHERE clave = ?`, clave)
	} else {
		_, err = d.SQL.ExecContext(ctx, `INSERT INTO airbnb_datos (clave, nombre, personas, telefono, nota, actualizada)
			VALUES (?, ?, ?, ?, ?, ?)
			ON CONFLICT (clave) DO UPDATE SET nombre = excluded.nombre, personas = excluded.personas,
				telefono = excluded.telefono, nota = excluded.nota, actualizada = excluded.actualizada`,
			clave, x.Nombre, x.Personas, x.Telefono, x.Nota, ahora.UTC().Format(time.RFC3339))
	}
	return err
}

// ---------------------------------------------------------------------------
// Panel

func (s *Server) guardarDatosAirbnb(w http.ResponseWriter, r *http.Request, _ Config, db DB) {
	clave := r.PathValue("clave")
	if !claveValida(clave) {
		writeJSON(w, http.StatusBadRequest, apiError{"Esa reserva de Airbnb no es válida."})
		return
	}
	var x DatosAirbnb
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 16<<10)).Decode(&x); err != nil {
		writeJSON(w, http.StatusBadRequest, apiError{"No se pudieron leer los datos."})
		return
	}
	recortarTextos(&x)
	if msg := limpiarDatosAirbnb(&x); msg != "" {
		writeJSON(w, http.StatusBadRequest, apiError{msg})
		return
	}
	if err := db.GuardarDatosAirbnb(r.Context(), clave, x, s.now()); err != nil {
		errorDB(w, "guardar datos de airbnb", err)
		return
	}
	detalle := "Se borraron los datos de la reserva " + clave
	if !x.vacio() {
		detalle = fmt.Sprintf("Reserva %s: %s", clave, strings.Join(noVacios(x.Nombre, x.Telefono, personasTexto(x.Personas)), ", "))
	}
	s.registrar(r.Context(), db, 0, "Datos de Airbnb", detalle)
	writeJSON(w, http.StatusOK, x)
}

func limpiarDatosAirbnb(x *DatosAirbnb) string {
	x.Nombre = strings.TrimSpace(x.Nombre)
	x.Telefono = strings.TrimSpace(x.Telefono)
	x.Nota = strings.TrimSpace(x.Nota)
	switch {
	case utf8.RuneCountInString(x.Nombre) > 80:
		return "El nombre es muy largo."
	case utf8.RuneCountInString(x.Telefono) > 40:
		return "El teléfono es muy largo."
	case utf8.RuneCountInString(x.Nota) > 1000:
		return "La nota es muy larga (máximo 1000 caracteres)."
	case x.Personas < 0 || x.Personas > maxPersonas:
		return fmt.Sprintf("La cantidad de personas tiene que ser de 1 a %d.", maxPersonas)
	}
	return ""
}

func personasTexto(n int) string {
	if n == 0 {
		return ""
	}
	return plural(n, "persona", "personas")
}

func noVacios(xs ...string) []string {
	var out []string
	for _, x := range xs {
		if x != "" {
			out = append(out, x)
		}
	}
	if out == nil {
		out = []string{"nota"}
	}
	return out
}
