// SPDX-License-Identifier: Apache-2.0

package apishape_test

import (
	"bytes"
	"encoding/json"
	"os"
	"testing"

	"github.com/kenwerk/kenwerk/internal/apishape"

	// The generator reads these two and imports neither. Without this, go test could answer from
	// its cache after one of them changed.
	_ "github.com/kenwerk/kenwerk/internal/app"
	_ "github.com/kenwerk/kenwerk/internal/httpapi"
)

// The file the API description is made with. It is generated from the handlers, so a handler that
// takes or answers something else changes it.
const shapesFile = "../httpapi/openapi_shapes.json"

func TestTheShapesOfTheAPIAreThoseOfItsHandlers(t *testing.T) {
	d, err := apishape.Read(".", "github.com/kenwerk/kenwerk/internal/httpapi", apishape.APINamed())
	if err != nil {
		t.Fatal(err)
	}
	for _, found := range d.Log {
		t.Log(found)
	}
	raw, err := json.MarshalIndent(d, "", " ")
	if err != nil {
		t.Fatal(err)
	}
	raw = append(raw, '\n')
	if os.Getenv("UPDATE_ROUTES") != "" {
		if err := os.WriteFile(shapesFile, raw, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	stored, err := os.ReadFile(shapesFile)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(stored, raw) {
		t.Fatal("internal/httpapi/openapi_shapes.json differs from the handlers. Regenerate with: UPDATE_ROUTES=1 go test ./internal/apishape/")
	}
}
