package reservas

import "testing"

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
