package reservas

import (
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/base64"
	"encoding/pem"
	"encoding/xml"
	"html"
	"io"
	"math/big"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/smallstep/pkcs7"
)

// arcaFalso imita el WSAA y el padrón A13 de ARCA.
type arcaFalso struct {
	tickets   atomic.Int32
	consultas atomic.Int32
	caido     atomic.Bool
}

// Personas del padrón falso: DNI → claves → nombre
// (con fecha de fallecimiento si murió, y de nacimiento si se sabe). En los documentos viejos, dos
// personas distintas pueden tener el mismo número.
var padronFalso = map[string][][5]string{
	"30123456": {{"20301234569", "JUAN CARLOS", "PEREZ", "", "1983-05-14T00:00:00-03:00"}},
	"28999111": {{"27289991114", "MARIA DE LOS ANGELES", "RUIZ", "", "1981-11-02T12:00:00-03:00"}},
	"5927214":  {{"20059272145", "OSCAR ALBERTO", "GOMEZ"}, {"23059272144", "", "BENITEZ ROSA", "2019-03-02T00:00:00-03:00"}},
	"4234268":  {{"20042342689", "", "SOSA PEDRO", "2001-05-01T00:00:00-03:00"}, {"27042342683", "ANA", "DIAZ", "2010-01-01T00:00:00-03:00"}},
	"6111222":  {{"20061112225", "LUIS", "PAZ", "", "1950-01-20T00:00:00-03:00"}, {"27061112224", "ELENA", "VERA", "", "1952-07-08T00:00:00-03:00"}},
	"7333444":  {{"20073334445", "JOSE", "RIOS"}, {"20073334446", "MARCOS", "LUNA"}},
	// La misma persona: la CUIL trae todo en el apellido, en otro orden y sin acento
	"8444555": {{"23084445552", "", "DIAZ CARLOS ALBERTO"}, {"20084445551", "CARLOS ALBERTO", "DÍAZ"}},
	// Todo en el apellido, con coma y un símbolo raro
	"9555666": {{"27095556661", "", "PEÑA, MARIA JOSE (H)"}},
}

func (a *arcaFalso) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	cuerpo, _ := io.ReadAll(r.Body)
	w.Header().Set("Content-Type", "text/xml")
	falla := func(texto string) {
		w.WriteHeader(http.StatusInternalServerError)
		_, _ = io.WriteString(w, `<soap:Envelope xmlns:soap="http://schemas.xmlsoap.org/soap/envelope/"><soap:Body><soap:Fault>`+
			`<faultcode>soap:Server</faultcode><faultstring>`+texto+`</faultstring></soap:Fault></soap:Body></soap:Envelope>`)
	}
	if a.caido.Load() {
		w.WriteHeader(http.StatusServiceUnavailable)
		return
	}
	switch r.URL.Path {
	case "/wsaa":
		var env struct {
			CMS string `xml:"Body>loginCms>in0"`
		}
		if xml.Unmarshal(cuerpo, &env) != nil {
			falla("pedido ilegible")
			return
		}
		der, _ := base64.StdEncoding.DecodeString(env.CMS)
		p7, err := pkcs7.Parse(der)
		if err != nil || p7.Verify() != nil || !strings.Contains(string(p7.Content), "<service>ws_sr_padron_a13</service>") {
			falla("cms.bad")
			return
		}
		a.tickets.Add(1)
		ta := `<?xml version="1.0" encoding="UTF-8" standalone="yes"?><loginTicketResponse version="1.0"><header>` +
			`<expirationTime>2027-01-05T21:00:00.000-03:00</expirationTime></header>` +
			`<credentials><token>TOKEN-FALSO</token><sign>SIGN-FALSO</sign></credentials></loginTicketResponse>`
		_, _ = io.WriteString(w, `<soapenv:Envelope xmlns:soapenv="http://schemas.xmlsoap.org/soap/envelope/"><soapenv:Body>`+
			`<loginCmsResponse xmlns="http://wsaa.view.ua.seg.afip.gov"><loginCmsReturn>`+html.EscapeString(ta)+
			`</loginCmsReturn></loginCmsResponse></soapenv:Body></soapenv:Envelope>`)
	case "/padron":
		a.consultas.Add(1)
		var env struct {
			Lista struct {
				Token, Sign, CUIT string
				Documento         string `xml:"documento"`
			} `xml:"Body>getIdPersonaListByDocumento"`
			Persona struct {
				ID string `xml:"idPersona"`
			} `xml:"Body>getPersona"`
		}
		_ = xml.Unmarshal(cuerpo, &env)
		if !strings.Contains(string(cuerpo), "<token>TOKEN-FALSO</token>") || !strings.Contains(string(cuerpo), "<cuitRepresentada>27111111119</cuitRepresentada>") {
			falla("token o cuit inválidos")
			return
		}
		if d := env.Lista.Documento; d != "" {
			claves, ok := padronFalso[d]
			if !ok {
				falla("No existe persona con ese Documento")
				return
			}
			ids := ""
			for _, c := range claves {
				ids += "<idPersona>" + c[0] + "</idPersona>"
			}
			_, _ = io.WriteString(w, `<soap:Envelope xmlns:soap="http://schemas.xmlsoap.org/soap/envelope/"><soap:Body>`+
				`<ns2:getIdPersonaListByDocumentoResponse xmlns:ns2="http://a13.soap.ws.server.puc.sr/"><idPersonaListReturn>`+ids+
				`<metadata><fechaHora>2027-01-05T09:00:00-03:00</fechaHora></metadata></idPersonaListReturn>`+
				`</ns2:getIdPersonaListByDocumentoResponse></soap:Body></soap:Envelope>`)
			return
		}
		for _, claves := range padronFalso {
			for _, c := range claves {
				if c[0] == env.Persona.ID {
					_, _ = io.WriteString(w, `<soap:Envelope xmlns:soap="http://schemas.xmlsoap.org/soap/envelope/"><soap:Body>`+
						`<ns2:getPersonaResponse xmlns:ns2="http://a13.soap.ws.server.puc.sr/"><personaReturn><persona>`+
						`<apellido>`+c[2]+`</apellido><estadoClave>ACTIVO</estadoClave><idPersona>`+c[0]+`</idPersona>`+
						`<nombre>`+c[1]+`</nombre><fechaFallecimiento>`+c[3]+`</fechaFallecimiento><fechaNacimiento>`+c[4]+`</fechaNacimiento>`+
						`<tipoClave>CUIL</tipoClave></persona></personaReturn>`+
						`</ns2:getPersonaResponse></soap:Body></soap:Envelope>`)
					return
				}
			}
		}
		falla("No existe persona con ese Id")
	default:
		http.NotFound(w, r)
	}
}

// conARCA configura el entorno con un certificado de prueba y el ARCA falso.
func conARCA(t *testing.T, e *entorno) *arcaFalso {
	t.Helper()
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	tpl := &x509.Certificate{SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "magatia", SerialNumber: "CUIT 27111111119"},
		NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(24 * time.Hour)}
	der, err := x509.CreateCertificate(rand.Reader, tpl, tpl, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	a := &arcaFalso{}
	srv := httptest.NewServer(a)
	t.Cleanup(srv.Close)
	e.srv.ArcaURL = srv.URL
	e.env = map[string]string{
		"ARCA_CUIT": "27-11111111-9",
		"ARCA_CERT": string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})),
		"ARCA_KEY":  string(pem.EncodeToMemory(&pem.Block{Type: "RSA PRIVATE KEY", Bytes: x509.MarshalPKCS1PrivateKey(key)})),
	}
	return a
}

func TestNombrePropio(t *testing.T) {
	for in, want := range map[string]string{
		"MARIA DE LOS ANGELES RUIZ": "Maria de los Angeles Ruiz",
		"JUAN  O'BRIEN":             "Juan O'Brien",
		"ANA-LIA PEÑA":              "Ana-Lia Peña",
	} {
		if got := nombrePropio(in); got != want {
			t.Errorf("nombrePropio(%q) = %q, quería %q", in, got, want)
		}
	}
	for in, want := range map[string]string{"30.123.456": "30123456", "7 654 321": "7654321", "AB123456": "", "123": "", "0030123456": "30123456"} {
		if got := dniArgentino(in); got != want {
			t.Errorf("dniArgentino(%q) = %q, quería %q", in, got, want)
		}
	}
}

func TestPadronEnElLink(t *testing.T) {
	e := nuevoEntorno(t)
	arca := conARCA(t, e)
	e.ingresar()
	var g respuestaGuardado
	r := reservaDe("Juancito", "juan@example.com", "2027-02-27", "2027-03-02", "pendiente")
	r["personas"] = 3
	e.pedir("POST", "/api/admin/reservas", r, &g)
	id := itoa(g.Reserva.ID)
	var creada respuestaInvitacion
	e.pedir("POST", "/api/admin/reservas/"+id+"/invitacion", map[string]any{"secciones": []string{"acompanantes"}, "alCompletar": "pendiente", "enviarPor": "link"}, &creada)
	token := creada.Invitacion.Link[strings.Index(creada.Invitacion.Link, "#")+1:]

	var v VistaInvitacion
	e.pedir("GET", "/api/invitacion/"+token, nil, &v)
	if !v.Padron {
		t.Fatal("la página tiene que saber que se puede buscar por DNI")
	}

	// La página busca los nombres antes de mostrarlos
	var p respuestaPadron
	if code := e.pedir("POST", "/api/invitacion/"+token+"/padron", map[string]any{"dnis": []string{"30.123.456", "99887766", "PAS123"}}, &p); code != 200 {
		t.Fatalf("padrón: %d", code)
	}
	if !p.Disponible || len(p.Resultados) != 3 || p.Resultados[0].Nombre != "Juan Carlos Perez" || !p.Resultados[0].Encontrado ||
		p.Resultados[1].Encontrado || p.Resultados[2].DNI != "" {
		t.Fatalf("resultados: %+v", p)
	}
	if code := e.pedir("POST", "/api/invitacion/"+token+"/padron", map[string]any{"dnis": []string{"1", "2", "3", "4"}}, nil); code != http.StatusBadRequest {
		t.Fatalf("más DNI que personas: %d", code)
	}
	// Un número de un varón y de una mujer: el link pregunta antes de mostrar un nombre
	p = respuestaPadron{}
	e.pedir("POST", "/api/invitacion/"+token+"/padron", map[string]any{"dnis": []string{"6111222"}}, &p)
	if r := p.Resultados[0]; !r.ElegirSexo || r.Encontrado || r.Nombre != "" || r.Opciones != nil {
		t.Fatalf("link, sin elegir: %+v", r)
	}
	p = respuestaPadron{}
	e.pedir("POST", "/api/invitacion/"+token+"/padron", map[string]any{"dnis": []string{"6111222"}, "sexos": []string{"F"}}, &p)
	if r := p.Resultados[0]; r.Nombre != "Elena Vera" || !r.Encontrado || r.Opciones != nil {
		t.Fatalf("link, eligiendo mujer: %+v", r)
	}

	datos := map[string]any{"sexo": "M", "dni": "30123456", "nacionalidad": "AR", "telefono": "+54 343 4123456", "email": "juan@example.com",
		"acompanantes": []map[string]string{{"sexo": "M", "dni": "99887766", "nacionalidad": "AR"}, {"sexo": "M", "dni": "c1234567", "nacionalidad": "UY", "tipoDoc": "pasaporte", "nombre": "Ana Silva"}}}
	var err apiError
	if code := e.pedir("POST", "/api/invitacion/"+token, datos, &err); code != http.StatusBadRequest || !strings.Contains(err.Error, "persona 2") {
		t.Fatalf("DNI que no está en el padrón y sin nombre: %d %q", code, err.Error)
	}
	datos["acompanantes"].([]map[string]string)[0]["nombre"] = "Leo Pérez"
	datos["nombre"] = "Cualquier cosa" // el padrón manda
	if code := e.pedir("POST", "/api/invitacion/"+token, datos, &v); code != 200 {
		t.Fatalf("completar: %d", code)
	}
	var d detalleReserva
	e.pedir("GET", "/api/admin/reservas/"+id, nil, &d)
	h := d.Reserva.Huesped
	if h.Nombre != "Juan Carlos Perez" || h.Verificado == "" || h.DNI != "30123456" || h.Nacionalidad != "AR" {
		t.Fatalf("titular: %+v", h)
	}
	a := d.Acompanantes
	if len(a) != 2 || a[0].Nombre != "Leo Pérez" || a[0].Verificado != "" || a[1].DNI != "C1234567" || a[1].TipoDoc != "pasaporte" || a[1].Nacionalidad != "UY" {
		t.Fatalf("acompañantes: %+v", a)
	}

	// Se busca la persona con ese número y ese sexo: si el número es de una
	// mujer y eligieron varón, no es ella
	p = respuestaPadron{}
	e.pedir("POST", "/api/invitacion/"+token+"/padron", map[string]any{"dnis": []string{"28999111", "28999111"}, "sexos": []string{"M", "F"}}, &p)
	if r := p.Resultados; r[0].Encontrado || !r[0].NoCoincide || r[0].Nombre != "" || !r[1].Encontrado || r[1].NoCoincide {
		t.Fatalf("otro sexo: %+v", r)
	}
	if code := e.pedir("PUT", "/api/admin/reservas/"+id+"/personas", map[string]any{"titular": map[string]string{"sexo": "M", "dni": "28999111"}}, &err); code != http.StatusBadRequest || !strings.Contains(err.Error, "nombre") {
		t.Fatalf("otro sexo, sin nombre: %d %q", code, err.Error)
	}

	// Desde el panel: cargar todas las personas
	personas := map[string]any{
		"titular":      map[string]string{"sexo": "M", "dni": "30123456", "nacionalidad": "AR"},
		"acompanantes": []map[string]string{{"sexo": "F", "dni": "28.999.111"}, {"sexo": "M", "dni": "AB998877", "nacionalidad": "BR", "tipoDoc": "cedula", "nombre": "João Souza"}},
	}
	if code := e.pedir("PUT", "/api/admin/reservas/"+id+"/personas", personas, nil); code != 200 {
		t.Fatalf("personas desde el panel: %d", code)
	}
	e.pedir("GET", "/api/admin/reservas/"+id, nil, &d)
	if d.Acompanantes[0].Nombre != "Maria de los Angeles Ruiz" || d.Acompanantes[0].Verificado == "" || d.Acompanantes[1].Nombre != "João Souza" {
		t.Fatalf("personas: %+v", d.Acompanantes)
	}
	// Número de un varón y de una mujer: el sexo dice cuál es
	personas["acompanantes"] = []map[string]string{{"sexo": "F", "dni": "6111222", "nombre": "elena  vera"}}
	if code := e.pedir("PUT", "/api/admin/reservas/"+id+"/personas", personas, nil); code != 200 {
		t.Fatalf("persona elegida: %d", code)
	}
	e.pedir("GET", "/api/admin/reservas/"+id, nil, &d)
	if x := d.Acompanantes[0]; x.Nombre != "Elena Vera" || x.Verificado == "" {
		t.Fatalf("persona elegida: %+v", x)
	}
	personas["acompanantes"] = []map[string]string{{"sexo": "M", "dni": "6111222", "nombre": "Rosa Paz"}}
	if code := e.pedir("PUT", "/api/admin/reservas/"+id+"/personas", personas, nil); code != 200 {
		t.Fatalf("varón: %d", code)
	}
	d = detalleReserva{}
	e.pedir("GET", "/api/admin/reservas/"+id, nil, &d)
	if x := d.Acompanantes[0]; x.Nombre != "Luis Paz" || x.Verificado == "" || x.Sexo != "M" {
		t.Fatalf("varón: %+v", x)
	}
	personas["acompanantes"] = []map[string]string{{"sexo": "M", "dni": "30123456"}}
	if code := e.pedir("PUT", "/api/admin/reservas/"+id+"/personas", personas, &err); code != http.StatusBadRequest || !strings.Contains(err.Error, "mismo documento") {
		t.Fatalf("DNI repetido: %d %q", code, err.Error)
	}

	// Al editar la reserva con un DNI nuevo, el nombre pasa a ser el del padrón
	r2 := reservaDe("Otra", "", "2027-03-10", "2027-03-12", "pendiente")
	r2["huesped"].(map[string]any)["dni"] = "28999111"
	var g2 respuestaGuardado
	e.pedir("POST", "/api/admin/reservas", r2, &g2)
	if g2.Reserva.Huesped.Nombre != "Maria de los Angeles Ruiz" || g2.Reserva.Huesped.Verificado == "" {
		t.Fatalf("reserva con DNI desde el panel: %+v", g2.Reserva.Huesped)
	}

	// Documentos viejos con el mismo número: no cuentan los fallecidos; si
	// quedan un varón y una mujer, se elige; si son dos varones, no se adivina
	p = respuestaPadron{}
	e.pedir("POST", "/api/admin/padron", map[string]any{"dnis": []string{"5927214", "04234268", "6.111.222", "7333444"}}, &p)
	if r := p.Resultados; len(r) != 4 || r[0].Nombre != "Oscar Alberto Gomez" || r[0].ElegirSexo || len(r[0].Opciones) != 1 || r[0].Opciones[0].Sexo != "M" || r[1].Encontrado ||
		r[2].Encontrado || !r[2].ElegirSexo || len(r[2].Opciones) != 2 || r[2].Opciones[0] != (OpcionPadron{"F", "Elena Vera", "1952-07-08"}) ||
		r[3].Encontrado || r[3].ElegirSexo {
		t.Fatalf("documentos viejos: %+v", p.Resultados)
	}
	p = respuestaPadron{}
	e.pedir("POST", "/api/admin/padron", map[string]any{"dnis": []string{"008.444.555", "9555666"}}, &p)
	if r := p.Resultados; r[0].Nombre != "Carlos Alberto Díaz" || r[0].DNI != "8444555" || r[1].Nombre != "Maria Jose Peña" {
		t.Fatalf("nombres raros: %+v", p.Resultados)
	}
	antes := arca.consultas.Load()
	p = respuestaPadron{}
	e.pedir("POST", "/api/admin/padron", map[string]any{"dnis": []string{"6111222"}, "sexos": []string{"M"}}, &p)
	if r := p.Resultados[0]; r.Nombre != "Luis Paz" || !r.Encontrado || arca.consultas.Load() != antes {
		t.Fatalf("eligiendo varón (y con lo guardado): %+v", r)
	}
	if code := e.pedir("POST", "/api/admin/padron", map[string]any{"dnis": []string{"6111222"}, "sexos": []string{"X"}}, nil); code != http.StatusBadRequest {
		t.Fatalf("sexo inválido: %d", code)
	}

	// Lo que no se encontró se vuelve a preguntar después de una hora
	antes = arca.consultas.Load()
	e.pedir("POST", "/api/admin/padron", map[string]any{"dnis": []string{"12345678"}}, &p)
	e.pedir("POST", "/api/admin/padron", map[string]any{"dnis": []string{"012345678"}}, &p)
	if n := arca.consultas.Load() - antes; n != 1 {
		t.Fatalf("no encontrado, dentro de la hora: %d consultas", n)
	}
	e.now = e.now.Add(2 * time.Hour)
	e.pedir("POST", "/api/admin/padron", map[string]any{"dnis": []string{"12345678"}}, &p)
	if n := arca.consultas.Load() - antes; n != 2 {
		t.Fatalf("no encontrado, después de la hora: %d consultas", n)
	}
	e.now = e.now.Add(-2 * time.Hour)

	// Un solo ticket para todo (se guarda 12 horas)
	if n := arca.tickets.Load(); n != 1 {
		t.Fatalf("tickets pedidos: %d", n)
	}
	// Lo consultado en el último día no se vuelve a preguntar
	antes = arca.consultas.Load()
	e.pedir("POST", "/api/admin/padron", map[string]any{"dnis": []string{"30123456"}}, &p)
	if arca.consultas.Load() != antes || !p.Resultados[0].Encontrado {
		t.Fatal("tenía que usar lo guardado")
	}

	// Si ARCA no responde, se sigue con el nombre escrito a mano
	arca.caido.Store(true)
	e.pedir("POST", "/api/admin/padron", map[string]any{"dnis": []string{"11222333"}}, &p)
	if p.Disponible {
		t.Fatal("con ARCA caído, disponible tiene que ser false")
	}
	personas = map[string]any{"titular": map[string]string{"sexo": "M", "dni": "11222333", "nombre": "Escrito A Mano"}}
	if code := e.pedir("PUT", "/api/admin/reservas/"+id+"/personas", personas, nil); code != 200 {
		t.Fatalf("con ARCA caído: %d", code)
	}
}

func TestPadronSinConfigurar(t *testing.T) {
	e := nuevoEntorno(t)
	e.ingresar()
	var p respuestaPadron
	e.pedir("POST", "/api/admin/padron", map[string]any{"dnis": []string{"30123456"}}, &p)
	if p.Disponible || p.Resultados[0].Encontrado {
		t.Fatalf("sin ARCA: %+v", p)
	}
	var estado map[string]string
	e.pedir("GET", "/api/admin/arca", nil, &estado)
	if estado["estado"] != "sin_configurar" {
		t.Fatalf("estado: %v", estado)
	}
}

func TestFechaPadron(t *testing.T) {
	for in, want := range map[string]string{
		"1983-05-14T00:00:00-03:00": "1983-05-14", " 1983-05-14 ": "1983-05-14", "": "", "1983-13-01": "", "0001-01-01T00:00:00Z": "", "14/05/1983": "",
	} {
		if got := fechaPadron(in); got != want {
			t.Errorf("fechaPadron(%q) = %q, quería %q", in, got, want)
		}
	}
	// Lo guardado se vuelve a leer igual, y lo guardado antes (sin fecha) se sigue leyendo
	for _, d := range []datoPadron{
		{Nombre: "Juan Perez", Sexo: "M", Nacimiento: "1983-05-14"},
		{Nombre: "Juan Perez"},
		{PorSexo: map[string]string{"F": "Elena Vera", "M": "Luis Paz"}, NacPorSexo: map[string]string{"F": "1952-07-08"}},
	} {
		if got := leerDatoPadron(d.guardado()); got.Nombre != d.Nombre || got.Sexo != d.Sexo || got.Nacimiento != d.Nacimiento ||
			got.PorSexo["F"] != d.PorSexo["F"] || got.NacPorSexo["F"] != d.NacPorSexo["F"] {
			t.Errorf("guardado %q → %+v", d.guardado(), got)
		}
	}
	for viejo, want := range map[string]datoPadron{
		"Juan Perez": {Nombre: "Juan Perez"}, `{"M":"Juan Perez"}`: {Nombre: "Juan Perez", Sexo: "M"},
	} {
		if got := leerDatoPadron(viejo); got.Nombre != want.Nombre || got.Sexo != want.Sexo {
			t.Errorf("viejo %q → %+v", viejo, got)
		}
	}
	if (datoPadron{}).guardado() != "" {
		t.Error("sin nadie se guarda vacío")
	}
}

// La fecha de nacimiento sale de ARCA junto con el nombre: se guarda en la
// ficha de cada persona, el huésped no la ve ni la puede cambiar, y si ARCA
// no responde queda la que había.
func TestNacimientoDelPadron(t *testing.T) {
	e := nuevoEntorno(t)
	arca := conARCA(t, e)
	e.ingresar()
	var g respuestaGuardado
	r := reservaDe("Juancito", "juan@example.com", "2027-02-27", "2027-03-02", "pendiente")
	r["personas"] = 4
	e.pedir("POST", "/api/admin/reservas", r, &g)
	id := itoa(g.Reserva.ID)

	personas := map[string]any{
		"titular": map[string]string{"sexo": "M", "dni": "30123456", "nacimiento": "2001-01-01"},
		"acompanantes": []map[string]string{{"sexo": "F", "dni": "28999111"}, {"sexo": "F", "dni": "6111222"},
			{"sexo": "F", "dni": "C1234567", "nacionalidad": "UY", "tipoDoc": "pasaporte", "nombre": "Ana Silva", "nacimiento": "2001-01-01"}},
	}
	if code := e.pedir("PUT", "/api/admin/reservas/"+id+"/personas", personas, nil); code != 200 {
		t.Fatalf("personas: %d", code)
	}
	revisar := func(cuando string) {
		t.Helper()
		var d detalleReserva
		e.pedir("GET", "/api/admin/reservas/"+id, nil, &d)
		a := d.Acompanantes
		if d.Reserva.Huesped.Nacimiento != "1983-05-14" || len(a) != 3 || a[0].Nacimiento != "1981-11-02" ||
			a[1].Nacimiento != "1952-07-08" || a[1].Nombre != "Elena Vera" || a[2].Nacimiento != "" {
			t.Fatalf("%s: titular %+v, acompañantes %+v", cuando, d.Reserva.Huesped, a)
		}
	}
	revisar("desde el panel")
	var ex Expediente
	e.pedir("GET", "/api/admin/expediente?clave=doc:AR:28999111", nil, &ex)
	if ex.Persona.Nacimiento != "1981-11-02" {
		t.Fatalf("expediente de una acompañante: %+v", ex.Persona)
	}

	// El link del huésped muestra la fecha (para confirmar quién es) y lo que mande no cuenta
	var creada respuestaInvitacion
	e.pedir("POST", "/api/admin/reservas/"+id+"/invitacion", map[string]any{"secciones": []string{"acompanantes"}, "alCompletar": "pendiente", "enviarPor": "link"}, &creada)
	token := creada.Invitacion.Link[strings.Index(creada.Invitacion.Link, "#")+1:]
	var vl VistaInvitacion
	e.pedir("GET", "/api/invitacion/"+token, nil, &vl)
	if vl.Nacimiento != "1983-05-14" || len(vl.Acompanantes) != 3 || vl.Acompanantes[0].Nacimiento != "1981-11-02" {
		t.Fatalf("el link: %+v", vl)
	}
	var pl respuestaPadron
	e.pedir("POST", "/api/invitacion/"+token+"/padron", map[string]any{"dnis": []string{"6111222", "30123456"}, "sexos": []string{"F", "M"}}, &pl)
	if r := pl.Resultados; r[0].Nacimiento != "1952-07-08" || r[1].Nacimiento != "1983-05-14" {
		t.Fatalf("padrón en el link: %+v", r)
	}
	datos := map[string]any{"sexo": "M", "dni": "30123456", "nacionalidad": "AR", "telefono": "+54 343 4123456", "email": "juan@example.com",
		"nacimiento": "1999-09-09",
		"acompanantes": []map[string]string{{"sexo": "F", "dni": "28999111", "nacimiento": "1999-09-09"}, {"sexo": "F", "dni": "6111222"},
			{"sexo": "F", "dni": "C1234567", "nacionalidad": "UY", "tipoDoc": "pasaporte", "nombre": "Ana Silva", "nacimiento": "1999-09-09"}}}
	e.ultimosMails()
	if code := e.pedir("POST", "/api/invitacion/"+token, datos, nil); code != 200 {
		t.Fatalf("completar el link: %d", code)
	}
	revisar("desde el link")
	// Los mails (al dueño y la copia al huésped) traen la fecha abajo del documento
	mails := e.ultimosMails()
	if len(mails) == 0 {
		t.Fatal("no salió ningún mail")
	}
	for _, m := range mails {
		if !strings.Contains(m.Text, "Fecha de nacimiento") || !strings.Contains(m.Text, "14/05/1983") || !strings.Contains(m.Text, "fecha de nacimiento 02/11/1981") {
			t.Fatalf("mail %q sin las fechas:\n%s", m.Subject, m.Text)
		}
	}

	// ARCA no responde: lo que ya estaba queda
	arca.caido.Store(true)
	if _, err := e.db.SQL.Exec(`DELETE FROM padron`); err != nil {
		t.Fatal(err)
	}
	// (sin ARCA, el nombre de cada uno se escribe a mano)
	sinARCA := map[string]any{
		"titular": map[string]string{"sexo": "M", "dni": "30123456", "nombre": "Juan Carlos Perez"},
		"acompanantes": []map[string]string{{"sexo": "F", "dni": "28999111", "nombre": "Maria de los Angeles Ruiz"},
			{"sexo": "F", "dni": "6111222", "nombre": "Elena Vera"},
			{"sexo": "F", "dni": "C1234567", "nacionalidad": "UY", "tipoDoc": "pasaporte", "nombre": "Ana Silva"}},
	}
	if code := e.pedir("PUT", "/api/admin/reservas/"+id+"/personas", sinARCA, nil); code != 200 {
		t.Fatalf("personas sin ARCA: %d", code)
	}
	revisar("sin ARCA")
}
