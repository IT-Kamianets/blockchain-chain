package ignite

import (
	"bytes"
	"strings"
	"testing"

	"github.com/IT-Kamianets/blockchain-chain/spec"
	"gopkg.in/yaml.v3"
)

func resolve(t *testing.T, network string) *spec.Resolved {
	t.Helper()
	s, err := spec.Load("../examples/chain.yaml")
	if err != nil {
		t.Fatal(err)
	}
	r, err := s.Resolve(network)
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func parsed(t *testing.T, c *Config) map[string]any {
	t.Helper()
	data, err := c.YAML()
	if err != nil {
		t.Fatal(err)
	}
	var m map[string]any
	if err := yaml.Unmarshal(data, &m); err != nil {
		t.Fatalf("generated YAML does not parse: %v\n%s", err, data)
	}
	return m
}

func TestBuildLocal(t *testing.T) {
	c, err := Build(resolve(t, "local"))
	if err != nil {
		t.Fatal(err)
	}
	if c.Version != 1 || c.Validation != "sovereign" || c.DefaultDenom != "udemo" {
		t.Errorf("header fields wrong: %+v", c)
	}
	if len(c.Accounts) != 2 || c.Accounts[0].Name != "alice" ||
		c.Accounts[0].Coins[0] != "1000000000000udemo" || c.Accounts[0].Address != "" {
		t.Errorf("accounts wrong: %+v", c.Accounts)
	}
	if len(c.Validators) != 1 || c.Validators[0].Name != "alice" || c.Validators[0].Bonded != "100000000000udemo" {
		t.Errorf("validators wrong: %+v", c.Validators)
	}

	m := parsed(t, c)
	g := m["genesis"].(map[string]any)
	if g["chain_id"] != "demo-local-1" {
		t.Errorf("chain_id = %v", g["chain_id"])
	}
	state := g["app_state"].(map[string]any)
	staking := state["staking"].(map[string]any)["params"].(map[string]any)
	if staking["unbonding_time"] != "1814400s" || staking["max_validators"] != 100 {
		t.Errorf("staking params wrong: %v", staking)
	}
	meta := state["bank"].(map[string]any)["denom_metadata"].([]any)[0].(map[string]any)
	if meta["base"] != "udemo" || meta["display"] != "demo" || meta["symbol"] != "DEMO" || meta["name"] != "Demo Coin" {
		t.Errorf("metadata wrong: %v", meta)
	}
	units := meta["denom_units"].([]any)
	if len(units) != 2 || units[1].(map[string]any)["exponent"] != 6 {
		t.Errorf("denom units wrong: %v", units)
	}
}

func TestBuildTestnetUsesAddressesAndOwnChainID(t *testing.T) {
	c, err := Build(resolve(t, "testnet"))
	if err != nil {
		t.Fatal(err)
	}
	if len(c.Accounts) != 2 || c.Accounts[0].Name != "founder" || !strings.HasPrefix(c.Accounts[0].Address, "demo1") {
		t.Errorf("testnet accounts wrong: %+v", c.Accounts)
	}
	if c.Genesis["chain_id"] != "demo-test-1" {
		t.Errorf("chain_id = %v", c.Genesis["chain_id"])
	}
}

func TestBankModuleParamsKeepMetadata(t *testing.T) {
	r := resolve(t, "local")
	r.Modules = map[string]map[string]any{"bank": {"default_send_enabled": true}}
	c, err := Build(r)
	if err != nil {
		t.Fatal(err)
	}
	bank := c.Genesis["app_state"].(map[string]any)["bank"].(map[string]any)
	if bank["params"].(map[string]any)["default_send_enabled"] != true {
		t.Error("bank params lost")
	}
	if _, ok := bank["denom_metadata"]; !ok {
		t.Error("coin metadata must be kept next to the bank params")
	}
}

func TestZeroExponentHasOneDenomUnit(t *testing.T) {
	r := resolve(t, "local")
	r.Coin.Exponent = 0
	r.Coin.Base = r.Coin.Display
	c, _ := Build(r)
	meta := c.Genesis["app_state"].(map[string]any)["bank"].(map[string]any)["denom_metadata"].([]any)[0].(map[string]any)
	if n := len(meta["denom_units"].([]any)); n != 1 {
		t.Errorf("denom units = %d, want 1", n)
	}
}

func TestBuildNil(t *testing.T) {
	if _, err := Build(nil); err == nil {
		t.Error("nil must fail")
	}
}

func TestYAMLHeaderAndDeterminism(t *testing.T) {
	c, _ := Build(resolve(t, "local"))
	a, err := c.YAML()
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.HasPrefix(a, []byte(Header)) {
		t.Error("missing generated header")
	}
	for i := 0; i < 5; i++ {
		c2, _ := Build(resolve(t, "local"))
		b, _ := c2.YAML()
		if !bytes.Equal(a, b) {
			t.Fatal("output is not deterministic")
		}
	}
}

func TestDefaultFile(t *testing.T) {
	for network, want := range map[string]string{"": "config.yml", "local": "config.yml", "testnet": "config.testnet.yml"} {
		if got := DefaultFile(network); got != want {
			t.Errorf("DefaultFile(%q) = %q, want %q", network, got, want)
		}
	}
}
