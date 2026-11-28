package cli

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func run(t *testing.T, args ...string) (code int, out, errOut string) {
	t.Helper()
	var o, e bytes.Buffer
	code = Run(args, &o, &e)
	return code, o.String(), e.String()
}

func writeSpec(t *testing.T, content string) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "chain.yaml")
	if err := os.WriteFile(p, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

const goodSpec = `version: 1
chain: {id: demo-local-1, name: Demo, prefix: demo}
coin: {name: Demo Coin, symbol: DEMO, display: demo, exponent: 6}
accounts:
  - {name: alice, balance: "1000"}
validators:
  - {name: alice, bonded: "100"}
`

func TestNoArgsAndHelp(t *testing.T) {
	code, _, errOut := run(t)
	if code != ExitUsage || !strings.Contains(errOut, "Usage:") {
		t.Errorf("no args: %d %q", code, errOut)
	}
	for _, h := range []string{"help", "-h", "--help"} {
		code, out, _ := run(t, h)
		if code != ExitOK || !strings.Contains(out, "validate") {
			t.Errorf("%s: %d %q", h, code, out)
		}
	}
}

func TestUnknownCommand(t *testing.T) {
	code, _, errOut := run(t, "frobnicate")
	if code != ExitUsage || !strings.Contains(errOut, `unknown command "frobnicate"`) {
		t.Errorf("%d %q", code, errOut)
	}
}

func TestVersion(t *testing.T) {
	Version = "v9.9.9"
	defer func() { Version = "dev" }()
	for _, args := range [][]string{{"version"}, {"--version"}, {"-v"}} {
		code, out, _ := run(t, args...)
		if code != ExitOK || out != "blockchain-chain v9.9.9\n" {
			t.Errorf("%v: %d %q", args, code, out)
		}
	}
}

func TestValidateOK(t *testing.T) {
	code, out, errOut := run(t, "validate", "-f", writeSpec(t, goodSpec))
	if code != ExitOK {
		t.Fatalf("code %d: %s", code, errOut)
	}
	for _, want := range []string{"is valid", "demo-local-1", "prefix     demo", "DEMO (udemo), 1 demo = 10^6 udemo", "networks   local"} {
		if !strings.Contains(out, want) {
			t.Errorf("output lacks %q:\n%s", want, out)
		}
	}
}

func TestValidateReportsEveryProblem(t *testing.T) {
	bad := strings.Replace(goodSpec, "demo-local-1", "bad", 1)
	bad = strings.Replace(bad, `balance: "1000"`, `balance: "x"`, 1)
	code, _, errOut := run(t, "validate", "-f", writeSpec(t, bad))
	if code != ExitInvalid {
		t.Errorf("code %d", code)
	}
	for _, want := range []string{"is not valid", "chain.id", "accounts[0].balance"} {
		if !strings.Contains(errOut, want) {
			t.Errorf("stderr lacks %q:\n%s", want, errOut)
		}
	}
}

func TestValidateUnreadableFile(t *testing.T) {
	code, _, errOut := run(t, "validate", "-f", filepath.Join(t.TempDir(), "nope.yaml"))
	if code != ExitUsage || errOut == "" {
		t.Errorf("%d %q", code, errOut)
	}
	code, _, _ = run(t, "validate", "-f", writeSpec(t, "version: ["))
	if code != ExitUsage {
		t.Errorf("broken yaml: %d", code)
	}
}

func TestValidateDefaultFileIsInCurrentDirectory(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "chain.yaml"), []byte(goodSpec), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Chdir(dir)
	if code, _, errOut := run(t, "validate"); code != ExitOK {
		t.Errorf("code %d: %s", code, errOut)
	}
}

func TestFlagErrors(t *testing.T) {
	if code, _, _ := run(t, "validate", "--nope"); code != ExitUsage {
		t.Errorf("unknown flag: %d", code)
	}
	if code, _, errOut := run(t, "validate", "extra"); code != ExitUsage || !strings.Contains(errOut, "unexpected argument") {
		t.Errorf("extra argument: %d %q", code, errOut)
	}
	if code, _, _ := run(t, "validate", "-h"); code != ExitOK {
		t.Errorf("-h should exit 0, got %d", code)
	}
}

// --- ignite command ---

func chainDir(t *testing.T, spec string) string {
	t.Helper()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "chain.yaml"), []byte(spec), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(dir, "app"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Chdir(dir)
	return dir
}

func read(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestIgniteWritesBothFiles(t *testing.T) {
	chainDir(t, goodSpec)
	code, out, errOut := run(t, "ignite")
	if code != ExitOK {
		t.Fatalf("code %d: %s", code, errOut)
	}
	for _, want := range []string{"network    local (chain ID demo-local-1)", "wrote      config.yml", "wrote      app/chainspec/chainspec.go", "ignite cosmos chain serve"} {
		if !strings.Contains(out, want) {
			t.Errorf("output lacks %q:\n%s", want, out)
		}
	}
	if y := read(t, "config.yml"); !strings.Contains(y, "default_denom: udemo") || !strings.HasPrefix(y, yamlMarker) {
		t.Errorf("config.yml wrong:\n%s", y)
	}
	g := read(t, "app/chainspec/chainspec.go")
	if !strings.Contains(g, `AccountAddressPrefix = "demo"`) || !strings.HasPrefix(g, goMarker) {
		t.Errorf("chainspec.go wrong:\n%s", g)
	}
	// Ignite declares AccountAddressPrefix in package app, so the constants
	// must never be generated into that package by default.
	if !strings.Contains(g, "package chainspec\n") {
		t.Errorf("chainspec.go must be package chainspec:\n%s", g)
	}
}

func TestIgniteIsRepeatable(t *testing.T) {
	chainDir(t, goodSpec)
	if code, _, e := run(t, "ignite"); code != ExitOK {
		t.Fatal(e)
	}
	first := read(t, "config.yml")
	if code, _, e := run(t, "ignite"); code != ExitOK {
		t.Fatalf("a generated file must be replaceable without -force: %s", e)
	}
	if read(t, "config.yml") != first {
		t.Error("second run changed the output")
	}
}

func TestIgniteNeverOverwritesHandWrittenFiles(t *testing.T) {
	dir := chainDir(t, goodSpec)
	hand := "version: 1\n# my own config\n"
	os.WriteFile(filepath.Join(dir, "config.yml"), []byte(hand), 0o600)
	code, _, errOut := run(t, "ignite")
	if code != ExitUsage || !strings.Contains(errOut, "-force") {
		t.Errorf("%d %q", code, errOut)
	}
	if read(t, "config.yml") != hand {
		t.Error("hand written file was overwritten")
	}
	if _, err := os.Stat(filepath.Join(dir, "app", "chainspec", "chainspec.go")); err == nil {
		t.Error("nothing may be written when the first file is refused")
	}
	if code, _, e := run(t, "ignite", "-force"); code != ExitOK {
		t.Errorf("-force: %d %s", code, e)
	}
	if !strings.HasPrefix(read(t, "config.yml"), yamlMarker) {
		t.Error("-force did not replace the file")
	}

	os.WriteFile(filepath.Join(dir, "app", "chainspec", "chainspec.go"), []byte("package chainspec\n"), 0o600)
	before := read(t, "config.yml")
	os.WriteFile(filepath.Join(dir, "config.yml"), []byte(before+"# touched\n"), 0o600)
	if code, _, errOut := run(t, "ignite"); code != ExitUsage || !strings.Contains(errOut, "chainspec.go") {
		t.Errorf("hand written go file: %d %q", code, errOut)
	}
	if read(t, "config.yml") != before+"# touched\n" {
		t.Error("config.yml must stay untouched when the Go file is refused")
	}
}

func TestIgniteOtherNetwork(t *testing.T) {
	spec := strings.Replace(goodSpec, "accounts:", `networks:
  testnet:
    chain_id: demo-test-1
    accounts:
      - {name: founder, address: demo1v4uxzmtsd3jj6en0w4hxgetj944k27fpyyv7z6ew, balance: "1000"}
    validators:
      - {name: founder, bonded: "100"}
accounts:`, 1)
	chainDir(t, spec)
	code, out, errOut := run(t, "ignite", "-network", "testnet", "-no-go")
	if code != ExitOK {
		t.Fatalf("%d: %s", code, errOut)
	}
	if !strings.Contains(out, "wrote      config.testnet.yml") || !strings.Contains(out, "ignite cosmos chain init --config config.testnet.yml") {
		t.Errorf("output:\n%s", out)
	}
	if strings.Contains(out, "chainspec.go") {
		t.Error("-no-go must skip the Go file")
	}
	if !strings.Contains(read(t, "config.testnet.yml"), "chain_id: demo-test-1") {
		t.Error("testnet chain id missing")
	}
	if _, err := os.Stat("config.yml"); err == nil {
		t.Error("local config must not be written for another network")
	}
}

func TestIgniteErrors(t *testing.T) {
	chainDir(t, goodSpec)
	if code, _, errOut := run(t, "ignite", "-network", "nowhere"); code != ExitInvalid || !strings.Contains(errOut, "unknown network") {
		t.Errorf("unknown network: %d %q", code, errOut)
	}
	if code, _, errOut := run(t, "ignite", "-go-package", "my-app"); code != ExitUsage || !strings.Contains(errOut, "package name") {
		t.Errorf("bad package: %d %q", code, errOut)
	}
	if code, _, errOut := run(t, "ignite", "-go-out", "missing/deeper/dir/x.go"); code != ExitUsage || !strings.Contains(errOut, "does not exist") {
		t.Errorf("missing dir: %d %q", code, errOut)
	}
	if code, _, _ := run(t, "ignite", "-f", "nope.yaml"); code != ExitUsage {
		t.Errorf("missing spec: %d", code)
	}

	os.WriteFile("chain.yaml", []byte(strings.Replace(goodSpec, "demo-local-1", "bad", 1)), 0o600)
	os.Remove("config.yml")
	code, _, errOut := run(t, "ignite")
	if code != ExitInvalid || !strings.Contains(errOut, "chain.id") {
		t.Errorf("invalid spec: %d %q", code, errOut)
	}
	if _, err := os.Stat("config.yml"); err == nil {
		t.Error("an invalid spec must write nothing")
	}
}

func TestIgniteCustomOutputPath(t *testing.T) {
	chainDir(t, goodSpec)
	if code, _, e := run(t, "ignite", "-o", "custom.yml", "-go-out", "app/id.go", "-go-package", "chain"); code != ExitOK {
		t.Fatal(e)
	}
	if !strings.Contains(read(t, "app/id.go"), "package chain") {
		t.Error("package flag ignored")
	}
	if _, err := os.Stat("custom.yml"); err != nil {
		t.Error("-o ignored")
	}
}

func TestFirstBytes(t *testing.T) {
	if string(firstBytes([]byte("abc"), 10)) != "abc" || string(firstBytes([]byte("abcdef"), 3)) != "abc" {
		t.Error("firstBytes wrong")
	}
}

// --- site command ---

func TestSiteWritesChainJSON(t *testing.T) {
	dir := chainDir(t, goodSpec)
	if err := os.Mkdir(filepath.Join(dir, "docs"), 0o755); err != nil {
		t.Fatal(err)
	}
	code, out, errOut := run(t, "site", "-rpc", "https://rpc.demo.example", "-rest", "https://api.demo.example", "-repo", "https://github.com/demo/demo")
	if code != ExitOK {
		t.Fatalf("code %d: %s", code, errOut)
	}
	if !strings.Contains(out, "wrote      docs/chain.json") {
		t.Errorf("output %q", out)
	}
	var got map[string]any
	if err := json.Unmarshal([]byte(read(t, "docs/chain.json")), &got); err != nil {
		t.Fatal(err)
	}
	coin := got["coin"].(map[string]any)
	if got["chainId"] != "demo-local-1" || got["prefix"] != "demo" || got["rpc"] != "https://rpc.demo.example" || coin["base"] != "udemo" || coin["exponent"] != float64(6) || got["gasPrice"] != "0.025" {
		t.Errorf("chain.json %v", got)
	}
	first := read(t, "docs/chain.json")
	run(t, "site", "-rpc", "https://rpc.demo.example", "-rest", "https://api.demo.example", "-repo", "https://github.com/demo/demo")
	if read(t, "docs/chain.json") != first {
		t.Error("site output must be deterministic")
	}
	if code, _, _ := run(t, "site", "-o", "missing/dir/chain.json"); code != ExitUsage {
		t.Errorf("missing dir: %d", code)
	}
	if code, _, _ := run(t, "site", "-rpc", ""); code != ExitUsage {
		t.Errorf("empty rpc: %d", code)
	}
	if code, _, _ := run(t, "site", "-network", "nope"); code != ExitInvalid {
		t.Errorf("unknown network: %d", code)
	}
}
