package reservas

import (
	"fmt"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"
)

// Tipos y estados de una reserva.
const (
	TipoReserva = "reserva"
	TipoBloqueo = "bloqueo"

	EstadoPendiente  = "pendiente"
	EstadoConfirmada = "confirmada"
	EstadoCancelada  = "cancelada"
)

// Huesped es la ficha de una persona que se alojó o va a alojarse.
type Huesped struct {
	ID       int64  `json:"id,omitempty"`
	Nombre   string `json:"nombre"`
	Email    string `json:"email,omitempty"`
	Telefono string `json:"telefono,omitempty"`
	DNI      string `json:"dni,omitempty"`
	Patente  string `json:"patente,omitempty"`
	Notas    string `json:"notas,omitempty"`
	Creado   string `json:"creado,omitempty"`
	// Documento: para argentinos (nacionalidad "" o "AR") el DNI, solo números
	Nacionalidad string `json:"nacionalidad,omitempty"` // código del país (AR, UY…)
	TipoDoc      string `json:"tipoDoc,omitempty"`      // dni | pasaporte | cedula
	Sexo         string `json:"sexo,omitempty"`         // F | M
	Verificado   string `json:"verificado,omitempty"`   // cuándo se tomó el nombre del padrón de ARCA
	Nacimiento   string `json:"nacimiento,omitempty"`   // AAAA-MM-DD, del padrón de ARCA
	Estadias     int    `json:"estadias,omitempty"`     // cantidad de reservas (calculado)
}

// Reserva es una reserva directa o un bloqueo de fechas.
type Reserva struct {
	ID           int64    `json:"id,omitempty"`
	Tipo         string   `json:"tipo"`
	Estado       string   `json:"estado"`
	HuespedID    int64    `json:"huespedId,omitempty"`
	Huesped      *Huesped `json:"huesped,omitempty"`
	Titulo       string   `json:"titulo,omitempty"`
	Llegada      string   `json:"llegada"`
	Salida       string   `json:"salida"`
	Personas     int      `json:"personas,omitempty"`
	Precio       int64    `json:"precio,omitempty"`
	Cobrado      int64    `json:"cobrado,omitempty"` // suma de los pagos (calculado)
	Nota         string   `json:"nota,omitempty"`
	ConsultaID   int64    `json:"consultaId,omitempty"`
	Recordatorio string   `json:"recordatorioEnviado,omitempty"`
	Resena       string   `json:"resenaEnviada,omitempty"`
	Creada       string   `json:"creada,omitempty"`
	Actualizada  string   `json:"actualizada,omitempty"`
	Pagos        []Pago   `json:"pagos,omitempty"`
	// Se marca desde el expediente de la estadía (no se cambia al editar)
	TitularNoVino bool `json:"titularNoVino,omitempty"`
	// Solo en la lista del panel: en qué quedó el link del huésped
	// ("enviado", "completado" o "comprobante" si subió uno sin registrar)
	LinkEstado string `json:"linkEstado,omitempty"`
}

// Ocupa dice si la reserva bloquea fechas (todas menos las canceladas).
func (r Reserva) Ocupa() bool { return r.Estado != EstadoCancelada }

// Noches devuelve la cantidad de noches de la estadía.
func (r Reserva) Noches() int { return noches(r.Llegada, r.Salida) }

// Saldo es lo que falta cobrar.
func (r Reserva) Saldo() int64 {
	if r.Precio <= r.Cobrado {
		return 0
	}
	return r.Precio - r.Cobrado
}

// Nombre es el nombre del huésped o el motivo del bloqueo.
func (r Reserva) Nombre() string {
	if r.Huesped != nil && r.Huesped.Nombre != "" {
		return r.Huesped.Nombre
	}
	if r.Titulo != "" {
		return r.Titulo
	}
	if r.Tipo == TipoBloqueo {
		return "Bloqueo"
	}
	return "Sin nombre"
}

// Email del huésped, o "" si no tiene.
func (r Reserva) Email() string {
	if r.Huesped == nil {
		return ""
	}
	return r.Huesped.Email
}

// Pago es un cobro de una reserva (seña, saldo, extras).
type Pago struct {
	ID              int64  `json:"id,omitempty"`
	ReservaID       int64  `json:"reservaId,omitempty"`
	Fecha           string `json:"fecha"`
	Monto           int64  `json:"monto"`
	Concepto        string `json:"concepto,omitempty"`
	Metodo          string `json:"metodo,omitempty"` // efectivo | transferencia | mercadopago | otro
	Comprobante     string `json:"-"`                // clave del archivo
	ComprobanteTipo string `json:"comprobanteTipo,omitempty"`
	// InvitacionID: el comprobante es el que subió el huésped por ese link
	InvitacionID int64  `json:"invitacionId,omitempty"`
	Creado       string `json:"creado,omitempty"`
}

// Formas de pago
const (
	MetodoEfectivo      = "efectivo"
	MetodoTransferencia = "transferencia"
	MetodoMercadoPago   = "mercadopago"
	MetodoOtro          = "otro"
)

// NombreMetodo es la forma de pago para mostrar.
func NombreMetodo(m string) string {
	switch m {
	case MetodoEfectivo:
		return "Efectivo"
	case MetodoTransferencia:
		return "Transferencia"
	case MetodoMercadoPago:
		return "Mercado Pago"
	case MetodoOtro:
		return "Otro"
	}
	return ""
}

// Consulta es lo que llega por el formulario de la web.
type Consulta struct {
	ID        int64  `json:"id,omitempty"`
	Creada    string `json:"creada"`
	Nombre    string `json:"nombre"`
	Email     string `json:"email,omitempty"`
	Telefono  string `json:"telefono,omitempty"`
	Llegada   string `json:"llegada,omitempty"`
	Salida    string `json:"salida,omitempty"`
	Personas  int    `json:"personas,omitempty"`
	Mensaje   string `json:"mensaje,omitempty"`
	Estado    string `json:"estado"` // nueva | convertida | archivada
	ReservaID int64  `json:"reservaId,omitempty"`
}

// Evento es una línea del historial.
type Evento struct {
	ID        int64  `json:"id"`
	Momento   string `json:"momento"`
	ReservaID int64  `json:"reservaId,omitempty"`
	Accion    string `json:"accion"`
	Detalle   string `json:"detalle,omitempty"`
}

// ReglaMinimo pide un mínimo de noches para llegadas entre Desde y Hasta (inclusive).
type ReglaMinimo struct {
	Desde  string `json:"desde"`
	Hasta  string `json:"hasta"`
	Noches int    `json:"noches"`
}

// Ajustes se editan desde el panel.
type Ajustes struct {
	HoraEntrada      string        `json:"horaEntrada"`
	HoraSalida       string        `json:"horaSalida"`
	Indicaciones     string        `json:"indicaciones"`
	MinimoNoches     int           `json:"minimoNoches"`
	Reglas           []ReglaMinimo `json:"reglas"`
	LinkResena       string        `json:"linkResena"`
	DiasRecordatorio int           `json:"diasRecordatorio"`
	MailRecordatorio bool          `json:"mailRecordatorio"`
	MailResena       bool          `json:"mailResena"`
	MailResumen      bool          `json:"mailResumen"`
	MailAvisoAirbnb  bool          `json:"mailAvisoAirbnb"`

	// Link de reserva: datos para pagar la seña y normas de la casa
	PagoAlias      string `json:"pagoAlias"`
	PagoCBU        string `json:"pagoCbu"`
	PagoTitular    string `json:"pagoTitular"`
	PagoBanco      string `json:"pagoBanco"`
	SenaPorcentaje int    `json:"senaPorcentaje"` // seña sugerida, en % del total
	Normas         string `json:"normas"`         // una norma por línea
}

// AjustesIniciales son los valores hasta que se guarden otros desde el panel.
func AjustesIniciales() Ajustes {
	return Ajustes{
		MinimoNoches:     1,
		Reglas:           []ReglaMinimo{},
		LinkResena:       "https://g.page/r/Cats6YpE0YwaEAE/review",
		DiasRecordatorio: 2,
		MailRecordatorio: true,
		MailResena:       true,
		MailResumen:      true,
		MailAvisoAirbnb:  true,
		SenaPorcentaje:   30,
		Normas:           "No se aceptan mascotas.\nLa capacidad máxima es de 6 personas.",
	}
}

// MinimoPara devuelve el mínimo de noches para una llegada.
func (a Ajustes) MinimoPara(llegada string) int {
	min := a.MinimoNoches
	for _, r := range a.Reglas {
		if llegada >= r.Desde && llegada <= r.Hasta && r.Noches > min {
			min = r.Noches
		}
	}
	if min < 1 {
		min = 1
	}
	return min
}

var horaRe = regexp.MustCompile(`^([01]\d|2[0-3]):[0-5]\d$`)

// Validar devuelve un mensaje para el panel, o "".
func (a *Ajustes) Validar() string {
	a.HoraEntrada = strings.TrimSpace(a.HoraEntrada)
	a.HoraSalida = strings.TrimSpace(a.HoraSalida)
	a.Indicaciones = strings.TrimSpace(a.Indicaciones)
	a.LinkResena = strings.TrimSpace(a.LinkResena)
	if a.HoraEntrada != "" && !horaRe.MatchString(a.HoraEntrada) {
		return "El horario de entrada tiene que ser como 14:00."
	}
	if a.HoraSalida != "" && !horaRe.MatchString(a.HoraSalida) {
		return "El horario de salida tiene que ser como 10:00."
	}
	if utf8.RuneCountInString(a.Indicaciones) > 2000 {
		return "Las indicaciones son demasiado largas (máximo 2000 caracteres)."
	}
	if a.LinkResena != "" && !strings.HasPrefix(a.LinkResena, "https://") {
		return "El link para reseñas tiene que empezar con https://."
	}
	if a.MinimoNoches < 1 || a.MinimoNoches > 30 {
		return "El mínimo de noches tiene que estar entre 1 y 30."
	}
	if a.DiasRecordatorio < 1 || a.DiasRecordatorio > 14 {
		return "El recordatorio se puede mandar entre 1 y 14 días antes."
	}
	a.PagoAlias = strings.TrimSpace(a.PagoAlias)
	a.PagoCBU = strings.TrimSpace(a.PagoCBU)
	a.PagoTitular = strings.TrimSpace(a.PagoTitular)
	a.PagoBanco = strings.TrimSpace(a.PagoBanco)
	a.Normas = strings.TrimSpace(a.Normas)
	for _, c := range []struct {
		campo, valor string
		max          int
	}{{"alias", a.PagoAlias, 40}, {"CBU o CVU", a.PagoCBU, 30}, {"titular", a.PagoTitular, 80},
		{"banco", a.PagoBanco, 60}, {"normas de la casa", a.Normas, 3000}} {
		if utf8.RuneCountInString(c.valor) > c.max {
			return fmt.Sprintf("El campo %s es demasiado largo.", c.campo)
		}
	}
	if a.SenaPorcentaje < 0 || a.SenaPorcentaje > 100 {
		return "La seña sugerida tiene que estar entre 0 y 100 %."
	}
	if a.Reglas == nil {
		a.Reglas = []ReglaMinimo{}
	}
	if len(a.Reglas) > 30 {
		return "Hay demasiadas reglas de mínimo de noches."
	}
	for i, r := range a.Reglas {
		if !fechaValida(r.Desde) || !fechaValida(r.Hasta) || r.Hasta < r.Desde {
			return fmt.Sprintf("Revisá las fechas de la regla %d de mínimo de noches.", i+1)
		}
		if r.Noches < 1 || r.Noches > 30 {
			return fmt.Sprintf("La regla %d tiene que pedir entre 1 y 30 noches.", i+1)
		}
	}
	return ""
}

// ---------------------------------------------------------------------------
// Validación de lo que llega del panel

// Sin espacios ni símbolos que en un mail separan o agregan direcciones (<>,;:"()[]\)
var emailRe = regexp.MustCompile(`^[^\s@<>,;:"()\[\]\\]+@[^\s@<>,;:"()\[\]\\]+\.[^\s@<>,;:"()\[\]\\]{2,}$`)

func limpiarHuesped(h *Huesped) string {
	h.Nombre = strings.TrimSpace(h.Nombre)
	h.Email = strings.TrimSpace(strings.ToLower(h.Email))
	h.Telefono = strings.TrimSpace(h.Telefono)
	h.Patente = strings.ToUpper(strings.TrimSpace(h.Patente))
	h.Notas = strings.TrimSpace(h.Notas)
	if msg := limpiarDocumento(&h.Nacionalidad, &h.TipoDoc, &h.DNI, false); msg != "" {
		return msg
	}
	if !sexoValido(h.Sexo) {
		return "Elegí el sexo: femenino o masculino."
	}
	h.Nombre = strings.Join(strings.Fields(h.Nombre), " ")
	if h.Nombre == "" {
		return "Poné el nombre del huésped."
	}
	if msg := revisarNombre(h.Nombre); msg != "" {
		return "Revisá el nombre del huésped: " + msg
	}
	if d := digitos(h.Telefono); h.Telefono != "" && (d < 8 || d > 15) {
		return "Revisá el teléfono: poné el código de área (por ejemplo, 343 412-3456)."
	}
	if h.Email != "" && !emailRe.MatchString(h.Email) {
		return "Revisá el mail del huésped: no parece válido."
	}
	for _, c := range []struct {
		campo, valor string
		max          int
	}{{"nombre", h.Nombre, 80}, {"mail", h.Email, 120}, {"teléfono", h.Telefono, 40},
		{"DNI", h.DNI, 20}, {"patente", h.Patente, 20}, {"notas", h.Notas, 1000}} {
		if utf8.RuneCountInString(c.valor) > c.max {
			return fmt.Sprintf("El campo %s es demasiado largo.", c.campo)
		}
	}
	return ""
}

func limpiarReserva(r *Reserva) string {
	r.Tipo = strings.TrimSpace(r.Tipo)
	r.Estado = strings.TrimSpace(r.Estado)
	r.Titulo = strings.TrimSpace(r.Titulo)
	r.Nota = strings.TrimSpace(r.Nota)
	if r.Tipo == "" {
		r.Tipo = TipoReserva
	}
	if r.Tipo != TipoReserva && r.Tipo != TipoBloqueo {
		return "Tipo de reserva no válido."
	}
	if r.Estado == "" {
		r.Estado = EstadoPendiente
	}
	if r.Estado != EstadoPendiente && r.Estado != EstadoConfirmada && r.Estado != EstadoCancelada {
		return "Estado no válido."
	}
	if r.Tipo == TipoBloqueo {
		// Los bloqueos no tienen huésped, cobros ni mails
		r.Huesped, r.HuespedID, r.Personas, r.Precio = nil, 0, 0, 0
		if r.Estado == EstadoPendiente {
			r.Estado = EstadoConfirmada
		}
	} else {
		if r.Huesped == nil {
			return "Poné el nombre del huésped."
		}
		if msg := limpiarHuesped(r.Huesped); msg != "" {
			return msg
		}
	}
	if !fechaValida(r.Llegada) {
		return "La fecha de llegada no es válida."
	}
	if !fechaValida(r.Salida) {
		return "La fecha de salida no es válida."
	}
	if r.Salida <= r.Llegada {
		return "La salida tiene que ser después de la llegada."
	}
	if n := r.Noches(); n > maxNoches {
		return fmt.Sprintf("La reserva no puede tener más de %d noches.", maxNoches)
	}
	if r.Personas < 0 || r.Personas > maxPersonas {
		return fmt.Sprintf("La cantidad de personas tiene que ser de 1 a %d.", maxPersonas)
	}
	if r.Precio < 0 || r.Precio > 1_000_000_000 {
		return "Revisá el precio."
	}
	if utf8.RuneCountInString(r.Titulo) > 80 {
		return "El motivo del bloqueo es demasiado largo."
	}
	if utf8.RuneCountInString(r.Nota) > 1000 {
		return "La nota es demasiado larga (máximo 1000 caracteres)."
	}
	return ""
}

func digitos(s string) int {
	n := 0
	for _, c := range s {
		if c >= '0' && c <= '9' {
			n++
		}
	}
	return n
}

func limpiarPago(p *Pago) string {
	p.Fecha = strings.TrimSpace(p.Fecha)
	p.Concepto = strings.TrimSpace(p.Concepto)
	if !fechaValida(p.Fecha) {
		return "La fecha del pago no es válida."
	}
	if p.Monto <= 0 || p.Monto > 1_000_000_000 {
		return "El monto tiene que ser mayor a cero."
	}
	if utf8.RuneCountInString(p.Concepto) > 80 {
		return "El concepto es demasiado largo."
	}
	if p.Metodo != "" && NombreMetodo(p.Metodo) == "" {
		return "Elegí cómo pagó: efectivo, transferencia, Mercado Pago u otro."
	}
	return ""
}

// ---------------------------------------------------------------------------
// Fechas

func fechaValida(s string) bool {
	t, err := time.Parse(dateLayout, s)
	return err == nil && t.Format(dateLayout) == s
}

func noches(desde, hasta string) int {
	d, err1 := time.Parse(dateLayout, desde)
	h, err2 := time.Parse(dateLayout, hasta)
	if err1 != nil || err2 != nil || !h.After(d) {
		return 0
	}
	return int(h.Sub(d).Hours() / 24)
}

func sumarDias(fecha string, dias int) string {
	t, err := time.Parse(dateLayout, fecha)
	if err != nil {
		return fecha
	}
	return t.AddDate(0, 0, dias).Format(dateLayout)
}

var (
	mesesCortos = []string{"ene", "feb", "mar", "abr", "may", "jun", "jul", "ago", "sep", "oct", "nov", "dic"}
	mesesLargos = []string{"enero", "febrero", "marzo", "abril", "mayo", "junio", "julio", "agosto", "septiembre", "octubre", "noviembre", "diciembre"}
	diasSemana  = []string{"domingo", "lunes", "martes", "miércoles", "jueves", "viernes", "sábado"}
)

// fechaLarga: "viernes 10 de enero de 2027".
func fechaLarga(fecha string) string {
	t, err := time.Parse(dateLayout, fecha)
	if err != nil {
		return fecha
	}
	return fmt.Sprintf("%s %d de %s de %d", diasSemana[t.Weekday()], t.Day(), mesesLargos[t.Month()-1], t.Year())
}

// fechaCorta: "10 ene 2027".
func fechaCorta(fecha string) string {
	t, err := time.Parse(dateLayout, fecha)
	if err != nil {
		return fecha
	}
	return fmt.Sprintf("%d %s %d", t.Day(), mesesCortos[t.Month()-1], t.Year())
}

// pesos: "$ 120.000".
func pesos(n int64) string {
	s := fmt.Sprint(n)
	neg := strings.HasPrefix(s, "-")
	s = strings.TrimPrefix(s, "-")
	var b strings.Builder
	for i, c := range s {
		if i > 0 && (len(s)-i)%3 == 0 {
			b.WriteByte('.')
		}
		b.WriteRune(c)
	}
	if neg {
		return "-$ " + b.String()
	}
	return "$ " + b.String()
}

func plural(n int, uno, varios string) string {
	if n == 1 {
		return "1 " + uno
	}
	return fmt.Sprintf("%d %s", n, varios)
}
