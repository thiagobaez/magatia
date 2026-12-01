//go:build js && wasm

// Worker del formulario de contacto de Magatia, escrito en Go y compilado a
// WebAssembly para Cloudflare Workers con github.com/syumai/workers-go.
//
// La lógica está en el paquete contacto (se prueba con `go test ./...`);
// este archivo solo la conecta con el runtime de Cloudflare.
package main

import (
	"net/http"

	"github.com/syumai/workers-go"
	"github.com/syumai/workers-go/cloudflare"
	"github.com/syumai/workers-go/cloudflare/fetch"

	"github.com/thiagobaez/magatia/worker/contacto"
)

func main() {
	srv := &contacto.Server{
		// Las variables y los secretos del Worker solo existen durante un pedido,
		// por eso la configuración se lee en cada uno.
		Config: func() contacto.Config { return contacto.ConfigFromEnv(cloudflare.Getenv) },
		// net/http no tiene red en WebAssembly: las llamadas salen por fetch().
		HTTP: fetch.NewClient().HTTPClient(fetch.RedirectModeFollow),
	}

	mux := http.NewServeMux()
	mux.Handle("/api/contacto", srv)
	mux.HandleFunc("/", contacto.NotFound)

	workers.Serve(mux)
}
