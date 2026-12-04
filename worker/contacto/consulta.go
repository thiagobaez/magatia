package contacto

import (
	"fmt"
	"net/url"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"
)

// Consulta es lo que completa el huésped en el formulario.
type Consulta struct {
	Nombre   string
	Email    string
	Telefono string
	Llegada  string // AAAA-MM-DD
	Salida   string // AAAA-MM-DD
	Personas string
	Mensaje  string

	// Lo completa el servidor (no viene del formulario): link a la consulta
	// en el panel de reservas, para agendarla con un botón.
	PanelURL string
}

var (
	// Sin espacios ni símbolos que en un mail separan o agregan direcciones (<>,;:"()[]\)
	emailRe    = regexp.MustCompile(`^[^\s@<>,;:"()\[\]\\]+@[^\s@<>,;:"()\[\]\\]+\.[^\s@<>,;:"()\[\]\\]{2,}$`)
	personasRe = regexp.MustCompile(`^[1-6]$`)
)

const dateLayout = "2006-01-02"

func ConsultaFromForm(f url.Values) Consulta {
	get := func(k string) string { return strings.TrimSpace(f.Get(k)) }
	return Consulta{
		Nombre:   get("nombre"),
		Email:    get("email"),
		Telefono: get("telefono"),
		Llegada:  get("llegada"),
		Salida:   get("salida"),
		Personas: get("personas"),
		Mensaje:  get("mensaje"),
	}
}

// Validate devuelve un mensaje para el huésped, o "" si está todo bien.
func (c Consulta) Validate() string {
	if c.Nombre == "" {
		return "Completá tu nombre."
	}
	if c.Email == "" {
		return "Completá tu email para poder responderte."
	}
	if !emailRe.MatchString(c.Email) {
		return "Revisá tu email: no parece válido."
	}

	limits := []struct {
		name, value string
		max         int
	}{
		{"nombre", c.Nombre, 80},
		{"email", c.Email, 120},
		{"telefono", c.Telefono, 40},
		{"mensaje", c.Mensaje, 2000},
	}
	for _, l := range limits {
		if utf8.RuneCountInString(l.value) > l.max {
			return fmt.Sprintf("El campo %s es demasiado largo (máximo %d caracteres).", l.name, l.max)
		}
	}

	llegada, errLlegada := time.Parse(dateLayout, c.Llegada)
	salida, errSalida := time.Parse(dateLayout, c.Salida)
	if c.Llegada != "" && errLlegada != nil {
		return "La fecha de llegada no es válida."
	}
	if c.Salida != "" && errSalida != nil {
		return "La fecha de salida no es válida."
	}
	if c.Llegada != "" && c.Salida != "" && !salida.After(llegada) {
		return "La salida tiene que ser después de la llegada."
	}
	if c.Personas != "" && !personasRe.MatchString(c.Personas) {
		return "Elegí entre 1 y 6 personas."
	}
	if c.Mensaje == "" && c.Llegada == "" {
		return "Contanos tus fechas o dejanos un mensaje."
	}
	return ""
}

// Noches devuelve la cantidad de noches, o 0 si faltan las fechas.
func (c Consulta) Noches() int {
	llegada, err1 := time.Parse(dateLayout, c.Llegada)
	salida, err2 := time.Parse(dateLayout, c.Salida)
	if err1 != nil || err2 != nil {
		return 0
	}
	return int(salida.Sub(llegada).Hours() / 24)
}

// Fechas devuelve "10/01/2027 al 13/01/2027", o "" si no hay llegada.
func (c Consulta) Fechas() string {
	if c.Llegada == "" {
		return ""
	}
	s := formatDate(c.Llegada)
	if c.Salida != "" {
		s += " al " + formatDate(c.Salida)
	}
	return s
}

func (c Consulta) PrimerNombre() string {
	if f := strings.Fields(c.Nombre); len(f) > 0 {
		return f[0]
	}
	return c.Nombre
}

func formatDate(iso string) string {
	t, err := time.Parse(dateLayout, iso)
	if err != nil {
		return iso
	}
	return t.Format("02/01/2006")
}

func plural(n int, one, many string) string {
	if n == 1 {
		return fmt.Sprintf("%d %s", n, one)
	}
	return fmt.Sprintf("%d %s", n, many)
}

// WhatsAppLink arma un link wa.me desde un teléfono argentino escrito de
// cualquier forma: "0343 15 744-9165", "+54 9 3437 44-9165", "3437449165"...
func WhatsAppLink(phone string) string {
	var b strings.Builder
	for _, r := range phone {
		if r >= '0' && r <= '9' {
			b.WriteRune(r)
		}
	}
	d := b.String()
	if len(d) < 8 {
		return ""
	}
	d = strings.TrimPrefix(d, "00")
	d = strings.TrimPrefix(d, "0") // 0343... -> 343...
	if len(d) == 12 && !strings.HasPrefix(d, "54") {
		// Celular con "15" después de la característica: 343 15 7449165 -> 343 7449165
		for _, i := range []int{2, 3, 4} {
			if d[i:i+2] == "15" {
				d = d[:i] + d[i+2:]
				break
			}
		}
	}
	if len(d) == 10 {
		d = "549" + d // 3437449165 -> 5493437449165
	}
	if len(d) == 12 && strings.HasPrefix(d, "54") && !strings.HasPrefix(d, "549") {
		d = "549" + d[2:] // 543437449165 -> 5493437449165
	}
	return "https://wa.me/" + d
}

var meses = [...]string{"enero", "febrero", "marzo", "abril", "mayo", "junio", "julio",
	"agosto", "septiembre", "octubre", "noviembre", "diciembre"}

// argentina: UTC-3 todo el año (sin horario de verano)
var argentina = time.FixedZone("ART", -3*60*60)

// fechaLarga: "1 de diciembre de 2026, 12:30"
func fechaLarga(t time.Time) string {
	t = t.In(argentina)
	return fmt.Sprintf("%d de %s de %d, %02d:%02d", t.Day(), meses[t.Month()-1], t.Year(), t.Hour(), t.Minute())
}
