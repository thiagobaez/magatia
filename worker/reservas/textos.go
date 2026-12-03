package reservas

import (
	"reflect"
	"strings"
	"unicode"
)

// Ningún dato que se escribe empieza ni termina con espacios (tampoco saltos
// de línea ni espacios invisibles que vienen al copiar y pegar). Se limpia
// todo lo que llega del panel y de la página del huésped, en un solo lugar.

func sinEspacios(s string) string {
	return strings.TrimFunc(s, func(r rune) bool {
		return unicode.IsSpace(r) || r == '\u200B' || r == '\u200C' || r == '\u200D' || r == '\u2060' || r == '\uFEFF'
	})
}

// recortarTextos limpia los bordes de cada texto de v (structs, listas, mapas y
// punteros, a cualquier profundidad). v tiene que ser un puntero.
func recortarTextos(v any) {
	recortar(reflect.ValueOf(v))
}

func recortar(v reflect.Value) {
	switch v.Kind() {
	case reflect.String:
		if v.CanSet() {
			v.SetString(sinEspacios(v.String()))
		}
	case reflect.Pointer:
		if !v.IsNil() {
			recortar(v.Elem())
		}
	case reflect.Interface:
		if v.IsNil() {
			return
		}
		// Lo que hay adentro de una interfaz no se puede cambiar: se reemplaza
		if v.CanSet() {
			v.Set(recortado(v.Elem()))
		}
	case reflect.Struct:
		for i := range v.NumField() {
			if v.Type().Field(i).IsExported() {
				recortar(v.Field(i))
			}
		}
	case reflect.Slice, reflect.Array:
		if v.Type().Elem().Kind() == reflect.Uint8 { // bytes, no texto
			return
		}
		for i := range v.Len() {
			recortar(v.Index(i))
		}
	case reflect.Map:
		if v.IsNil() {
			return
		}
		for _, k := range v.MapKeys() {
			v.SetMapIndex(k, recortado(v.MapIndex(k)))
		}
	}
}

// recortado devuelve una copia limpia de un valor que no se puede cambiar en
// su lugar (el de un mapa o el de una interfaz).
func recortado(x reflect.Value) reflect.Value {
	c := reflect.New(x.Type()).Elem()
	c.Set(x)
	recortar(c)
	return c
}
