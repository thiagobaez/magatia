package reservas

import (
	"bytes"
	"context"
	"crypto"
	"crypto/x509"
	"database/sql"
	"encoding/base64"
	"encoding/pem"
	"encoding/xml"
	"errors"
	"fmt"
	"html"
	"io"
	"log"
	"net/http"
	"regexp"
	"strings"
	"time"
	"unicode"

	"github.com/smallstep/pkcs7"
)

// Padrón de ARCA (ex AFIP): con el DNI se busca el nombre y apellido de cada
// persona. Usa el servicio "Consulta a Padrón Alcance 13" (ws_sr_padron_a13):
// getIdPersonaListByDocumento da las CUIT/CUIL de un DNI y getPersona, el
// nombre. Para usarlo hace falta un ticket del WSAA, que se pide firmando un
// pedido con el certificado de la CUIT (secretos ARCA_CERT y ARCA_KEY). El
// ticket dura 12 horas y queda guardado en la base: ARCA no da otro mientras
// el anterior siga vigente.

const servicioPadron = "ws_sr_padron_a13"

// Direcciones de ARCA (manual del WS, v1.4).
var urlsARCA = map[bool]struct{ wsaa, padron string }{
	false: {"https://wsaa.afip.gov.ar/ws/services/LoginCms", "https://aws.afip.gov.ar/sr-padron/webservices/personaServiceA13"},
	true:  {"https://wsaahomo.afip.gov.ar/ws/services/LoginCms", "https://awshomo.afip.gov.ar/sr-padron/webservices/personaServiceA13"},
}

// errPadronNoDisponible: ARCA no está configurado o no respondió. En ese caso
// el nombre se escribe a mano.
var errPadronNoDisponible = errors.New("padrón no disponible")

// ResultadoPadron es lo que se sabe de un DNI.
type ResultadoPadron struct {
	DNI        string `json:"dni"`
	Nombre     string `json:"nombre,omitempty"`
	Encontrado bool   `json:"encontrado"`
}

// dniArgentino deja solo los números de un DNI argentino ("30.123.456" →
// "30123456"). Devuelve "" si no parece un DNI.
func dniArgentino(s string) string {
	var b strings.Builder
	for _, c := range s {
		switch {
		case c >= '0' && c <= '9':
			b.WriteRune(c)
		case c == '.' || c == ' ' || c == '-':
		default:
			return ""
		}
	}
	d := strings.TrimLeft(b.String(), "0")
	if len(d) < 6 || len(d) > 8 {
		return ""
	}
	return d
}

// ---------------------------------------------------------------------------
// Ticket de acceso (WSAA)

type ticketARCA struct {
	Token, Sign string
	Vence       time.Time
}

func (d DB) ticketGuardado(ctx context.Context, servicio string) (ticketARCA, error) {
	var t ticketARCA
	var vence string
	err := d.SQL.QueryRowContext(ctx, `SELECT token, sign, vence FROM arca_tickets WHERE servicio = ?`, servicio).
		Scan(&t.Token, &t.Sign, &vence)
	if errors.Is(err, sql.ErrNoRows) {
		return t, errNoExiste
	}
	if err != nil {
		return t, err
	}
	t.Vence, err = time.Parse(time.RFC3339, vence)
	return t, err
}

func (d DB) guardarTicket(ctx context.Context, servicio string, t ticketARCA) error {
	_, err := d.SQL.ExecContext(ctx, `INSERT INTO arca_tickets (servicio, token, sign, vence) VALUES (?, ?, ?, ?)
		ON CONFLICT(servicio) DO UPDATE SET token = excluded.token, sign = excluded.sign, vence = excluded.vence`,
		servicio, t.Token, t.Sign, t.Vence.UTC().Format(time.RFC3339))
	return err
}

// ticket devuelve el ticket guardado o pide uno nuevo.
func (s *Server) ticket(ctx context.Context, cfg Config, db DB) (ticketARCA, error) {
	now := s.now()
	if t, err := db.ticketGuardado(ctx, servicioPadron); err == nil && t.Vence.After(now.Add(5*time.Minute)) {
		return t, nil
	}
	cert, key, err := certificadoARCA(cfg)
	if err != nil {
		return ticketARCA{}, err
	}
	tra := fmt.Sprintf(`<?xml version="1.0" encoding="UTF-8"?><loginTicketRequest version="1.0"><header>`+
		`<uniqueId>%d</uniqueId><generationTime>%s</generationTime><expirationTime>%s</expirationTime>`+
		`</header><service>%s</service></loginTicketRequest>`,
		now.Unix(), now.Add(-10*time.Minute).In(argentina).Format("2006-01-02T15:04:05-07:00"),
		now.Add(10*time.Minute).In(argentina).Format("2006-01-02T15:04:05-07:00"), servicioPadron)
	sd, err := pkcs7.NewSignedData([]byte(tra))
	if err != nil {
		return ticketARCA{}, err
	}
	sd.SetDigestAlgorithm(pkcs7.OIDDigestAlgorithmSHA256)
	if err := sd.AddSigner(cert, key, pkcs7.SignerInfoConfig{}); err != nil {
		return ticketARCA{}, fmt.Errorf("firmar pedido a ARCA: %w", err)
	}
	cms, err := sd.Finish()
	if err != nil {
		return ticketARCA{}, err
	}
	cuerpo := `<soapenv:Envelope xmlns:soapenv="http://schemas.xmlsoap.org/soap/envelope/" xmlns:wsaa="http://wsaa.view.ua.seg.afip.gov">` +
		`<soapenv:Header/><soapenv:Body><wsaa:loginCms><wsaa:in0>` + base64.StdEncoding.EncodeToString(cms) +
		`</wsaa:in0></wsaa:loginCms></soapenv:Body></soapenv:Envelope>`
	resp, err := s.soap(ctx, s.urlARCA(cfg).wsaa, cuerpo)
	if err != nil {
		return ticketARCA{}, fmt.Errorf("WSAA: %w", err)
	}
	var env struct {
		Retorno string `xml:"Body>loginCmsResponse>loginCmsReturn"`
	}
	if err := xml.Unmarshal(resp, &env); err != nil || env.Retorno == "" {
		return ticketARCA{}, errors.New("WSAA: respuesta sin ticket")
	}
	var ta struct {
		Vence string `xml:"header>expirationTime"`
		Token string `xml:"credentials>token"`
		Sign  string `xml:"credentials>sign"`
	}
	if err := xml.Unmarshal([]byte(env.Retorno), &ta); err != nil || ta.Token == "" {
		return ticketARCA{}, errors.New("WSAA: ticket ilegible")
	}
	t := ticketARCA{Token: ta.Token, Sign: ta.Sign}
	if t.Vence, err = time.Parse(time.RFC3339Nano, ta.Vence); err != nil {
		t.Vence = now.Add(11 * time.Hour)
	}
	if err := db.guardarTicket(ctx, servicioPadron, t); err != nil {
		log.Printf("ARCA, guardar ticket: %v", err)
	}
	return t, nil
}

func certificadoARCA(cfg Config) (*x509.Certificate, crypto.PrivateKey, error) {
	bc, _ := pem.Decode([]byte(cfg.ArcaCert))
	bk, _ := pem.Decode([]byte(cfg.ArcaKey))
	if bc == nil || bk == nil {
		return nil, nil, errors.New("ARCA: el certificado o la clave no están en formato PEM")
	}
	cert, err := x509.ParseCertificate(bc.Bytes)
	if err != nil {
		return nil, nil, fmt.Errorf("ARCA, certificado: %w", err)
	}
	var key crypto.PrivateKey
	if key, err = x509.ParsePKCS8PrivateKey(bk.Bytes); err != nil {
		if key, err = x509.ParsePKCS1PrivateKey(bk.Bytes); err != nil {
			return nil, nil, fmt.Errorf("ARCA, clave: %w", err)
		}
	}
	return cert, key, nil
}

func (s *Server) urlARCA(cfg Config) struct{ wsaa, padron string } {
	if s.ArcaURL != "" { // pruebas
		return struct{ wsaa, padron string }{s.ArcaURL + "/wsaa", s.ArcaURL + "/padron"}
	}
	return urlsARCA[cfg.ArcaHomologacion]
}

// soap manda el sobre y devuelve la respuesta. Si ARCA responde con un error
// (SOAP fault), lo devuelve como *faultARCA.
func (s *Server) soap(ctx context.Context, url, cuerpo string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(ctx, 12*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, strings.NewReader(cuerpo))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "text/xml; charset=utf-8")
	req.Header.Set("SOAPAction", `""`)
	resp, err := s.client().Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	datos, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return nil, err
	}
	var f struct {
		Texto string `xml:"Body>Fault>faultstring"`
	}
	if xml.Unmarshal(datos, &f) == nil && f.Texto != "" {
		return nil, &faultARCA{f.Texto}
	}
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	return datos, nil
}

type faultARCA struct{ texto string }

func (f *faultARCA) Error() string { return "ARCA: " + f.texto }

// noExiste: ARCA dice que no hay nadie con ese documento o esa clave.
func noExiste(err error) bool {
	var f *faultARCA
	if !errors.As(err, &f) {
		return false
	}
	t := strings.ToLower(f.texto)
	return strings.Contains(t, "no existe") || strings.Contains(t, "no se encontr") || strings.Contains(t, "inexistente")
}

// ---------------------------------------------------------------------------
// Padrón

// pedidoPadron arma el sobre de un método del padrón.
func pedidoPadron(metodo string, t ticketARCA, cuit, campo, valor string) string {
	esc := func(s string) string {
		var b bytes.Buffer
		_ = xml.EscapeText(&b, []byte(s))
		return b.String()
	}
	return `<soapenv:Envelope xmlns:soapenv="http://schemas.xmlsoap.org/soap/envelope/" xmlns:a13="http://a13.soap.ws.server.puc.sr/">` +
		`<soapenv:Header/><soapenv:Body><a13:` + metodo + `><token>` + esc(t.Token) + `</token><sign>` + esc(t.Sign) +
		`</sign><cuitRepresentada>` + esc(cuit) + `</cuitRepresentada><` + campo + `>` + esc(valor) + `</` + campo + `></a13:` +
		metodo + `></soapenv:Body></soapenv:Envelope>`
}

type personaPadron struct {
	Nombre      string `xml:"nombre"`
	Apellido    string `xml:"apellido"`
	EstadoClave string `xml:"estadoClave"`
}

// consultarPadron pregunta a ARCA el nombre de quien tiene ese DNI.
func (s *Server) consultarPadron(ctx context.Context, cfg Config, db DB, dni string) (string, bool, error) {
	t, err := s.ticket(ctx, cfg, db)
	if err != nil {
		return "", false, err
	}
	urls := s.urlARCA(cfg)
	resp, err := s.soap(ctx, urls.padron, pedidoPadron("getIdPersonaListByDocumento", t, cfg.ArcaCUIT, "documento", dni))
	if noExiste(err) {
		return "", false, nil
	}
	if err != nil {
		return "", false, err
	}
	var lista struct {
		IDs []string `xml:"Body>getIdPersonaListByDocumentoResponse>idPersonaListReturn>idPersona"`
	}
	if err := xml.Unmarshal(resp, &lista); err != nil {
		return "", false, err
	}
	// Un DNI puede tener más de una clave (por ejemplo, una CUIL vieja). Vale
	// el nombre de las activas; si dan nombres distintos, no se adivina.
	nombres := map[string]bool{}
	var primero string
	for n, id := range lista.IDs {
		if n == 3 {
			break
		}
		resp, err := s.soap(ctx, urls.padron, pedidoPadron("getPersona", t, cfg.ArcaCUIT, "idPersona", strings.TrimSpace(id)))
		if noExiste(err) {
			continue
		}
		if err != nil {
			return "", false, err
		}
		var p struct {
			Persona personaPadron `xml:"Body>getPersonaResponse>personaReturn>persona"`
		}
		if err := xml.Unmarshal(resp, &p); err != nil {
			return "", false, err
		}
		nombre := nombrePropio(p.Persona.Nombre + " " + p.Persona.Apellido)
		if nombre == "" {
			continue
		}
		if primero == "" {
			primero = nombre
		}
		if p.Persona.EstadoClave == "" || strings.EqualFold(p.Persona.EstadoClave, "ACTIVO") {
			nombres[nombre] = true
		}
	}
	switch {
	case len(nombres) == 1:
		for n := range nombres {
			return n, true, nil
		}
	case len(nombres) == 0 && primero != "":
		return primero, true, nil
	}
	return "", false, nil
}

// buscarEnPadron devuelve el nombre del DNI. Primero mira lo consultado en el
// último día (la página consulta para mostrarlo y vuelve a necesitarlo al guardar).
func (s *Server) buscarEnPadron(ctx context.Context, cfg Config, db DB, dni string) (string, bool, error) {
	dni = dniArgentino(dni)
	if dni == "" {
		return "", false, nil
	}
	if !cfg.PadronActivo() {
		return "", false, errPadronNoDisponible
	}
	desde := s.now().Add(-24 * time.Hour).UTC().Format(time.RFC3339)
	var nombre string
	err := db.SQL.QueryRowContext(ctx, `SELECT nombre FROM padron WHERE dni = ? AND consultado > ?`, dni, desde).Scan(&nombre)
	if err == nil {
		return nombre, nombre != "", nil
	}
	nombre, ok, err := s.consultarPadron(ctx, cfg, db, dni)
	if err != nil {
		log.Printf("padrón ARCA: %v", err)
		return "", false, errPadronNoDisponible
	}
	ahora := s.now().UTC().Format(time.RFC3339)
	if _, err := db.SQL.ExecContext(ctx, `INSERT INTO padron (dni, nombre, consultado) VALUES (?, ?, ?)
		ON CONFLICT(dni) DO UPDATE SET nombre = excluded.nombre, consultado = excluded.consultado`, dni, nombre, ahora); err != nil {
		log.Printf("padrón, guardar: %v", err)
	}
	_, _ = db.SQL.ExecContext(ctx, `DELETE FROM padron WHERE consultado < ?`, desde)
	return nombre, ok, nil
}

// buscarVarios consulta una lista de DNIs. disponible es false si ARCA no
// está configurado o no respondió.
func (s *Server) buscarVarios(ctx context.Context, cfg Config, db DB, dnis []string) ([]ResultadoPadron, bool) {
	out := make([]ResultadoPadron, 0, len(dnis))
	disponible := cfg.PadronActivo()
	for _, d := range dnis {
		r := ResultadoPadron{DNI: dniArgentino(d)}
		if r.DNI != "" && disponible {
			nombre, ok, err := s.buscarEnPadron(ctx, cfg, db, r.DNI)
			if errors.Is(err, errPadronNoDisponible) {
				disponible = false
			}
			r.Nombre, r.Encontrado = nombre, ok
		}
		out = append(out, r)
	}
	return out, disponible
}

// nombrePropio: "JUAN CARLOS DE LA PEÑA" → "Juan Carlos de la Peña".
func nombrePropio(s string) string {
	palabras := strings.Fields(strings.ToLower(html.UnescapeString(s)))
	for n, p := range palabras {
		if n > 0 && (p == "de" || p == "del" || p == "la" || p == "las" || p == "los" || p == "y") {
			continue
		}
		palabras[n] = mayusculaInicial(p)
	}
	return strings.Join(palabras, " ")
}

var separadorNombre = regexp.MustCompile(`[-']`)

func mayusculaInicial(p string) string {
	// También después de un guion o un apóstrofo: "maria-jose" → "Maria-Jose"
	partes := separadorNombre.Split(p, -1)
	seps := separadorNombre.FindAllString(p, -1)
	var b strings.Builder
	for n, parte := range partes {
		r := []rune(parte)
		if len(r) > 0 {
			r[0] = unicode.ToUpper(r[0])
		}
		b.WriteString(string(r))
		if n < len(seps) {
			b.WriteString(seps[n])
		}
	}
	return b.String()
}

// ---------------------------------------------------------------------------
// Rutas

type pedidoDNIs struct {
	DNIs []string `json:"dnis"`
}

type respuestaPadron struct {
	Resultados []ResultadoPadron `json:"resultados"`
	Disponible bool              `json:"disponible"`
}

const maxDNIsPorPedido = 6

// padronPanel atiende POST /api/admin/padron (con sesión).
func (s *Server) padronPanel(w http.ResponseWriter, r *http.Request, cfg Config, db DB) {
	var in pedidoDNIs
	if !leerJSON(w, r, &in) {
		return
	}
	if len(in.DNIs) == 0 || len(in.DNIs) > maxDNIsPorPedido {
		writeJSON(w, http.StatusBadRequest, apiError{"Mandá entre 1 y 6 DNI."})
		return
	}
	res, ok := s.buscarVarios(r.Context(), cfg, db, in.DNIs)
	writeJSON(w, http.StatusOK, respuestaPadron{res, ok})
}

// Límites de la consulta desde el link del huésped: alcanza de sobra para
// corregir varias veces, pero no para usar el link como buscador de nombres.
const (
	maxPadronPorLink = 15 // pedidos por día (cada uno, hasta 6 DNI)
	maxPadronPorIP   = 30 // pedidos por hora
)

// padronPublico atiende POST /api/invitacion/{token}/padron.
func (s *Server) padronPublico(w http.ResponseWriter, r *http.Request) {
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
		errorDB(w, "padrón", err)
		return
	}
	ctx := r.Context()
	inv, res, ok := s.cargarInvitacion(w, r, db)
	if !ok {
		return
	}
	var in pedidoDNIs
	if !leerJSON(w, r, &in) {
		return
	}
	tope := maxDNIsPorPedido
	if res.Personas > 0 {
		tope = min(res.Personas, maxDNIsPorPedido)
	}
	if len(in.DNIs) == 0 || len(in.DNIs) > tope {
		writeJSON(w, http.StatusBadRequest, apiError{fmt.Sprintf("Mandá entre 1 y %d DNI.", tope)})
		return
	}
	if !s.usarLimites(w, ctx, db,
		limite{fmt.Sprintf("padron:%d", inv.ID), maxPadronPorLink, 24 * time.Hour},
		limite{"padron-ip:" + ipDe(r), maxPadronPorIP, time.Hour}) {
		return
	}
	out, disponible := s.buscarVarios(ctx, cfg, db, in.DNIs)
	writeJSON(w, http.StatusOK, respuestaPadron{out, disponible})
}

// estadoARCA atiende GET /api/admin/arca: si el padrón está configurado y responde.
func (s *Server) estadoARCA(w http.ResponseWriter, r *http.Request, cfg Config, db DB) {
	if !cfg.PadronActivo() {
		writeJSON(w, http.StatusOK, map[string]string{"estado": "sin_configurar"})
		return
	}
	if _, err := s.ticket(r.Context(), cfg, db); err != nil {
		log.Printf("ARCA, estado: %v", err)
		writeJSON(w, http.StatusOK, map[string]string{"estado": "error", "detalle": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"estado": "ok"})
}
