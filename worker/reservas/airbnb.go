package reservas

import (
	"context"
	"fmt"
	"io"
	"log"
	"net/http"
	"time"
)

const (
	claveCopiaAirbnb = "airbnb_ical"
	claveAirbnbOK    = "airbnb_ultimo_ok"
	claveAvisoAirbnb = "airbnb_aviso_enviado"
	maxICalBytes     = 2 << 20
	airbnbTimeout    = 8 * time.Second
	memoriaAirbnb    = 30 * time.Second // evita pedirle lo mismo a Airbnb varias veces por segundo
)

// Estados de la lectura del calendario de Airbnb.
const (
	AirbnbEnVivo        = "en_vivo"
	AirbnbCopia         = "copia"
	AirbnbSinConexion   = "sin_conexion"
	AirbnbSinConfigurar = "sin_configurar"
)

type lecturaAirbnb struct {
	url    string
	rangos []Rango
	estado string
	cuando time.Time
	leido  time.Time
}

// LecturaAirbnb es el resultado de mirar el calendario de Airbnb.
type LecturaAirbnb struct {
	Rangos []Rango
	Estado string
	Cuando time.Time // de cuándo son los datos
	Error  error     // por qué no se pudo leer en vivo
}

// airbnb lee el calendario de Airbnb en este momento. Si Airbnb no responde,
// usa la última copia buena guardada en D1.
func (s *Server) airbnb(ctx context.Context, cfg Config, db DB) LecturaAirbnb {
	if cfg.AirbnbICalURL == "" {
		return LecturaAirbnb{Estado: AirbnbSinConfigurar}
	}
	now := s.now()

	s.mu.Lock()
	m := s.memoria
	s.mu.Unlock()
	if m != nil && m.url == cfg.AirbnbICalURL && now.Sub(m.leido) < memoriaAirbnb && m.estado == AirbnbEnVivo {
		return LecturaAirbnb{Rangos: m.rangos, Estado: m.estado, Cuando: m.cuando}
	}

	rangos, raw, err := s.leerAirbnb(ctx, cfg.AirbnbICalURL)
	if err != nil {
		log.Printf("airbnb: %v", err)
		out := LecturaAirbnb{Estado: AirbnbSinConexion, Error: err}
		valor, guardado, ok, errCopia := db.Valor(ctx, claveCopiaAirbnb)
		if errCopia != nil {
			log.Printf("airbnb, copia: %v", errCopia)
		}
		if ok {
			if copia, err := ParseICal([]byte(valor)); err == nil {
				for i := range copia {
					copia[i].Origen = "airbnb"
				}
				out.Rangos, out.Estado, out.Cuando = copia, AirbnbCopia, guardado
			}
		}
		return out
	}

	for i := range rangos {
		rangos[i].Origen = "airbnb"
	}
	if err := db.GuardarValor(ctx, claveCopiaAirbnb, raw, now); err != nil {
		log.Printf("airbnb, guardar copia: %v", err)
	}
	if err := db.GuardarValor(ctx, claveAirbnbOK, now.UTC().Format(time.RFC3339), now); err != nil {
		log.Printf("airbnb, guardar estado: %v", err)
	}
	s.mu.Lock()
	s.memoria = &lecturaAirbnb{url: cfg.AirbnbICalURL, rangos: rangos, estado: AirbnbEnVivo, cuando: now, leido: now}
	s.mu.Unlock()
	return LecturaAirbnb{Rangos: rangos, Estado: AirbnbEnVivo, Cuando: now}
}

func (s *Server) leerAirbnb(ctx context.Context, link string) ([]Rango, string, error) {
	ctx, cancel := context.WithTimeout(ctx, airbnbTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, link, nil)
	if err != nil {
		return nil, "", err
	}
	req.Header.Set("Accept", "text/calendar")
	req.Header.Set("User-Agent", "Magatia/1.0 (+https://www.magatia.com.ar)")
	res, err := s.client().Do(req)
	if err != nil {
		return nil, "", err
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return nil, "", fmt.Errorf("respondió %d", res.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(res.Body, maxICalBytes))
	if err != nil {
		return nil, "", err
	}
	rangos, err := ParseICal(body)
	return rangos, string(body), err
}

// nombreAirbnb traduce el título que pone Airbnb en su calendario.
func nombreAirbnb(summary string) string {
	switch {
	case esReservaAirbnb(summary):
		return "Reserva de Airbnb"
	case summary == "":
		return "Airbnb"
	default:
		return "Bloqueado en Airbnb"
	}
}
