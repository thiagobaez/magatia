package reservas

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	_ "modernc.org/sqlite"
)

const (
	testPassword = "una-clave-larga-de-prueba"
	testToken    = "token-secreto-de-prueba-1234"
	origen       = "https://www.magatia.com.ar"
)

// Calendario como el que exporta Airbnb (con una línea partida en dos)
const icalAirbnb = "BEGIN:VCALENDAR\r\nPRODID:-//Airbnb Inc//Hosting Calendar 1.0//EN\r\nVERSION:2.0\r\n" +
	"BEGIN:VEVENT\r\nDTEND;VALUE=DATE:20270115\r\nDTSTART;VALUE=DATE:20270110\r\nUID:a1@airbnb.com\r\n" +
	"DESCRIPTION:Reservation URL: https://www.airbnb.com/hosting/reservations/details/HM\r\n ABC123\\nPhone Number (Last 4 Digits): 1234\r\nSUMMARY:Reserved\r\nEND:VEVENT\r\n" +
	"BEGIN:VEVENT\r\nDTEND;VALUE=DATE:20270203\r\nDTSTART;VALUE=DATE:20270201\r\nUID:a2@airbnb.com\r\n" +
	"SUMMARY:Airbnb (Not available)\r\nEND:VEVENT\r\nEND:VCALENDAR\r\n"

type entorno struct {
	t        *testing.T
	srv      *Server
	mux      *http.ServeMux
	db       DB
	now      time.Time
	airbnb   *httptest.Server
	caido    bool // Airbnb no responde
	mu       sync.Mutex
	mails    []resendEmail
	cookie   *http.Cookie
	archivos *archivosMemoria
	env      map[string]string // variables extra (por ejemplo, las de ARCA)
}

// archivosMemoria reemplaza a R2 en las pruebas.
type archivosMemoria struct {
	mu    sync.Mutex
	datos map[string][]byte
	tipos map[string]string
}

func (a *archivosMemoria) Guardar(_ context.Context, clave, tipo string, datos []byte) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.datos[clave], a.tipos[clave] = datos, tipo
	return nil
}

func (a *archivosMemoria) Leer(_ context.Context, clave string) ([]byte, string, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	d, ok := a.datos[clave]
	if !ok {
		return nil, "", errors.New("no existe")
	}
	return d, a.tipos[clave], nil
}

func nuevoEntorno(t *testing.T) *entorno {
	t.Helper()
	sqldb, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	sqldb.SetMaxOpenConns(1) // una sola conexión: la base en memoria es por conexión
	t.Cleanup(func() { sqldb.Close() })
	migraciones, _ := filepath.Glob("../migrations/*.sql")
	if len(migraciones) == 0 {
		t.Fatal("no hay migraciones")
	}
	for _, m := range migraciones {
		esquema, err := os.ReadFile(m)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := sqldb.Exec(string(esquema)); err != nil {
			t.Fatalf("%s: %v", m, err)
		}
	}

	e := &entorno{t: t, db: DB{SQL: sqldb}, now: time.Date(2027, 1, 5, 12, 0, 0, 0, time.UTC),
		archivos: &archivosMemoria{datos: map[string][]byte{}, tipos: map[string]string{}}}
	e.airbnb = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if e.caido {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		_, _ = io.WriteString(w, icalAirbnb)
	}))
	resend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var m resendEmail
		_ = json.NewDecoder(r.Body).Decode(&m)
		e.mu.Lock()
		e.mails = append(e.mails, m)
		e.mu.Unlock()
		_, _ = io.WriteString(w, `{"id":"x"}`)
	}))
	t.Cleanup(func() { e.airbnb.Close(); resend.Close() })

	e.srv = &Server{
		Config: func() Config {
			return ConfigFromEnv(func(k string) string {
				if v, ok := e.env[k]; ok {
					return v
				}
				return map[string]string{
					"AIRBNB_ICAL_URL": e.airbnb.URL,
					"ADMIN_PASSWORD":  testPassword,
					"EXPORT_TOKEN":    testToken,
					"RESEND_API_KEY":  "re_test",
					"ALLOWED_ORIGINS": origen,
					"MAIL_TO":         "consultas@magatia.com.ar",
					"MAIL_FROM":       "no-reply@magatia.com.ar",
					"MAIL_FROM_NAME":  "Magatia",
				}[k]
			})
		},
		DB:        func() (DB, error) { return e.db, nil },
		Archivos:  func() (Archivos, error) { return e.archivos, nil },
		Now:       func() time.Time { return e.now },
		ResendURL: resend.URL,
	}
	e.mux = http.NewServeMux()
	e.srv.Register(e.mux)
	return e
}

// pedir hace un pedido al panel con la sesión (si hay) y decodifica la respuesta.
func (e *entorno) pedir(method, path string, body any, out any) int {
	e.t.Helper()
	var rd io.Reader
	if body != nil {
		b, _ := json.Marshal(body)
		rd = bytes.NewReader(b)
	}
	req := httptest.NewRequest(method, "https://www.magatia.com.ar"+path, rd)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Origin", origen)
	req.Header.Set("CF-Connecting-IP", "1.2.3.4")
	if e.cookie != nil {
		req.AddCookie(e.cookie)
	}
	rec := httptest.NewRecorder()
	e.mux.ServeHTTP(rec, req)
	for _, c := range rec.Result().Cookies() {
		if c.Name == cookieSesion {
			e.cookie = c
		}
	}
	if out != nil && rec.Body.Len() > 0 {
		if err := json.Unmarshal(rec.Body.Bytes(), out); err != nil {
			e.t.Fatalf("%s %s: respuesta no es JSON: %s", method, path, rec.Body.String())
		}
	}
	return rec.Code
}

func (e *entorno) ingresar() {
	e.t.Helper()
	if code := e.pedir("POST", "/api/admin/ingresar", map[string]string{"password": testPassword}, nil); code != http.StatusNoContent {
		e.t.Fatalf("ingresar: %d", code)
	}
}

func (e *entorno) ultimosMails() []resendEmail {
	e.mu.Lock()
	defer e.mu.Unlock()
	out := e.mails
	e.mails = nil
	return out
}

func reservaDe(nombre, email, llegada, salida, estado string) map[string]any {
	return map[string]any{
		"tipo": "reserva", "estado": estado, "llegada": llegada, "salida": salida, "personas": 4, "precio": 300000,
		"huesped": map[string]any{"nombre": nombre, "email": email, "telefono": "343 15 444-5555"},
	}
}

// ---------------------------------------------------------------------------

func TestParseICalYOcupado(t *testing.T) {
	rangos, err := ParseICal([]byte(icalAirbnb))
	if err != nil {
		t.Fatal(err)
	}
	if len(rangos) != 2 || rangos[0].Desde != "2027-01-10" || rangos[0].Hasta != "2027-01-15" || rangos[0].Detalle != "Reserved" {
		t.Fatalf("rangos = %+v", rangos)
	}
	if _, err := ParseICal([]byte("<html>")); err == nil {
		t.Fatal("una página HTML no debería leerse como calendario")
	}

	got := Ocupado([]Rango{
		{Desde: "2027-01-10", Hasta: "2027-01-15"},
		{Desde: "2027-01-15", Hasta: "2027-01-17"}, // se toca: se une
		{Desde: "2026-12-01", Hasta: "2026-12-05"}, // pasado: se descarta
		{Desde: "2027-02-01", Hasta: "2027-02-03"},
	}, "2027-01-05")
	want := []Rango{{Desde: "2027-01-10", Hasta: "2027-01-17"}, {Desde: "2027-02-01", Hasta: "2027-02-03"}}
	if len(got) != len(want) || got[0] != want[0] || got[1] != want[1] {
		t.Fatalf("Ocupado = %+v", got)
	}
}

func TestDisponibilidadJuntaAirbnbYDirectasSinNombres(t *testing.T) {
	e := nuevoEntorno(t)
	e.ingresar()
	if code := e.pedir("POST", "/api/admin/reservas", reservaDe("Juan Pérez", "", "2027-01-20", "2027-01-23", "pendiente"), nil); code != http.StatusCreated {
		t.Fatalf("crear: %d", code)
	}
	var cancelada respuestaGuardado
	e.pedir("POST", "/api/admin/reservas", reservaDe("Ana", "", "2027-03-01", "2027-03-05", "pendiente"), &cancelada)
	r := reservaDe("Ana", "", "2027-03-01", "2027-03-05", "cancelada")
	r["huesped"].(map[string]any)["id"] = cancelada.Reserva.HuespedID
	e.pedir("PUT", "/api/admin/reservas/"+itoa(cancelada.Reserva.ID), r, nil)

	req := httptest.NewRequest("GET", "https://www.magatia.com.ar/api/disponibilidad", nil)
	req.Header.Set("Origin", origen)
	rec := httptest.NewRecorder()
	e.mux.ServeHTTP(rec, req)
	if rec.Code != 200 {
		t.Fatalf("disponibilidad: %d %s", rec.Code, rec.Body.String())
	}
	if strings.Contains(rec.Body.String(), "Juan") || strings.Contains(rec.Body.String(), "Reserved") {
		t.Fatalf("la disponibilidad pública no debe mostrar nombres: %s", rec.Body.String())
	}
	if rec.Header().Get("Access-Control-Allow-Origin") != origen || rec.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("headers: %v", rec.Header())
	}
	var d Disponibilidad
	_ = json.Unmarshal(rec.Body.Bytes(), &d)
	want := []Rango{{Desde: "2027-01-10", Hasta: "2027-01-15"}, {Desde: "2027-01-20", Hasta: "2027-01-23"}, {Desde: "2027-02-01", Hasta: "2027-02-03"}}
	if d.Airbnb != AirbnbEnVivo || len(d.Ocupado) != 3 {
		t.Fatalf("disponibilidad = %+v", d)
	}
	for i := range want {
		if d.Ocupado[i] != want[i] {
			t.Fatalf("ocupado[%d] = %+v, quiero %+v", i, d.Ocupado[i], want[i])
		}
	}

	// Si Airbnb se cae, se usa la última copia
	e.caido = true
	e.srv.memoria = nil
	rec = httptest.NewRecorder()
	e.mux.ServeHTTP(rec, httptest.NewRequest("GET", "https://www.magatia.com.ar/api/disponibilidad", nil))
	_ = json.Unmarshal(rec.Body.Bytes(), &d)
	if d.Airbnb != AirbnbCopia || len(d.Ocupado) != 3 {
		t.Fatalf("con Airbnb caído: %+v", d)
	}
}

func TestIngreso(t *testing.T) {
	e := nuevoEntorno(t)
	if code := e.pedir("GET", "/api/admin/reservas", nil, nil); code != http.StatusUnauthorized {
		t.Fatalf("sin sesión: %d", code)
	}
	for i := 0; i < maxFallos; i++ {
		if code := e.pedir("POST", "/api/admin/ingresar", map[string]string{"password": "mal"}, nil); code != http.StatusUnauthorized {
			t.Fatalf("contraseña mal: %d", code)
		}
	}
	if code := e.pedir("POST", "/api/admin/ingresar", map[string]string{"password": testPassword}, nil); code != http.StatusTooManyRequests {
		t.Fatalf("después de %d fallos: %d", maxFallos, code)
	}
	e.now = e.now.Add(ventanaFallos + time.Minute)
	e.ingresar()
	if !e.cookie.HttpOnly || !e.cookie.Secure || e.cookie.SameSite != http.SameSiteStrictMode {
		t.Fatalf("cookie insegura: %+v", e.cookie)
	}
	if code := e.pedir("GET", "/api/admin/reservas", nil, nil); code != http.StatusOK {
		t.Fatalf("con sesión: %d", code)
	}

	// Otro sitio no puede usar la sesión
	req := httptest.NewRequest("POST", "https://www.magatia.com.ar/api/admin/reservas", strings.NewReader("{}"))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Origin", "https://otro-sitio.com")
	req.AddCookie(e.cookie)
	rec := httptest.NewRecorder()
	e.mux.ServeHTTP(rec, req)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("otro origen: %d", rec.Code)
	}

	// La sesión vence
	e.now = e.now.Add(duracionSesion + time.Hour)
	if code := e.pedir("GET", "/api/admin/reservas", nil, nil); code != http.StatusUnauthorized {
		t.Fatalf("sesión vencida: %d", code)
	}
}

func TestReservaConfirmadaCambiosYCancelacionMandanMails(t *testing.T) {
	e := nuevoEntorno(t)
	e.ingresar()

	// Se pisa con Airbnb: avisa y no guarda
	var choque respuestaChoque
	if code := e.pedir("POST", "/api/admin/reservas", reservaDe("Lucía Gómez", "lucia@example.com", "2027-01-12", "2027-01-16", "confirmada"), &choque); code != http.StatusConflict {
		t.Fatalf("choque: %d", code)
	}
	if len(choque.Choques) != 1 || choque.Choques[0].Origen != "airbnb" {
		t.Fatalf("choques = %+v", choque.Choques)
	}

	// Confirmada con mail: le llega la confirmación (con copia oculta al dueño)
	var g respuestaGuardado
	if code := e.pedir("POST", "/api/admin/reservas", reservaDe("Lucía Gómez", "lucia@example.com", "2027-01-16", "2027-01-19", "confirmada"), &g); code != http.StatusCreated {
		t.Fatalf("crear: %d", code)
	}
	if g.Mail != MailEnviado {
		t.Fatalf("mail = %q (%s)", g.Mail, g.MailError)
	}
	mails := e.ultimosMails()
	if len(mails) != 1 || mails[0].To[0] != "lucia@example.com" || len(mails[0].Bcc) != 0 ||
		mails[0].From != "Magatia <no-reply@magatia.com.ar>" || mails[0].ReplyTo != "consultas@magatia.com.ar" ||
		!strings.Contains(mails[0].Subject, "confirmada") || !strings.Contains(mails[0].HTML, "$ 300.000") {
		t.Fatalf("mail de confirmación: %+v", mails)
	}

	// Pago: mail con el saldo
	var p respuestaGuardado
	e.pedir("POST", "/api/admin/reservas/"+itoa(g.Reserva.ID)+"/pagos", Pago{Fecha: "2027-01-05", Monto: 100000, Concepto: "Seña"}, &p)
	if p.Reserva.Cobrado != 100000 || p.Reserva.Saldo() != 200000 || p.Mail != MailEnviado {
		t.Fatalf("pago: %+v", p)
	}
	if m := e.ultimosMails(); len(m) != 1 || !strings.Contains(m[0].Text, "$ 200.000") {
		t.Fatalf("mail de pago: %+v", m)
	}

	// Cambio de fechas: mail con lo que cambió
	r := reservaDe("Lucía Gómez", "lucia@example.com", "2027-01-17", "2027-01-20", "confirmada")
	r["huesped"].(map[string]any)["id"] = g.Reserva.HuespedID
	e.pedir("PUT", "/api/admin/reservas/"+itoa(g.Reserva.ID), r, &g)
	m := e.ultimosMails()
	if g.Mail != MailEnviado || len(m) != 1 || !strings.Contains(m[0].Text, "Llegada: antes 16 ene 2027, ahora 17 ene 2027") {
		t.Fatalf("mail de cambio: %q %+v", g.Mail, m)
	}

	// Cambiar solo la nota no avisa al huésped
	r["nota"] = "Llegan tarde"
	e.pedir("PUT", "/api/admin/reservas/"+itoa(g.Reserva.ID), r, &g)
	if m := e.ultimosMails(); len(m) != 0 {
		t.Fatalf("la nota no debería mandar mail: %+v", m)
	}

	// Cancelación
	r["estado"] = "cancelada"
	e.pedir("PUT", "/api/admin/reservas/"+itoa(g.Reserva.ID), r, &g)
	if m := e.ultimosMails(); len(m) != 1 || !strings.Contains(m[0].Subject, "cancelada") {
		t.Fatalf("mail de cancelación: %+v", m)
	}

	// Todo quedó en el historial
	var d detalleReserva
	e.pedir("GET", "/api/admin/reservas/"+itoa(g.Reserva.ID), nil, &d)
	if len(d.Historial) < 8 {
		t.Fatalf("historial corto: %+v", d.Historial)
	}
}

func TestSinMailNoSeManda(t *testing.T) {
	e := nuevoEntorno(t)
	e.ingresar()
	var g respuestaGuardado
	e.pedir("POST", "/api/admin/reservas", reservaDe("Pedro", "", "2027-02-10", "2027-02-12", "pendiente"), &g)
	if g.Mail != MailNoAplica {
		t.Fatalf("pendiente no debería mandar mail: %q", g.Mail)
	}
	r := reservaDe("Pedro", "", "2027-02-10", "2027-02-12", "confirmada")
	r["huesped"].(map[string]any)["id"] = g.Reserva.HuespedID
	e.pedir("PUT", "/api/admin/reservas/"+itoa(g.Reserva.ID), r, &g)
	if g.Mail != MailSinMail || len(e.ultimosMails()) != 0 {
		t.Fatalf("sin mail: %q", g.Mail)
	}
}

func TestConsultaSeConvierteEnReserva(t *testing.T) {
	e := nuevoEntorno(t)
	e.ingresar()
	c := Consulta{Creada: "2027-01-05T10:00:00Z", Nombre: "Marta", Email: "marta@example.com", Llegada: "2027-04-01", Salida: "2027-04-04", Personas: 2}
	if err := e.db.GuardarConsulta(t.Context(), &c); err != nil {
		t.Fatal(err)
	}
	var res struct{ ConsultasNuevas int }
	e.pedir("GET", "/api/admin/resumen", nil, &res)
	if res.ConsultasNuevas != 1 {
		t.Fatalf("consultas nuevas = %d", res.ConsultasNuevas)
	}
	r := reservaDe("Marta", "marta@example.com", "2027-04-01", "2027-04-04", "confirmada")
	r["consultaId"] = c.ID
	e.pedir("POST", "/api/admin/reservas", r, nil)
	var lista struct{ Consultas []Consulta }
	e.pedir("GET", "/api/admin/consultas", nil, &lista)
	if lista.Consultas[0].Estado != "convertida" || lista.Consultas[0].ReservaID == 0 {
		t.Fatalf("consulta = %+v", lista.Consultas[0])
	}
}

func TestExportarICalParaAirbnb(t *testing.T) {
	e := nuevoEntorno(t)
	e.ingresar()
	e.pedir("POST", "/api/admin/reservas", reservaDe("Juan", "", "2027-03-01", "2027-03-04", "confirmada"), nil)
	e.pedir("POST", "/api/admin/reservas", map[string]any{"tipo": "bloqueo", "titulo": "Pintura", "llegada": "2027-05-01", "salida": "2027-05-03"}, nil)

	rec := httptest.NewRecorder()
	e.mux.ServeHTTP(rec, httptest.NewRequest("GET", "https://www.magatia.com.ar/api/calendario/"+testToken+".ics", nil))
	body := rec.Body.String()
	if rec.Code != 200 || !strings.Contains(body, "DTSTART;VALUE=DATE:20270301") || !strings.Contains(body, "Bloqueado (Magatia)") {
		t.Fatalf("ics: %d %s", rec.Code, body)
	}
	if strings.Contains(body, "Juan") || strings.Contains(body, "Pintura") {
		t.Fatal("el .ics no debe llevar nombres")
	}
	rec = httptest.NewRecorder()
	e.mux.ServeHTTP(rec, httptest.NewRequest("GET", "https://www.magatia.com.ar/api/calendario/otro-token-cualquiera-x.ics", nil))
	if rec.Code != http.StatusNotFound {
		t.Fatalf("token incorrecto: %d", rec.Code)
	}
}

func TestTareasDelDia(t *testing.T) {
	e := nuevoEntorno(t)
	e.ingresar()
	// Llega en 2 días y salió ayer
	e.pedir("POST", "/api/admin/reservas", reservaDe("Llega Pronto", "llega@example.com", "2027-01-07", "2027-01-09", "confirmada"), nil)
	e.pedir("POST", "/api/admin/reservas", reservaDe("Ya Se Fue", "fue@example.com", "2027-01-01", "2027-01-04", "confirmada"), nil)
	// Y una que llega mañana sin mail (aparece en el resumen)
	e.pedir("POST", "/api/admin/reservas", reservaDe("Sin Mail", "", "2027-01-06", "2027-01-07", "confirmada"), nil)
	e.ultimosMails()

	e.now = time.Date(2027, 1, 5, 11, 0, 0, 0, time.UTC) // 8:00 en Argentina
	if err := e.srv.Tareas(t.Context()); err != nil {
		t.Fatal(err)
	}
	asuntos := map[string]resendEmail{}
	for _, m := range e.ultimosMails() {
		asuntos[m.Subject] = m
	}
	if _, ok := asuntos["Te esperamos el jueves 7 de enero de 2027"]; !ok {
		t.Fatalf("falta el recordatorio: %v", keys(asuntos))
	}
	if _, ok := asuntos["Gracias por quedarte en Magatia"]; !ok {
		t.Fatalf("falta el pedido de reseña: %v", keys(asuntos))
	}
	var resumen resendEmail
	for a, m := range asuntos {
		if strings.HasPrefix(a, "Magatia, resumen del día") {
			resumen = m
		}
	}
	if !strings.Contains(resumen.Text, "Mañana, miércoles 6 de enero") || !strings.Contains(resumen.Text, "Llega Sin Mail, 1 noche") {
		t.Fatalf("resumen: %q", resumen.Text)
	}

	// No se repiten
	if err := e.srv.Tareas(t.Context()); err != nil {
		t.Fatal(err)
	}
	for _, m := range e.ultimosMails() {
		if !strings.HasPrefix(m.Subject, "Magatia, resumen") {
			t.Fatalf("mail repetido: %s", m.Subject)
		}
	}
}

func TestAvisoSiAirbnbFalla(t *testing.T) {
	e := nuevoEntorno(t)
	e.now = time.Date(2027, 1, 5, 15, 0, 0, 0, time.UTC)
	if err := e.srv.Tareas(t.Context()); err != nil { // anda: queda registrado
		t.Fatal(err)
	}
	e.caido = true
	e.now = e.now.Add(time.Hour)
	_ = e.srv.Tareas(t.Context())
	if m := e.ultimosMails(); len(m) != 0 {
		t.Fatalf("no debería avisar a la hora: %+v", m)
	}
	e.now = e.now.Add(3 * time.Hour)
	_ = e.srv.Tareas(t.Context())
	m := e.ultimosMails()
	if len(m) != 1 || !strings.Contains(m[0].Subject, "Airbnb") {
		t.Fatalf("aviso: %+v", m)
	}
	e.now = e.now.Add(time.Hour)
	_ = e.srv.Tareas(t.Context())
	if m := e.ultimosMails(); len(m) != 0 {
		t.Fatalf("el aviso no debería repetirse enseguida: %+v", m)
	}
}

func TestEstadisticasYExcel(t *testing.T) {
	e := nuevoEntorno(t)
	e.ingresar()
	var g respuestaGuardado
	// 2 noches en febrero y 1 en marzo
	if code := e.pedir("POST", "/api/admin/reservas", reservaDe("Juan", "", "2027-02-27", "2027-03-02", "confirmada"), &g); code != http.StatusCreated {
		t.Fatalf("crear: %d", code)
	}
	e.now = time.Date(2027, 3, 15, 12, 0, 0, 0, time.UTC) // el pago es de febrero: ya pasó
	e.ingresar()
	e.pedir("POST", "/api/admin/reservas/"+itoa(g.Reserva.ID)+"/pagos", Pago{Fecha: "2027-02-10", Monto: 50000}, nil)
	e.now = time.Date(2027, 1, 5, 12, 0, 0, 0, time.UTC) // y se vuelve a hoy para ver lo que falta cobrar
	e.ingresar()

	var st estadisticas
	if code := e.pedir("GET", "/api/admin/estadisticas?anio=2027", nil, &st); code != 200 {
		t.Fatalf("estadísticas: %d", code)
	}
	ene, feb, mar := st.Meses[0], st.Meses[1], st.Meses[2]
	if ene.Airbnb != 5 || feb.Directas != 2 || mar.Directas != 1 || feb.Ingresos != 200000 || mar.Ingresos != 100000 || feb.Cobrado != 50000 {
		t.Fatalf("enero = %+v\nfebrero = %+v\nmarzo = %+v", ene, feb, mar)
	}
	if st.Total.Directas != 3 || st.Total.Airbnb != 5 {
		t.Fatalf("total = %+v", st.Total)
	}
	if st.SaldoPendiente != 250000 {
		t.Fatalf("saldo pendiente = %d", st.SaldoPendiente)
	}

	req := httptest.NewRequest("GET", "https://www.magatia.com.ar/api/admin/exportar.csv", nil)
	req.AddCookie(e.cookie)
	rec := httptest.NewRecorder()
	e.mux.ServeHTTP(rec, req)
	body := rec.Body.String()
	if !strings.HasPrefix(body, "\xEF\xBB\xBF") || !strings.Contains(body, "Directa;reserva;confirmada;Juan") || !strings.Contains(body, "Airbnb;") {
		t.Fatalf("csv: %s", body)
	}
}

func TestAjustesYMinimoNoches(t *testing.T) {
	e := nuevoEntorno(t)
	e.ingresar()
	a := AjustesIniciales()
	a.HoraEntrada, a.HoraSalida, a.MinimoNoches = "14:00", "10:00", 2
	a.Reglas = []ReglaMinimo{{Desde: "2027-01-01", Hasta: "2027-02-28", Noches: 3}}
	if code := e.pedir("PUT", "/api/admin/ajustes", a, nil); code != 200 {
		t.Fatalf("ajustes: %d", code)
	}
	a.HoraEntrada = "25:00"
	if code := e.pedir("PUT", "/api/admin/ajustes", a, nil); code != http.StatusBadRequest {
		t.Fatalf("hora mal: %d", code)
	}
	got, _ := e.db.Ajustes(t.Context())
	if got.MinimoPara("2027-01-15") != 3 || got.MinimoPara("2027-03-15") != 2 {
		t.Fatalf("mínimo: %+v", got)
	}
}

func itoa(n int64) string { b, _ := json.Marshal(n); return string(b) }

func keys(m map[string]resendEmail) []string {
	var out []string
	for k := range m {
		out = append(out, k)
	}
	return out
}

func TestPanelEnSuDominio(t *testing.T) {
	e := nuevoEntorno(t)
	base := e.srv.Config
	e.srv.Config = func() Config { c := base(); c.AdminHost = "panel.magatia.com.ar"; return c }
	h := e.srv.PorDominio(e.mux)

	var cookie *http.Cookie
	pedir := func(method, u string, body string) *httptest.ResponseRecorder {
		t.Helper()
		req := httptest.NewRequest(method, u, strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		if strings.HasPrefix(u, "https://admin.") {
			req.Header.Set("Origin", "https://panel.magatia.com.ar")
		}
		req.Header.Set("CF-Connecting-IP", "1.2.3.4")
		if cookie != nil {
			req.AddCookie(cookie)
		}
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		for _, c := range rec.Result().Cookies() {
			if c.Name == cookieSesion {
				cookie = c
			}
		}
		return rec
	}

	if rec := pedir("GET", "https://panel.magatia.com.ar/", ""); rec.Code != 200 || !strings.Contains(rec.Body.String(), `src="panel.js"`) {
		t.Fatalf("panel en admin: %d", rec.Code)
	}
	if rec := pedir("GET", "https://panel.magatia.com.ar/panel.js", ""); rec.Code != 200 {
		t.Fatalf("panel.js en admin: %d", rec.Code)
	}
	if rec := pedir("GET", "https://panel.magatia.com.ar/reservas", ""); rec.Code != http.StatusUnauthorized {
		t.Fatalf("sin sesión: %d", rec.Code)
	}
	if rec := pedir("POST", "https://panel.magatia.com.ar/ingresar", `{"password":"`+testPassword+`"}`); rec.Code != http.StatusNoContent {
		t.Fatalf("ingresar en admin: %d %s", rec.Code, rec.Body)
	}
	if rec := pedir("GET", "https://panel.magatia.com.ar/reservas", ""); rec.Code != 200 {
		t.Fatalf("reservas en admin: %d", rec.Code)
	}
	// En el dominio del panel no se atiende nada más
	if rec := pedir("GET", "https://panel.magatia.com.ar/api/disponibilidad", ""); rec.Code != http.StatusNotFound {
		t.Fatalf("disponibilidad en admin: %d", rec.Code)
	}

	// En el sitio público, el panel manda al dominio nuevo
	cookie = nil
	for u, want := range map[string]string{
		"https://www.magatia.com.ar/api/admin":              "https://panel.magatia.com.ar/",
		"https://www.magatia.com.ar/api/admin/":             "https://panel.magatia.com.ar/",
		"https://www.magatia.com.ar/api/admin/reservas?a=1": "https://panel.magatia.com.ar/reservas?a=1",
	} {
		if rec := pedir("GET", u, ""); rec.Code != http.StatusMovedPermanently || rec.Header().Get("Location") != want {
			t.Fatalf("%s: %d → %q", u, rec.Code, rec.Header().Get("Location"))
		}
	}
	if rec := pedir("POST", "https://www.magatia.com.ar/api/admin/ingresar", `{"password":"`+testPassword+`"}`); rec.Code != http.StatusNotFound {
		t.Fatalf("ingresar en www: %d", rec.Code)
	}
	if rec := pedir("GET", "https://www.magatia.com.ar/api/disponibilidad", ""); rec.Code != 200 {
		t.Fatalf("disponibilidad en www: %d", rec.Code)
	}
	// En la compu el panel sigue en /api/admin/
	if rec := pedir("GET", "http://localhost:8787/api/admin/", ""); rec.Code != 200 {
		t.Fatalf("panel en localhost: %d", rec.Code)
	}
	if got := e.srv.Config().PanelURL(); got != "https://panel.magatia.com.ar/" {
		t.Fatalf("PanelURL = %q", got)
	}
}

func TestDatosAirbnb(t *testing.T) {
	if c, f := datosDeICal("Reservation URL: https://www.airbnb.com/hosting/reservations/details/HMABC123 Phone Number (Last 4 Digits): 1234"); c != "HMABC123" || f != "1234" {
		t.Fatalf("datosDeICal = %q %q", c, f)
	}

	e := nuevoEntorno(t)
	e.ingresar()
	var lista struct {
		Airbnb []EstadiaAirbnb `json:"airbnb"`
	}
	e.pedir("GET", "/api/admin/reservas", nil, &lista)
	if len(lista.Airbnb) != 2 {
		t.Fatalf("airbnb = %+v", lista.Airbnb)
	}
	a, b := lista.Airbnb[0], lista.Airbnb[1]
	if !a.Reserva || a.Clave != "HMABC123" || a.Link != linkReservaAirbnb+"HMABC123" || a.TelefonoFinal != "1234" {
		t.Fatalf("reserva de airbnb = %+v", a)
	}
	if b.Reserva || b.Link != "" || b.Clave != "" {
		t.Fatalf("bloqueo de airbnb = %+v", b)
	}

	// El dueño le carga el nombre
	datos := DatosAirbnb{Nombre: " Marta Ruiz ", Personas: 3, Telefono: "+54 343 4123456", Nota: "Llega tarde"}
	if code := e.pedir("PUT", "/api/admin/airbnb/HMABC123", datos, nil); code != 200 {
		t.Fatalf("guardar datos: %d", code)
	}
	if code := e.pedir("PUT", "/api/admin/airbnb/no%20vale", datos, nil); code != http.StatusBadRequest {
		t.Fatalf("clave inválida: %d", code)
	}
	if code := e.pedir("PUT", "/api/admin/airbnb/HMABC123", DatosAirbnb{Personas: maxPersonas + 1}, nil); code != http.StatusBadRequest {
		t.Fatalf("personas de más: %d", code)
	}
	e.pedir("GET", "/api/admin/reservas", nil, &lista)
	if got := lista.Airbnb[0]; got.Nombre != "Marta Ruiz" || got.Personas != 3 || got.Nota != "Llega tarde" {
		t.Fatalf("con datos = %+v", got)
	}

	// Aparece con nombre en los choques
	var choque struct {
		Choques []Choque `json:"choques"`
	}
	if code := e.pedir("POST", "/api/admin/reservas", reservaDe("Otro", "", "2027-01-12", "2027-01-14", "pendiente"), &choque); code != http.StatusConflict ||
		len(choque.Choques) != 1 || choque.Choques[0].Nombre != "Marta Ruiz (Airbnb)" {
		t.Fatalf("choque: %d %+v", code, choque)
	}

	// La disponibilidad pública no muestra nada de esto
	req := httptest.NewRequest("GET", "https://www.magatia.com.ar/api/disponibilidad", nil)
	rec := httptest.NewRecorder()
	e.mux.ServeHTTP(rec, req)
	for _, x := range []string{"Marta", "HMABC", "1234", "4123456"} {
		if strings.Contains(rec.Body.String(), x) {
			t.Fatalf("la disponibilidad pública muestra %q: %s", x, rec.Body)
		}
	}

	// Borrar todo saca los datos
	e.pedir("PUT", "/api/admin/airbnb/HMABC123", DatosAirbnb{}, nil)
	e.pedir("GET", "/api/admin/reservas", nil, &lista)
	if lista.Airbnb[0].Nombre != "" {
		t.Fatalf("no se borraron: %+v", lista.Airbnb[0])
	}
}

func TestLinkDeReserva(t *testing.T) {
	e := nuevoEntorno(t)
	e.ingresar()
	a := AjustesIniciales()
	a.PagoAlias, a.PagoTitular = "magatia.lapaz", "Thiago Báez"
	a.HoraEntrada, a.HoraSalida = "14:00", "10:00"
	if err := e.db.GuardarAjustes(context.Background(), a, e.now); err != nil {
		t.Fatal(err)
	}

	r := reservaDe("Juan Pérez", "juan@example.com", "2027-02-27", "2027-03-02", "pendiente")
	r["personas"] = 3
	var g respuestaGuardado
	if code := e.pedir("POST", "/api/admin/reservas", r, &g); code != http.StatusCreated {
		t.Fatalf("crear reserva: %d", code)
	}
	id := itoa(g.Reserva.ID)
	e.ultimosMails()

	// Sin alias ni normas no deja pedirlas; con todo bien, manda el mail
	todo := []string{"acompanantes", "pago", "comprobante", "normas"}
	if code := e.pedir("POST", "/api/admin/reservas/"+id+"/invitacion", map[string]any{"secciones": todo, "alCompletar": "confirmar", "sena": 900000, "enviarPor": "mail"}, nil); code != http.StatusBadRequest {
		t.Fatalf("seña mayor al total: %d", code)
	}
	var creada respuestaInvitacion
	if code := e.pedir("POST", "/api/admin/reservas/"+id+"/invitacion", map[string]any{"secciones": todo, "alCompletar": "confirmar", "sena": 90000, "enviarPor": "mail", "email": "juan@example.com"}, &creada); code != http.StatusCreated {
		t.Fatalf("crear link: %d", code)
	}
	link := creada.Invitacion.Link
	token := link[strings.Index(link, "#")+1:]
	if !strings.HasPrefix(link, "https://www.magatia.com.ar/reserva#") || !tokenRe.MatchString(token) {
		t.Fatalf("link = %q", link)
	}
	mails := e.ultimosMails()
	if len(mails) != 1 || mails[0].To[0] != "juan@example.com" || !strings.Contains(mails[0].HTML, link) ||
		!strings.Contains(mails[0].HTML, "$ 90.000") || mails[0].ReplyTo != "consultas@magatia.com.ar" {
		t.Fatalf("mail del link: %+v", mails)
	}
	if !strings.Contains(creada.Mensaje, link) || !strings.Contains(creada.Mensaje, "Hola Juan!") {
		t.Fatalf("mensaje de WhatsApp: %q", creada.Mensaje)
	}

	// El huésped abre el link
	var v VistaInvitacion
	if code := e.pedir("GET", "/api/invitacion/"+token, nil, &v); code != 200 {
		t.Fatalf("ver link: %d", code)
	}
	if v.Personas != 3 || v.Sena != 90000 || v.Pago == nil || v.Pago.Alias != "magatia.lapaz" || len(v.Normas) != 2 || v.Nombre != "Juan Pérez" {
		t.Fatalf("vista = %+v", v)
	}
	if code := e.pedir("GET", "/api/invitacion/AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA", nil, nil); code != http.StatusNotFound {
		t.Fatalf("token inventado: %d", code)
	}

	datos := map[string]any{"nombre": "Juan Pérez", "sexo": "M", "dni": "30.123.456", "telefono": "+54 343 4123456", "email": "juan@example.com",
		"patente": "ab123cd", "horaLlegada": "16:30", "aceptaNormas": true,
		"acompanantes": []map[string]string{{"nombre": "Ana Gómez", "sexo": "M", "dni": "31111222"}}}
	if code := e.pedir("POST", "/api/invitacion/"+token, datos, nil); code != http.StatusBadRequest {
		t.Fatalf("faltan acompañantes: %d", code)
	}
	datos["acompanantes"] = []map[string]string{{"nombre": "Ana Gómez", "sexo": "M", "dni": "31111222"}, {"nombre": "Leo Pérez", "sexo": "M", "dni": "50222333"}}
	datos["aceptaNormas"] = false
	if code := e.pedir("POST", "/api/invitacion/"+token, datos, nil); code != http.StatusBadRequest {
		t.Fatalf("sin aceptar normas: %d", code)
	}
	datos["aceptaNormas"] = true
	if code := e.pedir("POST", "/api/invitacion/"+token, datos, &v); code != 200 || !strings.Contains(v.Aviso, "confirmada") {
		t.Fatalf("completar: %d %+v", code, v)
	}
	var d detalleReserva
	e.pedir("GET", "/api/admin/reservas/"+id, nil, &d)
	if d.Reserva.Estado != "confirmada" || d.Reserva.Huesped.DNI != "30123456" || d.Reserva.Huesped.Patente != "AB123CD" ||
		len(d.Acompanantes) != 2 || d.Invitaciones[0].HoraLlegada != "16:30" || d.Invitaciones[0].NormasAceptadas == "" {
		t.Fatalf("reserva completada: %+v", d)
	}
	mails = e.ultimosMails()
	asuntos := []string{}
	for _, m := range mails {
		asuntos = append(asuntos, m.To[0]+": "+m.Subject)
	}
	if len(mails) != 2 || !strings.Contains(asuntos[0], "juan@example.com: Tu reserva en Magatia está confirmada") ||
		!strings.Contains(asuntos[1], "consultas@magatia.com.ar: Juan Pérez completó sus datos") || !strings.Contains(mails[1].HTML, "Leo Pérez, DNI 50.222.333") ||
		!strings.Contains(mails[0].HTML, "Documento: DNI 30.123.456") || !strings.Contains(mails[0].HTML, "Leo Pérez, DNI 50.222.333") {
		t.Fatalf("mails al completar: %v", asuntos)
	}

	// Comprobante
	subir := func(cuerpo []byte) int {
		req := httptest.NewRequest("POST", "https://www.magatia.com.ar/api/invitacion/"+token+"/comprobante", bytes.NewReader(cuerpo))
		rec := httptest.NewRecorder()
		e.mux.ServeHTTP(rec, req)
		return rec.Code
	}
	if code := subir([]byte("<html><script>alert(1)</script>")); code != http.StatusUnsupportedMediaType {
		t.Fatalf("archivo no permitido: %d", code)
	}
	pdf := []byte("%PDF-1.4\n1 0 obj\n<<>>\nendobj\n")
	if code := subir(pdf); code != 200 {
		t.Fatalf("subir comprobante: %d", code)
	}
	if len(e.ultimosMails()) != 1 {
		t.Fatal("al dueño le tiene que llegar el aviso del comprobante")
	}
	req := httptest.NewRequest("GET", "https://www.magatia.com.ar/api/admin/invitaciones/"+itoa(creada.Invitacion.ID)+"/comprobante", nil)
	req.AddCookie(e.cookie)
	rec := httptest.NewRecorder()
	e.mux.ServeHTTP(rec, req)
	if rec.Code != 200 || rec.Header().Get("Content-Type") != "application/pdf" || !bytes.Equal(rec.Body.Bytes(), pdf) {
		t.Fatalf("ver comprobante: %d %s", rec.Code, rec.Header().Get("Content-Type"))
	}

	// La seña con el comprobante que subió el huésped
	var conComp respuestaGuardado
	if code := e.pedir("POST", "/api/admin/reservas/"+id+"/pagos", map[string]any{"fecha": "2027-01-05", "monto": 90000, "concepto": "Seña",
		"metodo": "transferencia", "invitacionId": creada.Invitacion.ID}, &conComp); code != http.StatusCreated {
		t.Fatalf("pago con comprobante del huésped: %d", code)
	}
	pg := conComp.Reserva.Pagos[0]
	if pg.Metodo != "transferencia" || pg.ComprobanteTipo != "application/pdf" || pg.InvitacionID != creada.Invitacion.ID {
		t.Fatalf("pago: %+v", pg)
	}
	if m := e.ultimosMails(); len(m) != 1 || !strings.Contains(m[0].HTML, "Transferencia") {
		t.Fatalf("el recibo dice la forma de pago: %v", m)
	}
	verPago := func(pid int64) *httptest.ResponseRecorder {
		req := httptest.NewRequest("GET", "https://www.magatia.com.ar/api/admin/pagos/"+itoa(pid)+"/comprobante", nil)
		req.AddCookie(e.cookie)
		rec := httptest.NewRecorder()
		e.mux.ServeHTTP(rec, req)
		return rec
	}
	if rec := verPago(pg.ID); rec.Code != 200 || !bytes.Equal(rec.Body.Bytes(), pdf) {
		t.Fatalf("ver comprobante del pago: %d", rec.Code)
	}
	if code := e.pedir("POST", "/api/admin/reservas/"+id+"/pagos", map[string]any{"fecha": "2027-01-05", "monto": 1, "metodo": "cheque"}, nil); code != http.StatusBadRequest {
		t.Fatalf("forma de pago inválida: %d", code)
	}
	// Saldo en efectivo y después le cargo la foto del recibo
	var efectivo respuestaGuardado
	e.pedir("POST", "/api/admin/reservas/"+id+"/pagos", map[string]any{"fecha": "2027-01-05", "monto": 10000, "metodo": "efectivo"}, &efectivo)
	pid := efectivo.Reserva.Pagos[1].ID
	if rec := verPago(pid); rec.Code != http.StatusNotFound {
		t.Fatalf("sin comprobante: %d", rec.Code)
	}
	png := append([]byte("\x89PNG\r\n\x1a\n"), make([]byte, 20)...)
	req = httptest.NewRequest("POST", "https://www.magatia.com.ar/api/admin/pagos/"+itoa(pid)+"/comprobante", bytes.NewReader(png))
	req.Header.Set("Content-Type", "application/octet-stream")
	req.Header.Set("Origin", origen)
	req.AddCookie(e.cookie)
	rec = httptest.NewRecorder()
	e.mux.ServeHTTP(rec, req)
	if rec.Code != http.StatusNoContent {
		t.Fatalf("subir comprobante del pago: %d %s", rec.Code, rec.Body.String())
	}
	if rec := verPago(pid); rec.Code != 200 || rec.Header().Get("Content-Type") != "image/png" {
		t.Fatalf("ver comprobante cargado: %d %s", rec.Code, rec.Header().Get("Content-Type"))
	}
	e.ultimosMails()

	// Un link nuevo anula el anterior
	var otro respuestaInvitacion
	if code := e.pedir("POST", "/api/admin/reservas/"+id+"/invitacion", map[string]any{"secciones": []string{}, "alCompletar": "pendiente", "enviarPor": "whatsapp"}, &otro); code != http.StatusCreated {
		t.Fatalf("link nuevo: %d", code)
	}
	if code := e.pedir("GET", "/api/invitacion/"+token, nil, nil); code != http.StatusGone {
		t.Fatalf("link anulado: %d", code)
	}
	if len(e.ultimosMails()) != 0 {
		t.Fatal("por WhatsApp no se manda mail")
	}
}

func TestLinkQueQuedaPendiente(t *testing.T) {
	e := nuevoEntorno(t)
	e.ingresar()
	var g respuestaGuardado
	e.pedir("POST", "/api/admin/reservas", reservaDe("Marta Ruiz", "", "2027-02-27", "2027-03-02", "pendiente"), &g)
	var creada respuestaInvitacion
	if code := e.pedir("POST", "/api/admin/reservas/"+itoa(g.Reserva.ID)+"/invitacion", map[string]any{"secciones": []string{}, "alCompletar": "pendiente", "enviarPor": "link"}, &creada); code != http.StatusCreated {
		t.Fatalf("crear link: %d", code)
	}
	token := creada.Invitacion.Link[strings.Index(creada.Invitacion.Link, "#")+1:]
	datos := map[string]any{"nombre": "Marta Ruiz", "sexo": "M", "dni": "28999111", "telefono": "343 4123456", "email": "marta@example.com"}
	var v VistaInvitacion
	if code := e.pedir("POST", "/api/invitacion/"+token, datos, &v); code != 200 || v.Estado != "pendiente" {
		t.Fatalf("completar: %d %+v", code, v)
	}
	mails := e.ultimosMails()
	if len(mails) != 2 || mails[0].To[0] != "marta@example.com" || !strings.Contains(mails[0].Subject, "Recibimos tus datos") ||
		!strings.Contains(mails[0].HTML, "28.999.111") || !strings.Contains(v.Aviso, "copia de tus datos a marta@example.com") {
		t.Fatalf("mails: %+v", mails)
	}
	if code := e.pedir("POST", "/api/invitacion/"+token+"/comprobante", nil, nil); code != http.StatusBadRequest {
		t.Fatalf("este link no pide comprobante: %d", code)
	}
}

func TestLimitesDelLinkYDelIngreso(t *testing.T) {
	e := nuevoEntorno(t)
	e.ingresar()
	var g respuestaGuardado
	e.pedir("POST", "/api/admin/reservas", reservaDe("Sofía Paz", "", "2027-03-10", "2027-03-12", "pendiente"), &g)
	var creada respuestaInvitacion
	e.pedir("POST", "/api/admin/reservas/"+itoa(g.Reserva.ID)+"/invitacion", map[string]any{"secciones": []string{}, "alCompletar": "pendiente", "enviarPor": "link"}, &creada)
	token := creada.Invitacion.Link[strings.Index(creada.Invitacion.Link, "#")+1:]

	// El mismo formulario muchas veces: a partir del límite se frena (y no salen más mails)
	datos := map[string]any{"nombre": "Sofía Paz", "sexo": "M", "dni": "28999111", "telefono": "343 4123456", "email": "sofia@example.com"}
	for i := 0; i < maxEnviosPorLink; i++ {
		if code := e.pedir("POST", "/api/invitacion/"+token, datos, nil); code != 200 {
			t.Fatalf("envío %d: %d", i+1, code)
		}
	}
	e.ultimosMails()
	if code := e.pedir("POST", "/api/invitacion/"+token, datos, nil); code != http.StatusTooManyRequests {
		t.Fatalf("envío de más: %d", code)
	}
	if len(e.ultimosMails()) != 0 {
		t.Fatal("frenado no manda mails")
	}
	if code := e.pedir("GET", "/api/invitacion/"+token, nil, nil); code != 200 {
		t.Fatalf("verlo sigue andando: %d", code)
	}

	// Links al azar: después de varios inválidos, esa conexión queda frenada (incluso con el bueno)
	for i := 0; i < maxLinksMalos; i++ {
		if code := e.pedir("GET", "/api/invitacion/AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA"+string(rune('A'+i%26)), nil, nil); code != http.StatusNotFound {
			t.Fatalf("link inventado %d: %d", i, code)
		}
	}
	if code := e.pedir("GET", "/api/invitacion/"+token, nil, nil); code != http.StatusTooManyRequests {
		t.Fatalf("después de probar links al azar: %d", code)
	}
	e.now = e.now.Add(time.Hour + time.Minute)
	if code := e.pedir("GET", "/api/invitacion/"+token, nil, nil); code != 200 {
		t.Fatalf("pasada la hora: %d", code)
	}

	// Contraseña: tope por día aunque se espere entre tandas
	e.cookie = nil
	for tanda := 0; tanda < maxFallosPorDia/maxFallos; tanda++ {
		for i := 0; i < maxFallos; i++ {
			e.pedir("POST", "/api/admin/ingresar", map[string]string{"password": "mal"}, nil)
		}
		e.now = e.now.Add(ventanaFallos + time.Minute)
	}
	if code := e.pedir("POST", "/api/admin/ingresar", map[string]string{"password": testPassword}, nil); code != http.StatusTooManyRequests {
		t.Fatalf("después de %d fallos en el día: %d", maxFallosPorDia, code)
	}
	e.now = e.now.Add(24 * time.Hour)
	e.ingresar()
}
