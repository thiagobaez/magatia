package reservas

import (
	"net/http"
	"strings"
	"testing"
)

// El link no puede marcar a nadie como que no vino: eso es solo del panel.
func TestElLinkNoMarcaQuienNoVino(t *testing.T) {
	in := RespuestaHuesped{Telefono: "+54 343 4123456", Email: "juan@example.com",
		Acompanantes: []Acompanante{{Nombre: "Ana Gómez", DNI: "31111222", NoVino: true}}}
	inv := Invitacion{Secciones: []string{SeccionAcompanantes}}
	if msg := in.limpiar(inv, Reserva{Personas: 2}); msg != "" {
		t.Fatalf("limpiar: %q", msg)
	}
	if in.Acompanantes[0].NoVino {
		t.Fatal("el link marcó a un acompañante como que no vino")
	}
}

// Un mail es una sola dirección: nada que la separe en varias.
func TestMailsConSimbolos(t *testing.T) {
	for _, m := range []string{"a@b.com,c@d.com", "a@b.com;c@d.com", "<a@b.com>", `"a"@b.com`, "a@b.com>,<c@d.com", "a b@c.com"} {
		if emailRe.MatchString(m) {
			t.Errorf("%q pasó como mail válido", m)
		}
	}
	for _, m := range []string{"juan.perez+reservas@gmail.com", "ana_gomez@mail.com.ar", "o'neil@example.ie"} {
		if !emailRe.MatchString(m) {
			t.Errorf("%q no pasó y es un mail válido", m)
		}
	}
}

// Los ingresos repartidos por noche suman exactamente el total de la reserva.
func TestIngresosSinPerderPesos(t *testing.T) {
	e := nuevoEntorno(t)
	e.ingresar()
	r := reservaDe("Lucía", "", "2027-05-20", "2027-05-27", "confirmada") // 7 noches
	r["precio"] = 900000
	if code := e.pedir("POST", "/api/admin/reservas", r, nil); code != http.StatusCreated {
		t.Fatalf("crear: %d", code)
	}
	var st estadisticas
	e.pedir("GET", "/api/admin/estadisticas?anio=2027", nil, &st)
	if st.Meses[4].Ingresos != 900000 || st.Total.Ingresos != 900000 {
		t.Fatalf("mayo = %d, total = %d", st.Meses[4].Ingresos, st.Total.Ingresos)
	}
}

// La lista del panel dice en qué quedó el link de cada reserva
func TestListaConEstadoDelLink(t *testing.T) {
	e := nuevoEntorno(t)
	e.ingresar()
	var g, sin respuestaGuardado
	e.pedir("POST", "/api/admin/reservas", reservaDe("Marta Ruiz", "", "2027-02-27", "2027-03-02", "pendiente"), &g)
	e.pedir("POST", "/api/admin/reservas", reservaDe("Juan Gil", "", "2027-03-10", "2027-03-12", "pendiente"), &sin)
	estadoDe := func(id int64) string {
		var l listaReservas
		e.pedir("GET", "/api/admin/reservas", nil, &l)
		for _, r := range l.Reservas {
			if r.ID == id {
				return r.LinkEstado
			}
		}
		t.Fatalf("no está la reserva %d", id)
		return ""
	}
	var creada respuestaInvitacion
	e.pedir("POST", "/api/admin/reservas/"+itoa(g.Reserva.ID)+"/invitacion", map[string]any{"secciones": []string{}, "alCompletar": "pendiente", "enviarPor": "link"}, &creada)
	if got := estadoDe(g.Reserva.ID); got != "enviado" {
		t.Fatalf("recién mandado: %q", got)
	}
	if got := estadoDe(sin.Reserva.ID); got != "" {
		t.Fatalf("sin link: %q", got)
	}
	token := creada.Invitacion.Link[strings.Index(creada.Invitacion.Link, "#")+1:]
	datos := map[string]any{"nombre": "Marta Ruiz", "sexo": "M", "dni": "28999111", "telefono": "343 4123456", "email": "marta@example.com"}
	e.pedir("POST", "/api/invitacion/"+token, datos, nil)
	if got := estadoDe(g.Reserva.ID); got != "completado" {
		t.Fatalf("completado: %q", got)
	}
}
