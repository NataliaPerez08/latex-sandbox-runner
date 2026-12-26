package main

import (
	"encoding/json"
	"testing"
)

// Regresión: el editor envía coordenadas inversas decimales (puntos PDF).
// Con X/Y como int, json.Decode devolvía "invalid JSON body".
func TestSynctexInverseFloatCoords(t *testing.T) {
	raw := `{"branch":"main","direction":"inverse","page":5,"x":393.7185185185185,"y":498.01481481481477,"compileId":1798259078150}`
	var b synctexBody
	if err := json.Unmarshal([]byte(raw), &b); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if b.Direction != "inverse" || b.Page != 5 || b.X < 393.71 || b.X > 393.72 || b.Y < 498.01 || b.Y > 498.02 {
		t.Fatalf("payload decodificado incorrectamente: %+v", b)
	}
	got := synctexInverseArg(b.Page, b.X, b.Y, "main.pdf")
	want := "5:393.719:498.015:main.pdf"
	if got != want {
		t.Fatalf("synctexInverseArg = %q, quiere %q", got, want)
	}
}
