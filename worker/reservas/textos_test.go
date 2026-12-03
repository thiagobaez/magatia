package reservas

import (
	"encoding/json"
	"testing"
)

func TestSinEspacios(t *testing.T) {
	type dentro struct{ Nombre string }
	var x struct {
		Nombre  string
		Puntero *string
		Lista   []dentro
		Mapa    map[string]string
		Cosas   map[string]any
		Numero  int
		Archivo []byte
	}
	in := `{"Nombre":"  Ana Paz \t","Puntero":" 343 ","Lista":[{"Nombre":"​Leo\n"}],
		"Mapa":{"a":" b "},"Cosas":{"x":[" y ",{"z":" w "}],"n":1},"Numero":3,"Archivo":"IA=="}`
	if err := json.Unmarshal([]byte(in), &x); err != nil {
		t.Fatal(err)
	}
	recortarTextos(&x)
	lista := x.Cosas["x"].([]any)
	if x.Nombre != "Ana Paz" || *x.Puntero != "343" || x.Lista[0].Nombre != "Leo" || x.Mapa["a"] != "b" ||
		lista[0] != "y" || lista[1].(map[string]any)["z"] != "w" || x.Numero != 3 || string(x.Archivo) != " " {
		t.Fatalf("%+v %v", x, lista)
	}
}
