package reservas

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net/http"
	"strings"
	"time"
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

const maxPersonas = 6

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
		if d := dniArgentino(*doc); d != "" {
			*doc = d
			return ""
		}
		return "Revisá el DNI: tiene que tener entre 7 y 8 números."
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

// nombreDelPadron busca en ARCA el nombre de un argentino con DNI. Si lo
// encuentra, lo pone en nombre y anota cuándo en verificado.
func (s *Server) nombreDelPadron(ctx context.Context, cfg Config, db DB, nacionalidad, dni string, nombre, verificado *string) {
	*verificado = ""
	if !esArgentino(nacionalidad) || dniArgentino(dni) == "" {
		return
	}
	n, ok, err := s.buscarEnPadron(ctx, cfg, db, dni)
	if err != nil && !errors.Is(err, errPadronNoDisponible) {
		log.Printf("padrón: %v", err)
	}
	if ok {
		*nombre = n
		*verificado = s.now().UTC().Format(time.RFC3339)
	}
}

// padronAlHuesped: si al huésped se le cargó un DNI argentino, su nombre pasa
// a ser el del padrón. Si el DNI no cambió y el nombre ya era el del padrón,
// no se vuelve a consultar.
func (s *Server) padronAlHuesped(ctx context.Context, cfg Config, db DB, h, antes *Huesped) {
	if h == nil {
		return
	}
	if antes != nil && antes.Verificado != "" && antes.DNI == h.DNI && antes.Nacionalidad == h.Nacionalidad && antes.Nombre == h.Nombre {
		h.Verificado = antes.Verificado
		return
	}
	s.nombreDelPadron(ctx, cfg, db, h.Nacionalidad, h.DNI, &h.Nombre, &h.Verificado)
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
	return ""
}

// completarPersonas busca en el padrón a cada persona argentina y revisa que
// todas tengan nombre. quien(n) dice cómo nombrar a la persona n en los errores.
func (s *Server) completarPersonas(ctx context.Context, cfg Config, db DB, ps []*Acompanante, quien func(int) string) string {
	for n, p := range ps {
		if msg := limpiarPersona(p, quien(n)); msg != "" {
			return msg
		}
	}
	for n, p := range ps {
		for m := range n {
			if ps[m].DNI == p.DNI && ps[m].Nacionalidad == p.Nacionalidad {
				return fmt.Sprintf("El documento %s está repetido.", p.DNI)
			}
		}
	}
	for n, p := range ps {
		s.nombreDelPadron(ctx, cfg, db, p.Nacionalidad, p.DNI, &p.Nombre, &p.Verificado)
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
	if t := documentoTexto(p.Nacionalidad, p.TipoDoc, p.DNI); t != "" {
		return p.Nombre + ", " + t
	}
	return p.Nombre
}

// ---------------------------------------------------------------------------
// Panel: cargar o corregir las personas de una reserva

type entradaPersonas struct {
	Titular      Acompanante   `json:"titular"`
	Acompanantes []Acompanante `json:"acompanantes"`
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
	if msg := s.completarPersonas(ctx, cfg, db, ps, quien); msg != "" {
		writeJSON(w, http.StatusBadRequest, apiError{msg})
		return
	}

	h := Huesped{}
	if res.Huesped != nil {
		h = *res.Huesped
	}
	antes := h.Nombre
	h.Nombre, h.DNI, h.Nacionalidad, h.TipoDoc, h.Verificado = in.Titular.Nombre, in.Titular.DNI, in.Titular.Nacionalidad, in.Titular.TipoDoc, in.Titular.Verificado
	now := s.now()
	if err := db.GuardarHuesped(ctx, &h, now); err != nil {
		errorDB(w, "personas", err)
		return
	}
	if h.ID != res.HuespedID {
		if err := db.AsignarHuesped(ctx, res.ID, h.ID); err != nil {
			errorDB(w, "personas", err)
			return
		}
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
	final, err := db.Reserva(ctx, res.ID)
	if err != nil {
		final = res
	}
	acomp, _ := db.Acompanantes(ctx, res.ID)
	writeJSON(w, http.StatusOK, map[string]any{"reserva": final, "acompanantes": acomp})
}
