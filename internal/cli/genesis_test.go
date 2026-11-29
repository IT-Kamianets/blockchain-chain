package cli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const (
	founder  = "demo1evxq8juwl9ac7w0dtdh9mu8etg3yym37phyzc3"
	treasury = "demo1v4uxzmtsd3jj6arjv4shxatj0ykkketew0zfku"
	baseFile = "../../genesis/testdata/base.json"
)

const genesisSpec = goodSpec + `networks:
  testnet:
    chain_id: demo-test-1
    genesis_time: "2027-01-15T12:00:00Z"
    total_supply: "15000000"
    accounts:
      - {name: founder, address: ` + founder + `, balance: "10000000"}
      - {name: treasury, address: ` + treasury + `, balance: "5000000"}
    validators:
      - {name: founder, bonded: "1000000", gentx: gentx/founder.json}
    modules:
      staking: {max_validators: 50}
`

// genesisDir writes the spec and the founder's gentx into a temporary
// directory and returns the spec path.
func genesisDir(t *testing.T, withGentx bool) string {
	t.Helper()
	p := writeSpec(t, genesisSpec)
	if withGentx {
		bz, err := os.ReadFile("../../genesis/testdata/gentx-founder.json")
		if err != nil {
			t.Fatal(err)
		}
		dir := filepath.Join(filepath.Dir(p), "gentx")
		if err := os.Mkdir(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "founder.json"), bz, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return p
}

func TestGenesisUsage(t *testing.T) {
	p := genesisDir(t, true)
	for _, c := range []struct {
		args []string
		want string
	}{
		{[]string{"-f", p, "-base", baseFile}, "-network is required"},
		{[]string{"-f", p, "-network", "testnet"}, "give -base"},
		{[]string{"-f", p, "-network", "local", "-base", baseFile}, "created by Ignite"},
		{[]string{"-f", p, "-network", "testnet", "-base", "missing.json"}, "cannot read the base genesis"},
		{[]string{"-f", p, "-network", "testnet", "-binary", filepath.Join(t.TempDir(), "nobinary")}, "cannot make the base genesis"},
		{[]string{"-f", p, "-network", "testnet", "-base", baseFile, "-o", filepath.Join(t.TempDir(), "no", "g.json")}, "does not exist"},
	} {
		code, _, errOut := run(t, append([]string{"genesis"}, c.args...)...)
		if code != ExitUsage || !strings.Contains(errOut, c.want) {
			t.Errorf("%v: %d %q", c.args, code, errOut)
		}
	}
	code, _, errOut := run(t, "genesis", "-f", genesisDir(t, false), "-network", "testnet", "-base", baseFile)
	if code != ExitUsage || !strings.Contains(errOut, `cannot read the gentx of validator "founder"`) {
		t.Errorf("missing gentx: %d %q", code, errOut)
	}
	code, _, errOut = run(t, "genesis", "-f", p, "-network", "mainnet", "-base", baseFile)
	if code != ExitInvalid || !strings.Contains(errOut, `unknown network "mainnet"`) {
		t.Errorf("unknown network: %d %q", code, errOut)
	}
}

func TestGenesisWriteAndCheck(t *testing.T) {
	p := genesisDir(t, true)
	out := filepath.Join(filepath.Dir(p), "genesis.json")
	code, stdout, errOut := run(t, "genesis", "-f", p, "-network", "testnet", "-base", baseFile, "-o", out)
	if code != ExitOK {
		t.Fatalf("code %d: %s", code, errOut)
	}
	for _, want := range []string{"network    testnet (chain ID demo-test-1)", "starts     2027-01-15T12:00:00Z",
		"accounts   2, total supply 15000000 demo", "validators 1 (gentx)", "sha256     "} {
		if !strings.Contains(stdout, want) {
			t.Errorf("output lacks %q:\n%s", want, stdout)
		}
	}
	bz, err := os.ReadFile(out)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(bz), `"max_validators": 50`) || !strings.Contains(string(bz), `"chain_id": "demo-test-1"`) {
		t.Error("the genesis lacks the spec values")
	}

	code, stdout, errOut = run(t, "genesis", "-f", p, "-network", "testnet", "-base", baseFile, "-o", out, "-check")
	if code != ExitOK || !strings.Contains(stdout, "is up to date") {
		t.Errorf("check: %d %q %q", code, stdout, errOut)
	}
	if err := os.WriteFile(out, append(bz, ' '), 0o600); err != nil {
		t.Fatal(err)
	}
	code, _, errOut = run(t, "genesis", "-f", p, "-network", "testnet", "-base", baseFile, "-o", out, "-check")
	if code != ExitInvalid || !strings.Contains(errOut, "is out of date") {
		t.Errorf("stale check: %d %q", code, errOut)
	}
	code, _, errOut = run(t, "genesis", "-f", p, "-network", "testnet", "-base", baseFile, "-o", out+".missing", "-check")
	if code != ExitInvalid || !strings.Contains(errOut, "cannot be checked") {
		t.Errorf("missing check: %d %q", code, errOut)
	}
}

func TestGenesisPrelaunchAndProblems(t *testing.T) {
	p := genesisDir(t, false)
	out := filepath.Join(filepath.Dir(p), "pre.json")
	code, stdout, errOut := run(t, "genesis", "-f", p, "-network", "testnet", "-base", baseFile, "-o", out, "-prelaunch")
	if code != ExitOK || !strings.Contains(stdout, "pre-launch genesis") {
		t.Errorf("prelaunch: %d %q %q", code, stdout, errOut)
	}

	bad := strings.Replace(genesisSpec, "max_validators: 50", "max_validator: 50", 1)
	p = writeSpec(t, bad)
	code, _, errOut = run(t, "genesis", "-f", p, "-network", "testnet", "-base", baseFile, "-prelaunch", "-o", filepath.Join(filepath.Dir(p), "g.json"))
	if code != ExitInvalid || !strings.Contains(errOut, "modules.staking.max_validator: unknown parameter") {
		t.Errorf("unknown parameter: %d %q", code, errOut)
	}
}

func TestValidateNotesMissingGentx(t *testing.T) {
	code, out, errOut := run(t, "validate", "-f", genesisDir(t, false))
	if code != ExitOK || !strings.Contains(out, "networks.testnet.validators[0].gentx: gentx/founder.json is not there yet") {
		t.Errorf("%d %q %q", code, out, errOut)
	}
	code, out, _ = run(t, "validate", "-f", genesisDir(t, true))
	if code != ExitOK || strings.Contains(out, "note") {
		t.Errorf("present gentx: %d %q", code, out)
	}
}
