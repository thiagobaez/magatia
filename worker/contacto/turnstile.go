package contacto

import (
	"encoding/json"
	"log"
	"net/http"
	"net/url"
	"slices"
	"strings"
)

type turnstileResult struct {
	Success    bool     `json:"success"`
	ErrorCodes []string `json:"error-codes"`
	Hostname   string   `json:"hostname"`
}

// verifyTurnstile devuelve un mensaje de error para el huésped, o "" si el captcha es válido.
func (s *Server) verifyTurnstile(r *http.Request, cfg Config, token string) string {
	if strings.TrimSpace(token) == "" {
		return "Completá la verificación de seguridad."
	}
	if cfg.TurnstileSecret == "" {
		log.Print("Falta el secreto TURNSTILE_SECRET_KEY")
		return "El formulario no está configurado todavía."
	}

	form := url.Values{}
	form.Set("secret", cfg.TurnstileSecret)
	form.Set("response", token)
	if ip := r.Header.Get("CF-Connecting-IP"); ip != "" {
		form.Set("remoteip", ip)
	}

	endpoint := s.TurnstileURL
	if endpoint == "" {
		endpoint = defaultTurnstileURL
	}

	req, err := http.NewRequestWithContext(r.Context(), http.MethodPost, endpoint, strings.NewReader(form.Encode()))
	if err != nil {
		return "No pudimos verificar el captcha. Probá de nuevo."
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")

	res, err := s.client().Do(req)
	if err != nil {
		log.Printf("Turnstile no respondió: %v", err)
		return "No pudimos verificar el captcha. Probá de nuevo."
	}
	defer res.Body.Close()

	var result turnstileResult
	if err := json.NewDecoder(res.Body).Decode(&result); err != nil {
		log.Printf("Turnstile: respuesta ilegible: %v", err)
		return "No pudimos verificar el captcha. Probá de nuevo."
	}
	if !result.Success {
		log.Printf("Turnstile rechazó el token: %v", result.ErrorCodes)
		return "La verificación de seguridad venció o falló. Probá de nuevo."
	}
	if len(cfg.TurnstileHostnames) > 0 && result.Hostname != "" && !slices.Contains(cfg.TurnstileHostnames, result.Hostname) {
		log.Printf("Turnstile: hostname inesperado %q", result.Hostname)
		return "La verificación de seguridad no es válida para este sitio."
	}
	return ""
}
