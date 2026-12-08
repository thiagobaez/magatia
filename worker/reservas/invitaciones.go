package reservas

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"html/template"
	"io"
	"log"
	"net/http"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

// Link de reserva: desde el panel se arma un link con un código al azar para
// que el huésped complete sus datos (DNI, acompañantes), vea cómo pagar la
// seña, suba el comprobante y acepte las normas de la casa. El dueño elige qué
// partes muestra cada link y si la reserva se confirma sola al completarlo.
// El link vence el día de llegada; armar uno nuevo anula el anterior.

// Partes que puede tener un link.
const (
	SeccionAcompanantes = "acompanantes"
	SeccionPago         = "pago"
	SeccionComprobante  = "comprobante"
	SeccionNormas       = "normas"
)

var seccionesValidas = []string{SeccionAcompanantes, SeccionPago, SeccionComprobante, SeccionNormas}

// Qué pasa con la reserva cuando el huésped completa el link.
const (
	AlCompletarPendiente = "pendiente"
	AlCompletarConfirmar = "confirmar"
)

const maxComprobante = 10 << 20

// Límites de las páginas públicas
const (
	maxLinksMalos          = 20 // links inválidos por conexión en una hora
	maxEnviosPorLink       = 10 // veces que se manda el formulario de un link en una hora
	maxEnviosPorIP         = 30
	maxComprobantesPorHora = 6
	maxComprobantesPorDia  = 20
	maxComprobantesPorIP   = 20
)

// limite: como mucho max usos de clave en la ventana.
type limite struct {
	clave   string
	max     int
	ventana time.Duration
}

// dentroDelLimite revisa (sin anotar) que la clave no haya pasado su límite.
// Si lo pasó, responde 429 y devuelve false.
func (s *Server) dentroDelLimite(w http.ResponseWriter, ctx context.Context, db DB, l limite) bool {
	n, err := db.UsosRecientes(ctx, l.clave, s.now().Add(-l.ventana))
	if err != nil {
		log.Printf("límites: %v", err) // si la base falla, no se frena a nadie por esto
		return true
	}
	if n >= l.max {
		w.Header().Set("Retry-After", strconv.Itoa(int(l.ventana.Seconds())))
		writeJSON(w, http.StatusTooManyRequests, apiError{"Hubo demasiados intentos seguidos. Esperá un rato y probá de nuevo, o escribinos por WhatsApp al " + whatsappDueno + "."})
		return false
	}
	return true
}

// usarLimites revisa todos los límites y, si ninguno se pasó, anota el uso en cada uno.
func (s *Server) usarLimites(w http.ResponseWriter, ctx context.Context, db DB, ls ...limite) bool {
	for _, l := range ls {
		if !s.dentroDelLimite(w, ctx, db, l) {
			return false
		}
	}
	for _, l := range ls {
		if err := db.AnotarUso(ctx, l.clave, s.now()); err != nil {
			log.Printf("límites: %v", err)
		}
	}
	return true
}

// ipDe es la IP de quien pide (Cloudflare la pone en CF-Connecting-IP).
func ipDe(r *http.Request) string {
	if ip := r.Header.Get("CF-Connecting-IP"); ip != "" {
		return ip
	}
	return "local"
}

// Invitacion es un link de reserva y lo que respondió el huésped.
type Invitacion struct {
	ID                int64    `json:"id"`
	ReservaID         int64    `json:"reservaId"`
	Token             string   `json:"-"`
	Link              string   `json:"link,omitempty"`
	Secciones         []string `json:"secciones"`
	AlCompletar       string   `json:"alCompletar"`
	Sena              int64    `json:"sena"`
	EnviadaPor        string   `json:"enviadaPor,omitempty"`
	Creada            string   `json:"creada"`
	Anulada           string   `json:"anulada,omitempty"`
	Completada        string   `json:"completada,omitempty"`
	Actualizada       string   `json:"actualizada,omitempty"`
	HoraLlegada       string   `json:"horaLlegada,omitempty"`
	Comentarios       string   `json:"comentarios,omitempty"`
	NormasAceptadas   string   `json:"normasAceptadas,omitempty"`
	Comprobante       string   `json:"-"` // clave del archivo
	ComprobanteTipo   string   `json:"comprobanteTipo,omitempty"`
	ComprobanteSubido string   `json:"comprobanteSubido,omitempty"`
}

// Tiene dice si el link muestra esa parte.
func (i Invitacion) Tiene(seccion string) bool { return slices.Contains(i.Secciones, seccion) }

// Acompanante es una persona que viene con el titular. Para argentinos el
// documento es el DNI (solo números) y el nombre sale del padrón de ARCA.
type Acompanante struct {
	Nombre       string `json:"nombre"`
	DNI          string `json:"dni"`
	Nacionalidad string `json:"nacionalidad,omitempty"`
	TipoDoc      string `json:"tipoDoc,omitempty"`
	Sexo         string `json:"sexo,omitempty"` // F | M
	Verificado   string `json:"verificado,omitempty"`
	Nacimiento   string `json:"nacimiento,omitempty"` // AAAA-MM-DD, del padrón de ARCA (lo que mande el huésped no cuenta)
	NoVino       bool   `json:"noVino,omitempty"`     // se marcó que no vino
}

// Archivos guarda los comprobantes (en producción, un bucket de R2).
type Archivos interface {
	Guardar(ctx context.Context, clave, tipo string, datos []byte) error
	Leer(ctx context.Context, clave string) (datos []byte, tipo string, err error)
}

func nuevoToken() (string, error) {
	b := make([]byte, 24)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(b), nil
}

var tokenRe = regexp.MustCompile(`^[A-Za-z0-9_-]{32}$`)

func linkInvitacion(cfg Config, token string) string {
	return cfg.SiteURL + "/reserva#" + token
}

// ---------------------------------------------------------------------------
// Base de datos

const invitacionCols = `id, reserva_id, token, secciones, al_completar, sena, enviada_por, creada, anulada,
	completada, actualizada, hora_llegada, comentarios, normas_aceptadas, comprobante, comprobante_tipo,
	comprobante_subido`

func scanInvitacion(s scanner) (Invitacion, error) {
	var i Invitacion
	var secciones string
	err := s.Scan(&i.ID, &i.ReservaID, &i.Token, &secciones, &i.AlCompletar, &i.Sena, &i.EnviadaPor, &i.Creada,
		&i.Anulada, &i.Completada, &i.Actualizada, &i.HoraLlegada, &i.Comentarios, &i.NormasAceptadas,
		&i.Comprobante, &i.ComprobanteTipo, &i.ComprobanteSubido)
	i.Secciones = lista(secciones)
	if i.Secciones == nil {
		i.Secciones = []string{}
	}
	return i, err
}

// CrearInvitacion guarda un link nuevo y anula los anteriores de la reserva.
func (d DB) CrearInvitacion(ctx context.Context, i *Invitacion, ahora time.Time) error {
	momento := ahora.UTC().Format(time.RFC3339)
	if _, err := d.SQL.ExecContext(ctx, `UPDATE invitaciones SET anulada = ? WHERE reserva_id = ? AND anulada = ''`,
		momento, i.ReservaID); err != nil {
		return err
	}
	i.Creada = momento
	res, err := d.SQL.ExecContext(ctx, `INSERT INTO invitaciones (reserva_id, token, secciones, al_completar, sena,
		enviada_por, creada) VALUES (?, ?, ?, ?, ?, ?, ?)`,
		i.ReservaID, i.Token, strings.Join(i.Secciones, ","), i.AlCompletar, i.Sena, i.EnviadaPor, i.Creada)
	if err != nil {
		return err
	}
	i.ID, err = res.LastInsertId()
	return err
}

func (d DB) invitacionDonde(ctx context.Context, donde string, arg any) (Invitacion, error) {
	i, err := scanInvitacion(d.SQL.QueryRowContext(ctx, `SELECT `+invitacionCols+` FROM invitaciones WHERE `+donde, arg))
	if errors.Is(err, sql.ErrNoRows) {
		return i, errNoExiste
	}
	return i, err
}

// InvitacionPorToken busca un link por su código.
func (d DB) InvitacionPorToken(ctx context.Context, token string) (Invitacion, error) {
	return d.invitacionDonde(ctx, `token = ?`, token)
}

// Invitacion busca un link por su ID.
func (d DB) Invitacion(ctx context.Context, id int64) (Invitacion, error) {
	return d.invitacionDonde(ctx, `id = ?`, id)
}

// InvitacionesDe devuelve los links de una reserva, el último primero.
func (d DB) InvitacionesDe(ctx context.Context, reservaID int64) ([]Invitacion, error) {
	rows, err := d.SQL.QueryContext(ctx, `SELECT `+invitacionCols+` FROM invitaciones WHERE reserva_id = ? ORDER BY id DESC`, reservaID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Invitacion{}
	for rows.Next() {
		i, err := scanInvitacion(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, i)
	}
	return out, rows.Err()
}

// AnularInvitacion deja el link sin efecto.
func (d DB) AnularInvitacion(ctx context.Context, id int64, ahora time.Time) (bool, error) {
	res, err := d.SQL.ExecContext(ctx, `UPDATE invitaciones SET anulada = ? WHERE id = ? AND anulada = ''`,
		ahora.UTC().Format(time.RFC3339), id)
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	return n > 0, err
}

// GuardarRespuesta anota lo que completó el huésped.
func (d DB) GuardarRespuesta(ctx context.Context, i Invitacion) error {
	_, err := d.SQL.ExecContext(ctx, `UPDATE invitaciones SET completada = ?, actualizada = ?, hora_llegada = ?,
		comentarios = ?, normas_aceptadas = ? WHERE id = ?`,
		i.Completada, i.Actualizada, i.HoraLlegada, i.Comentarios, i.NormasAceptadas, i.ID)
	return err
}

// GuardarComprobante anota el archivo que subió el huésped.
func (d DB) GuardarComprobante(ctx context.Context, id int64, clave, tipo string, cuando time.Time) error {
	_, err := d.SQL.ExecContext(ctx, `UPDATE invitaciones SET comprobante = ?, comprobante_tipo = ?, comprobante_subido = ?
		WHERE id = ?`, clave, tipo, cuando.UTC().Format(time.RFC3339), id)
	return err
}

// Acompanantes devuelve las personas que vienen con el titular.
func (d DB) Acompanantes(ctx context.Context, reservaID int64) ([]Acompanante, error) {
	rows, err := d.SQL.QueryContext(ctx, `SELECT nombre, dni, nacionalidad, tipo_doc, verificado, no_vino, sexo, nacimiento FROM acompanantes
		WHERE reserva_id = ? ORDER BY orden`, reservaID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Acompanante{}
	for rows.Next() {
		var a Acompanante
		if err := rows.Scan(&a.Nombre, &a.DNI, &a.Nacionalidad, &a.TipoDoc, &a.Verificado, &a.NoVino, &a.Sexo, &a.Nacimiento); err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

// GuardarAcompanantes reemplaza la lista de acompañantes de la reserva. Quien
// ya estaba marcado como que no vino lo sigue estando, y quien ya tenía su
// fecha de nacimiento la conserva (si ARCA no respondió).
func (d DB) GuardarAcompanantes(ctx context.Context, reservaID int64, lista []Acompanante) error {
	antes, err := d.Acompanantes(ctx, reservaID)
	if err != nil {
		return err
	}
	noVino := map[string]bool{}
	nacimiento := map[string]Acompanante{}
	for _, a := range antes {
		if c := claveDoc(a.Nacionalidad, a.DNI); c != "" && a.NoVino {
			noVino[c] = true
		}
		if c := claveDoc(a.Nacionalidad, a.DNI); c != "" && a.Nacimiento != "" {
			nacimiento[c] = a
		}
	}
	for n := range lista {
		x := &lista[n]
		c := claveDoc(x.Nacionalidad, x.DNI)
		if noVino[c] {
			x.NoVino = true
		}
		if a, hay := nacimiento[c]; hay && x.Nacimiento == "" && mismaPersona(a.Nacionalidad, a.DNI, a.Sexo, x.Nacionalidad, x.DNI, x.Sexo) {
			x.Nacimiento = a.Nacimiento
		}
	}
	if _, err := d.SQL.ExecContext(ctx, `DELETE FROM acompanantes WHERE reserva_id = ?`, reservaID); err != nil {
		return err
	}
	for n, a := range lista {
		if _, err := d.SQL.ExecContext(ctx, `INSERT INTO acompanantes (reserva_id, orden, nombre, dni, nacionalidad,
			tipo_doc, verificado, no_vino, sexo, nacimiento) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			reservaID, n+1, a.Nombre, a.DNI, a.Nacionalidad, a.TipoDoc, a.Verificado, a.NoVino, a.Sexo, a.Nacimiento); err != nil {
			return err
		}
	}
	return nil
}

// AsignarHuesped vincula la ficha con la reserva.
func (d DB) AsignarHuesped(ctx context.Context, reservaID, huespedID int64) error {
	_, err := d.SQL.ExecContext(ctx, `UPDATE reservas SET huesped_id = ? WHERE id = ?`, huespedID, reservaID)
	return err
}

// CambiarEstado cambia solo el estado de la reserva.
func (d DB) CambiarEstado(ctx context.Context, reservaID int64, estado string, ahora time.Time) error {
	_, err := d.SQL.ExecContext(ctx, `UPDATE reservas SET estado = ?, actualizada = ? WHERE id = ?`,
		estado, ahora.UTC().Format(time.RFC3339), reservaID)
	return err
}

// ---------------------------------------------------------------------------
// Panel

type entradaInvitacion struct {
	Secciones   []string `json:"secciones"`
	AlCompletar string   `json:"alCompletar"`
	Sena        int64    `json:"sena"`
	EnviarPor   string   `json:"enviarPor"` // mail | whatsapp | link
	Email       string   `json:"email"`
	Telefono    string   `json:"telefono"`
}

type respuestaInvitacion struct {
	Invitacion Invitacion `json:"invitacion"`
	Mensaje    string     `json:"mensaje"` // texto para mandar por WhatsApp
	Mail       string     `json:"mail,omitempty"`
	MailError  string     `json:"mailError,omitempty"`
}

func (s *Server) crearInvitacion(w http.ResponseWriter, r *http.Request, cfg Config, db DB) {
	id, ok := idDe(w, r)
	if !ok {
		return
	}
	var in entradaInvitacion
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
		errorDB(w, "link de reserva", err)
		return
	}
	ajustes, err := db.Ajustes(ctx)
	if err != nil {
		errorDB(w, "link de reserva", err)
		return
	}

	inv := Invitacion{ReservaID: id, AlCompletar: in.AlCompletar, Sena: in.Sena, Secciones: []string{}}
	for _, sec := range seccionesValidas {
		if slices.Contains(in.Secciones, sec) {
			inv.Secciones = append(inv.Secciones, sec)
		}
	}
	email := strings.ToLower(strings.TrimSpace(in.Email))
	telefono := strings.TrimSpace(in.Telefono)
	var msg string
	switch {
	case res.Tipo != TipoReserva || res.Estado == EstadoCancelada:
		msg = "Solo se puede armar el link de una reserva activa."
	case res.Llegada < s.hoy():
		msg = "Esa reserva ya empezó: el link vence el día de llegada."
	case inv.AlCompletar != AlCompletarPendiente && inv.AlCompletar != AlCompletarConfirmar:
		msg = "Elegí qué pasa con la reserva cuando el huésped complete el link."
	case inv.Sena < 0 || (res.Precio > 0 && inv.Sena > res.Precio):
		msg = "La seña no puede ser mayor que el precio total."
	case inv.Tiene(SeccionPago) && ajustes.PagoAlias == "" && ajustes.PagoCBU == "":
		msg = "Para mostrar cómo pagar la seña, cargá el alias o el CBU en Ajustes."
	case inv.Tiene(SeccionNormas) && ajustes.Normas == "":
		msg = "Para pedir que acepte las normas, cargalas en Ajustes."
	case in.EnviarPor != "mail" && in.EnviarPor != "whatsapp" && in.EnviarPor != "link":
		msg = "Elegí cómo le mandás el link."
	case in.EnviarPor == "mail" && email == "":
		msg = "Poné el mail del huésped para mandarle el link."
	case email != "" && !emailRe.MatchString(email):
		msg = "Revisá el mail del huésped: no parece válido."
	case utf8.RuneCountInString(telefono) > 40:
		msg = "El teléfono es demasiado largo."
	}
	if msg != "" {
		writeJSON(w, http.StatusBadRequest, apiError{msg})
		return
	}
	if !inv.Tiene(SeccionPago) {
		inv.Sena = 0
	}
	if in.EnviarPor != "link" {
		inv.EnviadaPor = in.EnviarPor
	}

	// El mail o el teléfono nuevos quedan en la ficha
	if h := res.Huesped; h != nil && ((email != "" && email != h.Email) || (telefono != "" && telefono != h.Telefono)) {
		copia := *h
		if email != "" {
			copia.Email = email
		}
		if telefono != "" {
			copia.Telefono = telefono
		}
		if err := db.GuardarHuesped(ctx, &copia, s.now()); err != nil {
			log.Printf("link de reserva, ficha: %v", err)
		} else {
			res.Huesped = &copia
		}
	}

	if inv.Token, err = nuevoToken(); err != nil {
		errorDB(w, "link de reserva", err)
		return
	}
	if err := db.CrearInvitacion(ctx, &inv, s.now()); err != nil {
		errorDB(w, "link de reserva", err)
		return
	}
	inv.Link = linkInvitacion(cfg, inv.Token)
	out := respuestaInvitacion{Invitacion: inv, Mensaje: textoInvitacion(res, inv, ajustes)}

	detalle := "Para mandar por WhatsApp"
	switch in.EnviarPor {
	case "link":
		detalle = "Para copiar y mandar"
	case "mail":
		if err := s.enviar(ctx, cfg, mailInvitacion(res, inv, ajustes, email)); err != nil {
			log.Printf("mail link de reserva: %v", err)
			out.Mail, out.MailError = MailError, "No se pudo mandar el mail. Copiá el link y mandalo por WhatsApp."
			detalle = "No se pudo mandar por mail a " + email
		} else {
			out.Mail = MailEnviado
			detalle = "Enviado por mail a " + email
		}
	}
	s.registrar(ctx, db, id, "Link para el huésped", detalle)
	writeJSON(w, http.StatusCreated, out)
}

func (s *Server) anularInvitacion(w http.ResponseWriter, r *http.Request, _ Config, db DB) {
	id, ok := idDe(w, r)
	if !ok {
		return
	}
	ctx := r.Context()
	inv, err := db.Invitacion(ctx, id)
	if errors.Is(err, errNoExiste) {
		writeJSON(w, http.StatusNotFound, apiError{"Ese link ya no existe."})
		return
	}
	if err != nil {
		errorDB(w, "anular link", err)
		return
	}
	if _, err := db.AnularInvitacion(ctx, id, s.now()); err != nil {
		errorDB(w, "anular link", err)
		return
	}
	s.registrar(ctx, db, inv.ReservaID, "Link anulado", "El huésped ya no puede usarlo")
	w.WriteHeader(http.StatusNoContent)
}

// verComprobante muestra el archivo que subió el huésped (solo con sesión).
func (s *Server) verComprobante(w http.ResponseWriter, r *http.Request, _ Config, db DB) {
	id, ok := idDe(w, r)
	if !ok {
		return
	}
	inv, err := db.Invitacion(r.Context(), id)
	if errors.Is(err, errNoExiste) || (err == nil && inv.Comprobante == "") {
		writeJSON(w, http.StatusNotFound, apiError{"No hay comprobante."})
		return
	}
	if err != nil {
		errorDB(w, "ver comprobante", err)
		return
	}
	s.mostrarArchivo(w, r, inv.Comprobante, fmt.Sprintf("comprobante-reserva-%d", inv.ReservaID))
}

// mostrarArchivo responde con un comprobante guardado (solo con sesión).
func (s *Server) mostrarArchivo(w http.ResponseWriter, r *http.Request, clave, nombre string) {
	archivos, err := s.archivos()
	if err != nil {
		writeJSON(w, http.StatusServiceUnavailable, apiError{"No se pueden leer los archivos ahora."})
		return
	}
	datos, tipo, err := archivos.Leer(r.Context(), clave)
	if err != nil {
		log.Printf("leer comprobante: %v", err)
		writeJSON(w, http.StatusNotFound, apiError{"No se encontró el archivo."})
		return
	}
	h := w.Header()
	h.Set("Content-Type", tipo)
	h.Set("Content-Disposition", fmt.Sprintf(`inline; filename="%s%s"`, nombre, extension(tipo)))
	h.Set("Cache-Control", "private, no-store")
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("X-Robots-Tag", "noindex, nofollow")
	_, _ = w.Write(datos)
}

// guardarComprobante lee el archivo del cuerpo (foto o PDF), revisa qué es y
// lo guarda en la carpeta de la reserva. Si algo falla, ya respondió.
func (s *Server) guardarComprobante(w http.ResponseWriter, r *http.Request, reservaID int64) (string, string, bool) {
	archivos, err := s.archivos()
	if err != nil {
		writeJSON(w, http.StatusServiceUnavailable, apiError{"Ahora no se pueden subir archivos. Mandanos el comprobante por WhatsApp."})
		return "", "", false
	}
	datos, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxComprobante))
	if err != nil {
		writeJSON(w, http.StatusRequestEntityTooLarge, apiError{"El archivo es muy grande (máximo 10 MB). Probá con una captura de pantalla."})
		return "", "", false
	}
	tipo := tipoComprobante(datos)
	if tipo == "" {
		writeJSON(w, http.StatusUnsupportedMediaType, apiError{"Subí una foto (JPG o PNG) o un PDF."})
		return "", "", false
	}
	sufijo := make([]byte, 4)
	_, _ = rand.Read(sufijo)
	clave := fmt.Sprintf("comprobantes/reserva-%d/%s-%s%s", reservaID, s.now().UTC().Format("20060102-150405"), hex.EncodeToString(sufijo), extension(tipo))
	if err := archivos.Guardar(r.Context(), clave, tipo, datos); err != nil {
		log.Printf("guardar comprobante: %v", err)
		writeJSON(w, http.StatusServiceUnavailable, apiError{"No pudimos guardar el archivo. Probá de nuevo o mandalo por WhatsApp."})
		return "", "", false
	}
	return clave, tipo, true
}

func (s *Server) archivos() (Archivos, error) {
	if s.Archivos == nil {
		return nil, errors.New("sin almacenamiento de archivos")
	}
	return s.Archivos()
}

// ---------------------------------------------------------------------------
// Página del huésped

// VistaInvitacion es lo que ve el huésped al abrir su link.
type VistaInvitacion struct {
	Nombre          string        `json:"nombre"`
	Email           string        `json:"email"`
	Telefono        string        `json:"telefono"`
	DNI             string        `json:"dni"`
	Nacionalidad    string        `json:"nacionalidad"`
	TipoDoc         string        `json:"tipoDoc"`
	Sexo            string        `json:"sexo"`
	Verificado      bool          `json:"verificado"` // el nombre salió del padrón
	Nacimiento      string        `json:"nacimiento,omitempty"`
	Padron          bool          `json:"padron"`     // se puede buscar el nombre por DNI
	Patente         string        `json:"patente"`
	Llegada         string        `json:"llegada"`
	Salida          string        `json:"salida"`
	Noches          int           `json:"noches"`
	Personas        int           `json:"personas"`
	Precio          int64         `json:"precio"`
	Sena            int64         `json:"sena"`
	Cobrado         int64         `json:"cobrado"`
	HoraEntrada     string        `json:"horaEntrada"`
	HoraSalida      string        `json:"horaSalida"`
	Estado          string        `json:"estado"` // pendiente | confirmada
	AlCompletar     string        `json:"alCompletar"`
	Secciones       []string      `json:"secciones"`
	Pago            *DatosPago    `json:"pago,omitempty"`
	Normas          []string      `json:"normas,omitempty"`
	Acompanantes    []Acompanante `json:"acompanantes"`
	HoraLlegada     string        `json:"horaLlegada"`
	Comentarios     string        `json:"comentarios"`
	NormasAceptadas bool          `json:"normasAceptadas"`
	Completada      string        `json:"completada,omitempty"`
	Comprobante     string        `json:"comprobante,omitempty"` // cuándo lo subió
	Aviso           string        `json:"aviso,omitempty"`       // resultado de lo último que hizo
}

// DatosPago es a dónde transferir la seña.
type DatosPago struct {
	Alias   string `json:"alias,omitempty"`
	CBU     string `json:"cbu,omitempty"`
	Titular string `json:"titular,omitempty"`
	Banco   string `json:"banco,omitempty"`
}

// RespuestaHuesped es lo que manda el huésped desde su link.
type RespuestaHuesped struct {
	Nombre       string        `json:"nombre"`
	DNI          string        `json:"dni"`
	Nacionalidad string        `json:"nacionalidad"`
	TipoDoc      string        `json:"tipoDoc"`
	Sexo         string        `json:"sexo"`
	Telefono     string        `json:"telefono"`
	Email        string        `json:"email"`
	Patente      string        `json:"patente"`
	HoraLlegada  string        `json:"horaLlegada"`
	Comentarios  string        `json:"comentarios"`
	Acompanantes []Acompanante `json:"acompanantes"`
	AceptaNormas bool          `json:"aceptaNormas"`
}

var dniRe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9 .-]{4,18}[A-Za-z0-9]$`)

// limpiar revisa los datos de contacto y cuántas personas vienen. Los
// documentos y los nombres se revisan después, con el padrón (completarPersonas).
func (in *RespuestaHuesped) limpiar(inv Invitacion, res Reserva) string {
	in.Telefono = strings.TrimSpace(in.Telefono)
	in.Email = strings.ToLower(strings.TrimSpace(in.Email))
	in.Patente = strings.ToUpper(strings.TrimSpace(in.Patente))
	in.HoraLlegada = strings.TrimSpace(in.HoraLlegada)
	in.Comentarios = strings.TrimSpace(in.Comentarios)
	digitosTel := 0
	for _, c := range in.Telefono {
		if c >= '0' && c <= '9' {
			digitosTel++
		}
	}
	switch {
	case digitosTel < 8 || utf8.RuneCountInString(in.Telefono) > 40:
		return "Revisá tu teléfono: poné el código de área."
	case !emailRe.MatchString(in.Email) || utf8.RuneCountInString(in.Email) > 120:
		return "Revisá tu mail: no parece válido."
	case utf8.RuneCountInString(in.Patente) > 12:
		return "La patente es demasiado larga."
	case in.HoraLlegada != "" && !horaRe.MatchString(in.HoraLlegada):
		return "Revisá la hora de llegada (por ejemplo, 15:30)."
	case utf8.RuneCountInString(in.Comentarios) > 1000:
		return "Los comentarios son demasiado largos (máximo 1000 caracteres)."
	case inv.Tiene(SeccionNormas) && !in.AceptaNormas:
		return "Para seguir, leé y aceptá las normas de la casa."
	}
	if !inv.Tiene(SeccionAcompanantes) {
		in.Acompanantes = nil
		return ""
	}
	// Quién no vino lo marca solo el panel, nunca el link
	for n := range in.Acompanantes {
		in.Acompanantes[n].NoVino = false
	}
	esperados := res.Personas - 1
	if res.Personas == 0 && len(in.Acompanantes) <= maxPersonas-1 {
		esperados = len(in.Acompanantes)
	}
	if len(in.Acompanantes) != esperados {
		return fmt.Sprintf("Completá los datos de las %d personas que vienen con vos.", max(esperados, 0))
	}
	return ""
}

// personas: el titular primero y después quienes vienen con él.
func (in *RespuestaHuesped) personas() []*Acompanante {
	titular := &Acompanante{Nombre: in.Nombre, DNI: in.DNI, Nacionalidad: in.Nacionalidad, TipoDoc: in.TipoDoc, Sexo: in.Sexo}
	ps := []*Acompanante{titular}
	for n := range in.Acompanantes {
		ps = append(ps, &in.Acompanantes[n])
	}
	return ps
}

func quienEnElLink(n int) string {
	if n == 0 {
		return "la persona 1 (vos)"
	}
	return fmt.Sprintf("la persona %d", n+1)
}

// invitacionPublica atiende /api/invitacion/{token}: GET para ver, POST para completar.
func (s *Server) invitacionPublica(w http.ResponseWriter, r *http.Request) {
	cfg := s.Config()
	if !s.cabecerasPublicas(w, r, cfg, "GET, POST, OPTIONS") {
		return
	}
	db, err := s.DB()
	if err != nil {
		errorDB(w, "link de reserva", err)
		return
	}
	ctx := r.Context()
	inv, res, ok := s.cargarInvitacion(w, r, db)
	if !ok {
		return
	}
	ajustes, err := db.Ajustes(ctx)
	if err != nil {
		errorDB(w, "link de reserva", err)
		return
	}
	switch r.Method {
	case http.MethodGet, http.MethodHead:
		s.responderVista(w, ctx, db, inv, res, ajustes, "")
		return
	case http.MethodPost:
	default:
		writeJSON(w, http.StatusMethodNotAllowed, apiError{"Método no permitido."})
		return
	}
	// Cada envío manda mails: se frena si se repite demasiado
	if !s.usarLimites(w, ctx, db,
		limite{fmt.Sprintf("envio:%d", inv.ID), maxEnviosPorLink, time.Hour},
		limite{"envio-ip:" + ipDe(r), maxEnviosPorIP, time.Hour}) {
		return
	}

	var in RespuestaHuesped
	if !leerJSON(w, r, &in) {
		return
	}
	if msg := in.limpiar(inv, res); msg != "" {
		writeJSON(w, http.StatusBadRequest, apiError{msg})
		return
	}
	// El nombre de cada argentino sale del padrón de ARCA
	ps := in.personas()
	if msg := s.completarPersonas(ctx, cfg, db, ps, quienEnElLink); msg != "" {
		writeJSON(w, http.StatusBadRequest, apiError{msg})
		return
	}
	if msg := db.enOtraReserva(ctx, res, ps); msg != "" {
		writeJSON(w, http.StatusBadRequest, apiError{msg + " Si es un error, escribinos por WhatsApp al " + whatsappDueno + "."})
		return
	}
	titular := ps[0]

	now := s.now()
	// Una persona, una ficha: si ya vino antes (o vino de acompañante y tiene
	// ficha), sus datos nuevos se suman a esa ficha
	h := Huesped{Nombre: titular.Nombre, Email: in.Email, Telefono: in.Telefono, DNI: titular.DNI, Patente: in.Patente,
		Nacionalidad: titular.Nacionalidad, TipoDoc: titular.TipoDoc, Sexo: titular.Sexo, Verificado: titular.Verificado,
		Nacimiento: titular.Nacimiento}
	if _, err := db.guardarFicha(ctx, res.Huesped, h, false, res.ID, now); err != nil {
		errorDB(w, "link de reserva", err)
		return
	}
	if inv.Tiene(SeccionAcompanantes) {
		if err := db.GuardarAcompanantes(ctx, res.ID, in.Acompanantes); err != nil {
			errorDB(w, "link de reserva", err)
			return
		}
	}
	primera := inv.Completada == ""
	momento := now.UTC().Format(time.RFC3339)
	if primera {
		inv.Completada = momento
	}
	inv.Actualizada = momento
	inv.HoraLlegada = in.HoraLlegada
	inv.Comentarios = in.Comentarios
	if inv.Tiene(SeccionNormas) && inv.NormasAceptadas == "" {
		inv.NormasAceptadas = momento
	}
	if err := db.GuardarRespuesta(ctx, inv); err != nil {
		errorDB(w, "link de reserva", err)
		return
	}
	if primera {
		s.registrar(ctx, db, res.ID, "Datos del huésped", "Completó el link")
	} else {
		s.registrar(ctx, db, res.ID, "Datos del huésped", "Actualizó sus datos")
	}

	// ¿Se confirma sola?
	confirmada := false
	var choques []Choque
	if inv.AlCompletar == AlCompletarConfirmar && res.Estado == EstadoPendiente {
		choques, err = s.choquesDe(ctx, cfg, db, res)
		if err != nil {
			log.Printf("link de reserva, choques: %v", err)
		} else if len(choques) == 0 {
			if err := db.CambiarEstado(ctx, res.ID, EstadoConfirmada, now); err != nil {
				log.Printf("link de reserva, confirmar: %v", err)
			} else {
				confirmada = true
				s.registrar(ctx, db, res.ID, "Confirmada", "Se confirmó sola al completar el link")
			}
		}
	}

	final, err := db.Reserva(ctx, res.ID)
	if err != nil {
		final = res
	}
	acomp, _ := db.Acompanantes(ctx, res.ID)
	aviso := "Listo, recibimos tus datos."
	switch {
	case confirmada:
		aviso = "Listo, tu reserva quedó confirmada."
	case !primera:
		aviso = "Listo, actualizamos tus datos."
	}
	// Al huésped le llega una copia de todo lo que completó (en la
	// confirmación, si la reserva se confirmó sola, para no mandarle dos mails)
	copia := mailDatosRecibidos(final, inv, acomp, primera, ajustes, cfg)
	if confirmada {
		copia = mailConfirmada(final, ajustes, cfg)
		copia.Bloques = append(copia.Bloques, bloquesDatos(final, inv, acomp)...)
	}
	if estadoMail, _ := s.avisarHuesped(ctx, cfg, db, final, copia); estadoMail == MailEnviado {
		aviso += " Te mandamos una copia de tus datos a " + final.Email() + "."
	}
	if err := s.enviar(ctx, cfg, mailDatosAlDueno(final, inv, acomp, primera, confirmada, choques, s, cfg)); err != nil {
		log.Printf("mail datos al dueño: %v", err)
	}
	s.responderVista(w, ctx, db, inv, final, ajustes, aviso)
}

// subirComprobante atiende POST /api/invitacion/{token}/comprobante. El cuerpo es
// el archivo tal cual (foto o PDF).
func (s *Server) subirComprobante(w http.ResponseWriter, r *http.Request) {
	cfg := s.Config()
	if !s.cabecerasPublicas(w, r, cfg, "POST, OPTIONS") {
		return
	}
	if r.Method != http.MethodPost {
		writeJSON(w, http.StatusMethodNotAllowed, apiError{"Método no permitido."})
		return
	}
	db, err := s.DB()
	if err != nil {
		errorDB(w, "comprobante", err)
		return
	}
	ctx := r.Context()
	inv, res, ok := s.cargarInvitacion(w, r, db)
	if !ok {
		return
	}
	if !inv.Tiene(SeccionComprobante) {
		writeJSON(w, http.StatusBadRequest, apiError{"Este link no pide comprobante."})
		return
	}
	if !s.usarLimites(w, ctx, db,
		limite{fmt.Sprintf("comprobante:%d", inv.ID), maxComprobantesPorHora, time.Hour},
		limite{fmt.Sprintf("comprobante-dia:%d", inv.ID), maxComprobantesPorDia, 24 * time.Hour},
		limite{"comprobante-ip:" + ipDe(r), maxComprobantesPorIP, time.Hour}) {
		return
	}
	clave, tipo, ok := s.guardarComprobante(w, r, res.ID)
	if !ok {
		return
	}
	now := s.now()
	if err := db.GuardarComprobante(ctx, inv.ID, clave, tipo, now); err != nil {
		errorDB(w, "comprobante", err)
		return
	}
	inv.Comprobante, inv.ComprobanteTipo, inv.ComprobanteSubido = clave, tipo, now.UTC().Format(time.RFC3339)
	s.registrar(ctx, db, res.ID, "Comprobante subido", "El huésped subió el comprobante de pago")
	if err := s.enviar(ctx, cfg, mailComprobanteAlDueno(res, s, cfg)); err != nil {
		log.Printf("mail comprobante: %v", err)
	}
	ajustes, _ := db.Ajustes(ctx)
	s.responderVista(w, ctx, db, inv, res, ajustes, "Listo, recibimos el comprobante. Te avisamos cuando lo revisemos.")
}

// cabecerasPublicas pone las cabeceras de las rutas que usa la página del
// huésped. Devuelve false si ya respondió (OPTIONS).
func (s *Server) cabecerasPublicas(w http.ResponseWriter, r *http.Request, cfg Config, metodos string) bool {
	h := w.Header()
	h.Set("Cache-Control", "no-store")
	h.Set("X-Robots-Tag", "noindex, nofollow")
	h.Set("Referrer-Policy", "no-referrer")
	h.Add("Vary", "Origin")
	if origin := r.Header.Get("Origin"); origin != "" && slices.Contains(cfg.AllowedOrigins, origin) {
		h.Set("Access-Control-Allow-Origin", origin)
		h.Set("Access-Control-Allow-Methods", metodos)
		h.Set("Access-Control-Allow-Headers", "Content-Type")
		h.Set("Access-Control-Max-Age", "86400")
	}
	if r.Method == http.MethodOptions {
		w.WriteHeader(http.StatusNoContent)
		return false
	}
	return true
}

// cargarInvitacion busca el link y revisa que siga activo. Si no, responde.
func (s *Server) cargarInvitacion(w http.ResponseWriter, r *http.Request, db DB) (Invitacion, Reserva, bool) {
	const pedirOtro = " Escribinos por WhatsApp al " + whatsappDueno + " y te mandamos uno nuevo."
	ctx := r.Context()
	token := r.PathValue("token")
	// Quien prueba links al azar queda frenado una hora
	malos := "link-malo:" + ipDe(r)
	if !s.dentroDelLimite(w, ctx, db, limite{malos, maxLinksMalos, time.Hour}) {
		return Invitacion{}, Reserva{}, false
	}
	invalido := func() {
		if err := db.AnotarUso(ctx, malos, s.now()); err != nil {
			log.Printf("límites: %v", err)
		}
		writeJSON(w, http.StatusNotFound, apiError{"Este link no es válido. Revisá que esté completo." + pedirOtro})
	}
	if !tokenRe.MatchString(token) {
		invalido()
		return Invitacion{}, Reserva{}, false
	}
	inv, err := db.InvitacionPorToken(ctx, token)
	if errors.Is(err, errNoExiste) {
		invalido()
		return inv, Reserva{}, false
	}
	if err != nil {
		errorDB(w, "link de reserva", err)
		return inv, Reserva{}, false
	}
	res, err := db.Reserva(ctx, inv.ReservaID)
	switch {
	case errors.Is(err, errNoExiste) || inv.Anulada != "":
		writeJSON(w, http.StatusGone, apiError{"Este link ya no está activo." + pedirOtro})
	case err != nil:
		errorDB(w, "link de reserva", err)
	case res.Estado == EstadoCancelada:
		writeJSON(w, http.StatusGone, apiError{"Esta reserva fue cancelada. Si es un error, escribinos por WhatsApp al " + whatsappDueno + "."})
	case s.hoy() > res.Llegada:
		writeJSON(w, http.StatusGone, apiError{"Este link venció el día de llegada. Si necesitás algo, escribinos por WhatsApp al " + whatsappDueno + "."})
	default:
		return inv, res, true
	}
	return inv, res, false
}

func (s *Server) responderVista(w http.ResponseWriter, ctx context.Context, db DB, inv Invitacion, res Reserva, a Ajustes, aviso string) {
	v := VistaInvitacion{
		Llegada: res.Llegada, Salida: res.Salida, Noches: res.Noches(), Personas: res.Personas,
		Precio: res.Precio, Sena: inv.Sena, Cobrado: res.Cobrado, HoraEntrada: a.HoraEntrada, HoraSalida: a.HoraSalida,
		Estado: res.Estado, AlCompletar: inv.AlCompletar, Secciones: inv.Secciones,
		HoraLlegada: inv.HoraLlegada, Comentarios: inv.Comentarios, NormasAceptadas: inv.NormasAceptadas != "",
		Completada: inv.Completada, Comprobante: inv.ComprobanteSubido, Aviso: aviso, Acompanantes: []Acompanante{},
	}
	if h := res.Huesped; h != nil {
		v.Nombre, v.Email, v.Telefono, v.DNI, v.Patente = h.Nombre, h.Email, h.Telefono, h.DNI, h.Patente
		v.Nacionalidad, v.TipoDoc, v.Sexo, v.Verificado = h.Nacionalidad, h.TipoDoc, h.Sexo, h.Verificado != ""
		v.Nacimiento = h.Nacimiento
	}
	v.Padron = s.Config().PadronActivo()
	if inv.Tiene(SeccionPago) {
		v.Pago = &DatosPago{Alias: a.PagoAlias, CBU: a.PagoCBU, Titular: a.PagoTitular, Banco: a.PagoBanco}
	}
	if inv.Tiene(SeccionNormas) {
		v.Normas = lineas(a.Normas)
	}
	if inv.Tiene(SeccionAcompanantes) {
		if acomp, err := db.Acompanantes(ctx, res.ID); err == nil {
			v.Acompanantes = acomp
		}
	}
	writeJSON(w, http.StatusOK, v)
}

func lineas(s string) []string {
	var out []string
	for _, l := range strings.Split(s, "\n") {
		if l = strings.TrimSpace(l); l != "" {
			out = append(out, l)
		}
	}
	return out
}

// tipoComprobante mira los primeros bytes del archivo (no lo que dice el navegador).
func tipoComprobante(datos []byte) string {
	if len(datos) >= 12 {
		switch string(datos[4:12]) {
		case "ftypheic", "ftypheix", "ftyphevc", "ftypmif1":
			return "image/heic"
		}
	}
	switch t := http.DetectContentType(datos); t {
	case "image/jpeg", "image/png", "image/webp", "application/pdf":
		return t
	}
	return ""
}

func extension(tipo string) string {
	switch tipo {
	case "image/jpeg":
		return ".jpg"
	case "image/png":
		return ".png"
	case "image/webp":
		return ".webp"
	case "image/heic":
		return ".heic"
	case "application/pdf":
		return ".pdf"
	}
	return ""
}

// ---------------------------------------------------------------------------
// Textos y mails

// pasosInvitacion dice qué tiene que hacer el huésped, según lo que pide el link.
func pasosInvitacion(inv Invitacion, a Ajustes) []string {
	var pasos []string
	datos := "Poné tu DNI, teléfono y mail"
	if inv.Tiene(SeccionAcompanantes) {
		datos = "Poné tu DNI y el de cada persona que viene con vos (el nombre lo completamos solos), tu teléfono y tu mail"
	}
	pasos = append(pasos, datos+".")
	if inv.Tiene(SeccionPago) {
		paso := "Transferí la seña"
		if inv.Sena > 0 {
			paso += " de " + pesos(inv.Sena)
		}
		pasos = append(pasos, paso+". Los datos para transferir están en el link.")
	}
	if inv.Tiene(SeccionComprobante) {
		pasos = append(pasos, "Subí el comprobante de la transferencia en el mismo link.")
	}
	if inv.Tiene(SeccionNormas) {
		pasos = append(pasos, "Leé y aceptá las normas de la casa.")
	}
	for n := range pasos {
		pasos[n] = fmt.Sprintf("%d. %s", n+1, pasos[n])
	}
	return pasos
}

func proximoPaso(inv Invitacion) string {
	switch {
	case inv.AlCompletar == AlCompletarConfirmar:
		return "Apenas envíes tus datos, la reserva queda confirmada y te llega un mail con todo."
	case inv.Tiene(SeccionPago):
		return "Cuando recibamos la seña te confirmamos la reserva por mail."
	default:
		return "Cuando revisemos tus datos te confirmamos la reserva por mail."
	}
}

// textoInvitacion es el mensaje para mandar el link por WhatsApp.
func textoInvitacion(r Reserva, inv Invitacion, a Ajustes) string {
	var b strings.Builder
	saludo := "Hola"
	if n := primerNombre(r); n != "" && r.Huesped != nil {
		saludo += " " + n
	}
	fmt.Fprintf(&b, "%s! Para dejar lista tu reserva en Magatia del %s al %s, completá tus datos en este link:\n%s\n\n",
		saludo, fechaSinAnio(r.Llegada), fechaSinAnio(r.Salida), inv.Link)
	b.WriteString("Te pide:\n")
	for _, p := range pasosInvitacion(inv, a) {
		b.WriteString(p + "\n")
	}
	b.WriteString("\n" + proximoPaso(inv) + " El link es personal y vence el día de llegada.")
	return b.String()
}

// fechaSinAnio: "viernes 10 de enero".
func fechaSinAnio(fecha string) string {
	t, err := time.Parse(dateLayout, fecha)
	if err != nil {
		return fecha
	}
	return fmt.Sprintf("%s %d de %s", diasSemana[t.Weekday()], t.Day(), mesesLargos[t.Month()-1])
}

func filasInvitacion(r Reserva, inv Invitacion) []FilaMail {
	filas := []FilaMail{{Etiqueta: "Noches", Valor: fmt.Sprint(r.Noches())}}
	if r.Precio > 0 {
		filas = append(filas, FilaMail{Etiqueta: "Total", Valor: pesos(r.Precio)})
	}
	if inv.Tiene(SeccionPago) && inv.Sena > 0 {
		filas = append(filas, FilaMail{Etiqueta: "Seña", Valor: pesos(inv.Sena), Destacar: true})
	}
	return filas
}

func mailInvitacion(r Reserva, inv Invitacion, a Ajustes, para string) Mensaje {
	m := Mensaje{Para: []string{para}, ResponderA: mailContacto, Etiqueta: "link-reserva"}
	m.Asunto = "Completá los datos de tu reserva en Magatia"
	m.Preheader = fmt.Sprintf("Del %s al %s. Te lleva unos minutos.", fechaCorta(r.Llegada), fechaCorta(r.Salida))
	m.Titulo = "Completá los datos de tu reserva"
	saludo := "Hola"
	if n := primerNombre(r); n != "" && r.Huesped != nil {
		saludo += " " + n
	}
	m.Intro = []string{saludo + ", para dejar lista tu estadía en Magatia necesitamos algunos datos. Te lleva unos minutos."}
	m.Estadia = estadiaDe(r, a)
	m.Filas = filasInvitacion(r, inv)
	m.Bloques = []BloqueMail{{Titulo: "Qué tenés que hacer", Lineas: pasosInvitacion(inv, a)}}
	m.Cierre = []string{proximoPaso(inv), "El link es personal y vence el día de llegada.", cierreContacto}
	m.Botones = []BotonMail{{Texto: "Completar mis datos", Href: templateURL(inv.Link)}}
	return m
}

func templateURL(s string) template.URL { return template.URL(s) }

func lineasPago(a Ajustes, sena int64) []string {
	var l []string
	if sena > 0 {
		l = append(l, "Seña: "+pesos(sena))
	}
	if a.PagoAlias != "" {
		l = append(l, "Alias: "+a.PagoAlias)
	}
	if a.PagoCBU != "" {
		l = append(l, "CBU/CVU: "+a.PagoCBU)
	}
	if a.PagoTitular != "" {
		l = append(l, "Titular: "+a.PagoTitular)
	}
	if a.PagoBanco != "" {
		l = append(l, "Banco: "+a.PagoBanco)
	}
	return l
}

// bloquesDatos es la copia de lo que completó el huésped.
func bloquesDatos(r Reserva, inv Invitacion, acomp []Acompanante) []BloqueMail {
	h := Huesped{}
	if r.Huesped != nil {
		h = *r.Huesped
	}
	datos := []string{"Nombre: " + h.Nombre, "Documento: " + documentoTexto(h.Nacionalidad, h.TipoDoc, h.DNI)}
	if h.Nacimiento != "" {
		datos = append(datos, "Fecha de nacimiento: "+fechaNacimiento(h.Nacimiento))
	}
	datos = append(datos, "Teléfono: "+h.Telefono, "Mail: "+h.Email)
	if h.Patente != "" {
		datos = append(datos, "Patente: "+h.Patente)
	}
	if inv.HoraLlegada != "" {
		datos = append(datos, "Hora estimada de llegada: "+inv.HoraLlegada)
	}
	bloques := []BloqueMail{{Titulo: "Tus datos", Lineas: datos}}
	if len(acomp) > 0 {
		l := make([]string, len(acomp))
		for n, a := range acomp {
			l[n] = a.texto()
		}
		bloques = append(bloques, BloqueMail{Titulo: "Quiénes vienen con vos", Lineas: l})
	}
	if inv.Comentarios != "" {
		bloques = append(bloques, BloqueMail{Titulo: "Tus comentarios", Lineas: strings.Split(inv.Comentarios, "\n")})
	}
	if inv.NormasAceptadas != "" {
		bloques = append(bloques, BloqueMail{Titulo: "Normas de la casa", Lineas: []string{"Las aceptaste al enviar tus datos."}})
	}
	return bloques
}

// mailDatosRecibidos le manda al huésped la copia de lo que completó.
func mailDatosRecibidos(r Reserva, inv Invitacion, acomp []Acompanante, primera bool, a Ajustes, cfg Config) Mensaje {
	m := paraHuesped(r, cfg, "datos-recibidos")
	m.Asunto = "Recibimos tus datos para la reserva en Magatia"
	m.Titulo = "Recibimos tus datos"
	m.Intro = []string{fmt.Sprintf("Gracias %s, ya tenemos tus datos para la estadía. Te dejamos una copia de lo que completaste.", primerNombre(r))}
	if !primera {
		m.Asunto = "Actualizamos tus datos para la reserva en Magatia"
		m.Titulo = "Actualizamos tus datos"
		m.Intro = []string{fmt.Sprintf("Hola %s, guardamos los cambios. Así quedaron tus datos:", primerNombre(r))}
	}
	m.Preheader = fmt.Sprintf("Del %s al %s", fechaCorta(r.Llegada), fechaCorta(r.Salida))
	m.Estadia = estadiaDe(r, a)
	m.Filas = filasInvitacion(r, inv)
	m.Bloques = bloquesDatos(r, inv, acomp)
	if r.Estado != EstadoConfirmada && inv.Tiene(SeccionPago) && inv.ComprobanteSubido == "" {
		lineas := lineasPago(a, inv.Sena)
		if inv.Tiene(SeccionComprobante) {
			lineas = append(lineas, "Cuando transfieras, subí el comprobante en el mismo link.")
		}
		m.Bloques = append(m.Bloques, BloqueMail{Titulo: "Para confirmar tu reserva", Lineas: lineas})
	}
	m.Cierre = []string{cierreContacto}
	if r.Estado != EstadoConfirmada {
		m.Cierre = []string{proximoPaso(inv), cierreContacto}
	}
	m.Botones = []BotonMail{{Texto: "Ver o corregir mis datos", Href: templateURL(inv.Link)}}
	return m
}

func mailDatosAlDueno(r Reserva, inv Invitacion, acomp []Acompanante, primera, confirmada bool, choques []Choque, s *Server, cfg Config) Mensaje {
	m := paraDueno(cfg, "datos-huesped")
	accion := "completó sus datos"
	if !primera {
		accion = "actualizó sus datos"
	}
	m.Asunto = fmt.Sprintf("%s %s (%s)", r.Nombre(), accion, fechaCorta(r.Llegada))
	m.Titulo = r.Nombre() + " " + accion
	switch {
	case confirmada:
		m.Intro = []string{"La reserva se confirmó sola y al huésped le llegó el mail de confirmación."}
	case len(choques) > 0:
		nombres := make([]string, len(choques))
		for n, c := range choques {
			nombres[n] = fmt.Sprintf("%s (%s al %s)", c.Nombre, fechaCorta(c.Llegada), fechaCorta(c.Salida))
		}
		m.Intro = []string{"Ojo: la reserva no se confirmó sola porque se pisa con " + strings.Join(nombres, ", ") + ". Revisala en el panel."}
	case r.Estado == EstadoPendiente:
		m.Intro = []string{"La reserva sigue pendiente: confirmala desde el panel cuando corresponda."}
	}
	h := Huesped{}
	if r.Huesped != nil {
		h = *r.Huesped
	}
	m.Filas = []FilaMail{
		{Etiqueta: "Estadía", Valor: fmt.Sprintf("%s al %s", fechaCorta(r.Llegada), fechaCorta(r.Salida))},
		{Etiqueta: "Documento", Valor: documentoTexto(h.Nacionalidad, h.TipoDoc, h.DNI)},
	}
	if h.Nacimiento != "" {
		m.Filas = append(m.Filas, FilaMail{Etiqueta: "Fecha de nacimiento", Valor: fechaNacimiento(h.Nacimiento)})
	}
	m.Filas = append(m.Filas, FilaMail{Etiqueta: "Teléfono", Valor: h.Telefono}, FilaMail{Etiqueta: "Mail", Valor: h.Email})
	if h.Patente != "" {
		m.Filas = append(m.Filas, FilaMail{Etiqueta: "Patente", Valor: h.Patente})
	}
	if inv.HoraLlegada != "" {
		m.Filas = append(m.Filas, FilaMail{Etiqueta: "Llega a las", Valor: inv.HoraLlegada})
	}
	if len(acomp) > 0 {
		l := make([]string, len(acomp))
		for n, a := range acomp {
			l[n] = a.texto()
		}
		m.Bloques = append(m.Bloques, BloqueMail{Titulo: "Acompañantes", Lineas: l})
	}
	if inv.Comentarios != "" {
		m.Bloques = append(m.Bloques, BloqueMail{Titulo: "Comentarios", Lineas: strings.Split(inv.Comentarios, "\n")})
	}
	m.Botones = []BotonMail{{Texto: "Ver la reserva", Href: s.linkPanel(cfg, fmt.Sprintf("reserva-%d", r.ID))}}
	return m
}

func mailComprobanteAlDueno(r Reserva, s *Server, cfg Config) Mensaje {
	m := paraDueno(cfg, "comprobante")
	m.Asunto = fmt.Sprintf("%s subió el comprobante (%s)", r.Nombre(), fechaCorta(r.Llegada))
	m.Titulo = r.Nombre() + " subió el comprobante"
	m.Intro = []string{"Revisalo en el panel y, si está todo bien, registrá el pago y confirmá la reserva."}
	m.Botones = []BotonMail{{Texto: "Ver la reserva", Href: s.linkPanel(cfg, fmt.Sprintf("reserva-%d", r.ID))}}
	return m
}
