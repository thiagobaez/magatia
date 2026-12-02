//go:build js && wasm

// Worker de Magatia, escrito en Go y compilado a WebAssembly para
// Cloudflare Workers con github.com/syumai/workers-go.
//
//   - /api/contacto: formulario de consultas de la web (paquete contacto).
//   - /api/disponibilidad y /api/calendario: disponibilidad y calendario de
//     Airbnb (paquete reservas).
//   - panel.magatia.com.ar: panel de reservas (paquete reservas).
//   - Cron: revisa Airbnb cada hora y manda los mails del día a las 8.
//
// La lógica está en los paquetes (se prueba con `go test ./...`); este
// archivo solo la conecta con el runtime de Cloudflare.
package main

import (
	"context"
	"database/sql"
	"fmt"
	"net/http"
	"strconv"
	"time"

	"github.com/syumai/workers-go"
	"github.com/syumai/workers-go/cloudflare"
	"github.com/syumai/workers-go/cloudflare/cron"
	"github.com/syumai/workers-go/cloudflare/d1"
	"github.com/syumai/workers-go/cloudflare/fetch"

	"github.com/thiagobaez/magatia/worker/contacto"
	"github.com/thiagobaez/magatia/worker/reservas"
)

// abrirDB conecta con la base D1 (binding "DB" en wrangler.toml). Las
// variables y bindings solo existen durante un pedido, por eso se abre en cada uno.
func abrirDB() (reservas.DB, error) {
	c, err := d1.OpenConnector("DB")
	if err != nil {
		return reservas.DB{}, fmt.Errorf("D1: %w", err)
	}
	return reservas.DB{SQL: sql.OpenDB(c)}, nil
}

func main() {
	client := fetch.NewClient().HTTPClient(fetch.RedirectModeFollow)

	res := &reservas.Server{
		Config: func() reservas.Config { return reservas.ConfigFromEnv(cloudflare.Getenv) },
		DB:     abrirDB,
		// net/http no tiene red en WebAssembly: las llamadas salen por fetch().
		HTTP: client,
	}

	form := &contacto.Server{
		Config: func() contacto.Config { return contacto.ConfigFromEnv(cloudflare.Getenv) },
		HTTP:   client,
		// Cada consulta queda en el panel para agendarla con un botón
		Guardar: func(ctx context.Context, c contacto.Consulta) (string, error) {
			db, err := abrirDB()
			if err != nil {
				return "", err
			}
			personas, _ := strconv.Atoi(c.Personas)
			nueva := reservas.Consulta{
				Creada: time.Now().UTC().Format(time.RFC3339), Nombre: c.Nombre, Email: c.Email,
				Telefono: c.Telefono, Llegada: c.Llegada, Salida: c.Salida, Personas: personas, Mensaje: c.Mensaje,
			}
			if err := db.GuardarConsulta(ctx, &nueva); err != nil {
				return "", err
			}
			cfg := res.Config()
			return fmt.Sprintf("%s#consulta-%d", cfg.PanelURL(), nueva.ID), nil
		},
	}

	mux := http.NewServeMux()
	mux.Handle("/api/contacto", form)
	res.Register(mux)
	mux.HandleFunc("/", contacto.NotFound)

	// Si la tarea devuelve error el runtime corta el Worker: se registra y listo.
	cron.ScheduleTaskNonBlock(func(ctx context.Context) error {
		reservas.LogTareas(res.Tareas(ctx))
		return nil
	})
	workers.Serve(res.PorDominio(mux))
}
