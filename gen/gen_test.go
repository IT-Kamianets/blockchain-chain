package gen

import (
	"go/ast"
	"go/parser"
	"go/token"
	"strconv"
	"strings"
	"testing"

	"github.com/IT-Kamianets/blockchain-chain/spec"
)

func resolved(t *testing.T) *spec.Resolved {
	t.Helper()
	s, err := spec.Load("../examples/chain.yaml")
	if err != nil {
		t.Fatal(err)
	}
	r, err := s.Resolve("local")
	if err != nil {
		t.Fatal(err)
	}
	return r
}

// constants parses generated source and returns its constants as strings.
func constants(t *testing.T, src []byte) (pkg string, consts map[string]string) {
	t.Helper()
	f, err := parser.ParseFile(token.NewFileSet(), "chainspec.go", src, parser.ParseComments)
	if err != nil {
		t.Fatalf("generated source does not parse: %v\n%s", err, src)
	}
	consts = map[string]string{}
	for _, d := range f.Decls {
		gd, ok := d.(*ast.GenDecl)
		if !ok || gd.Tok != token.CONST {
			continue
		}
		for _, sp := range gd.Specs {
			vs := sp.(*ast.ValueSpec)
			lit := vs.Values[0].(*ast.BasicLit)
			v := lit.Value
			if lit.Kind == token.STRING {
				v, _ = strconv.Unquote(v)
			}
			consts[vs.Names[0].Name] = v
		}
	}
	return f.Name.Name, consts
}

func TestConstants(t *testing.T) {
	src, err := Constants(resolved(t), "app")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(string(src), Header) {
		t.Error("missing generated code header")
	}
	pkg, c := constants(t, src)
	if pkg != "app" {
		t.Errorf("package = %q", pkg)
	}
	want := map[string]string{
		"ChainName": "Demo Chain", "AccountAddressPrefix": "demo", "CoinName": "Demo Coin",
		"CoinSymbol": "DEMO", "BaseDenom": "udemo", "DisplayDenom": "demo", "CoinExponent": "6",
	}
	for k, v := range want {
		if c[k] != v {
			t.Errorf("%s = %q, want %q", k, c[k], v)
		}
	}
	if len(c) != len(want) {
		t.Errorf("unexpected constants: %v", c)
	}
}

func TestStringsAreEscaped(t *testing.T) {
	r := resolved(t)
	r.Name = `Evil "Chain"` + "\n" + `\ ünï`
	src, err := Constants(r, "app")
	if err != nil {
		t.Fatal(err)
	}
	_, c := constants(t, src)
	if c["ChainName"] != r.Name {
		t.Errorf("round trip failed: %q", c["ChainName"])
	}
}

func TestPackageNameIsChecked(t *testing.T) {
	for _, bad := range []string{"", "my-app", "1app", "func", "a b"} {
		if _, err := Constants(resolved(t), bad); err == nil {
			t.Errorf("package %q must be rejected", bad)
		}
	}
	if _, err := Constants(nil, "app"); err == nil {
		t.Error("nil must fail")
	}
}

func TestDeterministic(t *testing.T) {
	a, _ := Constants(resolved(t), "app")
	b, _ := Constants(resolved(t), "app")
	if string(a) != string(b) {
		t.Error("output differs between runs")
	}
}
