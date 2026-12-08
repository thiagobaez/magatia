package reservas

import (
	"bytes"
	"context"
	"crypto"
	"crypto/x509"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"encoding/xml"
	"errors"
	"fmt"
	"html"
	"io"
	"log"
	"net/http"
	"regexp"
	"slices"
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

// ResultadoPadron es lo que se sabe de un DNI. Se busca la persona de ese
// número y de ese sexo: en los documentos viejos, un número puede ser de un
// varón y de una mujer, y si el número es de una sola persona del otro sexo,
// no es ella (NoCoincide: seguramente el DNI está mal escrito). Sin el sexo,
// si son dos personas hay que elegir (ElegirSexo). Las opciones, con el sexo
// de cada una, solo las ve el panel.
type ResultadoPadron struct {
	DNI        string         `json:"dni"`
	Nombre     string         `json:"nombre,omitempty"`
	Nacimiento string         `json:"nacimiento,omitempty"` // AAAA-MM-DD, de la persona encontrada
	Encontrado bool           `json:"encontrado"`
	ElegirSexo bool           `json:"elegirSexo,omitempty"`
	NoCoincide bool           `json:"noCoincide,omitempty"`
	Opciones   []OpcionPadron `json:"opciones,omitempty"`
}

// OpcionPadron: una persona con ese número. Sexo: "F", "M" o "" (no se sabe).
type OpcionPadron struct {
	Sexo       string `json:"sexo"`
	Nombre     string `json:"nombre"`
	Nacimiento string `json:"nacimiento,omitempty"` // AAAA-MM-DD
}

// datoPadron: lo que dice ARCA de un número. O una persona (con su sexo, si
// se sabe), o (documentos viejos) una mujer y un varón, o nada.
type datoPadron struct {
	Nombre     string            `json:"nombre,omitempty"`     // una sola persona
	Sexo       string            `json:"sexo,omitempty"`       // su sexo: "F", "M" o "" si no se sabe
	Nacimiento string            `json:"nacimiento,omitempty"` // su fecha de nacimiento (AAAA-MM-DD), si ARCA la tiene
	PorSexo    map[string]string `json:"porSexo,omitempty"`    // dos personas: el nombre de la mujer ("F") y el del varón ("M")
	NacPorSexo map[string]string `json:"nacPorSexo,omitempty"` // y la fecha de nacimiento de cada una
}

func (d datoPadron) dosPersonas() bool { return d.Nombre == "" && len(d.PorSexo) == 2 }

// nombreElegido: el nombre de la persona con ese número y ese sexo ("F", "M"
// o "" si no se sabe), o "" si no hay.
func (d datoPadron) nombreElegido(sexo string) string {
	if d.Nombre != "" {
		if d.otroSexo(sexo) {
			return ""
		}
		return d.Nombre
	}
	return d.PorSexo[sexo]
}

// nacimientoElegido: la fecha de nacimiento de la persona que da nombreElegido.
func (d datoPadron) nacimientoElegido(sexo string) string {
	if d.Nombre != "" {
		if d.otroSexo(sexo) {
			return ""
		}
		return d.Nacimiento
	}
	return d.NacPorSexo[sexo]
}

// otroSexo: el número es de una sola persona y es del otro sexo.
func (d datoPadron) otroSexo(sexo string) bool {
	return d.Nombre != "" && sexo != "" && d.Sexo != "" && sexo != d.Sexo
}

// opciones: cada persona con ese número y su sexo (para el panel).
func (d datoPadron) opciones() []OpcionPadron {
	switch {
	case d.Nombre != "":
		return []OpcionPadron{{d.Sexo, d.Nombre, d.Nacimiento}}
	case d.dosPersonas():
		return []OpcionPadron{{"F", d.PorSexo["F"], d.NacPorSexo["F"]}, {"M", d.PorSexo["M"], d.NacPorSexo["M"]}}
	}
	return nil
}

// En la tabla padron se guarda, en JSON, lo que dijo ARCA; si no encontró a
// nadie, nada. (Antes se guardaba el nombre o el nombre por sexo: se sigue
// leyendo.)
func (d datoPadron) guardado() string {
	if d.Nombre == "" && !d.dosPersonas() {
		return ""
	}
	b, _ := json.Marshal(d)
	return string(b)
}

func leerDatoPadron(s string) datoPadron {
	if !strings.HasPrefix(s, "{") {
		return datoPadron{Nombre: s}
	}
	var d datoPadron
	if json.Unmarshal([]byte(s), &d) == nil && (d.Nombre != "" || d.dosPersonas()) {
		return d
	}
	var m map[string]string
	if json.Unmarshal([]byte(s), &m) != nil {
		return datoPadron{}
	}
	if len(m) == 1 {
		for sx, n := range m {
			return datoPadron{Nombre: n, Sexo: sx}
		}
	}
	if len(m) == 2 && m["F"] != "" && m["M"] != "" {
		return datoPadron{PorSexo: m}
	}
	return datoPadron{}
}

// fechaPadron: "1985-03-12T00:00:00-03:00" → "1985-03-12" ("" si no es una fecha).
func fechaPadron(s string) string {
	s = strings.TrimSpace(s)
	if len(s) < 10 {
		return ""
	}
	t, err := time.Parse("2006-01-02", s[:10])
	if err != nil || t.Year() < 1900 {
		return ""
	}
	return s[:10]
}

// sexoPadron: en los documentos viejos, la libreta de enrolamiento era de
// varones y la libreta cívica, de mujeres; si no, lo dice el comienzo de la
// CUIT/CUIL (20 varón, 27 mujer). 23 y 24 no lo dicen.
func sexoPadron(id, tipoDoc string) string {
	switch strings.ToUpper(strings.TrimSpace(tipoDoc)) {
	case "LE":
		return "M"
	case "LC":
		return "F"
	}
	switch {
	case strings.HasPrefix(id, "20"):
		return "M"
	case strings.HasPrefix(id, "27"):
		return "F"
	}
	return ""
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
	Nombre             string `xml:"nombre"`
	Apellido           string `xml:"apellido"`
	EstadoClave        string `xml:"estadoClave"`
	FechaFallecimiento string `xml:"fechaFallecimiento"`
	FechaNacimiento    string `xml:"fechaNacimiento"`
	TipoDocumento      string `xml:"tipoDocumento"`
}

// consultarPadron pregunta a ARCA quién tiene ese número de DNI.
func (s *Server) consultarPadron(ctx context.Context, cfg Config, db DB, dni string) (datoPadron, error) {
	t, err := s.ticket(ctx, cfg, db)
	if err != nil {
		return datoPadron{}, err
	}
	urls := s.urlARCA(cfg)
	resp, err := s.soap(ctx, urls.padron, pedidoPadron("getIdPersonaListByDocumento", t, cfg.ArcaCUIT, "documento", dni))
	if noExiste(err) {
		return datoPadron{}, nil
	}
	if err != nil {
		return datoPadron{}, err
	}
	var lista struct {
		IDs []string `xml:"Body>getIdPersonaListByDocumentoResponse>idPersonaListReturn>idPersona"`
	}
	if err := xml.Unmarshal(resp, &lista); err != nil {
		return datoPadron{}, err
	}
	// Un número puede tener más de una clave: una CUIL vieja de la misma persona
	// o, en documentos viejos (libreta de enrolamiento y libreta cívica), otra
	// persona con el mismo número. No cuentan las personas fallecidas y valen
	// las claves activas (si no hay ninguna activa, todas).
	type candidato struct {
		nombre, sexo string
		nacimiento   string
		activo       bool
		separado     bool // vino con el nombre aparte del apellido (queda en el orden de siempre)
	}
	var todos []candidato
	for n, id := range lista.IDs {
		if n == 3 {
			break
		}
		id = strings.TrimSpace(id)
		resp, err := s.soap(ctx, urls.padron, pedidoPadron("getPersona", t, cfg.ArcaCUIT, "idPersona", id))
		if noExiste(err) {
			continue
		}
		if err != nil {
			return datoPadron{}, err
		}
		var p struct {
			Persona personaPadron `xml:"Body>getPersonaResponse>personaReturn>persona"`
		}
		if err := xml.Unmarshal(resp, &p); err != nil {
			return datoPadron{}, err
		}
		nombre := nombreDePadron(p.Persona.Nombre, p.Persona.Apellido)
		if nombre == "" || strings.TrimSpace(p.Persona.FechaFallecimiento) != "" {
			continue
		}
		todos = append(todos, candidato{nombre, sexoPadron(id, p.Persona.TipoDocumento), fechaPadron(p.Persona.FechaNacimiento),
			p.Persona.EstadoClave == "" || strings.EqualFold(p.Persona.EstadoClave, "ACTIVO"),
			strings.TrimSpace(p.Persona.Nombre) != ""})
	}
	cands := todos
	if activos := slices.DeleteFunc(slices.Clone(todos), func(c candidato) bool { return !c.activo }); len(activos) > 0 {
		cands = activos
	}
	// Las claves de una misma persona dan el mismo nombre, aunque a veces en
	// otro orden ("GOMEZ OSCAR ALBERTO" en el apellido de la CUIL y "OSCAR
	// ALBERTO" + "GOMEZ" en la CUIT): se comparan las palabras, sin importar el
	// orden ni los acentos, y queda la versión con el nombre primero.
	elegido := map[string]candidato{}
	for _, c := range cands {
		k := mismasPalabras(c.nombre)
		ya, hay := elegido[k]
		if !hay || (c.separado && !ya.separado) {
			if hay && c.sexo == "" {
				c.sexo = ya.sexo
			}
			if hay && c.nacimiento == "" {
				c.nacimiento = ya.nacimiento
			}
			elegido[k] = c
		} else {
			if ya.sexo == "" {
				ya.sexo = c.sexo
			}
			if ya.nacimiento == "" {
				ya.nacimiento = c.nacimiento
			}
			elegido[k] = ya
		}
	}
	porNombre := map[string]candidato{}
	for _, c := range elegido {
		porNombre[c.nombre] = c
	}
	switch len(porNombre) {
	case 1:
		for n, c := range porNombre {
			return datoPadron{Nombre: n, Sexo: c.sexo, Nacimiento: c.nacimiento}, nil
		}
	case 2:
		// Un varón y una mujer con el mismo número: que elijan. Si no, no se adivina.
		porSexo, nac := map[string]string{}, map[string]string{}
		for n, c := range porNombre {
			if c.sexo != "" {
				porSexo[c.sexo] = n
				if c.nacimiento != "" {
					nac[c.sexo] = c.nacimiento
				}
			}
		}
		if len(porSexo) == 2 {
			d := datoPadron{PorSexo: porSexo}
			if len(nac) > 0 {
				d.NacPorSexo = nac
			}
			return d, nil
		}
	}
	return datoPadron{}, nil
}

// buscarEnPadron dice quién tiene ese DNI. Primero mira lo consultado en el
// último día (la página consulta para mostrarlo y vuelve a necesitarlo al guardar).
func (s *Server) buscarEnPadron(ctx context.Context, cfg Config, db DB, dni string) (datoPadron, error) {
	dni = dniArgentino(dni)
	if dni == "" {
		return datoPadron{}, nil
	}
	if !cfg.PadronActivo() {
		return datoPadron{}, errPadronNoDisponible
	}
	// Lo encontrado se recuerda un día; lo no encontrado, una hora (por si
	// ARCA tenía un problema o se cargó hace poco)
	desde := s.now().Add(-24 * time.Hour).UTC().Format(time.RFC3339)
	desdeVacio := s.now().Add(-time.Hour).UTC().Format(time.RFC3339)
	var guardado string
	err := db.SQL.QueryRowContext(ctx, `SELECT nombre FROM padron WHERE dni = ? AND consultado > ? AND (nombre <> '' OR consultado > ?)`,
		dni, desde, desdeVacio).Scan(&guardado)
	if err == nil {
		return leerDatoPadron(guardado), nil
	}
	d, err := s.consultarPadron(ctx, cfg, db, dni)
	if err != nil {
		log.Printf("padrón ARCA: %v", err)
		return datoPadron{}, errPadronNoDisponible
	}
	ahora := s.now().UTC().Format(time.RFC3339)
	if _, err := db.SQL.ExecContext(ctx, `INSERT INTO padron (dni, nombre, consultado) VALUES (?, ?, ?)
		ON CONFLICT(dni) DO UPDATE SET nombre = excluded.nombre, consultado = excluded.consultado`, dni, d.guardado(), ahora); err != nil {
		log.Printf("padrón, guardar: %v", err)
	}
	_, _ = db.SQL.ExecContext(ctx, `DELETE FROM padron WHERE consultado < ?`, desde)
	return d, nil
}

// buscarVarios consulta una lista de DNIs. sexos (opcional, en el mismo orden)
// dice cuál elegir cuando un número es de dos personas. conOpciones: el panel
// ve los dos nombres; el link del huésped, no. disponible es false si ARCA no
// está configurado o no respondió.
func (s *Server) buscarVarios(ctx context.Context, cfg Config, db DB, dnis, sexos []string, conOpciones bool) ([]ResultadoPadron, bool) {
	out := make([]ResultadoPadron, 0, len(dnis))
	disponible := cfg.PadronActivo()
	for n, d := range dnis {
		r := ResultadoPadron{DNI: dniArgentino(d)}
		if r.DNI != "" && disponible {
			dato, err := s.buscarEnPadron(ctx, cfg, db, r.DNI)
			if errors.Is(err, errPadronNoDisponible) {
				disponible = false
			}
			sexo := ""
			if n < len(sexos) {
				sexo = sexos[n]
			}
			r.Nombre = dato.nombreElegido(sexo)
			r.Encontrado = r.Nombre != ""
			r.Nacimiento = dato.nacimientoElegido(sexo)
			r.ElegirSexo = dato.dosPersonas() && !r.Encontrado
			r.NoCoincide = dato.otroSexo(sexo)
			if conOpciones {
				r.Opciones = dato.opciones()
			}
		}
		out = append(out, r)
	}
	return out, disponible
}

// nombreDePadron arma el nombre como se muestra a partir de lo que manda
// ARCA. Algunas claves traen todo en el apellido y con coma ("PEREZ, JUAN"):
// queda "Juan Perez". Lo que no va en un nombre se saca; si igual no sirve
// como nombre, devuelve "" (y se escribe a mano).
func nombreDePadron(nombre, apellido string) string {
	nombre, apellido = html.UnescapeString(nombre), html.UnescapeString(apellido)
	if strings.TrimSpace(nombre) == "" {
		if a, n, ok := strings.Cut(apellido, ","); ok {
			nombre, apellido = n, a
		}
	}
	// Lo que va entre paréntesis, como "(H)", no es parte del nombre
	limpio := strings.Map(func(c rune) rune {
		if unicode.IsLetter(c) || c == '\'' || c == '’' || c == '-' || c == '.' {
			return c
		}
		return ' '
	}, entreParentesis.ReplaceAllString(nombre+" "+apellido, " "))
	n := nombrePropio(limpio)
	if revisarNombre(n) != "" {
		return ""
	}
	return n
}

// mismasPalabras: la misma persona aunque cambie el orden o los acentos.
func mismasPalabras(n string) string {
	sinAcento := strings.NewReplacer("á", "a", "é", "e", "í", "i", "ó", "o", "ú", "u", "ü", "u", "à", "a", "è", "e", "ì", "i", "ò", "o", "ù", "u")
	ps := strings.Fields(sinAcento.Replace(strings.ToLower(n)))
	slices.Sort(ps)
	return strings.Join(ps, " ")
}

// nombrePropio: "JUAN CARLOS DE LA PEÑA" → "Juan Carlos de la Peña".
func nombrePropio(s string) string {
	palabras := strings.Fields(strings.ToLower(s))
	for n, p := range palabras {
		if n > 0 && (p == "de" || p == "del" || p == "la" || p == "las" || p == "los" || p == "y") {
			continue
		}
		palabras[n] = mayusculaInicial(p)
	}
	return strings.Join(palabras, " ")
}

var (
	separadorNombre = regexp.MustCompile(`[-']`)
	entreParentesis = regexp.MustCompile(`\([^)]*\)`)
)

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
	DNIs  []string `json:"dnis"`
	Sexos []string `json:"sexos"` // opcional: "F", "M" o "" por cada DNI
}

func (p pedidoDNIs) valido(tope int) string {
	if len(p.DNIs) == 0 || len(p.DNIs) > tope {
		return fmt.Sprintf("Mandá entre 1 y %d DNI.", tope)
	}
	if len(p.Sexos) > len(p.DNIs) {
		return "Sobran datos."
	}
	for _, sx := range p.Sexos {
		if sx != "" && sx != "F" && sx != "M" {
			return "Elegí el sexo: femenino o masculino."
		}
	}
	return ""
}

type respuestaPadron struct {
	Resultados []ResultadoPadron `json:"resultados"`
	Disponible bool              `json:"disponible"`
}

const maxDNIsPorPedido = maxPersonas

// padronPanel atiende POST /api/admin/padron (con sesión).
func (s *Server) padronPanel(w http.ResponseWriter, r *http.Request, cfg Config, db DB) {
	var in pedidoDNIs
	if !leerJSON(w, r, &in) {
		return
	}
	if msg := in.valido(maxDNIsPorPedido); msg != "" {
		writeJSON(w, http.StatusBadRequest, apiError{msg})
		return
	}
	res, ok := s.buscarVarios(r.Context(), cfg, db, in.DNIs, in.Sexos, true)
	writeJSON(w, http.StatusOK, respuestaPadron{res, ok})
}

// Límites de la consulta desde el link del huésped: alcanza de sobra para
// corregir varias veces, pero no para usar el link como buscador de nombres.
const (
	maxPadronPorLink = 15 // pedidos por día (cada uno, un DNI por persona)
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
	if msg := in.valido(tope); msg != "" {
		writeJSON(w, http.StatusBadRequest, apiError{msg})
		return
	}
	if !s.usarLimites(w, ctx, db,
		limite{fmt.Sprintf("padron:%d", inv.ID), maxPadronPorLink, 24 * time.Hour},
		limite{"padron-ip:" + ipDe(r), maxPadronPorIP, time.Hour}) {
		return
	}
	out, disponible := s.buscarVarios(ctx, cfg, db, in.DNIs, in.Sexos, false)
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
