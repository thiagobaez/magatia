package reservas

import (
	"bytes"
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"html/template"
	"io"
	"net/http"
	"strings"
)

const (
	direccion        = "Ituzaingó 836, La Paz, Entre Ríos"
	mailContacto     = "consultas@magatia.com.ar"
	linkMapa         = "https://maps.app.goo.gl/3a1MSE8tu7v3yhep8"
	whatsappDueno    = "+54 9 3437 44-9165"
	resendPorDefecto = "https://api.resend.com/emails"
)

// Resultado del envío de un mail, para mostrar en el panel.
const (
	MailEnviado  = "enviado"
	MailSinMail  = "sin_mail" // el huésped no tiene mail cargado
	MailError    = "error"
	MailNoAplica = "" // el cambio no avisa a nadie
)

//go:embed templates/aviso.html
var avisoHTML string

var avisoTmpl = template.Must(template.New("aviso").Funcs(template.FuncMap{
	// html/template borra los comentarios HTML; los condicionales de Outlook
	// se insertan con esta función (solo con texto fijo de la plantilla).
	"mso": func(s string) template.HTML { return template.HTML(s) },
}).Parse(avisoHTML))

// Mensaje es un mail listo para armar y mandar.
type Mensaje struct {
	Para       []string
	ResponderA string
	Asunto     string
	Preheader  string
	Titulo     string
	Intro      []string
	Estadia    *EstadiaMail
	Filas      []FilaMail
	Bloques    []BloqueMail
	Cierre     []string
	Botones    []BotonMail
	Etiqueta   string // para filtrar en Resend
}

type EstadiaMail struct {
	Llegada, LlegadaNota, Salida, SalidaNota string
	TercerEtiqueta, TercerValor              string
}

type FilaMail struct {
	Etiqueta, Valor string
	Destacar        bool
}

type BloqueMail struct {
	Titulo string
	Lineas []string
}

type BotonMail struct {
	Texto string
	Href  template.URL
}

// HTML arma el mail con la plantilla.
func (m Mensaje) HTML() (string, error) {
	var b bytes.Buffer
	err := avisoTmpl.Execute(&b, m)
	return b.String(), err
}

// Texto es la versión en texto plano.
func (m Mensaje) Texto() string {
	var b strings.Builder
	b.WriteString(m.Titulo + "\n\n")
	for _, p := range m.Intro {
		b.WriteString(p + "\n\n")
	}
	if e := m.Estadia; e != nil {
		fmt.Fprintf(&b, "Llegada: %s %s\nSalida: %s %s\n%s: %s\n\n", e.Llegada, e.LlegadaNota, e.Salida, e.SalidaNota, e.TercerEtiqueta, e.TercerValor)
	}
	for _, f := range m.Filas {
		fmt.Fprintf(&b, "%s: %s\n", f.Etiqueta, f.Valor)
	}
	if len(m.Filas) > 0 {
		b.WriteString("\n")
	}
	for _, bl := range m.Bloques {
		b.WriteString(bl.Titulo + "\n")
		for _, l := range bl.Lineas {
			b.WriteString(l + "\n")
		}
		b.WriteString("\n")
	}
	for _, p := range m.Cierre {
		b.WriteString(p + "\n\n")
	}
	for _, bt := range m.Botones {
		fmt.Fprintf(&b, "%s: %s\n", bt.Texto, bt.Href)
	}
	b.WriteString("\nMagatia, " + direccion + "\nWhatsApp " + whatsappDueno + "\n")
	return b.String()
}

type resendEmail struct {
	From    string      `json:"from"`
	To      []string    `json:"to"`
	Bcc     []string    `json:"bcc,omitempty"`
	ReplyTo string      `json:"reply_to,omitempty"`
	Subject string      `json:"subject"`
	HTML    string      `json:"html"`
	Text    string      `json:"text"`
	Tags    []resendTag `json:"tags,omitempty"`
}

type resendTag struct {
	Name  string `json:"name"`
	Value string `json:"value"`
}

// enviar manda el mail con Resend.
func (s *Server) enviar(ctx context.Context, cfg Config, m Mensaje) error {
	if cfg.ResendAPIKey == "" {
		return errors.New("falta el secreto RESEND_API_KEY")
	}
	if cfg.MailFrom == "" {
		return errors.New("falta la variable MAIL_FROM")
	}
	if len(m.Para) == 0 {
		return errors.New("el mail no tiene destinatario")
	}
	html, err := m.HTML()
	if err != nil {
		return fmt.Errorf("plantilla: %w", err)
	}
	from := cfg.MailFrom
	if cfg.MailFromName != "" {
		from = fmt.Sprintf("%s <%s>", cfg.MailFromName, cfg.MailFrom)
	}
	var tags []resendTag
	if m.Etiqueta != "" {
		tags = []resendTag{{Name: "tipo", Value: m.Etiqueta}}
	}
	// Nada sale sin "responder a": si alguien responde un mail de no-reply@,
	// la respuesta llega a consultas@
	if m.ResponderA == "" {
		m.ResponderA = mailContacto
	}
	body, err := json.Marshal(resendEmail{From: from, To: m.Para, ReplyTo: m.ResponderA,
		Subject: m.Asunto, HTML: html, Text: m.Texto(), Tags: tags})
	if err != nil {
		return err
	}
	endpoint := s.ResendURL
	if endpoint == "" {
		endpoint = resendPorDefecto
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+cfg.ResendAPIKey)
	req.Header.Set("Content-Type", "application/json")
	res, err := s.client().Do(req)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	if res.StatusCode < 200 || res.StatusCode > 299 {
		detalle, _ := io.ReadAll(io.LimitReader(res.Body, 2048))
		return fmt.Errorf("Resend respondió %d: %s", res.StatusCode, detalle)
	}
	return nil
}

// ---------------------------------------------------------------------------
// Mails al huésped

func paraHuesped(r Reserva, cfg Config, etiqueta string) Mensaje {
	// Sale de no-reply@: las respuestas van a la casilla de consultas
	return Mensaje{Para: []string{r.Email()}, ResponderA: mailContacto, Etiqueta: etiqueta}
}

func primerNombre(r Reserva) string {
	if f := strings.Fields(r.Nombre()); len(f) > 0 {
		return f[0]
	}
	return ""
}

func estadiaDe(r Reserva, a Ajustes) *EstadiaMail {
	e := &EstadiaMail{
		Llegada:        fechaCorta(r.Llegada),
		Salida:         fechaCorta(r.Salida),
		TercerEtiqueta: "Personas",
		TercerValor:    "—",
	}
	if a.HoraEntrada != "" {
		e.LlegadaNota = "Desde las " + a.HoraEntrada
	}
	if a.HoraSalida != "" {
		e.SalidaNota = "Hasta las " + a.HoraSalida
	}
	if r.Personas > 0 {
		e.TercerValor = fmt.Sprint(r.Personas)
	}
	return e
}

func filasCobro(r Reserva) []FilaMail {
	if r.Precio <= 0 {
		return nil
	}
	filas := []FilaMail{{Etiqueta: "Total", Valor: pesos(r.Precio)}}
	if r.Cobrado > 0 {
		filas = append(filas, FilaMail{Etiqueta: "Pagado", Valor: pesos(r.Cobrado)})
	}
	if s := r.Saldo(); s > 0 {
		filas = append(filas, FilaMail{Etiqueta: "Saldo pendiente", Valor: pesos(s), Destacar: true})
	} else {
		filas = append(filas, FilaMail{Etiqueta: "Saldo", Valor: "Pagado en su totalidad"})
	}
	return filas
}

func bloqueIndicaciones(a Ajustes) []BloqueMail {
	if a.Indicaciones == "" {
		return nil
	}
	return []BloqueMail{{Titulo: "Para tu llegada", Lineas: strings.Split(a.Indicaciones, "\n")}}
}

const cierreContacto = "Si necesitás algo, escribinos a " + mailContacto + " o por WhatsApp al " + whatsappDueno + "."

func mailConfirmada(r Reserva, a Ajustes, cfg Config) Mensaje {
	m := paraHuesped(r, cfg, "reserva-confirmada")
	m.Asunto = "Tu reserva en Magatia está confirmada"
	m.Preheader = fmt.Sprintf("Del %s al %s, %s", fechaCorta(r.Llegada), fechaCorta(r.Salida), plural(r.Noches(), "noche", "noches"))
	m.Titulo = "Tu reserva está confirmada"
	m.Intro = []string{fmt.Sprintf("Hola %s, confirmamos tu estadía en Magatia. Estos son los datos de tu reserva:", primerNombre(r))}
	m.Estadia = estadiaDe(r, a)
	m.Filas = append([]FilaMail{{Etiqueta: "Noches", Valor: fmt.Sprint(r.Noches())}, {Etiqueta: "Dirección", Valor: direccion}}, filasCobro(r)...)
	m.Bloques = bloqueIndicaciones(a)
	m.Cierre = []string{cierreContacto, "¡Te esperamos!"}
	m.Botones = []BotonMail{{Texto: "Cómo llegar", Href: linkMapa}}
	return m
}

func mailModificada(antes, r Reserva, a Ajustes, cfg Config) Mensaje {
	m := paraHuesped(r, cfg, "reserva-modificada")
	m.Asunto = "Cambios en tu reserva en Magatia"
	m.Titulo = "Actualizamos tu reserva"
	m.Intro = []string{fmt.Sprintf("Hola %s, hicimos cambios en tu reserva. Así queda:", primerNombre(r))}
	m.Preheader = strings.Join(cambiosReserva(antes, r), ", ")
	m.Bloques = []BloqueMail{{Titulo: "Qué cambió", Lineas: cambiosReserva(antes, r)}}
	m.Estadia = estadiaDe(r, a)
	m.Filas = append([]FilaMail{{Etiqueta: "Noches", Valor: fmt.Sprint(r.Noches())}}, filasCobro(r)...)
	m.Cierre = []string{"Si algo no coincide con lo que hablamos, escribinos a " + mailContacto + " o por WhatsApp al " + whatsappDueno + "."}
	return m
}

func mailCancelada(r Reserva, cfg Config) Mensaje {
	m := paraHuesped(r, cfg, "reserva-cancelada")
	m.Asunto = "Tu reserva en Magatia fue cancelada"
	m.Titulo = "Cancelamos tu reserva"
	m.Preheader = fmt.Sprintf("Del %s al %s", fechaCorta(r.Llegada), fechaCorta(r.Salida))
	m.Intro = []string{fmt.Sprintf("Hola %s, tu reserva del %s al %s quedó cancelada.", primerNombre(r), fechaLarga(r.Llegada), fechaLarga(r.Salida))}
	if r.Cobrado > 0 {
		m.Filas = []FilaMail{{Etiqueta: "Pagado", Valor: pesos(r.Cobrado)}}
	}
	m.Cierre = []string{"Si es un error o querés elegir otras fechas, escribinos a " + mailContacto + " o por WhatsApp al " + whatsappDueno + "."}
	return m
}

func mailPago(r Reserva, p Pago, cfg Config) Mensaje {
	m := paraHuesped(r, cfg, "pago-registrado")
	m.Asunto = "Recibimos tu pago para Magatia"
	m.Titulo = "Registramos tu pago"
	m.Preheader = pesos(p.Monto) + " para tu reserva del " + fechaCorta(r.Llegada)
	m.Intro = []string{fmt.Sprintf("Hola %s, registramos un pago de %s para tu reserva del %s al %s.",
		primerNombre(r), pesos(p.Monto), fechaCorta(r.Llegada), fechaCorta(r.Salida))}
	m.Filas = []FilaMail{{Etiqueta: "Fecha del pago", Valor: fechaCorta(p.Fecha)}}
	if p.Concepto != "" {
		m.Filas = append(m.Filas, FilaMail{Etiqueta: "Concepto", Valor: p.Concepto})
	}
	if f := NombreMetodo(p.Metodo); f != "" && p.Metodo != MetodoOtro {
		m.Filas = append(m.Filas, FilaMail{Etiqueta: "Forma de pago", Valor: f})
	}
	m.Filas = append(m.Filas, filasCobro(r)...)
	m.Cierre = []string{"¡Gracias!"}
	return m
}

func mailPagoBorrado(r Reserva, p Pago, cfg Config) Mensaje {
	m := paraHuesped(r, cfg, "pago-corregido")
	m.Asunto = "Corregimos un pago de tu reserva en Magatia"
	m.Titulo = "Corregimos un pago"
	m.Intro = []string{fmt.Sprintf("Hola %s, quitamos un pago de %s del %s que estaba cargado por error en tu reserva del %s al %s.",
		primerNombre(r), pesos(p.Monto), fechaCorta(p.Fecha), fechaCorta(r.Llegada), fechaCorta(r.Salida))}
	m.Filas = filasCobro(r)
	m.Cierre = []string{"Si tenés dudas, escribinos a " + mailContacto + " o por WhatsApp al " + whatsappDueno + "."}
	return m
}

func mailRecordatorio(r Reserva, a Ajustes, cfg Config) Mensaje {
	m := paraHuesped(r, cfg, "recordatorio")
	m.Asunto = "Te esperamos el " + fechaLarga(r.Llegada)
	m.Titulo = "Ya falta poco"
	m.Preheader = "Dirección, horarios y cómo llegar"
	intro := fmt.Sprintf("Hola %s, te esperamos el %s", primerNombre(r), fechaLarga(r.Llegada))
	if a.HoraEntrada != "" {
		intro += " a partir de las " + a.HoraEntrada
	}
	m.Intro = []string{intro + "."}
	m.Estadia = estadiaDe(r, a)
	m.Filas = []FilaMail{{Etiqueta: "Dirección", Valor: direccion}}
	if s := r.Saldo(); s > 0 {
		m.Filas = append(m.Filas, FilaMail{Etiqueta: "Saldo pendiente", Valor: pesos(s), Destacar: true})
	}
	m.Bloques = bloqueIndicaciones(a)
	m.Cierre = []string{cierreContacto}
	m.Botones = []BotonMail{{Texto: "Cómo llegar", Href: linkMapa}}
	return m
}

func mailResena(r Reserva, a Ajustes, cfg Config) Mensaje {
	m := paraHuesped(r, cfg, "pedido-resena")
	m.Asunto = "Gracias por quedarte en Magatia"
	m.Titulo = "Gracias por elegirnos"
	m.Preheader = "Tu opinión ayuda a otros viajeros"
	m.Intro = []string{
		fmt.Sprintf("Hola %s, esperamos que hayas disfrutado tu estadía en La Paz.", primerNombre(r)),
		"Si tenés un minuto, contanos cómo te fue: tu reseña en Google ayuda mucho a otros viajeros a elegir.",
	}
	m.Botones = []BotonMail{{Texto: "Dejar una reseña", Href: template.URL(a.LinkResena)}}
	m.Cierre = []string{"¡Te esperamos de nuevo!"}
	return m
}

// cambiosReserva describe lo que cambió entre dos versiones, para el huésped.
func cambiosReserva(antes, r Reserva) []string {
	var out []string
	if antes.Llegada != r.Llegada {
		out = append(out, fmt.Sprintf("Llegada: antes %s, ahora %s", fechaCorta(antes.Llegada), fechaCorta(r.Llegada)))
	}
	if antes.Salida != r.Salida {
		out = append(out, fmt.Sprintf("Salida: antes %s, ahora %s", fechaCorta(antes.Salida), fechaCorta(r.Salida)))
	}
	if antes.Personas != r.Personas {
		out = append(out, fmt.Sprintf("Personas: antes %d, ahora %d", antes.Personas, r.Personas))
	}
	if antes.Precio != r.Precio {
		out = append(out, fmt.Sprintf("Total: antes %s, ahora %s", pesos(antes.Precio), pesos(r.Precio)))
	}
	return out
}

// ---------------------------------------------------------------------------
// Mails al dueño

func paraDueno(cfg Config, etiqueta string) Mensaje {
	return Mensaje{Para: cfg.MailTo, Etiqueta: etiqueta}
}

func (s *Server) linkPanel(cfg Config, fragmento string) template.URL {
	u := cfg.PanelURL()
	if fragmento != "" {
		u += "#" + fragmento
	}
	return template.URL(u)
}
