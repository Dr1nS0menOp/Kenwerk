// SPDX-License-Identifier: Apache-2.0

package outward

import (
	"context"
	"errors"
	"go/ast"
	"go/parser"
	"go/token"
	"net/http"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/kenwerk/kenwerk/internal/db"
)

// noHostListed is a database whose list of outgoing calls is empty. It answers only the one question
// that Get asks of the list.
type noHostListed struct{ db.Pool }

func (noHostListed) QueryRow(context.Context, string, ...any) pgx.Row { return notFound{} }

type notFound struct{}

func (notFound) Scan(dest ...any) error {
	found, ok := dest[0].(*bool)
	if !ok {
		return errors.New("the test answers only whether a host is listed")
	}
	*found = false
	return nil
}

func TestAGetForAHostThatIsNotListedMakesNoRequest(t *testing.T) {
	g := newRig(t, func(w http.ResponseWriter, _ *http.Request, _ int) { w.WriteHeader(http.StatusOK) })
	s := ownService(t, "https://kenwerk.example.org", false)
	s.pool, s.fetch = noHostListed{}, g.fetch
	stream, err := s.Get(context.Background(), siteGet(NoRedirect))
	if err == nil {
		_ = stream.Body.Close()
	}
	if err == nil || err.Error() != errHostNotAllowed().Error() || g.count() != 0 {
		t.Fatalf("got %v after %d requests, want the refusal of the host and no request", err, g.count())
	}
}

func TestTheZeroCheckedAddressIsNeverCalled(t *testing.T) {
	g := newRig(t, func(w http.ResponseWriter, _ *http.Request, _ int) { w.WriteHeader(http.StatusOK) })
	resp, err := g.fetch.send(context.Background(), checkedAddress{}, "Basic dGVzdA==")
	if err == nil {
		_ = resp.Body.Close()
	}
	if !errors.Is(err, ErrRefused) || g.count() != 0 {
		t.Fatalf("got %v after %d requests, want a refusal and no request", err, g.count())
	}
}

// A checkedAddress says that an address was checked, so only the two checks may make one.
func TestOnlyTheChecksMakeACheckedAddress(t *testing.T) {
	entries, err := os.ReadDir(".")
	if err != nil {
		t.Fatal(err)
	}
	var makers []string
	files := token.NewFileSet()
	for _, entry := range entries {
		name := entry.Name()
		if !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") {
			continue
		}
		file, err := parser.ParseFile(files, name, nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		for _, decl := range file.Decls {
			if writesCheckedAddress(decl) {
				makers = append(makers, declName(decl))
			}
		}
	}
	slices.Sort(makers)
	if want := []string{"check", "redirectTarget"}; !slices.Equal(makers, want) {
		t.Fatalf("checkedAddress{} is written in %v, want only in %v", makers, want)
	}
}

// writesCheckedAddress says whether decl holds a composite literal of checkedAddress.
func writesCheckedAddress(decl ast.Decl) bool {
	written := false
	ast.Inspect(decl, func(n ast.Node) bool {
		if lit, ok := n.(*ast.CompositeLit); ok {
			typ, named := lit.Type.(*ast.Ident)
			written = written || (named && typ.Name == "checkedAddress")
		}
		return true
	})
	return written
}

func declName(decl ast.Decl) string {
	if f, ok := decl.(*ast.FuncDecl); ok {
		return f.Name.Name
	}
	return "a declaration that is no function"
}

func TestAnAddressOnAnotherPortOrOverPlainHTTPIsRefused(t *testing.T) {
	s := ownService(t, "https://kenwerk.example.org", false)
	for address, want := range map[string]string{
		"https://hooks.example.com:8443/x": "Calls go to the normal https port.",
		"http://hooks.example.com/x":       "Calls go over https.",
	} {
		if _, err := s.parseTarget(address); err == nil || !strings.HasSuffix(err.Error(), want) {
			t.Errorf("%s: got %v, want %q", address, err, want)
		}
	}
}

// A proxy would look up and reach the address itself, past the check of the dialer (SEC-357).
func TestNoOutgoingCallUsesAProxy(t *testing.T) {
	if (Options{}).transport(time.Second).Proxy != nil {
		t.Fatal("the transport of outgoing calls names a proxy")
	}
	if (connection{}).transport().Proxy != nil {
		t.Fatal("the transport of a connection names a proxy")
	}
}
