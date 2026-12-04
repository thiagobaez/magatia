package contacto

import (
	"bytes"
	"encoding/json"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"
)

// fakeAPIs simula Turnstile y Resend con servidores locales.
type fakeAPIs struct {
	turnstileOK  bool
	hostname     string
	resendStatus int
	turnstile    *httptest.Server
	resend       *httptest.Server
	turnstileHit int
	resendReqs   []resendCall
}

type resendCall struct {
	auth string
	body resendEmail
}

func newFakeAPIs(t *testing.T) *fakeAPIs {
	f := &fakeAPIs{turnstileOK: true, hostname: "www.magatia.com.ar", resendStatus: 200}
	f.turnstile = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.turnstileHit++
		_ = r.ParseForm()
		if r.PostForm.Get("secret") != "secreto" || r.PostForm.Get("remoteip") != "1.2.3.4" {
			t.Errorf("Turnstile recibió secret=%q remoteip=%q", r.PostForm.Get("secret"), r.PostForm.Get("remoteip"))
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"success": f.turnstileOK, "hostname": f.hostname, "error-codes": []string{}})
	}))
	f.resend = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body resendEmail
		_ = json.NewDecoder(r.Body).Decode(&body)
		f.resendReqs = append(f.resendReqs, resendCall{auth: r.Header.Get("Authorization"), body: body})
		w.WriteHeader(f.resendStatus)
		_, _ = io.WriteString(w, `{"id":"x"}`)
	}))
	t.Cleanup(func() { f.turnstile.Close(); f.resend.Close() })
	return f
}

func (f *fakeAPIs) server() *Server {
	cfg := ConfigFromEnv(func(k string) string {
		return map[string]string{
			"MAIL_TO":              "consultas@magatia.com.ar",
			"MAIL_FROM":            "web@magatia.com.ar",
			"MAIL_FROM_NAME":       "Web de Magatia",
			"ALLOWED_ORIGINS":      "https://www.magatia.com.ar, https://magatia.com.ar",
			"TURNSTILE_HOSTNAMES":  "www.magatia.com.ar,magatia.com.ar",
			"RETURN_URL":           "https://www.magatia.com.ar/",
			"TURNSTILE_SECRET_KEY": "secreto",
			"RESEND_API_KEY":       "re_clave",
		}[k]
	})
	return &Server{
		Config:       func() Config { return cfg },
		HTTP:         http.DefaultClient,
		TurnstileURL: f.turnstile.URL,
		ResendURL:    f.resend.URL,
		Now:          func() time.Time { return time.Date(2026, 12, 1, 15, 30, 0, 0, time.UTC) },
	}
}

var valid = map[string]string{
	"nombre":                "Ana <script>",
	"email":                 "ana@example.com",
	"telefono":              "0343 15 744-9165",
	"llegada":               "2027-01-10",
	"salida":                "2027-01-13",
	"personas":              "4",
	"mensaje":               "Hola, ¿tienen lugar?",
	"cf-turnstile-response": "token",
}

func with(changes map[string]string) map[string]string {
	out := map[string]string{}
	for k, v := range valid {
		out[k] = v
	}
	for k, v := range changes {
		if v == "" {
			delete(out, k)
		} else {
			out[k] = v
		}
	}
	return out
}

func post(t *testing.T, s *Server, fields map[string]string, accept, origin string) *httptest.ResponseRecorder {
	t.Helper()
	var body bytes.Buffer
	mw := multipart.NewWriter(&body)
	for k, v := range fields {
		_ = mw.WriteField(k, v)
	}
	_ = mw.Close()
	req := httptest.NewRequest(http.MethodPost, "https://www.magatia.com.ar/api/contacto", &body)
	req.Header.Set("Content-Type", mw.FormDataContentType())
	req.Header.Set("Accept", accept)
	req.Header.Set("Origin", origin)
	req.Header.Set("CF-Connecting-IP", "1.2.3.4")
	rec := httptest.NewRecorder()
	s.ServeHTTP(rec, req)
	return rec
}

func postJSON(t *testing.T, s *Server, fields map[string]string) (int, Response) {
	t.Helper()
	rec := post(t, s, fields, "application/json", "https://www.magatia.com.ar")
	var res Response
	if err := json.Unmarshal(rec.Body.Bytes(), &res); err != nil {
		t.Fatalf("respuesta no es JSON: %q", rec.Body.String())
	}
	return rec.Code, res
}

func TestEnviaConsultaConResend(t *testing.T) {
	f := newFakeAPIs(t)
	code, res := postJSON(t, f.server(), valid)
	if code != 200 || !res.OK {
		t.Fatalf("esperaba 200 ok, recibí %d %+v", code, res)
	}
	if len(f.resendReqs) != 1 {
		t.Fatalf("esperaba 1 llamada a Resend, hubo %d", len(f.resendReqs))
	}
	call := f.resendReqs[0]
	if call.auth != "Bearer re_clave" {
		t.Errorf("Authorization = %q", call.auth)
	}
	m := call.body
	if len(m.To) != 1 || m.To[0] != "consultas@magatia.com.ar" {
		t.Errorf("to = %v", m.To)
	}
	if m.From != "Web de Magatia <web@magatia.com.ar>" {
		t.Errorf("from = %q", m.From)
	}
	if m.ReplyTo != "ana@example.com" {
		t.Errorf("reply_to = %q", m.ReplyTo)
	}
	if !strings.Contains(m.Subject, "10/01/2027 al 13/01/2027") {
		t.Errorf("subject = %q", m.Subject)
	}
	if !strings.Contains(m.Text, "3 noches") {
		t.Errorf("el texto no tiene las noches: %q", m.Text)
	}
	if !strings.Contains(m.HTML, "https://wa.me/5493437449165") {
		t.Error("el HTML no tiene el link de WhatsApp")
	}
	if strings.Contains(m.HTML, "<script>") || !strings.Contains(m.HTML, "Ana &lt;script&gt;") {
		t.Error("el HTML no escapa lo que escribe el huésped")
	}
	if !strings.Contains(m.HTML, "<!--[if mso]>") {
		t.Error("se perdieron los condicionales de Outlook")
	}
	if !strings.Contains(m.HTML, "1 de diciembre de 2026, 12:30") {
		t.Error("la fecha de recepción no está en hora argentina")
	}
}

func TestRechazaCaptchaInvalido(t *testing.T) {
	f := newFakeAPIs(t)
	f.turnstileOK = false
	code, _ := postJSON(t, f.server(), valid)
	if code != 400 || len(f.resendReqs) != 0 {
		t.Fatalf("esperaba 400 sin mail, recibí %d y %d mails", code, len(f.resendReqs))
	}
}

func TestRechazaSinToken(t *testing.T) {
	f := newFakeAPIs(t)
	code, res := postJSON(t, f.server(), with(map[string]string{"cf-turnstile-response": ""}))
	if code != 400 || f.turnstileHit != 0 || !strings.Contains(res.Error, "verificación") {
		t.Fatalf("esperaba 400 sin consultar Turnstile, recibí %d %+v", code, res)
	}
}

func TestRechazaHostnameAjeno(t *testing.T) {
	f := newFakeAPIs(t)
	f.hostname = "otro-sitio.com"
	code, _ := postJSON(t, f.server(), valid)
	if code != 400 || len(f.resendReqs) != 0 {
		t.Fatalf("esperaba 400, recibí %d", code)
	}
}

func TestValidaciones(t *testing.T) {
	casos := map[string]map[string]string{
		"email inválido":      {"email": "no-es-mail"},
		"dos mails juntos":    {"email": "a@b.com,c@d.com"},
		"salida antes":        {"salida": "2027-01-09"},
		"fecha mal escrita":   {"llegada": "10/01/2027"},
		"personas de más":     {"personas": "9"},
		"sin nombre":          {"nombre": ""},
		"sin fechas ni texto": {"llegada": "", "salida": "", "mensaje": ""},
		"nombre muy largo":    {"nombre": strings.Repeat("a", 81)},
	}
	for nombre, cambios := range casos {
		t.Run(nombre, func(t *testing.T) {
			f := newFakeAPIs(t)
			code, res := postJSON(t, f.server(), with(cambios))
			if code != 400 || res.Error == "" || f.turnstileHit != 0 {
				t.Fatalf("esperaba 400 con mensaje, recibí %d %+v", code, res)
			}
		})
	}
}

func TestCampoTrampa(t *testing.T) {
	f := newFakeAPIs(t)
	code, res := postJSON(t, f.server(), with(map[string]string{"sitio_web": "http://spam"}))
	if code != 200 || !res.OK || f.turnstileHit != 0 || len(f.resendReqs) != 0 {
		t.Fatalf("esperaba ok silencioso, recibí %d %+v", code, res)
	}
}

func TestBloqueaOtrosOrigenes(t *testing.T) {
	f := newFakeAPIs(t)
	rec := post(t, f.server(), valid, "application/json", "https://otro.com")
	if rec.Code != 403 {
		t.Fatalf("esperaba 403, recibí %d", rec.Code)
	}
}

func TestErrorDeResend(t *testing.T) {
	f := newFakeAPIs(t)
	f.resendStatus = 403
	code, res := postJSON(t, f.server(), valid)
	if code != 502 || !strings.Contains(res.Error, "WhatsApp") {
		t.Fatalf("esperaba 502 con WhatsApp, recibí %d %+v", code, res)
	}
}

func TestSinJavaScriptRedirige(t *testing.T) {
	f := newFakeAPIs(t)
	rec := post(t, f.server(), valid, "text/html", "https://www.magatia.com.ar")
	if rec.Code != 303 || rec.Header().Get("Location") != "https://www.magatia.com.ar/?consulta=enviado#contacto" {
		t.Fatalf("esperaba 303 a la página, recibí %d %q", rec.Code, rec.Header().Get("Location"))
	}
}

func TestFormularioURLEncoded(t *testing.T) {
	f := newFakeAPIs(t)
	form := url.Values{}
	for k, v := range valid {
		form.Set(k, v)
	}
	req := httptest.NewRequest(http.MethodPost, "/api/contacto", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Accept", "application/json")
	req.Header.Set("CF-Connecting-IP", "1.2.3.4")
	rec := httptest.NewRecorder()
	f.server().ServeHTTP(rec, req)
	if rec.Code != 200 {
		t.Fatalf("esperaba 200, recibí %d %s", rec.Code, rec.Body)
	}
}

func TestPreflightCORS(t *testing.T) {
	f := newFakeAPIs(t)
	req := httptest.NewRequest(http.MethodOptions, "/api/contacto", nil)
	req.Header.Set("Origin", "https://www.magatia.com.ar")
	rec := httptest.NewRecorder()
	f.server().ServeHTTP(rec, req)
	if rec.Code != 204 || rec.Header().Get("Access-Control-Allow-Origin") != "https://www.magatia.com.ar" {
		t.Fatalf("preflight: %d %q", rec.Code, rec.Header().Get("Access-Control-Allow-Origin"))
	}
}

func TestMetodoNoPermitido(t *testing.T) {
	f := newFakeAPIs(t)
	rec := httptest.NewRecorder()
	f.server().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/contacto", nil))
	if rec.Code != 405 {
		t.Fatalf("esperaba 405, recibí %d", rec.Code)
	}
}

func TestSinSecretos(t *testing.T) {
	f := newFakeAPIs(t)
	s := f.server()
	s.Config = func() Config { return Config{AllowedOrigins: []string{"https://www.magatia.com.ar"}} }
	code, res := postJSON(t, s, valid)
	if code != 400 || !strings.Contains(res.Error, "no está configurado") {
		t.Fatalf("esperaba aviso de configuración, recibí %d %+v", code, res)
	}
}

func TestWhatsAppLink(t *testing.T) {
	casos := map[string]string{
		"0343 15 744-9165":   "https://wa.me/5493437449165",
		"+54 9 3437 44-9165": "https://wa.me/5493437449165",
		"3437449165":         "https://wa.me/5493437449165",
		"011 15 2345-6789":   "https://wa.me/5491123456789",
		"03456 15 12-3456":   "https://wa.me/5493456123456",
		"+54 3437 449165":    "https://wa.me/5493437449165",
		"123":                "",
		"":                   "",
	}
	for in, want := range casos {
		if got := WhatsAppLink(in); got != want {
			t.Errorf("WhatsAppLink(%q) = %q, quería %q", in, got, want)
		}
	}
}
