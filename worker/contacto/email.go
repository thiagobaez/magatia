package contacto

import (
	"bytes"
	_ "embed"
	"fmt"
	"html/template"
	"strings"
	"time"
)

// La plantilla del mail tiene el mismo diseño que la página: gris carbón
// y dorado del logo. Está hecha con tablas y estilos en línea
// para que se vea bien en Gmail, Outlook y Apple Mail.
//
//go:embed templates/consulta.html
var consultaHTML string

var consultaTmpl = template.Must(template.New("consulta").Funcs(template.FuncMap{
	// html/template borra los comentarios HTML; los condicionales de Outlook
	// se insertan con esta función (solo con texto fijo de la plantilla).
	"mso": func(s string) template.HTML { return template.HTML(s) },
	"nl2br": func(s string) template.HTML {
		return template.HTML(strings.ReplaceAll(template.HTMLEscapeString(s), "\n", "<br>"))
	},
}).Parse(consultaHTML))

// Email es el mail listo para mandar.
type Email struct {
	Subject string
	HTML    string
	Text    string
}

type emailData struct {
	Consulta
	Subject      string
	Preheader    string
	LlegadaFmt   string
	SalidaFmt    string
	NochesFmt    string
	ReplyHref    template.URL
	TelHref      template.URL
	WhatsAppHref template.URL
	PanelHref    template.URL
	Recibido     string
}

// RenderEmail arma el asunto, el HTML y la versión en texto plano.
func RenderEmail(c Consulta, receivedAt time.Time) (Email, error) {
	fechas := c.Fechas()
	noches := c.Noches()

	subject := "Consulta web: " + c.Nombre
	if fechas != "" {
		subject += ", " + fechas
	}

	d := emailData{
		Consulta:   c,
		Subject:    subject,
		Preheader:  preheader(c, fechas, noches),
		LlegadaFmt: dash(c.Llegada, formatDate),
		SalidaFmt:  dash(c.Salida, formatDate),
		ReplyHref:  template.URL("mailto:" + c.Email + "?subject=Tu%20consulta%20en%20Magatia"),
		Recibido:   fechaLarga(receivedAt),
	}
	if noches > 0 {
		d.NochesFmt = plural(noches, "noche", "noches")
	}
	if c.Telefono != "" {
		d.TelHref = template.URL("tel:" + strings.Map(func(r rune) rune {
			if (r >= '0' && r <= '9') || r == '+' {
				return r
			}
			return -1
		}, c.Telefono))
	}
	if wa := WhatsAppLink(c.Telefono); wa != "" {
		d.WhatsAppHref = template.URL(wa)
	}
	if strings.HasPrefix(c.PanelURL, "https://") || strings.HasPrefix(c.PanelURL, "http://localhost") {
		d.PanelHref = template.URL(c.PanelURL)
	}

	var buf bytes.Buffer
	if err := consultaTmpl.Execute(&buf, d); err != nil {
		return Email{}, err
	}

	return Email{Subject: subject, HTML: buf.String(), Text: textVersion(c, d, noches)}, nil
}

func preheader(c Consulta, fechas string, noches int) string {
	var parts []string
	switch {
	case fechas != "" && noches > 0:
		parts = append(parts, fmt.Sprintf("%s (%s)", fechas, plural(noches, "noche", "noches")))
	case fechas != "":
		parts = append(parts, fechas)
	default:
		parts = append(parts, "Sin fechas")
	}
	if c.Personas != "" {
		n := int(c.Personas[0] - '0')
		parts = append(parts, plural(n, "persona", "personas"))
	}
	if c.Mensaje != "" {
		m := []rune(c.Mensaje)
		if len(m) > 60 {
			m = m[:60]
		}
		parts = append(parts, string(m))
	}
	return strings.Join(parts, ", ")
}

func textVersion(c Consulta, d emailData, noches int) string {
	var b strings.Builder
	fmt.Fprintf(&b, "Consulta de %s\n\n", c.Nombre)
	fmt.Fprintf(&b, "Llegada: %s\n", d.LlegadaFmt)
	fmt.Fprintf(&b, "Salida: %s", d.SalidaFmt)
	if noches > 0 {
		fmt.Fprintf(&b, " (%s)", d.NochesFmt)
	}
	fmt.Fprintf(&b, "\nPersonas: %s\n", dash(c.Personas, nil))
	fmt.Fprintf(&b, "Email: %s\n", c.Email)
	fmt.Fprintf(&b, "Teléfono: %s\n\n", dash(c.Telefono, nil))
	if c.Mensaje != "" {
		b.WriteString(c.Mensaje)
	} else {
		b.WriteString("(sin mensaje)")
	}
	b.WriteString("\n\nRespondé este mail para contestarle directamente.\n")
	if d.WhatsAppHref != "" {
		fmt.Fprintf(&b, "WhatsApp: %s\n", d.WhatsAppHref)
	}
	if d.PanelHref != "" {
		fmt.Fprintf(&b, "Agendar en el panel: %s\n", d.PanelHref)
	}
	fmt.Fprintf(&b, "Recibido el %s desde www.magatia.com.ar\n", d.Recibido)
	return b.String()
}

func dash(s string, f func(string) string) string {
	if s == "" {
		return "—"
	}
	if f != nil {
		return f(s)
	}
	return s
}
