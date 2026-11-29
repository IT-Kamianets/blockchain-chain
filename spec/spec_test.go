package spec

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/IT-Kamianets/blockchain-core/address"
)

const (
	addrA = "demo1v4uxzmtsd3jj6en0w4hxgetj944k27fpyyv7z6ew"
	addrB = "demo1v4uxzmtsd3jj6arjv4shxatj0ykkketew0zfku"
)

func otherPrefix(t *testing.T, addr string) string {
	t.Helper()
	out, err := address.Convert(addr, "other")
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func valid() *Spec {
	return &Spec{
		Version: 1,
		Chain:   Chain{ID: "demo-local-1", Name: "Demo Chain", Prefix: "demo"},
		Coin:    Coin{Name: "Demo Coin", Symbol: "DEMO", Display: "demo", Exponent: 6},
		Accounts: []Account{
			{Name: "alice", Balance: "1000"},
			{Name: "bob", Balance: "500"},
		},
		Validators: []Validator{{Name: "alice", Bonded: "100"}},
	}
}

func issues(t *testing.T, err error) []Issue {
	t.Helper()
	var e *Error
	if !errors.As(err, &e) {
		t.Fatalf("expected *Error, got %T: %v", err, err)
	}
	return e.Issues
}

func hasIssue(is []Issue, path, contains string) bool {
	for _, i := range is {
		if i.Path == path && strings.Contains(i.Message, contains) {
			return true
		}
	}
	return false
}

func TestExampleFileIsValid(t *testing.T) {
	s, err := Load("../examples/chain.yaml")
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Validate(); err != nil {
		t.Fatalf("the shipped example must be valid: %v", err)
	}
	for _, n := range s.NetworkNames() {
		if _, err := s.Resolve(n); err != nil {
			t.Errorf("Resolve(%s): %v", n, err)
		}
	}
}

func TestValidSpec(t *testing.T) {
	if err := valid().Validate(); err != nil {
		t.Fatal(err)
	}
}

func TestParseRejectsUnknownFieldsAndEmpty(t *testing.T) {
	if _, err := Parse([]byte("version: 1\nchian:\n  id: x\n")); err == nil {
		t.Error("a typo in a field name must be an error")
	}
	if _, err := Parse(nil); err == nil || !strings.Contains(err.Error(), "empty") {
		t.Errorf("empty file: %v", err)
	}
	if _, err := Parse([]byte("version: [")); err == nil {
		t.Error("broken yaml must be an error")
	}
}

func TestLoad(t *testing.T) {
	if _, err := Load(filepath.Join(t.TempDir(), "missing.yaml")); err == nil {
		t.Error("missing file must be an error")
	}
	bad := filepath.Join(t.TempDir(), "bad.yaml")
	os.WriteFile(bad, []byte("version: ["), 0o600)
	if _, err := Load(bad); err == nil || !strings.Contains(err.Error(), "bad.yaml") {
		t.Errorf("error should name the file: %v", err)
	}
}

func TestChainRules(t *testing.T) {
	cases := []struct {
		name   string
		mutate func(*Spec)
		path   string
		text   string
	}{
		{"version", func(s *Spec) { s.Version = 2 }, "version", "must be 1"},
		{"id empty", func(s *Spec) { s.Chain.ID = "" }, "chain.id", "required"},
		{"id no revision", func(s *Spec) { s.Chain.ID = "demo" }, "chain.id", "<name>-<revision>"},
		{"id upper", func(s *Spec) { s.Chain.ID = "Demo-1" }, "chain.id", "<name>-<revision>"},
		{"id zero revision", func(s *Spec) { s.Chain.ID = "demo-0" }, "chain.id", "<name>-<revision>"},
		{"id long", func(s *Spec) { s.Chain.ID = strings.Repeat("a", 50) + "-1" }, "chain.id", "at most 48"},
		{"name", func(s *Spec) { s.Chain.Name = " " }, "chain.name", "required"},
		{"prefix bad", func(s *Spec) { s.Chain.Prefix = "Demo" }, "chain.prefix", "lower case"},
		{"prefix reserved", func(s *Spec) { s.Chain.Prefix = "cosmos" }, "chain.prefix", "another network"},
		{"exponent", func(s *Spec) { s.Coin.Exponent = 30 }, "coin.exponent", "at most 18"},
		{"exponent no prefix", func(s *Spec) { s.Coin.Exponent = 7 }, "coin", "set Base explicitly"},
		{"symbol", func(s *Spec) { s.Coin.Symbol = "demo" }, "coin", "symbol"},
		{"no validators", func(s *Spec) { s.Validators = nil }, "validators", "at least one"},
	}
	for _, c := range cases {
		s := valid()
		c.mutate(s)
		is := issues(t, s.Validate())
		if !hasIssue(is, c.path, c.text) {
			t.Errorf("%s: want issue %s containing %q, got %v", c.name, c.path, c.text, is)
		}
	}
}

func TestAccountAndValidatorRules(t *testing.T) {
	cases := []struct {
		name   string
		mutate func(*Spec)
		path   string
		text   string
	}{
		{"bad name", func(s *Spec) { s.Accounts[0].Name = "Alice" }, "accounts[0].name", "lower case"},
		{"duplicate", func(s *Spec) { s.Accounts[1].Name = "alice" }, "accounts[1].name", "used twice"},
		{"bad balance", func(s *Spec) { s.Accounts[0].Balance = "abc" }, "accounts[0].balance", "invalid amount"},
		{"too many decimals", func(s *Spec) { s.Accounts[0].Balance = "1.0000001" }, "accounts[0].balance", "more than 6 decimals"},
		{"zero balance", func(s *Spec) { s.Accounts[0].Balance = "0" }, "accounts[0].balance", "greater than zero"},
		{"negative balance", func(s *Spec) { s.Accounts[0].Balance = "-5" }, "accounts[0].balance", "negative"},
		{"wrong prefix address", func(s *Spec) { s.Accounts[0].Address = otherPrefix(t, addrA) }, "accounts[0].address", "has prefix"},
		{"garbage address", func(s *Spec) { s.Accounts[0].Address = "demo1xyz" }, "accounts[0].address", "bech32"},
		{"validator unknown", func(s *Spec) { s.Validators[0].Name = "carol" }, "validators[0].name", "not in the accounts"},
		{"validator twice", func(s *Spec) { s.Validators = append(s.Validators, s.Validators[0]) }, "validators[1].name", "used twice"},
		{"bonded bad", func(s *Spec) { s.Validators[0].Bonded = "x" }, "validators[0].bonded", "invalid amount"},
		{"bonded zero", func(s *Spec) { s.Validators[0].Bonded = "0" }, "validators[0].bonded", "greater than zero"},
		{"bonded all", func(s *Spec) { s.Validators[0].Bonded = "1000" }, "validators[0].bonded", "less than the balance"},
	}
	for _, c := range cases {
		s := valid()
		c.mutate(s)
		is := issues(t, s.Validate())
		if !hasIssue(is, c.path, c.text) {
			t.Errorf("%s: want issue %s containing %q, got %v", c.name, c.path, c.text, is)
		}
	}
}

func TestAllProblemsAreReportedAtOnce(t *testing.T) {
	s := valid()
	s.Chain.ID = "bad"
	s.Chain.Prefix = "X"
	s.Accounts[0].Balance = "nope"
	err := s.Validate()
	is := issues(t, err)
	if len(is) < 3 {
		t.Errorf("want at least 3 issues, got %v", is)
	}
	if !strings.Contains(err.Error(), "problem(s)") || !strings.Contains(err.Error(), "chain.id") {
		t.Errorf("unexpected message: %s", err)
	}
}

func TestExplicitBase(t *testing.T) {
	s := valid()
	s.Coin = Coin{Name: "Weird", Symbol: "WRD", Display: "weird", Exponent: 7, Base: "tweird"}
	if err := s.Validate(); err != nil {
		t.Fatalf("explicit base must allow any exponent: %v", err)
	}
	r, err := s.Resolve("")
	if err != nil {
		t.Fatal(err)
	}
	if r.Coin.Base != "tweird" || r.Accounts[0].Balance.String() != "10000000000" {
		t.Errorf("unexpected resolve: %+v", r.Coin)
	}
}

func TestModules(t *testing.T) {
	s := valid()
	s.Modules = map[string]map[string]any{"Bad_Name": {"a": 1}, "gov": nil, "staking": {"max_validators": 100}}
	is := issues(t, s.Validate())
	if !hasIssue(is, "modules.Bad_Name", "lower case") || !hasIssue(is, "modules.gov", "no parameters") {
		t.Errorf("unexpected issues %v", is)
	}
	if hasIssue(is, "modules.staking", "") {
		t.Errorf("staking is fine: %v", is)
	}
}

func TestNetworks(t *testing.T) {
	s := valid()
	s.Networks = map[string]Network{
		"local":   {ChainID: "x-1"},
		"Bad":     {ChainID: "x-1", Accounts: []Account{{Name: "a1", Address: addrA, Balance: "10"}}},
		"same":    {ChainID: "demo-local-1", Accounts: []Account{{Name: "a1", Address: addrA, Balance: "10"}}},
		"reuse":   {ChainID: "demo-reuse-1"},
		"nochain": {Accounts: []Account{{Name: "a1", Address: addrA, Balance: "10"}}},
		"nokeys":  {ChainID: "demo-nokeys-1", Accounts: []Account{{Name: "a1", Balance: "10"}}},
	}
	is := issues(t, s.Validate())
	for _, want := range []struct{ path, text string }{
		{"networks.local", "built in"},
		{"networks.Bad", "lower case"},
		{"networks.same.chain_id", "must differ"},
		{"networks.reuse.accounts[0].address", "required on this network"},
		{"networks.nochain.chain_id", "required"},
		{"networks.nokeys.accounts[0].address", "required on this network"},
	} {
		if !hasIssue(is, want.path, want.text) {
			t.Errorf("missing issue %s %q in %v", want.path, want.text, is)
		}
	}
}

func TestNetworkWithOwnValidatorsOnly(t *testing.T) {
	s := valid()
	s.Accounts[0].Address = addrA
	s.Accounts[1].Address = addrB
	s.Networks = map[string]Network{
		"testnet": {ChainID: "demo-test-1", Validators: []Validator{{Name: "bob", Bonded: "50"}}},
	}
	if err := s.Validate(); err != nil {
		t.Fatal(err)
	}
	r, err := s.Resolve("testnet")
	if err != nil {
		t.Fatal(err)
	}
	if r.ChainID != "demo-test-1" || len(r.Validators) != 1 || r.Validators[0].Name != "bob" || len(r.Accounts) != 2 {
		t.Errorf("unexpected network resolution: %+v", r)
	}
}

func TestResolve(t *testing.T) {
	s := valid()
	s.Modules = map[string]map[string]any{"staking": {"max_validators": 10}}
	r, err := s.Resolve("")
	if err != nil {
		t.Fatal(err)
	}
	if r.Network != "local" || r.ChainID != "demo-local-1" || r.Prefix != "demo" || r.Name != "Demo Chain" {
		t.Errorf("unexpected: %+v", r)
	}
	if r.Coin.Base != "udemo" {
		t.Errorf("base = %q", r.Coin.Base)
	}
	if r.Accounts[0].Balance.String() != "1000000000" || r.Validators[0].Bonded.String() != "100000000" {
		t.Errorf("amounts: %s %s", r.Accounts[0].Balance, r.Validators[0].Bonded)
	}
	if r.Modules["staking"]["max_validators"] != 10 {
		t.Errorf("modules lost: %v", r.Modules)
	}

	if _, err := s.Resolve("nowhere"); err == nil || !strings.Contains(err.Error(), "available: local") {
		t.Errorf("unknown network: %v", err)
	}
	s.Chain.ID = ""
	if _, err := s.Resolve(""); err == nil {
		t.Error("invalid spec must not resolve")
	}
}

func TestNetworkNames(t *testing.T) {
	s := valid()
	s.Networks = map[string]Network{"testnet": {}, "devnet": {}}
	got := strings.Join(s.NetworkNames(), ",")
	if got != "local,devnet,testnet" {
		t.Errorf("NetworkNames = %s", got)
	}
}

const pubkey = "WaaKhthvInc6seTRp4pfYM8k4sopgv3d/W3butbWjJE="

func genesisNetwork() Network {
	return Network{
		ChainID:     "demo-test-1",
		GenesisTime: "2027-01-15T14:00:00+02:00",
		TotalSupply: "1500",
		Accounts: []Account{
			{Name: "founder", Address: addrA, Balance: "1000"},
			{Name: "treasury", Address: addrB, Balance: "500"},
		},
		Validators: []Validator{{Name: "founder", Bonded: "100", Gentx: "gentx/founder.json"}},
		Modules:    map[string]map[string]any{"staking": {"max_validators": 50, "nested": map[string]any{"b": 2}}},
	}
}

func TestNetworkGenesisFields(t *testing.T) {
	s := valid()
	s.Modules = map[string]map[string]any{
		"staking": {"max_validators": 10, "unbonding_time": "60s", "nested": map[string]any{"a": 1}},
		"gov":     {"voting_period": "60s"},
	}
	s.Networks = map[string]Network{"testnet": genesisNetwork()}
	r, err := s.Resolve("testnet")
	if err != nil {
		t.Fatal(err)
	}
	if got := r.GenesisTime.Format("2006-01-02T15:04:05Z07:00"); got != "2027-01-15T12:00:00Z" {
		t.Errorf("genesis time %s, want it in UTC", got)
	}
	if r.TotalSupply.String() != "1500000000" {
		t.Errorf("total supply %s", r.TotalSupply)
	}
	v := r.Validators[0]
	if v.Gentx != "gentx/founder.json" || v.Address != addrA || v.Pubkey != nil {
		t.Errorf("validator %+v", v)
	}
	st := r.Modules["staking"]
	if st["max_validators"] != 50 || st["unbonding_time"] != "60s" || r.Modules["gov"]["voting_period"] != "60s" {
		t.Errorf("merged modules %v", r.Modules)
	}
	if n := st["nested"].(map[string]any); n["a"] != 1 || n["b"] != 2 {
		t.Errorf("nested objects must merge: %v", n)
	}
	if s.Modules["staking"]["max_validators"] != 10 {
		t.Error("merging changed the top level modules")
	}
	// local keeps the top level modules and has no genesis time
	l, err := s.Resolve("local")
	if err != nil {
		t.Fatal(err)
	}
	if l.Modules["staking"]["max_validators"] != 10 || !l.GenesisTime.IsZero() || !l.TotalSupply.IsNil() {
		t.Errorf("local: %+v", l)
	}
}

func TestPubkeyValidator(t *testing.T) {
	s := valid()
	n := genesisNetwork()
	n.Validators = []Validator{{Name: "founder", Bonded: "100", Pubkey: pubkey}}
	s.Networks = map[string]Network{"mainnet": n}
	r, err := s.Resolve("mainnet")
	if err != nil {
		t.Fatal(err)
	}
	v := r.Validators[0]
	if len(v.Pubkey) != 32 || v.Moniker != "founder" || v.Commission.Rate.String() != "0.100000000000000000" ||
		v.Commission.MaxRate.String() != "0.200000000000000000" || v.Commission.MaxChangeRate.String() != "0.010000000000000000" {
		t.Errorf("defaults: %+v", v)
	}
}

func TestNetworkGenesisRules(t *testing.T) {
	s := valid()
	s.Validators[0].Gentx = "x.json"
	n := genesisNetwork()
	n.GenesisTime = "tomorrow"
	n.TotalSupply = "1499"
	n.Accounts[1].Address = addrA
	n.Validators = []Validator{
		{Name: "founder", Bonded: "100", Gentx: "a.json", Pubkey: pubkey},
		{Name: "treasury", Bonded: "10", Pubkey: "short", Moniker: "T", Commission: &Commission{Rate: "0.5", MaxRate: "0.2", MaxChangeRate: "2"}},
	}
	n.Modules = map[string]map[string]any{"Bad": {"x": 1}, "gov": nil}
	other := genesisNetwork()
	other.ChainID = "demo-dev-1"
	other.GenesisTime = "1970-01-01T00:00:00Z"
	other.Validators = []Validator{
		{Name: "founder", Bonded: "100", Moniker: "lonely"},
		{Name: "treasury", Bonded: "10", Gentx: "b.json", Commission: &Commission{Rate: "0.1", MaxRate: "0.2", MaxChangeRate: "0.01"}},
	}
	s.Networks = map[string]Network{"testnet": n, "devnet": other}
	is := issues(t, s.Validate())
	for _, want := range [][2]string{
		{"validators[0]", "for networks under networks:"},
		{"networks.testnet.genesis_time", "RFC 3339"},
		{"networks.devnet.genesis_time", "too far in the past"},
		{"networks.testnet.total_supply", "is 1499 but the accounts add up to 1500"},
		{"networks.testnet.accounts[1].address", "is used twice"},
		{"networks.testnet.validators[0]", "either gentx or pubkey"},
		{"networks.testnet.validators[1].pubkey", "base64 ed25519 key of 32 bytes"},
		{"networks.testnet.validators[1].commission.rate", "must not exceed max_rate"},
		{"networks.testnet.validators[1].commission.max_change_rate", "between 0 and 1"},
		{"networks.testnet.validators", "not both in one network"},
		{"networks.testnet.modules.Bad", ""},
		{"networks.testnet.modules.gov", "has no parameters"},
		{"networks.devnet.validators[0]", "moniker and commission need a pubkey"},
		{"networks.devnet.validators[1]", "moniker and commission are part of the gentx"},
	} {
		if !hasIssue(is, want[0], want[1]) {
			t.Errorf("missing issue %s: %s\nall: %v", want[0], want[1], is)
		}
	}
}

func TestDuplicateGentxAndPubkey(t *testing.T) {
	s := valid()
	n := genesisNetwork()
	n.TotalSupply = ""
	n.Validators = []Validator{{Name: "founder", Bonded: "100", Gentx: "a.json"}, {Name: "treasury", Bonded: "10", Gentx: "a.json"}}
	m := genesisNetwork()
	m.ChainID = "demo-main-1"
	m.Validators = []Validator{{Name: "founder", Bonded: "100", Pubkey: pubkey}, {Name: "treasury", Bonded: "10", Pubkey: pubkey}}
	s.Networks = map[string]Network{"testnet": n, "mainnet": m}
	is := issues(t, s.Validate())
	if !hasIssue(is, "networks.testnet.validators[1].gentx", "used twice") || !hasIssue(is, "networks.mainnet.validators[1].pubkey", "used twice") {
		t.Errorf("issues: %v", is)
	}
}

func TestMergeModules(t *testing.T) {
	if MergeModules(nil, nil) != nil {
		t.Error("nothing to merge must give nil")
	}
	got := MergeModules(nil, map[string]map[string]any{"gov": {"a": map[string]any{"b": 1}}})
	if got["gov"]["a"].(map[string]any)["b"] != 1 {
		t.Errorf("got %v", got)
	}
	got = MergeModules(map[string]map[string]any{"gov": {"a": "x", "l": []any{1}}}, map[string]map[string]any{"gov": {"a": map[string]any{"b": 1}, "l": []any{2}}})
	if _, ok := got["gov"]["a"].(map[string]any); !ok || got["gov"]["l"].([]any)[0] != 2 {
		t.Errorf("got %v", got)
	}
}
