package reservas

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"strconv"
	"strings"
	"time"
)

// ---------------------------------------------------------------------------
// Resumen para el encabezado del panel

type resumenPanel struct {
	Hoy             string   `json:"hoy"`
	Airbnb          string   `json:"airbnb"`
	Actualizado     string   `json:"actualizado,omitempty"`
	ConsultasNuevas int      `json:"consultasNuevas"`
	Exportar        string   `json:"exportar,omitempty"`
	FaltaConfigurar []string `json:"faltaConfigurar"`
}

func (s *Server) resumenPanel(w http.ResponseWriter, r *http.Request, cfg Config, db DB) {
	ctx := r.Context()
	nuevas, err := db.ConsultasNuevas(ctx)
	if err != nil {
		errorDB(w, "resumen", err)
		return
	}
	ab := s.airbnb(ctx, cfg, db)
	out := resumenPanel{Hoy: s.hoy(), Airbnb: ab.Estado, ConsultasNuevas: nuevas, FaltaConfigurar: []string{}}
	if !ab.Cuando.IsZero() {
		out.Actualizado = ab.Cuando.UTC().Format(time.RFC3339)
	}
	if len(cfg.ExportToken) >= 16 {
		out.Exportar = cfg.SiteURL + "/api/calendario/" + cfg.ExportToken + ".ics"
	} else {
		out.FaltaConfigurar = append(out.FaltaConfigurar, "EXPORT_TOKEN (link para que Airbnb importe tus reservas)")
	}
	if cfg.AirbnbICalURL == "" {
		out.FaltaConfigurar = append(out.FaltaConfigurar, "AIRBNB_ICAL_URL (calendario de Airbnb)")
	}
	if cfg.ResendAPIKey == "" {
		out.FaltaConfigurar = append(out.FaltaConfigurar, "RESEND_API_KEY (envío de mails)")
	}
	if a, err := db.Ajustes(ctx); err == nil && (a.HoraEntrada == "" || a.HoraSalida == "") {
		out.FaltaConfigurar = append(out.FaltaConfigurar, "Horarios de entrada y salida (en Ajustes)")
	}
	writeJSON(w, http.StatusOK, out)
}

// ---------------------------------------------------------------------------
// Reservas

type listaReservas struct {
	Reservas    []Reserva       `json:"reservas"`
	Airbnb      []EstadiaAirbnb `json:"airbnb"`
	Estado      string          `json:"airbnbEstado"`
	Actualizado string          `json:"actualizado,omitempty"`
}

func (s *Server) listarReservas(w http.ResponseWriter, r *http.Request, cfg Config, db DB) {
	ctx := r.Context()
	desde := r.URL.Query().Get("desde")
	if !fechaValida(desde) {
		desde = sumarDias(s.hoy(), -62)
	}
	reservas, err := db.Reservas(ctx, desde, true)
	if err != nil {
		errorDB(w, "listar reservas", err)
		return
	}
	// En la lista se ve qué falta de cada una sin abrirla
	if links, err := db.EstadoLinks(ctx, desde); err != nil {
		log.Printf("estado de los links: %v", err)
	} else {
		for i := range reservas {
			reservas[i].LinkEstado = links[reservas[i].ID]
		}
	}
	ab := s.airbnb(ctx, cfg, db)
	out := listaReservas{Reservas: reservas, Airbnb: s.estadiasAirbnb(ctx, db, ab.Rangos, desde), Estado: ab.Estado}
	if out.Reservas == nil {
		out.Reservas = []Reserva{}
	}
	if !ab.Cuando.IsZero() {
		out.Actualizado = ab.Cuando.UTC().Format(time.RFC3339)
	}
	writeJSON(w, http.StatusOK, out)
}

type detalleReserva struct {
	Reserva      Reserva       `json:"reserva"`
	Historial    []Evento      `json:"historial"`
	Invitaciones []Invitacion  `json:"invitaciones"`
	Acompanantes []Acompanante `json:"acompanantes"`
	// Mensaje para reenviar por WhatsApp el link activo
	MensajeLink string `json:"mensajeLink,omitempty"`
	// Quiénes de la reserva ya se alojaron antes
	Antecedentes []Antecedente `json:"antecedentes"`
}

func (s *Server) verReserva(w http.ResponseWriter, r *http.Request, _ Config, db DB) {
	id, ok := idDe(w, r)
	if !ok {
		return
	}
	res, err := db.Reserva(r.Context(), id)
	if errors.Is(err, errNoExiste) {
		writeJSON(w, http.StatusNotFound, apiError{"Esa reserva ya no existe."})
		return
	}
	if err != nil {
		errorDB(w, "ver reserva", err)
		return
	}
	hist, err := db.Historial(r.Context(), id, 100)
	if err != nil {
		errorDB(w, "ver reserva", err)
		return
	}
	if hist == nil {
		hist = []Evento{}
	}
	out := detalleReserva{Reserva: res, Historial: hist, Invitaciones: []Invitacion{}, Acompanantes: []Acompanante{}}
	if invs, err := db.InvitacionesDe(r.Context(), id); err == nil {
		cfg := s.Config()
		for n := range invs {
			invs[n].Link = linkInvitacion(cfg, invs[n].Token)
		}
		out.Invitaciones = invs
		if len(invs) > 0 && invs[0].Anulada == "" {
			ajustes, _ := db.Ajustes(r.Context())
			out.MensajeLink = textoInvitacion(res, invs[0], ajustes)
		}
	} else {
		log.Printf("ver reserva, links: %v", err)
	}
	if acomp, err := db.Acompanantes(r.Context(), id); err == nil {
		out.Acompanantes = acomp
	}
	out.Antecedentes = []Antecedente{}
	if res.Tipo == TipoReserva {
		out.Antecedentes = db.antecedentes(r.Context(), res, out.Acompanantes, s.hoy())
	}
	writeJSON(w, http.StatusOK, out)
}

// entradaReserva es lo que manda el panel al crear o editar.
type entradaReserva struct {
	Reserva
	Forzar bool `json:"forzar"` // guardar aunque se pise con otra
}

// Choque es otra reserva que comparte noches con la que se quiere guardar.
type Choque struct {
	Origen  string `json:"origen"`
	Nombre  string `json:"nombre"`
	Llegada string `json:"llegada"`
	Salida  string `json:"salida"`
}

type respuestaChoque struct {
	apiError
	Choques []Choque `json:"choques"`
}

// respuestaGuardado le dice al panel qué pasó con el mail al huésped.
type respuestaGuardado struct {
	Reserva   Reserva `json:"reserva"`
	Mail      string  `json:"mail"`
	MailError string  `json:"mailError,omitempty"`
}

func (s *Server) crearReserva(w http.ResponseWriter, r *http.Request, cfg Config, db DB) {
	var in entradaReserva
	if !leerJSON(w, r, &in) {
		return
	}
	res := in.Reserva
	res.ID = 0
	if msg := limpiarReserva(&res); msg != "" {
		writeJSON(w, http.StatusBadRequest, apiError{msg})
		return
	}
	ctx := r.Context()
	if !s.sinChoques(w, ctx, cfg, db, res, in.Forzar) {
		return
	}
	// Con DNI argentino, el nombre es el del padrón de ARCA
	s.padronAlHuesped(ctx, cfg, db, res.Huesped, nil)

	now := s.now()
	// Una persona, una ficha: si ese documento ya tiene ficha, la reserva va a esa
	if res.Huesped != nil {
		f, err := db.guardarFicha(ctx, db.fichaElegida(ctx, res.Huesped, nil), *res.Huesped, true, 0, now)
		if err != nil {
			errorDB(w, "crear reserva", err)
			return
		}
		res.Huesped = &f
	}
	if err := db.CrearReserva(ctx, &res, now); err != nil {
		errorDB(w, "crear reserva", err)
		return
	}
	if res.ConsultaID != 0 {
		if _, err := db.CambiarConsulta(ctx, res.ConsultaID, "convertida", res.ID); err != nil {
			log.Printf("crear reserva, consulta: %v", err)
		}
	}
	s.registrar(ctx, db, res.ID, "Creada", descripcion(res))

	final, err := db.Reserva(ctx, res.ID)
	if err != nil {
		final = res
	}
	out := respuestaGuardado{Reserva: final}
	if final.Tipo == TipoReserva && final.Estado == EstadoConfirmada {
		ajustes, _ := db.Ajustes(ctx)
		out.Mail, out.MailError = s.avisarHuesped(ctx, cfg, db, final, mailConfirmada(final, ajustes, cfg))
	}
	writeJSON(w, http.StatusCreated, out)
}

func (s *Server) editarReserva(w http.ResponseWriter, r *http.Request, cfg Config, db DB) {
	id, ok := idDe(w, r)
	if !ok {
		return
	}
	var in entradaReserva
	if !leerJSON(w, r, &in) {
		return
	}
	ctx := r.Context()
	antes, err := db.Reserva(ctx, id)
	if errors.Is(err, errNoExiste) {
		writeJSON(w, http.StatusNotFound, apiError{"Esa reserva ya no existe."})
		return
	}
	if err != nil {
		errorDB(w, "editar reserva", err)
		return
	}

	res := in.Reserva
	res.ID = id
	res.ConsultaID = antes.ConsultaID
	if msg := limpiarReserva(&res); msg != "" {
		writeJSON(w, http.StatusBadRequest, apiError{msg})
		return
	}
	if res.Tipo == TipoReserva {
		acomp, _ := db.Acompanantes(ctx, id)
		cargadas := len(acomp)
		if antes.Huesped != nil && antes.Huesped.DNI != "" {
			cargadas++
		}
		switch {
		case res.Personas > 0 && cargadas > res.Personas:
			writeJSON(w, http.StatusBadRequest, apiError{fmt.Sprintf("Hay %d personas cargadas en la reserva. Para que sean menos, sacá a alguien en Quiénes vienen.", cargadas)})
			return
		case res.Precio > 0 && res.Precio < antes.Cobrado:
			writeJSON(w, http.StatusBadRequest, apiError{fmt.Sprintf("Ya pagó %s: el precio total no puede ser menor.", pesos(antes.Cobrado))})
			return
		}
	}
	// La ficha del huésped la decide el panel: con ID se actualiza esa ficha
	// (por ejemplo, para corregir el nombre); sin ID se crea una nueva.
	if !s.sinChoques(w, ctx, cfg, db, res, in.Forzar) {
		return
	}
	if res.Huesped != nil && antes.Huesped != nil && res.Huesped.ID == antes.Huesped.ID {
		s.padronAlHuesped(ctx, cfg, db, res.Huesped, antes.Huesped)
	} else {
		s.padronAlHuesped(ctx, cfg, db, res.Huesped, nil)
	}
	if res.Huesped != nil {
		f, err := db.guardarFicha(ctx, db.fichaElegida(ctx, res.Huesped, antes.Huesped), *res.Huesped, true, 0, s.now())
		if err != nil {
			errorDB(w, "editar reserva", err)
			return
		}
		res.Huesped = &f
	}
	if err := db.ActualizarReserva(ctx, &res, s.now()); err != nil {
		errorDB(w, "editar reserva", err)
		return
	}
	if antes.HuespedID != res.HuespedID {
		db.borrarFichaSinReservas(ctx, antes.HuespedID)
	}
	final, err := db.Reserva(ctx, id)
	if err != nil {
		final = res
	}
	if cambios := cambiosPanel(antes, final); len(cambios) > 0 {
		s.registrar(ctx, db, id, "Modificada", strings.Join(cambios, "; "))
	}

	out := respuestaGuardado{Reserva: final}
	if final.Tipo == TipoReserva {
		ajustes, _ := db.Ajustes(ctx)
		switch {
		case antes.Estado != EstadoConfirmada && final.Estado == EstadoConfirmada:
			out.Mail, out.MailError = s.avisarHuesped(ctx, cfg, db, final, mailConfirmada(final, ajustes, cfg))
		case antes.Estado == EstadoConfirmada && final.Estado == EstadoCancelada:
			out.Mail, out.MailError = s.avisarHuesped(ctx, cfg, db, final, mailCancelada(final, cfg))
		case antes.Estado == EstadoConfirmada && final.Estado == EstadoConfirmada && len(cambiosReserva(antes, final)) > 0:
			out.Mail, out.MailError = s.avisarHuesped(ctx, cfg, db, final, mailModificada(antes, final, ajustes, cfg))
		}
	}
	writeJSON(w, http.StatusOK, out)
}

// borrarReserva elimina sin avisar a nadie (para errores de carga).
// Para cancelar una reserva confirmada y avisarle al huésped se usa editar.
func (s *Server) borrarReserva(w http.ResponseWriter, r *http.Request, _ Config, db DB) {
	id, ok := idDe(w, r)
	if !ok {
		return
	}
	ctx := r.Context()
	antes, err := db.Reserva(ctx, id)
	if errors.Is(err, errNoExiste) {
		writeJSON(w, http.StatusNotFound, apiError{"Esa reserva ya no existe."})
		return
	}
	if err != nil {
		errorDB(w, "borrar reserva", err)
		return
	}
	if _, err := db.BorrarReserva(ctx, id); err != nil {
		errorDB(w, "borrar reserva", err)
		return
	}
	if antes.ConsultaID != 0 {
		if _, err := db.CambiarConsulta(ctx, antes.ConsultaID, "nueva", 0); err != nil {
			log.Printf("borrar reserva, consulta: %v", err)
		}
	}
	s.registrar(ctx, db, id, "Eliminada", descripcion(antes))
	w.WriteHeader(http.StatusNoContent)
}

// sinChoques revisa que la reserva no se pise con otra (directa o de Airbnb).
// Si se pisa y no se pidió forzar, responde 409 con el detalle y devuelve false.
func (s *Server) sinChoques(w http.ResponseWriter, ctx context.Context, cfg Config, db DB, res Reserva, forzar bool) bool {
	if forzar || !res.Ocupa() {
		return true
	}
	choques, err := s.choquesDe(ctx, cfg, db, res)
	if err != nil {
		errorDB(w, "revisar choques", err)
		return false
	}
	if len(choques) == 0 {
		return true
	}
	writeJSON(w, http.StatusConflict, respuestaChoque{apiError{"Esas fechas se pisan con otra reserva."}, choques})
	return false
}

// choquesDe lista las reservas (directas o de Airbnb) que comparten noches con res.
func (s *Server) choquesDe(ctx context.Context, cfg Config, db DB, res Reserva) ([]Choque, error) {
	otras, err := db.ReservasEntre(ctx, res.Llegada, res.Salida)
	if err != nil {
		return nil, err
	}
	var choques []Choque
	for _, o := range otras {
		if o.ID != res.ID && o.Ocupa() {
			choques = append(choques, Choque{Origen: "manual", Nombre: o.Nombre(), Llegada: o.Llegada, Salida: o.Salida})
		}
	}
	for _, a := range s.estadiasAirbnb(ctx, db, s.airbnb(ctx, cfg, db).Rangos, res.Llegada) {
		if res.Llegada < a.Hasta && a.Desde < res.Salida {
			choques = append(choques, Choque{Origen: "airbnb", Nombre: a.Titulo(), Llegada: a.Desde, Salida: a.Hasta})
		}
	}
	return choques, nil
}

// ---------------------------------------------------------------------------
// Pagos

func (s *Server) agregarPago(w http.ResponseWriter, r *http.Request, cfg Config, db DB) {
	id, ok := idDe(w, r)
	if !ok {
		return
	}
	var p Pago
	if !leerJSON(w, r, &p) {
		return
	}
	if msg := limpiarPago(&p); msg != "" {
		writeJSON(w, http.StatusBadRequest, apiError{msg})
		return
	}
	ctx := r.Context()
	res, err := db.Reserva(ctx, id)
	if errors.Is(err, errNoExiste) {
		writeJSON(w, http.StatusNotFound, apiError{"Esa reserva ya no existe."})
		return
	}
	if err != nil {
		errorDB(w, "agregar pago", err)
		return
	}
	if res.Tipo != TipoReserva {
		writeJSON(w, http.StatusBadRequest, apiError{"Los bloqueos no llevan pagos."})
		return
	}
	if p.Fecha > s.hoy() {
		writeJSON(w, http.StatusBadRequest, apiError{"La fecha del pago no puede ser de un día que todavía no pasó."})
		return
	}
	// La seña y el saldo no pueden ser más de lo que falta (otros cobros, como
	// una noche extra, sí)
	if c := strings.ToLower(p.Concepto); res.Precio > 0 && (c == "seña" || c == "saldo" || c == "") && p.Monto > res.Precio-res.Cobrado {
		falta := res.Precio - res.Cobrado
		msg := fmt.Sprintf("Es más de lo que falta pagar (%s).", pesos(falta))
		if falta <= 0 {
			msg = "Ya está todo pagado."
		}
		writeJSON(w, http.StatusBadRequest, apiError{msg + " Si es por otra cosa, elegí \"Otra cosa\" y escribí qué es."})
		return
	}
	p.ReservaID = id
	p.Comprobante, p.ComprobanteTipo = "", ""
	// El comprobante que subió el huésped por su link queda con este pago
	if p.InvitacionID != 0 {
		inv, err := db.Invitacion(ctx, p.InvitacionID)
		if err != nil || inv.ReservaID != id || inv.Comprobante == "" {
			writeJSON(w, http.StatusBadRequest, apiError{"No encontramos el comprobante que subió el huésped."})
			return
		}
		p.Comprobante, p.ComprobanteTipo = inv.Comprobante, inv.ComprobanteTipo
	}
	if err := db.AgregarPago(ctx, &p, s.now()); err != nil {
		errorDB(w, "agregar pago", err)
		return
	}
	s.registrar(ctx, db, id, "Pago registrado", detallePago(p))

	final, err := db.Reserva(ctx, id)
	if err != nil {
		final = res
	}
	out := respuestaGuardado{Reserva: final}
	if final.Estado == EstadoConfirmada {
		out.Mail, out.MailError = s.avisarHuesped(ctx, cfg, db, final, mailPago(final, p, cfg))
	}
	writeJSON(w, http.StatusCreated, out)
}

func (s *Server) borrarPago(w http.ResponseWriter, r *http.Request, cfg Config, db DB) {
	id, ok := idDe(w, r)
	if !ok {
		return
	}
	ctx := r.Context()
	p, err := db.BorrarPago(ctx, id)
	if errors.Is(err, errNoExiste) {
		writeJSON(w, http.StatusNotFound, apiError{"Ese pago ya no existe."})
		return
	}
	if err != nil {
		errorDB(w, "borrar pago", err)
		return
	}
	s.registrar(ctx, db, p.ReservaID, "Pago eliminado", detallePago(p))
	final, err := db.Reserva(ctx, p.ReservaID)
	if err != nil {
		errorDB(w, "borrar pago", err)
		return
	}
	out := respuestaGuardado{Reserva: final}
	if final.Estado == EstadoConfirmada {
		out.Mail, out.MailError = s.avisarHuesped(ctx, cfg, db, final, mailPagoBorrado(final, p, cfg))
	}
	writeJSON(w, http.StatusOK, out)
}

// detallePago resume un pago para el historial: "$ 50.000 del 3 dic (Seña, transferencia)".
func detallePago(p Pago) string {
	d := pesos(p.Monto) + " del " + fechaCorta(p.Fecha)
	var extra []string
	if p.Concepto != "" {
		extra = append(extra, p.Concepto)
	}
	if m := NombreMetodo(p.Metodo); m != "" {
		extra = append(extra, strings.ToLower(m[:1])+m[1:])
	}
	if len(extra) > 0 {
		d += " (" + strings.Join(extra, ", ") + ")"
	}
	return d
}

// subirComprobantePago guarda la foto o el PDF del comprobante de un pago que
// carga el dueño (por ejemplo, la captura que le mandaron por WhatsApp).
func (s *Server) subirComprobantePago(w http.ResponseWriter, r *http.Request, _ Config, db DB) {
	id, ok := idDe(w, r)
	if !ok {
		return
	}
	ctx := r.Context()
	p, err := db.Pago(ctx, id)
	if errors.Is(err, errNoExiste) {
		writeJSON(w, http.StatusNotFound, apiError{"Ese pago ya no existe."})
		return
	}
	if err != nil {
		errorDB(w, "comprobante del pago", err)
		return
	}
	clave, tipo, ok := s.guardarComprobante(w, r, p.ReservaID)
	if !ok {
		return
	}
	if err := db.GuardarComprobantePago(ctx, id, clave, tipo); err != nil {
		errorDB(w, "comprobante del pago", err)
		return
	}
	s.registrar(ctx, db, p.ReservaID, "Comprobante cargado", detallePago(p))
	w.WriteHeader(http.StatusNoContent)
}

// verComprobantePago muestra el comprobante de un pago.
func (s *Server) verComprobantePago(w http.ResponseWriter, r *http.Request, _ Config, db DB) {
	id, ok := idDe(w, r)
	if !ok {
		return
	}
	p, err := db.Pago(r.Context(), id)
	if errors.Is(err, errNoExiste) || (err == nil && p.Comprobante == "") {
		writeJSON(w, http.StatusNotFound, apiError{"Ese pago no tiene comprobante."})
		return
	}
	if err != nil {
		errorDB(w, "ver comprobante", err)
		return
	}
	s.mostrarArchivo(w, r, p.Comprobante, fmt.Sprintf("comprobante-reserva-%d", p.ReservaID))
}

// ---------------------------------------------------------------------------
// Huéspedes

func (s *Server) listarHuespedes(w http.ResponseWriter, r *http.Request, _ Config, db DB) {
	hs, err := db.Huespedes(r.Context(), r.URL.Query().Get("q"), 200)
	if err != nil {
		errorDB(w, "huéspedes", err)
		return
	}
	if hs == nil {
		hs = []Huesped{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"huespedes": hs})
}

func (s *Server) verHuesped(w http.ResponseWriter, r *http.Request, _ Config, db DB) {
	id, ok := idDe(w, r)
	if !ok {
		return
	}
	res, err := db.ReservasDeHuesped(r.Context(), id)
	if err != nil {
		errorDB(w, "huésped", err)
		return
	}
	if res == nil {
		res = []Reserva{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"reservas": res})
}

func (s *Server) editarHuesped(w http.ResponseWriter, r *http.Request, cfg Config, db DB) {
	id, ok := idDe(w, r)
	if !ok {
		return
	}
	var h Huesped
	if !leerJSON(w, r, &h) {
		return
	}
	h.ID = id
	if msg := limpiarHuesped(&h); msg != "" {
		writeJSON(w, http.StatusBadRequest, apiError{msg})
		return
	}
	s.padronAlHuesped(r.Context(), cfg, db, &h, nil)
	// Si ese documento ya es de otra ficha, es la misma persona: se juntan
	actual, err := db.Huesped(r.Context(), id)
	if errors.Is(err, errNoExiste) {
		writeJSON(w, http.StatusNotFound, apiError{"Esa ficha ya no existe."})
		return
	}
	if err != nil {
		errorDB(w, "editar huésped", err)
		return
	}
	h, err = db.guardarFicha(r.Context(), &actual, h, true, 0, s.now())
	if err != nil {
		errorDB(w, "editar huésped", err)
		return
	}
	writeJSON(w, http.StatusOK, h)
}

// ---------------------------------------------------------------------------
// Consultas

func (s *Server) listarConsultas(w http.ResponseWriter, r *http.Request, _ Config, db DB) {
	estado := r.URL.Query().Get("estado")
	if estado != "" && estado != "nueva" && estado != "convertida" && estado != "archivada" {
		estado = ""
	}
	cs, err := db.Consultas(r.Context(), estado, 200)
	if err != nil {
		errorDB(w, "consultas", err)
		return
	}
	if cs == nil {
		cs = []Consulta{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"consultas": cs})
}

func (s *Server) archivarConsulta(w http.ResponseWriter, r *http.Request, _ Config, db DB) {
	id, ok := idDe(w, r)
	if !ok {
		return
	}
	var in struct {
		Restaurar bool `json:"restaurar"`
	}
	if !leerJSON(w, r, &in) {
		return
	}
	estado := "archivada"
	if in.Restaurar {
		estado = "nueva"
	}
	ok, err := db.CambiarConsulta(r.Context(), id, estado, 0)
	if err != nil {
		errorDB(w, "archivar consulta", err)
		return
	}
	if !ok {
		writeJSON(w, http.StatusNotFound, apiError{"Esa consulta ya no existe."})
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// ---------------------------------------------------------------------------
// Historial y ajustes

func (s *Server) verHistorial(w http.ResponseWriter, r *http.Request, _ Config, db DB) {
	hist, err := db.Historial(r.Context(), 0, 300)
	if err != nil {
		errorDB(w, "historial", err)
		return
	}
	if hist == nil {
		hist = []Evento{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"historial": hist})
}

func (s *Server) verAjustes(w http.ResponseWriter, r *http.Request, _ Config, db DB) {
	a, err := db.Ajustes(r.Context())
	if err != nil {
		errorDB(w, "ajustes", err)
		return
	}
	writeJSON(w, http.StatusOK, a)
}

func (s *Server) guardarAjustes(w http.ResponseWriter, r *http.Request, _ Config, db DB) {
	var a Ajustes
	if !leerJSON(w, r, &a) {
		return
	}
	if msg := a.Validar(); msg != "" {
		writeJSON(w, http.StatusBadRequest, apiError{msg})
		return
	}
	if err := db.GuardarAjustes(r.Context(), a, s.now()); err != nil {
		errorDB(w, "guardar ajustes", err)
		return
	}
	s.registrar(r.Context(), db, 0, "Ajustes guardados", "")
	writeJSON(w, http.StatusOK, a)
}

// ---------------------------------------------------------------------------
// Ayudas

// avisarHuesped manda el mail si el huésped tiene mail y lo anota en el historial.
func (s *Server) avisarHuesped(ctx context.Context, cfg Config, db DB, r Reserva, m Mensaje) (string, string) {
	if r.Email() == "" {
		s.registrar(ctx, db, r.ID, "Mail no enviado", m.Asunto+": el huésped no tiene mail")
		return MailSinMail, ""
	}
	if err := s.enviar(ctx, cfg, m); err != nil {
		log.Printf("mail %q: %v", m.Asunto, err)
		s.registrar(ctx, db, r.ID, "Mail con error", m.Asunto+" a "+r.Email())
		return MailError, "No se pudo mandar el mail al huésped. Avisale por WhatsApp."
	}
	s.registrar(ctx, db, r.ID, "Mail enviado", m.Asunto+" a "+r.Email())
	return MailEnviado, ""
}

func (s *Server) registrar(ctx context.Context, db DB, reservaID int64, accion, detalle string) {
	if err := db.Registrar(ctx, reservaID, accion, detalle, s.now()); err != nil {
		log.Printf("historial: %v", err)
	}
}

// descripcion resume una reserva para el historial.
func descripcion(r Reserva) string {
	tipo := "Reserva"
	if r.Tipo == TipoBloqueo {
		tipo = "Bloqueo"
	}
	d := fmt.Sprintf("%s %s de %s, del %s al %s (%s)", tipo, r.Estado, r.Nombre(), fechaCorta(r.Llegada),
		fechaCorta(r.Salida), plural(r.Noches(), "noche", "noches"))
	if r.Precio > 0 {
		d += ", total " + pesos(r.Precio)
	}
	return d
}

// cambiosPanel describe todo lo que cambió, para el historial.
func cambiosPanel(antes, r Reserva) []string {
	out := cambiosReserva(antes, r)
	if antes.Estado != r.Estado {
		out = append(out, fmt.Sprintf("Estado: %s → %s", antes.Estado, r.Estado))
	}
	if antes.Tipo != r.Tipo {
		out = append(out, fmt.Sprintf("Tipo: %s → %s", antes.Tipo, r.Tipo))
	}
	if antes.Nombre() != r.Nombre() {
		out = append(out, fmt.Sprintf("Nombre: %s → %s", antes.Nombre(), r.Nombre()))
	}
	if antes.Email() != r.Email() {
		out = append(out, "Mail del huésped actualizado")
	}
	if antes.Nota != r.Nota {
		out = append(out, "Nota actualizada")
	}
	return out
}

func idDe(w http.ResponseWriter, r *http.Request) (int64, bool) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id <= 0 {
		writeJSON(w, http.StatusBadRequest, apiError{"Identificador no válido."})
		return 0, false
	}
	return id, true
}

func leerJSON(w http.ResponseWriter, r *http.Request, v any) bool {
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxBody))
	if err := dec.Decode(v); err != nil {
		writeJSON(w, http.StatusBadRequest, apiError{"No pudimos leer los datos enviados."})
		return false
	}
	recortarTextos(v)
	return true
}

func errorDB(w http.ResponseWriter, donde string, err error) {
	log.Printf("%s: %v", donde, err)
	writeJSON(w, http.StatusServiceUnavailable, apiError{"No pudimos acceder a la base de datos. Probá de nuevo."})
}
