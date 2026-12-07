// Package reservas junta las reservas de Airbnb con las directas que se
// cargan en el panel (/api/admin/), muestra la disponibilidad en la web,
// le pasa a Airbnb las reservas directas y manda los mails a los huéspedes.
package reservas

import (
	"crypto/subtle"
	"embed"
	"encoding/json"
	"log"
	"net"
	"net/http"
	"net/url"
	"path"
	"slices"
	"strings"
	"sync"
	"time"
)

// Argentina no tiene horario de verano: UTC-3 fijo (WebAssembly no trae la base de zonas).
var argentina = time.FixedZone("ART", -3*60*60)

const (
	maxBody         = 32 << 10
	maxNoches       = 120
	horizonteMeses  = 24
	sitioPorDefecto = "https://www.magatia.com.ar"
)

// Config sale de las variables y los secretos del Worker.
type Config struct {
	AirbnbICalURL  string   // secreto AIRBNB_ICAL_URL: link de exportación del calendario de Airbnb
	AdminPassword  string   // secreto ADMIN_PASSWORD: contraseña del panel
	ExportToken    string   // secreto EXPORT_TOKEN: parte secreta del link que importa Airbnb
	ResendAPIKey   string   // secreto RESEND_API_KEY
	AllowedOrigins []string // ALLOWED_ORIGINS: sitios que pueden leer la disponibilidad
	MailTo         []string // MAIL_TO: el dueño (consultas, resumen del día y avisos)
	MailFrom       string   // MAIL_FROM
	MailFromName   string   // MAIL_FROM_NAME
	SiteURL        string   // SITE_URL: para los links de los mails
	AdminHost      string   // ADMIN_HOST: dominio propio del panel (panel.magatia.com.ar)
	// Padrón de ARCA para sacar el nombre del DNI (ver arca.go)
	ArcaCUIT         string // ARCA_CUIT: CUIT dueña del certificado
	ArcaCert         string // secreto ARCA_CERT: certificado (PEM)
	ArcaKey          string // secreto ARCA_KEY: clave privada (PEM)
	ArcaHomologacion bool   // ARCA_ENTORNO=homologacion: servidores de prueba de ARCA
}

// PadronActivo dice si está todo lo necesario para consultar el padrón.
func (c Config) PadronActivo() bool {
	return c.ArcaCUIT != "" && c.ArcaCert != "" && c.ArcaKey != ""
}

// PanelURL es la dirección del panel, para los links de los mails.
func (c Config) PanelURL() string {
	if c.AdminHost != "" {
		return "https://" + c.AdminHost + "/"
	}
	return c.SiteURL + "/api/admin/"
}

// ConfigFromEnv arma la configuración con una función tipo os.Getenv.
func ConfigFromEnv(getenv func(string) string) Config {
	site := strings.TrimRight(strings.TrimSpace(getenv("SITE_URL")), "/")
	if site == "" {
		site = sitioPorDefecto
	}
	return Config{
		AirbnbICalURL:    strings.TrimSpace(getenv("AIRBNB_ICAL_URL")),
		AdminPassword:    getenv("ADMIN_PASSWORD"),
		ExportToken:      strings.TrimSpace(getenv("EXPORT_TOKEN")),
		ResendAPIKey:     strings.TrimSpace(getenv("RESEND_API_KEY")),
		AllowedOrigins:   lista(getenv("ALLOWED_ORIGINS")),
		MailTo:           lista(getenv("MAIL_TO")),
		MailFrom:         strings.TrimSpace(getenv("MAIL_FROM")),
		MailFromName:     strings.TrimSpace(getenv("MAIL_FROM_NAME")),
		SiteURL:          site,
		AdminHost:        strings.ToLower(strings.TrimSpace(getenv("ADMIN_HOST"))),
		ArcaCUIT:         strings.NewReplacer("-", "", " ", "").Replace(strings.TrimSpace(getenv("ARCA_CUIT"))),
		ArcaCert:         strings.TrimSpace(getenv("ARCA_CERT")),
		ArcaKey:          strings.TrimSpace(getenv("ARCA_KEY")),
		ArcaHomologacion: strings.EqualFold(strings.TrimSpace(getenv("ARCA_ENTORNO")), "homologacion"),
	}
}

// Server atiende /api/disponibilidad, /api/calendario y /api/admin (el panel,
// que en producción se ve en su propio dominio: ver PorDominio).
type Server struct {
	Config    func() Config
	DB        func() (DB, error)
	HTTP      *http.Client
	Now       func() time.Time // opcional, para las pruebas
	ResendURL string           // opcional, para las pruebas
	ArcaURL   string           // opcional, para las pruebas (ARCA de mentira)
	// Archivos guarda los comprobantes que suben los huéspedes (R2)
	Archivos func() (Archivos, error)

	mu      sync.Mutex
	memoria *lecturaAirbnb
}

// Register agrega las rutas al mux.
func (s *Server) Register(mux *http.ServeMux) {
	mux.HandleFunc("/api/disponibilidad", s.disponibilidad)
	mux.HandleFunc("GET /api/calendario/{archivo}", s.exportarICal)

	// Link de reserva: la página del huésped (magatia.com.ar/reserva) usa estas rutas
	mux.HandleFunc("/api/invitacion/{token}", s.invitacionPublica)
	mux.HandleFunc("/api/invitacion/{token}/comprobante", s.subirComprobante)
	mux.HandleFunc("/api/invitacion/{token}/padron", s.padronPublico)

	// Panel: la página y sus archivos
	mux.HandleFunc("GET /api/admin", func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "/api/admin/", http.StatusMovedPermanently)
	})
	mux.HandleFunc("GET /api/admin/{$}", s.archivoPanel("index.html"))
	for _, f := range []string{"panel.js", "panel.css", "manifest.webmanifest", "sw.js", "icono-192.png", "icono-512.png",
		"logo.png", "figtree.woff2"} {
		mux.HandleFunc("GET /api/admin/"+f, s.archivoPanel(f))
	}

	// Panel: sesión
	mux.HandleFunc("POST /api/admin/ingresar", s.ingresar)
	mux.HandleFunc("POST /api/admin/salir", s.salir)

	// Panel: datos (todo con sesión)
	mux.HandleFunc("GET /api/admin/resumen", s.conSesion(s.resumenPanel))
	mux.HandleFunc("GET /api/admin/reservas", s.conSesion(s.listarReservas))
	mux.HandleFunc("POST /api/admin/reservas", s.conSesion(s.crearReserva))
	mux.HandleFunc("GET /api/admin/reservas/{id}", s.conSesion(s.verReserva))
	mux.HandleFunc("PUT /api/admin/reservas/{id}", s.conSesion(s.editarReserva))
	mux.HandleFunc("DELETE /api/admin/reservas/{id}", s.conSesion(s.borrarReserva))
	mux.HandleFunc("POST /api/admin/reservas/{id}/pagos", s.conSesion(s.agregarPago))
	mux.HandleFunc("DELETE /api/admin/pagos/{id}", s.conSesion(s.borrarPago))
	mux.HandleFunc("POST /api/admin/pagos/{id}/comprobante", s.conSesion(s.subirComprobantePago))
	mux.HandleFunc("GET /api/admin/pagos/{id}/comprobante", s.conSesion(s.verComprobantePago))
	mux.HandleFunc("POST /api/admin/reservas/{id}/invitacion", s.conSesion(s.crearInvitacion))
	mux.HandleFunc("DELETE /api/admin/invitaciones/{id}", s.conSesion(s.anularInvitacion))
	mux.HandleFunc("GET /api/admin/invitaciones/{id}/comprobante", s.conSesion(s.verComprobante))
	mux.HandleFunc("PUT /api/admin/reservas/{id}/personas", s.conSesion(s.guardarPersonas))
	mux.HandleFunc("PUT /api/admin/reservas/{id}/asistencia", s.conSesion(s.marcarAsistencia))
	mux.HandleFunc("POST /api/admin/padron", s.conSesion(s.padronPanel))
	mux.HandleFunc("GET /api/admin/arca", s.conSesion(s.estadoARCA))
	mux.HandleFunc("GET /api/admin/personas", s.conSesion(s.listarPersonas))
	mux.HandleFunc("PUT /api/admin/personas", s.conSesion(s.editarPersona))
	mux.HandleFunc("GET /api/admin/expediente", s.conSesion(s.verExpediente))
	mux.HandleFunc("GET /api/admin/huespedes", s.conSesion(s.listarHuespedes))
	mux.HandleFunc("GET /api/admin/huespedes/{id}", s.conSesion(s.verHuesped))
	mux.HandleFunc("PUT /api/admin/huespedes/{id}", s.conSesion(s.editarHuesped))
	mux.HandleFunc("GET /api/admin/consultas", s.conSesion(s.listarConsultas))
	mux.HandleFunc("POST /api/admin/consultas/{id}/archivar", s.conSesion(s.archivarConsulta))
	mux.HandleFunc("GET /api/admin/historial", s.conSesion(s.verHistorial))
	mux.HandleFunc("GET /api/admin/estadisticas", s.conSesion(s.verEstadisticas))
	mux.HandleFunc("GET /api/admin/exportar.csv", s.conSesion(s.exportarCSV))
	mux.HandleFunc("PUT /api/admin/airbnb/{clave}", s.conSesion(s.guardarDatosAirbnb))
	mux.HandleFunc("GET /api/admin/ajustes", s.conSesion(s.verAjustes))
	mux.HandleFunc("PUT /api/admin/ajustes", s.conSesion(s.guardarAjustes))
}

// PorDominio pone el panel en su propio dominio (ADMIN_HOST): ahí "/" es el
// panel y no se atiende nada más. En el sitio público, /api/admin/ manda a ese
// dominio. En la compu (localhost) el panel sigue en /api/admin/.
func (s *Server) PorDominio(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		admin := s.Config().AdminHost
		host := strings.ToLower(r.Host)
		if h, _, err := net.SplitHostPort(host); err == nil {
			host = h
		}
		if admin == "" || esLocal(host) {
			next.ServeHTTP(w, r)
			return
		}
		if host == admin {
			// Todo lo de este dominio es el panel: "/x" se atiende como "/api/admin/x"
			r2 := new(http.Request)
			*r2 = *r
			u := *r.URL
			u.Path = "/api/admin" + r.URL.Path
			u.RawPath = ""
			r2.URL = &u
			next.ServeHTTP(w, r2)
			return
		}
		if resto, ok := strings.CutPrefix(r.URL.Path, "/api/admin"); ok && (resto == "" || resto[0] == '/') {
			if r.Method != http.MethodGet && r.Method != http.MethodHead {
				writeJSON(w, http.StatusNotFound, apiError{"El panel está en https://" + admin + "/"})
				return
			}
			destino := url.URL{Scheme: "https", Host: admin, Path: "/" + strings.TrimPrefix(resto, "/"), RawQuery: r.URL.RawQuery}
			http.Redirect(w, r, destino.String(), http.StatusMovedPermanently)
			return
		}
		next.ServeHTTP(w, r)
	})
}

func esLocal(host string) bool {
	return host == "localhost" || host == "127.0.0.1" || host == "::1" || strings.HasSuffix(host, ".localhost")
}

// ---------------------------------------------------------------------------
// Disponibilidad pública

// Disponibilidad es lo que recibe el calendario de la web. No lleva nombres.
type Disponibilidad struct {
	Ocupado      []Rango       `json:"ocupado"`
	Hoy          string        `json:"hoy"`
	MinimoNoches int           `json:"minimoNoches"`
	Reglas       []ReglaMinimo `json:"reglas"`
	Airbnb       string        `json:"estado"` // estado de la lectura del calendario externo
	Actualizado  string        `json:"actualizado,omitempty"`
}

func (s *Server) disponibilidad(w http.ResponseWriter, r *http.Request) {
	cfg := s.Config()
	h := w.Header()
	h.Add("Vary", "Origin")
	if origin := r.Header.Get("Origin"); origin != "" && slices.Contains(cfg.AllowedOrigins, origin) {
		h.Set("Access-Control-Allow-Origin", origin)
		h.Set("Access-Control-Allow-Methods", "GET, OPTIONS")
		h.Set("Access-Control-Max-Age", "86400")
	}
	switch r.Method {
	case http.MethodOptions:
		w.WriteHeader(http.StatusNoContent)
		return
	case http.MethodGet, http.MethodHead:
	default:
		h.Set("Allow", "GET, OPTIONS")
		writeJSON(w, http.StatusMethodNotAllowed, apiError{"Método no permitido."})
		return
	}
	// Se calcula en el momento: sin caché en el navegador ni en Cloudflare
	h.Set("Cache-Control", "no-store")

	db, err := s.DB()
	if err != nil {
		log.Printf("disponibilidad: %v", err)
		writeJSON(w, http.StatusServiceUnavailable, apiError{"No pudimos leer la disponibilidad."})
		return
	}
	ctx := r.Context()
	hoy := s.hoy()
	manuales, err := db.Reservas(ctx, hoy, false)
	if err != nil {
		log.Printf("disponibilidad: %v", err)
		writeJSON(w, http.StatusServiceUnavailable, apiError{"No pudimos leer la disponibilidad."})
		return
	}
	ajustes, err := db.Ajustes(ctx)
	if err != nil {
		log.Printf("disponibilidad, ajustes: %v", err)
	}
	ab := s.airbnb(ctx, cfg, db)

	todo := rangosDe(manuales)
	todo = append(todo, ab.Rangos...)
	limite := s.now().In(argentina).AddDate(0, horizonteMeses, 0).Format(dateLayout)
	ocupado := []Rango{}
	for _, rg := range Ocupado(todo, hoy) {
		if rg.Desde < limite {
			ocupado = append(ocupado, rg)
		}
	}

	res := Disponibilidad{Ocupado: ocupado, Hoy: hoy, MinimoNoches: max(ajustes.MinimoNoches, 1), Reglas: ajustes.Reglas, Airbnb: ab.Estado}
	if res.Reglas == nil {
		res.Reglas = []ReglaMinimo{}
	}
	if !ab.Cuando.IsZero() {
		res.Actualizado = ab.Cuando.UTC().Format(time.RFC3339)
	}
	writeJSON(w, http.StatusOK, res)
}

// rangosDe convierte las reservas que ocupan fechas en rangos.
func rangosDe(reservas []Reserva) []Rango {
	out := make([]Rango, 0, len(reservas))
	for _, m := range reservas {
		if m.Ocupa() {
			out = append(out, Rango{Desde: m.Llegada, Hasta: m.Salida, Origen: "manual", Detalle: m.Nombre()})
		}
	}
	return out
}

// ---------------------------------------------------------------------------
// Calendario para que Airbnb importe las reservas directas y los bloqueos

func (s *Server) exportarICal(w http.ResponseWriter, r *http.Request) {
	cfg := s.Config()
	token, ok := strings.CutSuffix(r.PathValue("archivo"), ".ics")
	if !ok || len(cfg.ExportToken) < 16 ||
		subtle.ConstantTimeCompare([]byte(token), []byte(cfg.ExportToken)) != 1 {
		writeJSON(w, http.StatusNotFound, apiError{"No encontrado."})
		return
	}
	db, err := s.DB()
	if err == nil {
		var reservas []Reserva
		if reservas, err = db.Reservas(r.Context(), s.hoy(), false); err == nil {
			w.Header().Set("Content-Type", "text/calendar; charset=utf-8")
			w.Header().Set("Cache-Control", "no-store")
			w.Header().Set("X-Robots-Tag", "noindex")
			_, _ = w.Write(WriteICal(reservas, s.now()))
			return
		}
	}
	log.Printf("exportar: %v", err)
	writeJSON(w, http.StatusServiceUnavailable, apiError{"No pudimos leer las reservas."})
}

// ---------------------------------------------------------------------------
// Archivos del panel

//go:embed panel
var panelFS embed.FS

var tiposPanel = map[string]string{
	".html":        "text/html; charset=utf-8",
	".js":          "text/javascript; charset=utf-8",
	".css":         "text/css; charset=utf-8",
	".webmanifest": "application/manifest+json",
	".png":         "image/png",
	".woff2":       "font/woff2",
}

func panelHeaders(w http.ResponseWriter) {
	h := w.Header()
	h.Set("Cache-Control", "no-store")
	h.Set("X-Robots-Tag", "noindex, nofollow")
	h.Set("X-Frame-Options", "DENY")
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Referrer-Policy", "no-referrer")
	// Siempre por HTTPS, y sin cámara, micrófono ni ubicación (el panel no los usa)
	h.Set("Strict-Transport-Security", "max-age=31536000")
	h.Set("Permissions-Policy", "camera=(), microphone=(), geolocation=(), payment=(), usb=()")
	h.Set("Content-Security-Policy",
		"default-src 'none'; script-src 'self'; style-src 'self' 'unsafe-inline'; img-src 'self' data: https://www.magatia.com.ar; font-src 'self'; "+
			"connect-src 'self'; manifest-src 'self'; worker-src 'self'; form-action 'self'; "+
			"frame-ancestors 'none'; base-uri 'none'")
}

func (s *Server) archivoPanel(nombre string) http.HandlerFunc {
	return func(w http.ResponseWriter, _ *http.Request) {
		data, err := panelFS.ReadFile("panel/" + nombre)
		if err != nil {
			http.NotFound(w, nil)
			return
		}
		panelHeaders(w)
		w.Header().Set("Content-Type", tiposPanel[path.Ext(nombre)])
		// Tipografías e imágenes no cambian: el navegador las guarda una semana
		if ext := path.Ext(nombre); ext == ".woff2" || ext == ".png" {
			w.Header().Set("Cache-Control", "public, max-age=604800")
		}
		_, _ = w.Write(data)
	}
}

// ---------------------------------------------------------------------------

type apiError struct {
	Error string `json:"error"`
}

func (s *Server) now() time.Time {
	if s.Now != nil {
		return s.Now()
	}
	return time.Now()
}

func (s *Server) hoy() string { return s.now().In(argentina).Format(dateLayout) }

func (s *Server) client() *http.Client {
	if s.HTTP != nil {
		return s.HTTP
	}
	return http.DefaultClient
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	// Que el navegador nunca lo tome por otra cosa (HTML, script)
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func lista(s string) []string {
	var out []string
	for _, p := range strings.Split(s, ",") {
		if p = strings.TrimSpace(p); p != "" {
			out = append(out, p)
		}
	}
	return out
}

// mismoOrigen evita que otro sitio use la sesión del panel (CSRF).
func mismoOrigen(r *http.Request) bool {
	if site := r.Header.Get("Sec-Fetch-Site"); site != "" && site != "same-origin" && site != "none" {
		return false
	}
	origin := r.Header.Get("Origin")
	if origin == "" {
		return true
	}
	u, err := url.Parse(origin)
	if err != nil {
		return false
	}
	host := r.Host
	if host == "" {
		host = r.URL.Host
	}
	return u.Host == host
}
