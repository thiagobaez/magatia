// Package contacto recibe las consultas del formulario de www.magatia.com.ar,
// valida el captcha de Cloudflare Turnstile y las envía por mail con Resend.
package contacto

import (
	"context"
	"encoding/json"
	"errors"
	"log"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"
)

const (
	defaultTurnstileURL = "https://challenges.cloudflare.com/turnstile/v0/siteverify"
	defaultResendURL    = "https://api.resend.com/emails"
	maxBodyBytes        = 64 << 10
	whatsappContacto    = "+54 9 3437 44-9165"
)

// Config sale de las variables de entorno y los secretos del Worker.
type Config struct {
	MailTo             []string // MAIL_TO: destinatarios, separados por coma
	MailFrom           string   // MAIL_FROM: remitente del dominio verificado en Resend
	MailFromName       string   // MAIL_FROM_NAME
	AllowedOrigins     []string // ALLOWED_ORIGINS
	TurnstileHostnames []string // TURNSTILE_HOSTNAMES (vacío: no se controla)
	ReturnURL          string   // RETURN_URL: a dónde volver sin JavaScript
	TurnstileSecret    string   // secreto TURNSTILE_SECRET_KEY
	ResendAPIKey       string   // secreto RESEND_API_KEY
}

// ConfigFromEnv arma la configuración con una función tipo os.Getenv.
func ConfigFromEnv(getenv func(string) string) Config {
	return Config{
		MailTo:             splitList(getenv("MAIL_TO")),
		MailFrom:           strings.TrimSpace(getenv("MAIL_FROM")),
		MailFromName:       strings.TrimSpace(getenv("MAIL_FROM_NAME")),
		AllowedOrigins:     splitList(getenv("ALLOWED_ORIGINS")),
		TurnstileHostnames: splitList(getenv("TURNSTILE_HOSTNAMES")),
		ReturnURL:          strings.TrimSpace(getenv("RETURN_URL")),
		TurnstileSecret:    strings.TrimSpace(getenv("TURNSTILE_SECRET_KEY")),
		ResendAPIKey:       strings.TrimSpace(getenv("RESEND_API_KEY")),
	}
}

// Server atiende POST /api/contacto.
type Server struct {
	Config func() Config
	HTTP   *http.Client

	// Guardar deja la consulta en el panel de reservas y devuelve el link para
	// abrirla. Es opcional: si falla, el mail se manda igual.
	Guardar func(ctx context.Context, c Consulta) (panelURL string, err error)

	// Opcionales, para las pruebas
	TurnstileURL string
	ResendURL    string
	Now          func() time.Time
}

// Response es lo que recibe el formulario cuando lo envía con JavaScript.
type Response struct {
	OK    bool   `json:"ok"`
	Error string `json:"error,omitempty"`
}

func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	cfg := s.Config()
	setCORS(w, r, cfg)

	switch r.Method {
	case http.MethodOptions:
		w.WriteHeader(http.StatusNoContent)
		return
	case http.MethodPost:
	default:
		w.Header().Set("Allow", "POST, OPTIONS")
		writeJSON(w, http.StatusMethodNotAllowed, Response{Error: "Método no permitido."})
		return
	}

	if origin := r.Header.Get("Origin"); origin != "" && !slices.Contains(cfg.AllowedOrigins, origin) {
		writeJSON(w, http.StatusForbidden, Response{Error: "Origen no permitido."})
		return
	}

	wantsJSON := strings.Contains(r.Header.Get("Accept"), "application/json")
	reply := func(status int, res Response) {
		if wantsJSON {
			writeJSON(w, status, res)
			return
		}
		redirectBack(w, r, cfg, res.OK)
	}

	r.Body = http.MaxBytesReader(w, r.Body, maxBodyBytes)
	if err := parseForm(r); err != nil {
		reply(http.StatusBadRequest, Response{Error: "No pudimos leer el formulario."})
		return
	}

	// Campo trampa: los bots lo completan, las personas no lo ven
	if strings.TrimSpace(r.PostForm.Get("sitio_web")) != "" {
		reply(http.StatusOK, Response{OK: true})
		return
	}

	c := ConsultaFromForm(r.PostForm)
	if msg := c.Validate(); msg != "" {
		reply(http.StatusBadRequest, Response{Error: msg})
		return
	}

	if msg := s.verifyTurnstile(r, cfg, r.PostForm.Get("cf-turnstile-response")); msg != "" {
		reply(http.StatusBadRequest, Response{Error: msg})
		return
	}

	if s.Guardar != nil {
		if link, err := s.Guardar(r.Context(), c); err != nil {
			log.Printf("guardar consulta: %v", err)
		} else {
			c.PanelURL = link
		}
	}

	if err := s.sendEmail(r, cfg, c); err != nil {
		log.Printf("Resend: %v", err)
		reply(http.StatusBadGateway, Response{
			Error: "No pudimos enviar tu consulta. Escribinos por WhatsApp al " + whatsappContacto + ".",
		})
		return
	}

	reply(http.StatusOK, Response{OK: true})
}

// NotFound responde cualquier otra ruta del Worker.
func NotFound(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusNotFound, Response{Error: "No encontrado."})
}

func (s *Server) now() time.Time {
	if s.Now != nil {
		return s.Now()
	}
	return time.Now()
}

func (s *Server) client() *http.Client {
	if s.HTTP != nil {
		return s.HTTP
	}
	return http.DefaultClient
}

func parseForm(r *http.Request) error {
	err := r.ParseMultipartForm(maxBodyBytes)
	if errors.Is(err, http.ErrNotMultipart) {
		return r.ParseForm()
	}
	return err
}

func setCORS(w http.ResponseWriter, r *http.Request, cfg Config) {
	h := w.Header()
	h.Add("Vary", "Origin")
	origin := r.Header.Get("Origin")
	if origin == "" || !slices.Contains(cfg.AllowedOrigins, origin) {
		return
	}
	h.Set("Access-Control-Allow-Origin", origin)
	h.Set("Access-Control-Allow-Methods", "POST, OPTIONS")
	h.Set("Access-Control-Allow-Headers", "Content-Type, Accept")
	h.Set("Access-Control-Max-Age", "86400")
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	// Que el navegador nunca lo tome por otra cosa (HTML, script)
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func redirectBack(w http.ResponseWriter, r *http.Request, cfg Config, ok bool) {
	target, err := url.Parse(cfg.ReturnURL)
	if err != nil || cfg.ReturnURL == "" {
		target, _ = url.Parse("https://www.magatia.com.ar/")
	}
	estado := "error"
	if ok {
		estado = "enviado"
	}
	q := target.Query()
	q.Set("consulta", estado)
	target.RawQuery = q.Encode()
	target.Fragment = "contacto"
	http.Redirect(w, r, target.String(), http.StatusSeeOther)
}

func splitList(s string) []string {
	var out []string
	for _, part := range strings.Split(s, ",") {
		if p := strings.TrimSpace(part); p != "" {
			out = append(out, p)
		}
	}
	return out
}
