package genesis

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"strings"
	"testing"

	"github.com/IT-Kamianets/blockchain-chain/spec"
)

// The fixtures were written by the constructor's demo binary (demod):
// testdata/base.json by `demod init --default-denom stake`, and
// testdata/gentx-founder.json by `demod genesis gentx` for the key below,
// staking 1000000 demo on demo-test-1.
const (
	founder    = "demo1evxq8juwl9ac7w0dtdh9mu8etg3yym37phyzc3"
	treasury   = "demo1v4uxzmtsd3jj6arjv4shxatj0ykkketew0zfku"
	founderKey = "WaaKhthvInc6seTRp4pfYM8k4sopgv3d/W3butbWjJE="
)

const specHead = `version: 1
chain: {id: demo-local-1, name: Demo Chain, prefix: demo}
coin: {name: Demo Coin, symbol: DEMO, display: demo, exponent: 6}
accounts:
  - {name: alice, balance: "1000"}
validators:
  - {name: alice, bonded: "100"}
modules:
  gov: {voting_period: 120s}
`

const gentxSpec = specHead + `networks:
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
      gov:
        voting_period: 172800s
        min_deposit: [{denom: udemo, amount: 5000000}]
      staking: {max_validators: 50, unbonding_time: 1209600s}
      mint: {inflation_max: 0.1, blocks_per_year: 6000000}
      token: {creator_role: issuer}
`

func resolve(t *testing.T, yml, network string) *spec.Resolved {
	t.Helper()
	s, err := spec.Parse([]byte(yml))
	if err != nil {
		t.Fatal(err)
	}
	r, err := s.Resolve(network)
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func read(t *testing.T, name string) []byte {
	t.Helper()
	bz, err := os.ReadFile("testdata/" + name)
	if err != nil {
		t.Fatal(err)
	}
	return bz
}

func inputs(t *testing.T) Inputs {
	return Inputs{Base: read(t, "base.json"), Gentxs: map[string][]byte{"founder": read(t, "gentx-founder.json")}}
}

func doc(t *testing.T, bz []byte) map[string]any {
	t.Helper()
	d, err := decode(bz)
	if err != nil {
		t.Fatal(err)
	}
	return d
}

// at walks a decoded JSON document: keys for objects, numbers for lists.
func at(t *testing.T, v any, path ...any) any {
	t.Helper()
	for _, p := range path {
		switch k := p.(type) {
		case string:
			m, ok := v.(map[string]any)
			if !ok {
				t.Fatalf("%v: not an object at %q", path, k)
			}
			v = m[k]
		case int:
			l, ok := v.([]any)
			if !ok || k >= len(l) {
				t.Fatalf("%v: no element %d", path, k)
			}
			v = l[k]
		}
	}
	return v
}

func str(v any) string {
	if n, ok := v.(json.Number); ok {
		return n.String()
	}
	s, _ := v.(string)
	return s
}

func problems(t *testing.T, err error) string {
	t.Helper()
	var e *Error
	if !errors.As(err, &e) {
		t.Fatalf("expected *Error, got %T: %v", err, err)
	}
	return strings.Join(e.Problems, "\n")
}

func TestBuildWithGentx(t *testing.T) {
	r := resolve(t, gentxSpec, "testnet")
	res, err := Build(r, inputs(t))
	if err != nil {
		t.Fatal(err)
	}
	d := doc(t, res.JSON)
	checks := map[string][2]string{
		"chain_id":     {str(at(t, d, "chain_id")), "demo-test-1"},
		"genesis_time": {str(at(t, d, "genesis_time")), "2027-01-15T12:00:00Z"},
		"bond_denom":   {str(at(t, d, "app_state", "staking", "params", "bond_denom")), "udemo"},
		"key rotation": {str(at(t, d, "app_state", "staking", "params", "key_rotation_fee", "denom")), "udemo"},
		"mint_denom":   {str(at(t, d, "app_state", "mint", "params", "mint_denom")), "udemo"},
		"expedited":    {str(at(t, d, "app_state", "gov", "params", "expedited_min_deposit", 0, "denom")), "udemo"},
		"min_deposit":  {str(at(t, d, "app_state", "gov", "params", "min_deposit", 0, "amount")), "5000000"},
		"voting":       {str(at(t, d, "app_state", "gov", "params", "voting_period")), "172800s"},
		"max_vals":     {str(at(t, d, "app_state", "staking", "params", "max_validators")), "50"},
		"inflation":    {str(at(t, d, "app_state", "mint", "params", "inflation_max")), "0.1"},
		"per year":     {str(at(t, d, "app_state", "mint", "params", "blocks_per_year")), "6000000"},
		"token role":   {str(at(t, d, "app_state", "token", "params", "creator_role")), "issuer"},
		"metadata":     {str(at(t, d, "app_state", "bank", "denom_metadata", 0, "display")), "demo"},
		"supply":       {str(at(t, d, "app_state", "bank", "supply", 0, "amount")), "15000000000000"},
		"first":        {str(at(t, d, "app_state", "bank", "balances", 0, "address")), founder},
		"account":      {str(at(t, d, "app_state", "auth", "accounts", 1, "address")), treasury},
		"gentx":        {str(at(t, d, "app_state", "genutil", "gen_txs", 0, "body", "messages", 0, "pubkey", "key")), founderKey},
	}
	for name, c := range checks {
		if c[0] != c[1] {
			t.Errorf("%s: got %q, want %q", name, c[0], c[1])
		}
	}
	if bytes.Contains(res.JSON, []byte(`"stake"`)) {
		t.Error("the default denom stake is still in the genesis")
	}
	sm := res.Summary
	if sm.Mode != ModeGentx || sm.Validators != 1 || sm.Accounts != 2 || sm.Supply.String() != "15000000000000" || len(sm.SHA256) != 64 {
		t.Errorf("summary %+v", sm)
	}

	// The same inputs give the same bytes.
	again, err := Build(resolve(t, gentxSpec, "testnet"), inputs(t))
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(res.JSON, again.JSON) {
		t.Error("the genesis is not deterministic")
	}
}

func TestBuildPrelaunch(t *testing.T) {
	in := inputs(t)
	in.Gentxs, in.Prelaunch = nil, true
	res, err := Build(resolve(t, gentxSpec, "testnet"), in)
	if err != nil {
		t.Fatal(err)
	}
	d := doc(t, res.JSON)
	if n := len(at(t, d, "app_state", "genutil", "gen_txs").([]any)); n != 0 {
		t.Errorf("prelaunch has %d gentxs", n)
	}
	if res.Summary.Mode != ModePrelaunch || res.Summary.Validators != 0 {
		t.Errorf("summary %+v", res.Summary)
	}
}

const pubkeySpec = specHead + `networks:
  mainnet:
    chain_id: demo-main-1
    genesis_time: "2027-01-15T12:00:00Z"
    accounts:
      - {name: founder, address: ` + founder + `, balance: "10000000"}
      - {name: treasury, address: ` + treasury + `, balance: "5000000"}
    validators:
      - {name: founder, bonded: "1000000", pubkey: "` + founderKey + `", moniker: Founder, commission: {rate: "0.05", max_rate: "0.2", max_change_rate: "0.01"}}
`

func TestBuildWithPubkey(t *testing.T) {
	res, err := Build(resolve(t, pubkeySpec, "mainnet"), Inputs{Base: read(t, "base.json")})
	if err != nil {
		t.Fatal(err)
	}
	d := doc(t, res.JSON)
	st := at(t, d, "app_state", "staking")
	pool, _ := moduleAddress("demo", NotBondedPoolName)
	checks := map[string][2]string{
		"operator": {str(at(t, st, "validators", 0, "operator_address")), "demovaloper1evxq8juwl9ac7w0dtdh9mu8etg3yym37z2s3nw"},
		"key":      {str(at(t, st, "validators", 0, "consensus_pubkey", "key")), founderKey},
		"status":   {str(at(t, st, "validators", 0, "status")), "BOND_STATUS_UNBONDED"},
		"tokens":   {str(at(t, st, "validators", 0, "tokens")), "1000000000000"},
		"moniker":  {str(at(t, st, "validators", 0, "description", "moniker")), "Founder"},
		"rate":     {str(at(t, st, "validators", 0, "commission", "commission_rates", "rate")), "0.050000000000000000"},
		"shares":   {str(at(t, st, "delegations", 0, "shares")), "1000000000000.000000000000000000"},
		"founder":  {str(at(t, d, "app_state", "bank", "balances", 0, "coins", 0, "amount")), "9000000000000"},
		"supply":   {str(at(t, d, "app_state", "bank", "supply", 0, "amount")), "15000000000000"},
	}
	for name, c := range checks {
		if c[0] != c[1] {
			t.Errorf("%s: got %q, want %q", name, c[0], c[1])
		}
	}
	if n := len(at(t, d, "app_state", "genutil", "gen_txs").([]any)); n != 0 {
		t.Errorf("%d gentxs in a pubkey genesis", n)
	}
	found := false
	for _, b := range at(t, d, "app_state", "bank", "balances").([]any) {
		if str(at(t, b, "address")) == pool && str(at(t, b, "coins", 0, "amount")) == "1000000000000" {
			found = true
		}
	}
	if !found {
		t.Errorf("the stake is not in the not bonded pool %s", pool)
	}
	if res.Summary.Mode != ModePubkey {
		t.Errorf("mode %s", res.Summary.Mode)
	}
}

func TestModuleAddress(t *testing.T) {
	// The address the SDK derives for the not bonded pool with prefix cosmos.
	got, err := moduleAddress("cosmos", NotBondedPoolName)
	if err != nil {
		t.Fatal(err)
	}
	if want := "cosmos1tygms3xhhs3yv487phx3dw4a95jn7t7lpm470r"; got != want {
		t.Errorf("got %s, want %s", got, want)
	}
}

func TestBuildProblems(t *testing.T) {
	cases := []struct {
		name   string
		yml    string
		in     func(*Inputs)
		expect []string
	}{
		{
			name: "unknown module, parameter and wrong kinds",
			yml: strings.Replace(gentxSpec, "token: {creator_role: issuer}",
				"token: {creator_rol: issuer}\n      market: {fee: \"1\"}\n      bank: {default_send_enabled: \"yes\"}\n      distribution: {community_tax: [1]}", 1),
			expect: []string{
				"modules.token.creator_rol: unknown parameter; known: allowed_creators, creation_fee, creator_role",
				`modules.market: the chain has no module "market"`,
				"modules.bank.default_send_enabled: must be true or false",
				"modules.distribution.community_tax: must be a string or a number",
			},
		},
		{
			name:   "unknown field inside a list",
			yml:    strings.Replace(gentxSpec, "{denom: udemo, amount: 5000000}", "{denom: udemo, amout: 5000000}", 1),
			expect: []string{"modules.gov.min_deposit[0].amout: unknown field"},
		},
		{
			name:   "bond denom changed by a module entry",
			yml:    strings.Replace(gentxSpec, "staking: {max_validators: 50,", "staking: {bond_denom: uother, max_validators: 50,", 1),
			expect: []string{`staking.params.bond_denom is "uother", the native coin is "udemo"`},
		},
		{
			name:   "missing genesis time",
			yml:    strings.Replace(gentxSpec, `genesis_time: "2027-01-15T12:00:00Z"`, "", 1),
			expect: []string{"networks.testnet.genesis_time is required"},
		},
		{
			name:   "gentx stakes another amount",
			yml:    strings.Replace(gentxSpec, `bonded: "1000000", gentx`, `bonded: "2000000", gentx`, 1),
			expect: []string{"stakes 1000000000000udemo, chain.yaml says bonded 2000000000000udemo"},
		},
		{
			name: "gentx signed by another account",
			yml: strings.Replace(gentxSpec, `{name: founder, bonded: "1000000", gentx: gentx/founder.json}`,
				`{name: treasury, bonded: "1000000", gentx: gentx/founder.json}`, 1),
			in:     func(in *Inputs) { in.Gentxs = map[string][]byte{"treasury": in.Gentxs["founder"]} },
			expect: []string{"which is not the account " + treasury + ` of "treasury"`},
		},
		{
			name:   "gentx is not a transaction",
			yml:    gentxSpec,
			in:     func(in *Inputs) { in.Gentxs["founder"] = []byte(`{"body":{"messages":[]}}`) },
			expect: []string{"must hold exactly one /cosmos.staking.v1beta1.MsgCreateValidator"},
		},
		{
			name:   "gentx missing",
			yml:    strings.Replace(gentxSpec, `, gentx: gentx/founder.json`, "", 1),
			expect: []string{"validator(s) founder give neither gentx nor pubkey", "--prelaunch"},
		},
		{
			name: "account already in the base",
			yml:  gentxSpec,
			in: func(in *Inputs) {
				in.Base = bytes.Replace(in.Base, []byte(`"accounts": []`), []byte(`"accounts": [{"address": "`+treasury+`"}]`), 1)
			},
			expect: []string{`account "treasury" (` + treasury + `) is already in the base genesis`},
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			s, err := spec.Parse([]byte(c.yml))
			if err != nil {
				t.Fatal(err)
			}
			r, err := s.Resolve("testnet")
			if c.expect == nil {
				if err == nil {
					t.Fatal("expected the spec to be invalid")
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			in := inputs(t)
			if c.in != nil {
				c.in(&in)
			}
			_, err = Build(r, in)
			if err == nil {
				t.Fatal("expected an error")
			}
			got := problems(t, err)
			for _, want := range c.expect {
				if !strings.Contains(got, want) {
					t.Errorf("problems lack %q:\n%s", want, got)
				}
			}
		})
	}
}

func TestBuildTotalSupplyAndCommission(t *testing.T) {
	r := resolve(t, pubkeySpec, "mainnet")
	r.TotalSupply = r.Accounts[0].Balance // the accounts hold more than that
	in := Inputs{Base: bytes.Replace(read(t, "base.json"),
		[]byte(`"min_commission_rate": "0.000000000000000000"`), []byte(`"min_commission_rate": "0.100000000000000000"`), 1)}
	_, err := Build(r, in)
	got := problems(t, err)
	for _, want := range []string{
		"the total supply is 15000000000000udemo, networks.mainnet.total_supply says 10000000000000udemo",
		`validator "founder": commission rate 0.050000000000000000 is below the chain's min_commission_rate 0.100000000000000000`,
	} {
		if !strings.Contains(got, want) {
			t.Errorf("problems lack %q:\n%s", want, got)
		}
	}
}

func TestBuildRefusesLocalAndBadBase(t *testing.T) {
	if _, err := Build(nil, Inputs{}); err == nil {
		t.Error("nil spec accepted")
	}
	if _, err := Build(resolve(t, gentxSpec, "local"), inputs(t)); err == nil || !strings.Contains(err.Error(), "Ignite") {
		t.Errorf("local: %v", err)
	}
	for _, base := range []string{"", "nope", "{}", "null"} {
		in := inputs(t)
		in.Base = []byte(base)
		if _, err := Build(resolve(t, gentxSpec, "testnet"), in); err == nil {
			t.Errorf("base %q accepted", base)
		}
	}
}

func TestCoerce(t *testing.T) {
	cases := []struct {
		tmpl, v any
		want    string
	}{
		{"1", 5, `"5"`},
		{"0.1", 0.25, `"0.25"`},
		{"x", "y", `"y"`},
		{json.Number("1"), 7, `7`},
		{json.Number("1"), "8", `8`},
		{true, false, `false`},
		{[]any{}, []any{1, "a"}, `["1","a"]`},
		{nil, map[string]any{"a": 1}, `{"a":1}`},
	}
	for _, c := range cases {
		got, err := coerce(c.tmpl, c.v, "p")
		if err != nil {
			t.Errorf("%v <- %v: %v", c.tmpl, c.v, err)
			continue
		}
		bz, _ := json.Marshal(got)
		if string(bz) != c.want {
			t.Errorf("%v <- %v: got %s, want %s", c.tmpl, c.v, bz, c.want)
		}
	}
	for _, bad := range []struct{ tmpl, v any }{
		{json.Number("1"), "x"}, {json.Number("1"), true}, {"s", true}, {"s", nil}, {[]any{}, "x"}, {map[string]any{}, 1},
	} {
		if _, err := coerce(bad.tmpl, bad.v, "p"); err == nil {
			t.Errorf("%v <- %v accepted", bad.tmpl, bad.v)
		}
	}
}
