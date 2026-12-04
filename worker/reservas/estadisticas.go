package reservas

import (
	"bytes"
	"encoding/csv"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"
)

// Mes son los números de un mes.
type Mes struct {
	Mes        int     `json:"mes"` // 1 a 12
	Nombre     string  `json:"nombre"`
	Noches     int     `json:"noches"`     // noches del mes
	Directas   int     `json:"directas"`   // noches vendidas en forma directa (confirmadas)
	Airbnb     int     `json:"airbnb"`     // noches reservadas por Airbnb
	Bloqueadas int     `json:"bloqueadas"` // noches bloqueadas
	Ocupacion  float64 `json:"ocupacion"`  // 0 a 1, sobre las noches del mes
	Ingresos   int64   `json:"ingresos"`   // de las directas, repartido por noche
	Cobrado    int64   `json:"cobrado"`    // pagos registrados en el mes
}

type estadisticas struct {
	Anio           int    `json:"anio"`
	Meses          []Mes  `json:"meses"`
	Total          Mes    `json:"total"`
	SaldoPendiente int64  `json:"saldoPendiente"` // de las reservas confirmadas que vienen
	ConSaldo       int    `json:"conSaldo"`
	DesdeAirbnb    string `json:"desdeAirbnb,omitempty"` // primera estadía de Airbnb registrada
	// Lo cobrado en el año según la forma de pago ("" son los pagos sin ese dato)
	PorMetodo map[string]int64 `json:"porMetodo"`
}

func (s *Server) verEstadisticas(w http.ResponseWriter, r *http.Request, cfg Config, db DB) {
	ctx := r.Context()
	anio, err := strconv.Atoi(r.URL.Query().Get("anio"))
	if err != nil || anio < 2020 || anio > 2100 {
		anio = s.now().In(argentina).Year()
	}
	inicio := fmt.Sprintf("%d-01-01", anio)
	fin := fmt.Sprintf("%d-01-01", anio+1)

	reservas, err := db.ReservasEntre(ctx, inicio, fin)
	if err != nil {
		errorDB(w, "estadísticas", err)
		return
	}
	airbnb, err := db.EstadiasAirbnb(ctx, inicio, fin)
	if err != nil {
		errorDB(w, "estadísticas", err)
		return
	}
	// Se suman las de Airbnb vigentes por si el cron todavía no las guardó
	vistas := map[string]bool{}
	for _, a := range airbnb {
		vistas[a.Desde+a.Hasta] = true
	}
	for _, a := range s.airbnb(ctx, cfg, db).Rangos {
		if esReservaAirbnb(a.Detalle) && !vistas[a.Desde+a.Hasta] && a.Hasta > inicio && a.Desde < fin {
			airbnb = append(airbnb, a)
		}
	}
	pagos, err := db.PagosEntre(ctx, inicio, fmt.Sprintf("%d-12-31", anio))
	if err != nil {
		errorDB(w, "estadísticas", err)
		return
	}

	out := estadisticas{Anio: anio, Meses: make([]Mes, 12)}
	for i := range out.Meses {
		out.Meses[i] = Mes{Mes: i + 1, Nombre: mesesLargos[i]}
	}

	// Cada noche se cuenta una sola vez: directa, después Airbnb, después bloqueo
	const (
		libre = iota
		bloqueo
		deAirbnb
		directa
	)
	dia0, _ := time.Parse(dateLayout, inicio)
	diasAnio := int(time.Date(anio+1, 1, 1, 0, 0, 0, 0, time.UTC).Sub(dia0).Hours() / 24)
	tipo := make([]int, diasAnio)
	ingreso := make([]int64, diasAnio)
	// El total se reparte por noche sin perder centavos: si no da justo, las
	// primeras noches llevan un peso más (900.000 en 7 noches suma 900.000)
	marcar := func(desde, hasta string, t int, total int64) {
		n := int64(noches(desde, hasta))
		for f := max(desde, inicio); f < hasta && f < fin; f = sumarDias(f, 1) {
			d, err := time.Parse(dateLayout, f)
			if err != nil {
				return
			}
			i := int(d.Sub(dia0).Hours() / 24)
			if t > tipo[i] {
				tipo[i] = t
			}
			if total > 0 && n > 0 {
				porNoche := total / n
				if int64(noches(desde, f)) < total%n {
					porNoche++
				}
				ingreso[i] += porNoche
			}
		}
	}
	for _, rs := range reservas {
		switch {
		case rs.Tipo == TipoBloqueo:
			marcar(rs.Llegada, rs.Salida, bloqueo, 0)
		case rs.Estado == EstadoConfirmada:
			marcar(rs.Llegada, rs.Salida, directa, rs.Precio)
		}
	}
	for _, a := range airbnb {
		marcar(a.Desde, a.Hasta, deAirbnb, 0)
	}

	for i := 0; i < diasAnio; i++ {
		m := &out.Meses[dia0.AddDate(0, 0, i).Month()-1]
		m.Noches++
		m.Ingresos += ingreso[i]
		switch tipo[i] {
		case directa:
			m.Directas++
		case deAirbnb:
			m.Airbnb++
		case bloqueo:
			m.Bloqueadas++
		}
	}
	out.PorMetodo = map[string]int64{}
	for _, p := range pagos {
		if mes, err := strconv.Atoi(p.Fecha[5:7]); err == nil && mes >= 1 && mes <= 12 {
			out.Meses[mes-1].Cobrado += p.Monto
			out.PorMetodo[p.Metodo] += p.Monto
		}
	}

	t := &out.Total
	t.Nombre = "Total"
	for i := range out.Meses {
		m := &out.Meses[i]
		if m.Noches > 0 {
			m.Ocupacion = float64(m.Directas+m.Airbnb) / float64(m.Noches)
		}
		t.Noches += m.Noches
		t.Directas += m.Directas
		t.Airbnb += m.Airbnb
		t.Bloqueadas += m.Bloqueadas
		t.Ingresos += m.Ingresos
		t.Cobrado += m.Cobrado
	}
	if t.Noches > 0 {
		t.Ocupacion = float64(t.Directas+t.Airbnb) / float64(t.Noches)
	}

	proximas, err := db.Reservas(ctx, s.hoy(), false)
	if err != nil {
		errorDB(w, "estadísticas", err)
		return
	}
	for _, rs := range proximas {
		if rs.Tipo == TipoReserva && rs.Estado == EstadoConfirmada && rs.Saldo() > 0 {
			out.SaldoPendiente += rs.Saldo()
			out.ConSaldo++
		}
	}
	if primera, err := db.EstadiasAirbnb(ctx, "0000-01-01", "9999-12-31"); err == nil && len(primera) > 0 {
		out.DesdeAirbnb = primera[0].Desde
	}
	writeJSON(w, http.StatusOK, out)
}

// exportarCSV descarga todas las reservas en un archivo que abre Excel.
func (s *Server) exportarCSV(w http.ResponseWriter, r *http.Request, cfg Config, db DB) {
	ctx := r.Context()
	reservas, err := db.Reservas(ctx, "0000-01-01", true)
	if err != nil {
		errorDB(w, "exportar", err)
		return
	}
	airbnb, err := db.EstadiasAirbnb(ctx, "0000-01-01", "9999-12-31")
	if err != nil {
		errorDB(w, "exportar", err)
		return
	}
	vistas := map[string]bool{}
	for _, a := range airbnb {
		vistas[a.Desde+a.Hasta] = true
	}
	for _, a := range s.airbnb(ctx, cfg, db).Rangos {
		if esReservaAirbnb(a.Detalle) && !vistas[a.Desde+a.Hasta] {
			airbnb = append(airbnb, a)
		}
	}

	var b bytes.Buffer
	b.WriteString("\xEF\xBB\xBF") // para que Excel reconozca los acentos
	cw := csv.NewWriter(&b)
	cw.Comma = ';' // Excel en español usa punto y coma
	_ = cw.Write([]string{"Origen", "Tipo", "Estado", "Huésped", "Mail", "Teléfono", "DNI", "Patente",
		"Llegada", "Salida", "Noches", "Personas", "Total", "Cobrado", "Saldo", "Nota", "Creada"})
	for _, rs := range reservas {
		var h Huesped
		if rs.Huesped != nil {
			h = *rs.Huesped
		}
		_ = cw.Write(celdas(
			"Directa", rs.Tipo, rs.Estado, rs.Nombre(), h.Email, h.Telefono, h.DNI, h.Patente,
			rs.Llegada, rs.Salida, strconv.Itoa(rs.Noches()), numeroOVacio(int64(rs.Personas)),
			numeroOVacio(rs.Precio), numeroOVacio(rs.Cobrado), numeroOVacio(rs.Saldo()), rs.Nota, fechaDeMomento(rs.Creada),
		))
	}
	for _, a := range airbnb {
		_ = cw.Write(celdas("Airbnb", "reserva", "confirmada", "Reserva de Airbnb", "", "", "", "",
			a.Desde, a.Hasta, strconv.Itoa(noches(a.Desde, a.Hasta)), "", "", "", "", "", ""))
	}
	cw.Flush()

	w.Header().Set("Content-Type", "text/csv; charset=utf-8")
	w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="magatia-reservas-%s.csv"`, s.hoy()))
	_, _ = w.Write(b.Bytes())
}

// celdas evita que Excel interprete como fórmula un texto que empieza con =, +, - o @.
func celdas(vals ...string) []string {
	for i, v := range vals {
		if v != "" && strings.ContainsRune("=+-@\t\r", rune(v[0])) {
			vals[i] = "'" + v
		}
	}
	return vals
}

func numeroOVacio(n int64) string {
	if n == 0 {
		return ""
	}
	return strconv.FormatInt(n, 10)
}

func fechaDeMomento(rfc string) string {
	t, err := time.Parse(time.RFC3339, rfc)
	if err != nil {
		return ""
	}
	return t.In(argentina).Format(dateLayout)
}
