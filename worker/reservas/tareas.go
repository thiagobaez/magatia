package reservas

import (
	"context"
	"errors"
	"fmt"
	"log"
	"strings"
	"time"
)

const (
	// Si Airbnb no responde durante este tiempo, se avisa por mail.
	avisoAirbnbTras = 3 * time.Hour
	// Y no se repite el aviso antes de esto.
	avisoAirbnbCada = 24 * time.Hour
)

// Tareas corre desde el cron del Worker (ver wrangler.toml). Cada hora revisa
// Airbnb; a las 8 de la mañana (hora argentina) manda los mails del día.
func (s *Server) Tareas(ctx context.Context) error {
	cfg := s.Config()
	db, err := s.DB()
	if err != nil {
		return err
	}
	now := s.now()
	var errs []error

	if err := s.revisarAirbnb(ctx, cfg, db); err != nil {
		errs = append(errs, fmt.Errorf("airbnb: %w", err))
	}
	if err := db.LimpiarRegistros(ctx, now); err != nil {
		errs = append(errs, fmt.Errorf("limpiar registros: %w", err))
	}
	if now.In(argentina).Hour() == 8 {
		if err := s.tareasDelDia(ctx, cfg, db); err != nil {
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}

// revisarAirbnb guarda las estadías de Airbnb (para estadísticas) y avisa si
// el calendario dejó de responder.
func (s *Server) revisarAirbnb(ctx context.Context, cfg Config, db DB) error {
	if cfg.AirbnbICalURL == "" {
		return nil
	}
	// Siempre se lee en vivo: la copia en memoria no sirve para saber si anda
	s.mu.Lock()
	s.memoria = nil
	s.mu.Unlock()

	now := s.now()
	ab := s.airbnb(ctx, cfg, db)
	if ab.Estado == AirbnbEnVivo {
		if err := db.GuardarEstadiasAirbnb(ctx, ab.Rangos, now); err != nil {
			return err
		}
		return db.QuitarEstadiasAirbnbDesde(ctx, s.hoy(), ab.Rangos)
	}

	ajustes, err := db.Ajustes(ctx)
	if err != nil || !ajustes.MailAvisoAirbnb {
		return err
	}
	ultimoOK := time.Time{}
	if v, _, ok, err := db.Valor(ctx, claveAirbnbOK); err == nil && ok {
		ultimoOK, _ = time.Parse(time.RFC3339, v)
	}
	if !ultimoOK.IsZero() && now.Sub(ultimoOK) < avisoAirbnbTras {
		return nil
	}
	if _, cuando, ok, err := db.Valor(ctx, claveAvisoAirbnb); err == nil && ok && now.Sub(cuando) < avisoAirbnbCada {
		return nil
	}

	m := paraDueno(cfg, "aviso-airbnb")
	m.Asunto = "Magatia: no se puede leer el calendario de Airbnb"
	m.Titulo = "El calendario de Airbnb no responde"
	desde := "hace un rato"
	if !ultimoOK.IsZero() {
		desde = "desde el " + ultimoOK.In(argentina).Format("02/01 a las 15:04")
	}
	m.Intro = []string{
		"La web no puede leer tu calendario de Airbnb " + desde + ". Mientras tanto, la disponibilidad de la web usa la última copia que se pudo leer, y podría no mostrar reservas nuevas de Airbnb.",
	}
	m.Bloques = []BloqueMail{{Titulo: "Qué revisar", Lineas: []string{
		"1. En Airbnb, entrá a Calendario, Disponibilidad, Conectar calendarios, y fijate que el link para exportar sea el mismo que está cargado en el Worker (AIRBNB_ICAL_URL).",
		"2. Si Airbnb cambió el link, cargá el nuevo con: npx wrangler secret put AIRBNB_ICAL_URL",
		"3. Hasta que se resuelva, confirmá la disponibilidad en Airbnb antes de aceptar una reserva directa.",
	}}}
	if ab.Error != nil {
		m.Filas = []FilaMail{{Etiqueta: "Error", Valor: ab.Error.Error()}}
	}
	m.Botones = []BotonMail{{Texto: "Abrir el panel", Href: s.linkPanel(cfg, "")}}
	if err := s.enviar(ctx, cfg, m); err != nil {
		return err
	}
	s.registrar(ctx, db, 0, "Aviso enviado", "El calendario de Airbnb no responde")
	return db.GuardarValor(ctx, claveAvisoAirbnb, "1", now)
}

// tareasDelDia manda los recordatorios, los pedidos de reseña y el resumen.
func (s *Server) tareasDelDia(ctx context.Context, cfg Config, db DB) error {
	ajustes, err := db.Ajustes(ctx)
	if err != nil {
		return err
	}
	hoy := s.hoy()
	// Alcanza con mirar desde hace una semana (reseñas) hasta dos semanas adelante
	reservas, err := db.ReservasEntre(ctx, sumarDias(hoy, -7), sumarDias(hoy, 15))
	if err != nil {
		return err
	}
	var errs []error
	now := s.now()

	for _, r := range reservas {
		if r.Tipo != TipoReserva || r.Estado != EstadoConfirmada || r.Email() == "" {
			continue
		}
		// Recordatorio: N días antes (o el primer día posible si se confirmó tarde)
		if ajustes.MailRecordatorio && r.Recordatorio == "" && r.Llegada > hoy && r.Llegada <= sumarDias(hoy, ajustes.DiasRecordatorio) {
			if estado, _ := s.avisarHuesped(ctx, cfg, db, r, mailRecordatorio(r, ajustes, cfg)); estado == MailEnviado {
				errs = append(errs, db.MarcarEnviado(ctx, r.ID, "recordatorio_enviado", now))
			}
		}
		// Reseña: el día después de la salida (hasta 3 días tarde, por si falló el cron)
		if ajustes.MailResena && ajustes.LinkResena != "" && r.Resena == "" &&
			r.Salida < hoy && r.Salida >= sumarDias(hoy, -3) {
			if estado, _ := s.avisarHuesped(ctx, cfg, db, r, mailResena(r, ajustes, cfg)); estado == MailEnviado {
				errs = append(errs, db.MarcarEnviado(ctx, r.ID, "resena_enviada", now))
			}
		}
	}

	if ajustes.MailResumen {
		if err := s.mandarResumen(ctx, cfg, db, reservas); err != nil {
			errs = append(errs, fmt.Errorf("resumen: %w", err))
		}
	}
	return errors.Join(errs...)
}

// mandarResumen avisa al dueño quién llega y quién se va hoy y mañana.
// Solo se manda si hay movimiento o consultas sin responder.
func (s *Server) mandarResumen(ctx context.Context, cfg Config, db DB, reservas []Reserva) error {
	hoy := s.hoy()
	manana := sumarDias(hoy, 1)
	ab := s.airbnb(ctx, cfg, db)

	dias := map[string]*BloqueMail{
		hoy:    {Titulo: "Hoy, " + fechaLarga(hoy)},
		manana: {Titulo: "Mañana, " + fechaLarga(manana)},
	}
	hay := false
	agregar := func(fecha, linea string) {
		if b, ok := dias[fecha]; ok {
			b.Lineas = append(b.Lineas, linea)
			hay = true
		}
	}

	for _, r := range reservas {
		if r.Tipo != TipoReserva || !r.Ocupa() {
			continue
		}
		extra := ""
		if r.Estado == EstadoPendiente {
			extra = " (pendiente de confirmar)"
		}
		llega := fmt.Sprintf("Llega %s, %s%s", r.Nombre(), plural(r.Noches(), "noche", "noches"), extra)
		if r.Personas > 0 {
			llega += ", " + plural(r.Personas, "persona", "personas")
		}
		if s := r.Saldo(); s > 0 {
			llega += ", saldo pendiente " + pesos(s)
		}
		if h := r.Huesped; h != nil && h.Telefono != "" {
			llega += ", tel. " + h.Telefono
		}
		agregar(r.Llegada, llega)
		agregar(r.Salida, "Se va "+r.Nombre())
	}
	for _, a := range s.estadiasAirbnb(ctx, db, ab.Rangos, "") {
		if !a.Reserva {
			continue
		}
		quien := "una reserva de Airbnb"
		if a.Nombre != "" {
			quien = a.Titulo()
		}
		llega := fmt.Sprintf("Llega %s, %s", quien, plural(noches(a.Desde, a.Hasta), "noche", "noches"))
		if a.Personas > 0 {
			llega += ", " + plural(a.Personas, "persona", "personas")
		}
		if a.Telefono != "" {
			llega += ", tel. " + a.Telefono
		}
		agregar(a.Desde, llega)
		if a.Nombre != "" {
			agregar(a.Hasta, "Se va "+a.Titulo())
		} else {
			agregar(a.Hasta, "Se va la reserva de Airbnb")
		}
	}

	nuevas, err := db.ConsultasNuevas(ctx)
	if err != nil {
		return err
	}
	if !hay && nuevas == 0 {
		return nil
	}

	m := paraDueno(cfg, "resumen-diario")
	var partes []string
	for _, f := range []string{hoy, manana} {
		if len(dias[f].Lineas) > 0 {
			m.Bloques = append(m.Bloques, *dias[f])
			partes = append(partes, strings.ToLower(strings.SplitN(dias[f].Titulo, ",", 2)[0])+": "+plural(len(dias[f].Lineas), "movimiento", "movimientos"))
		}
	}
	if nuevas > 0 {
		partes = append(partes, plural(nuevas, "consulta sin responder", "consultas sin responder"))
		m.Bloques = append(m.Bloques, BloqueMail{Titulo: "Consultas", Lineas: []string{
			fmt.Sprintf("Tenés %s en el panel.", plural(nuevas, "consulta sin responder", "consultas sin responder")),
		}})
	}
	m.Asunto = "Magatia, resumen del día: " + strings.Join(partes, ", ")
	m.Titulo = "Resumen del día"
	m.Preheader = strings.Join(partes, ", ")
	if ab.Estado != AirbnbEnVivo && ab.Estado != AirbnbSinConfigurar {
		m.Intro = []string{"Ojo: el calendario de Airbnb no respondió, así que las reservas de Airbnb pueden estar desactualizadas."}
	}
	m.Botones = []BotonMail{{Texto: "Abrir el panel", Href: s.linkPanel(cfg, "")}}
	if err := s.enviar(ctx, cfg, m); err != nil {
		return err
	}
	s.registrar(ctx, db, 0, "Resumen enviado", strings.Join(partes, ", "))
	return nil
}

// LogTareas es para el cron: deja el error en los logs sin cortar el Worker.
func LogTareas(err error) {
	if err != nil {
		log.Printf("tareas: %v", err)
	}
}
