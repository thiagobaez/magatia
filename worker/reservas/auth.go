package reservas

import (
	"crypto/hmac"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"log"
	"net/http"
	"strconv"
	"strings"
	"time"
)

const (
	cookieSesion     = "__Host-magatia_admin"
	duracionSesion   = 30 * 24 * time.Hour
	maxFallos        = 5
	maxFallosPorDia  = 20
	ventanaFallos    = 15 * time.Minute
	minLargoPassword = 12
)

// La sesión es "vencimiento.firma". La clave sale de la contraseña: si la
// cambiás, todas las sesiones abiertas se cierran solas.
func claveSesion(password string) []byte {
	sum := sha256.Sum256([]byte("magatia-admin-sesion|" + password))
	return sum[:]
}

func firmar(password string, vence int64) string {
	mac := hmac.New(sha256.New, claveSesion(password))
	mac.Write([]byte(strconv.FormatInt(vence, 10)))
	return strconv.FormatInt(vence, 10) + "." + hex.EncodeToString(mac.Sum(nil))
}

func sesionValida(password, valor string, now time.Time) bool {
	venceStr, _, ok := strings.Cut(valor, ".")
	if !ok {
		return false
	}
	vence, err := strconv.ParseInt(venceStr, 10, 64)
	if err != nil || now.Unix() >= vence {
		return false
	}
	return hmac.Equal([]byte(valor), []byte(firmar(password, vence)))
}

func panelHabilitado(cfg Config) bool { return len(cfg.AdminPassword) >= minLargoPassword }

type handlerConSesion func(http.ResponseWriter, *http.Request, Config, DB)

// conSesion deja pasar solo con una sesión válida y desde el mismo sitio.
func (s *Server) conSesion(next handlerConSesion) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		panelHeaders(w)
		cfg := s.Config()
		if !panelHabilitado(cfg) {
			writeJSON(w, http.StatusServiceUnavailable, apiError{"El panel no está configurado: falta ADMIN_PASSWORD o tiene menos de 12 caracteres."})
			return
		}
		if !mismoOrigen(r) {
			writeJSON(w, http.StatusForbidden, apiError{"Origen no permitido."})
			return
		}
		c, err := r.Cookie(cookieSesion)
		if err != nil || !sesionValida(cfg.AdminPassword, c.Value, s.now()) {
			writeJSON(w, http.StatusUnauthorized, apiError{"Tu sesión venció. Ingresá de nuevo."})
			return
		}
		// JSON o un archivo: otro sitio no puede mandar ninguno de los dos sin permiso del navegador
		if ct := r.Header.Get("Content-Type"); r.Method == http.MethodPost &&
			!strings.HasPrefix(ct, "application/json") && ct != "application/octet-stream" {
			writeJSON(w, http.StatusUnsupportedMediaType, apiError{"Formato no válido."})
			return
		}
		db, err := s.DB()
		if err != nil {
			log.Printf("panel: %v", err)
			writeJSON(w, http.StatusServiceUnavailable, apiError{"No hay conexión con la base de datos."})
			return
		}
		next(w, r, cfg, db)
	}
}

func (s *Server) ingresar(w http.ResponseWriter, r *http.Request) {
	panelHeaders(w)
	cfg := s.Config()
	if !panelHabilitado(cfg) {
		writeJSON(w, http.StatusServiceUnavailable, apiError{"El panel no está configurado: falta ADMIN_PASSWORD o tiene menos de 12 caracteres."})
		return
	}
	if !mismoOrigen(r) {
		writeJSON(w, http.StatusForbidden, apiError{"Origen no permitido."})
		return
	}
	db, err := s.DB()
	if err != nil {
		log.Printf("ingresar: %v", err)
		writeJSON(w, http.StatusServiceUnavailable, apiError{"No hay conexión con la base de datos."})
		return
	}

	ip := r.Header.Get("CF-Connecting-IP")
	if ip == "" {
		ip = "local"
	}
	now := s.now()
	fallos, err := db.IntentosFallidos(r.Context(), ip, now.Add(-ventanaFallos))
	if err != nil {
		log.Printf("ingresar: %v", err)
		writeJSON(w, http.StatusServiceUnavailable, apiError{"No hay conexión con la base de datos."})
		return
	}
	if fallos >= maxFallos {
		writeJSON(w, http.StatusTooManyRequests, apiError{"Demasiados intentos. Esperá 15 minutos y probá de nuevo."})
		return
	}
	// Además, un tope por día: frena a quien prueba de a poco para no llegar a los 5
	if delDia, err := db.IntentosFallidos(r.Context(), ip, now.Add(-24*time.Hour)); err == nil && delDia >= maxFallosPorDia {
		writeJSON(w, http.StatusTooManyRequests, apiError{"Demasiados intentos por hoy. Probá de nuevo mañana."})
		return
	}

	var in struct {
		Password string `json:"password"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4<<10)).Decode(&in); err != nil {
		writeJSON(w, http.StatusBadRequest, apiError{"No pudimos leer la contraseña."})
		return
	}

	// Se comparan los hashes para que el tiempo no dependa del largo
	got := sha256.Sum256([]byte(in.Password))
	want := sha256.Sum256([]byte(cfg.AdminPassword))
	if subtle.ConstantTimeCompare(got[:], want[:]) != 1 {
		if err := db.RegistrarFallo(r.Context(), ip, now); err != nil {
			log.Printf("ingresar: %v", err)
		}
		writeJSON(w, http.StatusUnauthorized, apiError{"La contraseña no es correcta."})
		return
	}
	if err := db.LimpiarFallos(r.Context(), ip); err != nil {
		log.Printf("ingresar: %v", err)
	}

	vence := now.Add(duracionSesion)
	http.SetCookie(w, &http.Cookie{
		Name:     cookieSesion,
		Value:    firmar(cfg.AdminPassword, vence.Unix()),
		Path:     "/",
		Expires:  vence,
		MaxAge:   int(duracionSesion.Seconds()),
		Secure:   true,
		HttpOnly: true,
		SameSite: http.SameSiteStrictMode,
	})
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) salir(w http.ResponseWriter, r *http.Request) {
	panelHeaders(w)
	if !mismoOrigen(r) {
		writeJSON(w, http.StatusForbidden, apiError{"Origen no permitido."})
		return
	}
	http.SetCookie(w, &http.Cookie{
		Name: cookieSesion, Value: "", Path: "/", MaxAge: -1,
		Secure: true, HttpOnly: true, SameSite: http.SameSiteStrictMode,
	})
	w.WriteHeader(http.StatusNoContent)
}
