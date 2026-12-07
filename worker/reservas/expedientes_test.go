package reservas

import (
	"context"
	"net/http"
	"net/url"
	"strings"
	"testing"
)

func TestExpedienteYYaVinoAntes(t *testing.T) {
	e := nuevoEntorno(t)
	e.ingresar()
	crear := func(nombre, dni, llegada, salida string, acomp []map[string]string) int64 {
		t.Helper()
		r := reservaDe(nombre, "", llegada, salida, "confirmada")
		r["huesped"].(map[string]any)["dni"] = dni
		var g respuestaGuardado
		if code := e.pedir("POST", "/api/admin/reservas", r, &g); code != http.StatusCreated {
			t.Fatalf("crear %s: %d", nombre, code)
		}
		if acomp != nil {
			personas := map[string]any{"titular": map[string]string{"nombre": nombre, "sexo": "M", "dni": dni}, "acompanantes": acomp}
			if code := e.pedir("PUT", "/api/admin/reservas/"+itoa(g.Reserva.ID)+"/personas", personas, nil); code != 200 {
				t.Fatalf("personas %s: %d", nombre, code)
			}
		}
		return g.Reserva.ID
	}
	// Ana reserva en noviembre y viene con Beto; en marzo reserva Beto y viene con Ana
	crear("Ana Gómez", "30.111.222", "2026-11-10", "2026-11-13", []map[string]string{{"nombre": "Beto Ruiz", "sexo": "M", "dni": "28111222"}})
	marzo := crear("Beto Ruiz", "28111222", "2027-03-01", "2027-03-05", []map[string]string{{"nombre": "Ana Gómez", "sexo": "M", "dni": "30111222"},
		{"nombre": "Carla Souza", "sexo": "M", "dni": "XY123456", "nacionalidad": "BR", "tipoDoc": "pasaporte"}})

	var d detalleReserva
	e.pedir("GET", "/api/admin/reservas/"+itoa(marzo), nil, &d)
	if len(d.Antecedentes) != 2 || d.Antecedentes[0].Nombre != "Beto Ruiz" || d.Antecedentes[0].Veces != 1 ||
		d.Antecedentes[1].Nombre != "Ana Gómez" || d.Antecedentes[1].Ultima != "2026-11-10" {
		t.Fatalf("antecedentes: %+v", d.Antecedentes)
	}

	var ex Expediente
	if code := e.pedir("GET", "/api/admin/expediente?clave="+url.QueryEscape("doc:AR:30111222"), nil, &ex); code != 200 {
		t.Fatalf("expediente: %d", code)
	}
	if ex.Persona.Nombre != "Ana Gómez" || ex.Persona.Veces != 1 || ex.Persona.Proxima != "2027-03-01" || len(ex.Estadias) != 2 || ex.Noches != 3 ||
		ex.Estadias[0].Reservo || ex.Estadias[0].Titular != "Beto Ruiz" || len(ex.Estadias[0].Con) != 2 ||
		!ex.Estadias[1].Reservo || ex.Estadias[1].Con[0] != "Beto Ruiz" {
		t.Fatalf("expediente de Ana: %+v", ex)
	}

	// La búsqueda encuentra también a quien solo vino de acompañante
	var lista struct{ Personas []PersonaResumen }
	e.pedir("GET", "/api/admin/personas?q=souza", nil, &lista)
	if len(lista.Personas) != 1 || lista.Personas[0].Clave != "doc:BR:XY123456" || lista.Personas[0].Veces != 0 || lista.Personas[0].Proxima != "2027-03-01" {
		t.Fatalf("buscar acompañante: %+v", lista.Personas)
	}
	e.pedir("GET", "/api/admin/personas?q=30.111", nil, &lista)
	if len(lista.Personas) != 1 || lista.Personas[0].Nombre != "Ana Gómez" {
		t.Fatalf("buscar por DNI con puntos: %+v", lista.Personas)
	}
	// Beto no vino en noviembre: deja de contar como que ya vino, y sigue
	// marcado aunque se vuelvan a guardar las personas
	nov := ex.Estadias[1].ReservaID
	if code := e.pedir("PUT", "/api/admin/reservas/"+itoa(nov)+"/asistencia", map[string]any{"clave": "doc:AR:28111222", "vino": false}, nil); code != http.StatusNoContent {
		t.Fatalf("marcar que no vino: %d", code)
	}
	e.pedir("PUT", "/api/admin/reservas/"+itoa(nov)+"/personas", map[string]any{"titular": map[string]string{"nombre": "Ana Gómez", "sexo": "M", "dni": "30111222"},
		"acompanantes": []map[string]string{{"nombre": "Beto Ruiz", "sexo": "M", "dni": "28.111.222"}}}, nil)
	var dn detalleReserva
	e.pedir("GET", "/api/admin/reservas/"+itoa(nov), nil, &dn)
	if !dn.Acompanantes[0].NoVino {
		t.Fatal("al volver a guardar las personas se perdió que no vino")
	}
	e.pedir("GET", "/api/admin/reservas/"+itoa(marzo), nil, &d)
	if len(d.Antecedentes) != 1 || d.Antecedentes[0].Nombre != "Ana Gómez" {
		t.Fatalf("antecedentes sin Beto: %+v", d.Antecedentes)
	}
	var exB Expediente
	e.pedir("GET", "/api/admin/expediente?clave="+url.QueryEscape("doc:AR:28111222"), nil, &exB)
	if exB.Persona.Veces != 0 || exB.Estadias[1].Vino {
		t.Fatalf("expediente de Beto: %+v", exB)
	}
	// La titular tampoco vino
	e.pedir("PUT", "/api/admin/reservas/"+itoa(nov)+"/asistencia", map[string]any{"clave": "doc:AR:30111222", "vino": false}, nil)
	e.pedir("GET", "/api/admin/reservas/"+itoa(nov), nil, &dn)
	if !dn.Reserva.TitularNoVino {
		t.Fatal("titular que no vino")
	}
	if code := e.pedir("PUT", "/api/admin/reservas/"+itoa(nov)+"/asistencia", map[string]any{"clave": "doc:AR:1", "vino": false}, nil); code != http.StatusNotFound {
		t.Fatalf("persona que no está: %d", code)
	}
	if code := e.pedir("GET", "/api/admin/expediente?clave=x", nil, nil); code != http.StatusBadRequest {
		t.Fatalf("clave inválida: %d", code)
	}
}

func TestUnaPersonaUnaFicha(t *testing.T) {
	e := nuevoEntorno(t)
	e.ingresar()
	contar := func() int {
		var n int
		_ = e.db.SQL.QueryRow(`SELECT COUNT(*) FROM huespedes`).Scan(&n)
		return n
	}
	crear := func(h map[string]any, llegada, salida string, personas int) respuestaGuardado {
		t.Helper()
		r := map[string]any{"tipo": "reserva", "estado": "pendiente", "llegada": llegada, "salida": salida, "personas": personas, "huesped": h}
		var g respuestaGuardado
		if code := e.pedir("POST", "/api/admin/reservas", r, &g); code != http.StatusCreated {
			t.Fatalf("crear: %d", code)
		}
		return g
	}
	link := func(id int64) string {
		var c respuestaInvitacion
		e.pedir("POST", "/api/admin/reservas/"+itoa(id)+"/invitacion", map[string]any{"secciones": []string{"acompanantes"}, "alCompletar": "pendiente", "enviarPor": "link"}, &c)
		return c.Invitacion.Link[strings.Index(c.Invitacion.Link, "#")+1:]
	}

	// 1. Ana reserva por teléfono; 2. vuelve y deja el mail: misma ficha, con los dos datos
	r1 := crear(map[string]any{"nombre": "Ana Gómez", "sexo": "M", "dni": "30111222", "telefono": "343 111-1111"}, "2027-02-10", "2027-02-12", 2)
	r2 := crear(map[string]any{"nombre": "Ana G.", "sexo": "M", "dni": "30.111.222", "email": "ana@example.com"}, "2027-03-01", "2027-03-03", 2)
	if r2.Reserva.HuespedID != r1.Reserva.HuespedID || contar() != 1 {
		t.Fatalf("Ana tiene que tener una sola ficha: %d y %d (%d fichas)", r1.Reserva.HuespedID, r2.Reserva.HuespedID, contar())
	}
	if h := r2.Reserva.Huesped; h.Email != "ana@example.com" || h.Telefono != "343 111-1111" {
		t.Fatalf("ficha de Ana: %+v", h)
	}
	ana := r1.Reserva.HuespedID

	// Leo viene de acompañante de Ana
	e.pedir("PUT", "/api/admin/reservas/"+itoa(r2.Reserva.ID)+"/personas", map[string]any{"titular": map[string]string{"nombre": "Ana Gómez", "sexo": "M", "dni": "30111222"},
		"acompanantes": []map[string]string{{"nombre": "Leo Pérez", "sexo": "M", "dni": "50222333"}}}, nil)

	// 3. Después Leo reserva él: el panel carga solo el nombre y Leo completa el link
	r3 := crear(map[string]any{"nombre": "Leo"}, "2027-04-01", "2027-04-03", 1)
	tok := link(r3.Reserva.ID)
	if code := e.pedir("POST", "/api/invitacion/"+tok, map[string]any{"nombre": "Leo Pérez", "sexo": "M", "dni": "50222333", "telefono": "+54 343 222-2222", "email": "leo@example.com"}, nil); code != 200 {
		t.Fatalf("Leo completa el link: %d", code)
	}
	var ex Expediente
	e.pedir("GET", "/api/admin/expediente?clave=doc:AR:50222333", nil, &ex)
	if len(ex.Estadias) != 2 || ex.Persona.Email != "leo@example.com" || ex.Persona.Telefono != "+54 343 222-2222" {
		t.Fatalf("expediente de Leo (acompañante y después titular): %+v", ex)
	}

	// 4. Ana vuelve: el panel crea la reserva con un nombre y ella completa con su DNI y un teléfono nuevo
	r4 := crear(map[string]any{"nombre": "Anita"}, "2027-05-01", "2027-05-03", 1)
	provisoria := r4.Reserva.HuespedID
	antes := contar()
	e.pedir("POST", "/api/invitacion/"+link(r4.Reserva.ID), map[string]any{"nombre": "Ana Gómez", "sexo": "M", "dni": "30111222", "telefono": "+54 343 999-9999", "email": "ana@example.com"}, nil)
	var d detalleReserva
	e.pedir("GET", "/api/admin/reservas/"+itoa(r4.Reserva.ID), nil, &d)
	if d.Reserva.HuespedID != ana || contar() != antes-1 {
		t.Fatalf("la reserva tenía que pasar a la ficha de Ana y borrarse la provisoria %d: ficha %d, %d fichas", provisoria, d.Reserva.HuespedID, contar())
	}
	if h := d.Reserva.Huesped; h.Telefono != "+54 343 999-9999" || h.Email != "ana@example.com" || h.Nombre != "Ana Gómez" {
		t.Fatalf("datos de Ana después de volver: %+v", h)
	}

	// 5. El panel eligió la ficha de Ana por error, pero completa Marta: no se pisan los datos de Ana
	r5 := crear(map[string]any{"id": ana, "nombre": "Ana Gómez", "dni": "30111222", "telefono": "+54 343 999-9999", "email": "ana@example.com"}, "2027-06-01", "2027-06-03", 1)
	e.pedir("POST", "/api/invitacion/"+link(r5.Reserva.ID), map[string]any{"nombre": "Marta Ruiz", "sexo": "M", "dni": "28999111", "telefono": "+54 343 555-5555", "email": "marta@example.com"}, nil)
	e.pedir("GET", "/api/admin/reservas/"+itoa(r5.Reserva.ID), nil, &d)
	if d.Reserva.HuespedID == ana || d.Reserva.Huesped.Nombre != "Marta Ruiz" {
		t.Fatalf("Marta tenía que quedar en su propia ficha: %+v", d.Reserva.Huesped)
	}
	e.pedir("GET", "/api/admin/reservas/"+itoa(r1.Reserva.ID), nil, &d)
	if h := d.Reserva.Huesped; h.DNI != "30111222" || h.Email != "ana@example.com" || h.Nombre != "Ana Gómez" {
		t.Fatalf("la ficha de Ana se tocó: %+v", h)
	}

	// 6. Una ficha repetida de antes (mismo DNI): al corregirla se junta con la de Ana
	res, err := e.db.SQL.Exec(`INSERT INTO huespedes (nombre, dni, notas, creado) VALUES ('Ana vieja', '30.111.222', 'Pide cuna', '2026-01-01T00:00:00Z')`)
	if err != nil {
		t.Fatal(err)
	}
	vieja, _ := res.LastInsertId()
	r6 := crear(map[string]any{"nombre": "Xavier"}, "2027-07-01", "2027-07-03", 1)
	_, _ = e.db.SQL.Exec(`UPDATE reservas SET huesped_id = ? WHERE id = ?`, vieja, r6.Reserva.ID)
	var hj Huesped
	if code := e.pedir("PUT", "/api/admin/huespedes/"+itoa(vieja), map[string]any{"nombre": "Ana Gómez", "sexo": "M", "dni": "30111222", "notas": "Pide cuna"}, &hj); code != 200 || hj.ID != ana {
		t.Fatalf("juntar ficha repetida: %d %+v", code, hj)
	}
	e.pedir("GET", "/api/admin/reservas/"+itoa(r6.Reserva.ID), nil, &d)
	if d.Reserva.HuespedID != ana || !strings.Contains(d.Reserva.Huesped.Notas, "Pide cuna") || d.Reserva.Huesped.Telefono == "" {
		t.Fatalf("después de juntar: %+v", d.Reserva.Huesped)
	}
	var queda int
	_ = e.db.SQL.QueryRow(`SELECT COUNT(*) FROM huespedes WHERE id = ?`, vieja).Scan(&queda)
	if queda != 0 {
		t.Fatal("la ficha repetida tenía que borrarse")
	}

	// La búsqueda muestra a Ana una sola vez
	var lista struct{ Personas []PersonaResumen }
	e.pedir("GET", "/api/admin/personas?q=ana", nil, &lista)
	if len(lista.Personas) != 1 {
		t.Fatalf("Ana aparece %d veces", len(lista.Personas))
	}
}

func TestAgregarPersonaCambiaElPrecio(t *testing.T) {
	e := nuevoEntorno(t)
	e.ingresar()
	r := reservaDe("Ana Gómez", "ana@example.com", "2027-03-10", "2027-03-12", "confirmada")
	r["personas"], r["precio"] = 2, 200000
	var g respuestaGuardado
	e.pedir("POST", "/api/admin/reservas", r, &g)
	id := itoa(g.Reserva.ID)
	e.ultimosMails()
	tres := []map[string]string{{"nombre": "Leo Pérez", "sexo": "M", "dni": "50222333"}, {"nombre": "Eva Pérez", "sexo": "M", "dni": "51222333"}}
	if code := e.pedir("PUT", "/api/admin/reservas/"+id+"/personas", map[string]any{"titular": map[string]string{"nombre": "Ana Gómez", "sexo": "M", "dni": "30111222"},
		"acompanantes": tres, "personas": 2}, nil); code != http.StatusBadRequest {
		t.Fatalf("menos personas que las cargadas: %d", code)
	}
	var out struct {
		Reserva Reserva `json:"reserva"`
		Mail    string  `json:"mail"`
	}
	if code := e.pedir("PUT", "/api/admin/reservas/"+id+"/personas", map[string]any{"titular": map[string]string{"nombre": "Ana Gómez", "sexo": "M", "dni": "30111222"},
		"acompanantes": tres, "personas": 3, "precio": 260000}, &out); code != 200 {
		t.Fatalf("agregar persona con precio nuevo: %d", code)
	}
	if out.Reserva.Personas != 3 || out.Reserva.Precio != 260000 || out.Mail != "enviado" {
		t.Fatalf("reserva: %+v, mail %q", out.Reserva, out.Mail)
	}
	m := e.ultimosMails()
	if len(m) != 1 || m[0].To[0] != "ana@example.com" || !strings.Contains(m[0].HTML, "260.000") {
		t.Fatalf("aviso al huésped del cambio: %+v", m)
	}
	// Mismo precio: solo cambian las personas, sin otro mail de precio
	if code := e.pedir("PUT", "/api/admin/reservas/"+id+"/personas", map[string]any{"titular": map[string]string{"nombre": "Ana Gómez", "sexo": "M", "dni": "30111222"},
		"acompanantes": tres, "personas": 3, "precio": 260000}, &out); code != 200 || len(e.ultimosMails()) != 0 {
		t.Fatalf("sin cambios no se manda nada: %d", code)
	}
}

func TestValidaciones(t *testing.T) {
	e := nuevoEntorno(t)
	e.ingresar()
	r := reservaDe("Ana Gómez", "ana@example.com", "2027-03-10", "2027-03-12", "confirmada")
	r["personas"], r["precio"] = 2, 200000
	var g respuestaGuardado
	e.pedir("POST", "/api/admin/reservas", r, &g)
	id := itoa(g.Reserva.ID)
	mal := func(que, metodo, ruta string, body any, contiene string) {
		t.Helper()
		var er apiError
		if code := e.pedir(metodo, ruta, body, &er); code != http.StatusBadRequest || !strings.Contains(er.Error, contiene) {
			t.Fatalf("%s: %d %q", que, code, er.Error)
		}
	}
	titular := map[string]string{"nombre": "Ana Gómez", "sexo": "M", "dni": "30111222"}
	personas := func(acomp ...map[string]string) map[string]any {
		return map[string]any{"titular": titular, "acompanantes": acomp}
	}

	// Personas
	mal("DNI repetido", "PUT", "/api/admin/reservas/"+id+"/personas", personas(map[string]string{"nombre": "Otra", "sexo": "M", "dni": "30.111.222"}), "mismo documento")
	mal("sin sexo", "PUT", "/api/admin/reservas/"+id+"/personas", personas(map[string]string{"nombre": "Leo Pérez", "dni": "50222333"}), "sexo de la persona 2")
	mal("sexo inventado", "PUT", "/api/admin/reservas/"+id+"/personas", personas(map[string]string{"sexo": "X", "nombre": "Leo Pérez", "dni": "50222333"}), "sexo de la persona 2")
	mal("DNI inventado", "PUT", "/api/admin/reservas/"+id+"/personas", personas(map[string]string{"nombre": "Leo Pérez", "sexo": "M", "dni": "11111111"}), "DNI")
	mal("nombre con números", "PUT", "/api/admin/reservas/"+id+"/personas", personas(map[string]string{"nombre": "Leo 2", "sexo": "M", "dni": "50222333"}), "números")
	mal("más personas sin confirmar el precio", "PUT", "/api/admin/reservas/"+id+"/personas",
		personas(map[string]string{"nombre": "Leo Pérez", "sexo": "M", "dni": "50222333"}, map[string]string{"nombre": "Eva Pérez", "sexo": "M", "dni": "51222333"}), "precio")
	if code := e.pedir("PUT", "/api/admin/reservas/"+id+"/personas", personas(map[string]string{"nombre": "Leo Pérez", "sexo": "M", "dni": "50222333"}), nil); code != 200 {
		t.Fatalf("personas bien: %d", code)
	}

	// Reserva: no menos personas que las cargadas, ni precio menor a lo pagado
	editar := map[string]any{"tipo": "reserva", "estado": "confirmada", "llegada": "2027-03-10", "salida": "2027-03-12", "personas": 1, "precio": 200000,
		"huesped": map[string]any{"id": g.Reserva.HuespedID, "nombre": "Ana Gómez", "dni": "30111222", "email": "ana@example.com"}}
	mal("menos personas que las cargadas", "PUT", "/api/admin/reservas/"+id, editar, "Hay 2 personas")
	e.pedir("POST", "/api/admin/reservas/"+id+"/pagos", map[string]any{"fecha": "2027-01-05", "monto": 150000, "concepto": "Seña"}, nil)
	editar["personas"], editar["precio"] = 2, 100000
	mal("precio menor a lo pagado", "PUT", "/api/admin/reservas/"+id, editar, "Ya pagó")
	mal("nombre de huésped inválido", "PUT", "/api/admin/reservas/"+id, map[string]any{"tipo": "reserva", "llegada": "2027-03-10", "salida": "2027-03-12",
		"huesped": map[string]any{"nombre": "123"}}, "nombre")

	// Pagos
	mal("saldo de más", "POST", "/api/admin/reservas/"+id+"/pagos", map[string]any{"fecha": "2027-01-05", "monto": 60000, "concepto": "Saldo"}, "falta pagar ($ 50.000)")
	mal("pago con fecha futura", "POST", "/api/admin/reservas/"+id+"/pagos", map[string]any{"fecha": "2027-02-01", "monto": 1000, "concepto": "Saldo"}, "todavía no pasó")
	if code := e.pedir("POST", "/api/admin/reservas/"+id+"/pagos", map[string]any{"fecha": "2027-01-05", "monto": 60000, "concepto": "Noche extra"}, nil); code != http.StatusCreated {
		t.Fatalf("otro cobro (más allá del total): %d", code)
	}

	// Quién vino: solo cuando la estadía empezó
	mal("asistencia antes de llegar", "PUT", "/api/admin/reservas/"+id+"/asistencia", map[string]any{"clave": "doc:AR:50222333", "vino": false}, "ya empezó")

	// Una persona no puede estar en dos reservas que se pisan
	otra := reservaDe("Pepe Ruiz", "", "2027-03-11", "2027-03-13", "pendiente")
	var g2 respuestaGuardado
	e.pedir("POST", "/api/admin/reservas", map[string]any{"tipo": otra["tipo"], "estado": "pendiente", "llegada": "2027-03-11", "salida": "2027-03-13",
		"personas": 2, "huesped": otra["huesped"], "forzar": true}, &g2)
	mal("misma persona en dos reservas a la vez", "PUT", "/api/admin/reservas/"+itoa(g2.Reserva.ID)+"/personas",
		map[string]any{"titular": map[string]string{"nombre": "Pepe Ruiz", "sexo": "M", "dni": "28111222"}, "acompanantes": []map[string]string{{"nombre": "Leo Pérez", "sexo": "M", "dni": "50222333"}}}, "ya está en otra reserva")
}

// Desde Huéspedes se corrigen los datos de cualquier persona (también de quien
// solo vino de acompañante): su ficha y, donde vino de acompañante, su nombre y
// documento. Nada queda sin su huésped.
func TestCorregirPersona(t *testing.T) {
	e := nuevoEntorno(t)
	e.ingresar()
	r := map[string]any{"tipo": "reserva", "estado": "pendiente", "llegada": "2027-02-10", "salida": "2027-02-12", "personas": 2,
		"huesped": map[string]any{"nombre": "Ana Gómez", "sexo": "F", "dni": "30111222"}}
	var g respuestaGuardado
	e.pedir("POST", "/api/admin/reservas", r, &g)
	e.pedir("PUT", "/api/admin/reservas/"+itoa(g.Reserva.ID)+"/personas", map[string]any{"titular": map[string]string{"nombre": "Ana Gómez", "sexo": "F", "dni": "30111222"},
		"acompanantes": []map[string]string{{"nombre": "Leo Peres", "sexo": "M", "dni": "50222333"}}}, nil)

	// Leo solo vino de acompañante: se corrigen su nombre y su DNI, y se le cargan teléfono y mail
	var out map[string]string
	if code := e.pedir("PUT", "/api/admin/personas", map[string]any{"clave": "doc:AR:50222333", "nombre": "Leo Pérez", "dni": "50.222.334", "telefono": "343 412-0000", "email": "leo@example.com"}, &out); code != 200 || out["clave"] != "doc:AR:50222334" {
		t.Fatalf("corregir a Leo: %d %v", code, out)
	}
	var ex Expediente
	if code := e.pedir("GET", "/api/admin/expediente?clave=doc:AR:50222334", nil, &ex); code != 200 || ex.Persona.Nombre != "Leo Pérez" || len(ex.Estadias) != 1 ||
		ex.Persona.Telefono != "343 412-0000" || ex.Persona.Email != "leo@example.com" {
		t.Fatalf("Leo después: %d %+v", code, ex)
	}
	// Su ficha no se borra sola por no tener reservas propias: es de un acompañante
	e.db.borrarFichaSinReservas(context.Background(), ex.Persona.HuespedID)
	if _, err := e.db.Huesped(context.Background(), ex.Persona.HuespedID); ex.Persona.HuespedID == 0 || err != nil {
		t.Fatalf("la ficha de Leo tiene que quedar: %d %v", ex.Persona.HuespedID, err)
	}
	// Sin documento no se lo puede reconocer en la reserva
	if code := e.pedir("PUT", "/api/admin/personas", map[string]any{"clave": "doc:AR:50222334", "nombre": "Leo Pérez", "dni": ""}, nil); code != http.StatusBadRequest {
		t.Fatalf("sin documento: %d", code)
	}
	// No puede tomar el documento de Ana, que vino en la misma reserva
	if code := e.pedir("PUT", "/api/admin/personas", map[string]any{"clave": "doc:AR:50222334", "nombre": "Leo Pérez", "dni": "30111222"}, nil); code != http.StatusBadRequest {
		t.Fatalf("documento de otra: %d", code)
	}

	// Ana reservó: se corrige su ficha (contacto incluido) y la reserva sigue siendo de ella
	if code := e.pedir("PUT", "/api/admin/personas", map[string]any{"clave": "doc:AR:30111222", "nombre": "Ana María Gómez", "dni": "30111222",
		"telefono": "343 412-3456", "email": "ana@example.com", "patente": "ab123cd"}, &out); code != 200 {
		t.Fatalf("corregir a Ana: %d", code)
	}
	res, err := e.db.Reserva(context.Background(), g.Reserva.ID)
	if err != nil || res.Huesped == nil || res.Huesped.Nombre != "Ana María Gómez" || res.Huesped.Email != "ana@example.com" || res.Huesped.Patente != "AB123CD" {
		t.Fatalf("reserva de Ana: %v %+v", err, res.Huesped)
	}
	if code := e.pedir("PUT", "/api/admin/personas", map[string]any{"clave": "doc:AR:99999999", "nombre": "Nadie"}, nil); code != http.StatusNotFound {
		t.Fatalf("persona que no existe: %d", code)
	}
}

// Un documento extranjero con puntos o guiones es el mismo sin ellos: si no,
// la persona no aparece en la lista de huéspedes.
func TestClaveDocumentoExtranjero(t *testing.T) {
	if c := claveDoc("CL", "15.888.999-k"); c != "doc:CL:15888999K" {
		t.Fatalf("clave = %q", c)
	}
	if c := claveDoc("", "30.123.456"); c != "doc:AR:30123456" {
		t.Fatalf("clave = %q", c)
	}
}
