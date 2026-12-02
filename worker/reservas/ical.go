package reservas

import (
	"bufio"
	"bytes"
	"fmt"
	"sort"
	"strings"
	"time"
)

// Rango es un período ocupado. Desde es el día de llegada y Hasta el de
// salida (no incluido): la noche de Hasta queda libre para otra llegada.
// Las fechas van en formato AAAA-MM-DD.
type Rango struct {
	Desde   string `json:"desde"`
	Hasta   string `json:"hasta"`
	Origen  string `json:"origen,omitempty"` // "airbnb" o "manual"
	Detalle string `json:"detalle,omitempty"`
	// Descripción del evento (en Airbnb: link de la reserva y final del
	// teléfono). Nunca sale en la disponibilidad pública.
	Descripcion string `json:"-"`
}

const dateLayout = "2006-01-02"

// ParseICal lee los eventos de un calendario iCal (como el que exporta Airbnb)
// y devuelve sus rangos de fechas. Los eventos sin fecha válida se ignoran.
func ParseICal(data []byte) ([]Rango, error) {
	if !bytes.Contains(data, []byte("BEGIN:VCALENDAR")) {
		return nil, fmt.Errorf("ical: la respuesta no es un calendario")
	}

	var (
		out     []Rango
		inEvent bool
		start   string
		end     string
		summary string
		desc    string
	)
	for _, line := range unfold(data) {
		name, value := splitProp(line)
		switch {
		case line == "BEGIN:VEVENT":
			inEvent, start, end, summary, desc = true, "", "", "", ""
		case line == "END:VEVENT":
			inEvent = false
			desde, err := time.Parse(dateLayout, start)
			if err != nil {
				continue
			}
			hasta, err := time.Parse(dateLayout, end)
			if err != nil || !hasta.After(desde) {
				// Sin fin (o mal formado): ocupa solo esa noche
				hasta = desde.AddDate(0, 0, 1)
			}
			out = append(out, Rango{
				Desde:       desde.Format(dateLayout),
				Hasta:       hasta.Format(dateLayout),
				Detalle:     summary,
				Descripcion: desc,
			})
		case !inEvent:
		case name == "DTSTART":
			start = icalDate(value)
		case name == "DTEND":
			end = icalDate(value)
		case name == "SUMMARY":
			summary = unescapeText(value)
		case name == "DESCRIPTION":
			desc = unescapeText(value)
		}
	}
	return out, nil
}

// WriteICal arma el calendario con las reservas manuales para que Airbnb lo
// importe y bloquee esas fechas.
func WriteICal(reservas []Reserva, now time.Time) []byte {
	var b strings.Builder
	line := func(s string) { b.WriteString(s); b.WriteString("\r\n") }

	line("BEGIN:VCALENDAR")
	line("VERSION:2.0")
	line("PRODID:-//Magatia//Reservas//ES")
	line("CALSCALE:GREGORIAN")
	line("METHOD:PUBLISH")
	line("X-WR-CALNAME:Magatia - reservas directas")
	stamp := now.UTC().Format("20060102T150405Z")
	for _, r := range reservas {
		if !r.Ocupa() {
			continue
		}
		desde, err1 := time.Parse(dateLayout, r.Llegada)
		hasta, err2 := time.Parse(dateLayout, r.Salida)
		if err1 != nil || err2 != nil {
			continue
		}
		line("BEGIN:VEVENT")
		line(fmt.Sprintf("UID:reserva-%d@magatia.com.ar", r.ID))
		line("DTSTAMP:" + stamp)
		line("DTSTART;VALUE=DATE:" + desde.Format("20060102"))
		line("DTEND;VALUE=DATE:" + hasta.Format("20060102"))
		// Sin datos del huésped: Airbnb solo necesita saber que está ocupado
		if r.Tipo == TipoBloqueo {
			line("SUMMARY:Bloqueado (Magatia)")
		} else {
			line("SUMMARY:Reservado (Magatia)")
		}
		line("END:VEVENT")
	}
	line("END:VCALENDAR")
	return []byte(b.String())
}

// Ocupado junta y ordena los rangos, une los que se pisan o se tocan y deja
// solo lo que termina después de hoy. No incluye nombres ni detalles.
func Ocupado(rangos []Rango, hoy string) []Rango {
	var vigentes []Rango
	for _, r := range rangos {
		if r.Hasta > hoy {
			vigentes = append(vigentes, Rango{Desde: r.Desde, Hasta: r.Hasta})
		}
	}
	sort.Slice(vigentes, func(i, j int) bool { return vigentes[i].Desde < vigentes[j].Desde })

	var out []Rango
	for _, r := range vigentes {
		if n := len(out); n > 0 && r.Desde <= out[n-1].Hasta {
			if r.Hasta > out[n-1].Hasta {
				out[n-1].Hasta = r.Hasta
			}
			continue
		}
		out = append(out, r)
	}
	return out
}

// SePisa dice si la estadía llegada→salida comparte alguna noche con el rango.
func SePisa(llegada, salida string, r Rango) bool {
	return llegada < r.Hasta && r.Desde < salida
}

// unfold separa las líneas y une las que el formato iCal parte en varias
// (las continuaciones empiezan con un espacio o un tab).
func unfold(data []byte) []string {
	var lines []string
	sc := bufio.NewScanner(bytes.NewReader(data))
	sc.Buffer(make([]byte, 64<<10), 1<<20)
	for sc.Scan() {
		l := strings.TrimRight(sc.Text(), "\r")
		if (strings.HasPrefix(l, " ") || strings.HasPrefix(l, "\t")) && len(lines) > 0 {
			lines[len(lines)-1] += l[1:]
			continue
		}
		lines = append(lines, l)
	}
	return lines
}

// splitProp separa "DTSTART;VALUE=DATE:20270110" en ("DTSTART", "20270110").
func splitProp(line string) (name, value string) {
	colon := strings.IndexByte(line, ':')
	if colon < 0 {
		return strings.ToUpper(line), ""
	}
	name = line[:colon]
	if semi := strings.IndexByte(name, ';'); semi >= 0 {
		name = name[:semi]
	}
	return strings.ToUpper(name), line[colon+1:]
}

// icalDate toma "20270110" o "20270110T140000Z" y devuelve "2027-01-10".
func icalDate(v string) string {
	v = strings.TrimSpace(v)
	if len(v) < 8 {
		return ""
	}
	return v[0:4] + "-" + v[4:6] + "-" + v[6:8]
}

func unescapeText(s string) string {
	r := strings.NewReplacer(`\n`, " ", `\N`, " ", `\,`, ",", `\;`, ";", `\\`, `\`)
	return strings.TrimSpace(r.Replace(s))
}
