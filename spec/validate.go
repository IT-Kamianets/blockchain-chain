package spec

import (
	"encoding/base64"
	"fmt"
	"regexp"
	"sort"
	"strings"
	"time"

	sdkmath "cosmossdk.io/math"
	"github.com/IT-Kamianets/blockchain-core/address"
	"github.com/IT-Kamianets/blockchain-core/coin"
	"github.com/IT-Kamianets/blockchain-core/conventions"
)

var (
	chainIDRe     = regexp.MustCompile(`^[a-z][a-z0-9]*(-[a-z0-9]+)*-[1-9][0-9]*$`)
	accountNameRe = regexp.MustCompile(`^[a-z][a-z0-9_-]{1,31}$`)
	networkNameRe = regexp.MustCompile(`^[a-z][a-z0-9]{1,15}$`)
)

// Ed25519PubKeySize is the size of a consensus public key in bytes.
const Ed25519PubKeySize = 32

// DefaultCommission is the commission of a Pubkey validator that gives none.
var DefaultCommission = Commission{Rate: "0.10", MaxRate: "0.20", MaxChangeRate: "0.01"}

// Issue is one problem found in a spec.
type Issue struct {
	// Path points at the field, for example "accounts[1].balance".
	Path string
	// Message says what is wrong and, where possible, how to fix it.
	Message string
}

func (i Issue) String() string { return i.Path + ": " + i.Message }

// Error is returned by Validate and holds every problem found, not just the
// first, so the file can be fixed in one pass.
type Error struct {
	Issues []Issue
}

func (e *Error) Error() string {
	lines := make([]string, len(e.Issues))
	for i, is := range e.Issues {
		lines[i] = is.String()
	}
	return fmt.Sprintf("spec: %d problem(s) in the chain spec:\n  %s", len(e.Issues), strings.Join(lines, "\n  "))
}

// Validate checks the whole spec: the top level and every network. It
// returns an *Error listing all problems, or nil.
func (s *Spec) Validate() error {
	var v validator
	v.spec(s)
	return v.err()
}

// Resolved is a spec reduced to one network, with every value parsed. It is
// what the generators work from.
type Resolved struct {
	// Network is the name of the network, "local" or a key of Networks.
	Network string
	// ChainID is the chain ID of that network.
	ChainID string
	// GenesisTime is the start of the network, in UTC. It is zero on the
	// local network and on a network that does not set it.
	GenesisTime time.Time
	// TotalSupply is the expected sum of the genesis balances in base units,
	// or a nil Int (IsNil) when the network does not set it.
	TotalSupply sdkmath.Int
	// Name, Prefix and Description come from the chain section.
	Name, Prefix, Description string
	// Coin is the native coin.
	Coin coin.Metadata
	// Accounts and Validators are the ones in effect on this network.
	Accounts   []ResolvedAccount
	Validators []ResolvedValidator
	// Modules are the module parameters in effect on this network: the top
	// level modules with the network's own merged over them.
	Modules map[string]map[string]any
}

// ResolvedAccount is an account with its balance in base units.
type ResolvedAccount struct {
	Name    string
	Address string
	Balance sdkmath.Int
}

// ResolvedValidator is a validator with its stake in base units.
type ResolvedValidator struct {
	Name string
	// Address is the account address of the validator's operator, empty on
	// the local network when Ignite creates the key.
	Address string
	Bonded  sdkmath.Int
	// Gentx is the path of the genesis transaction as written in the spec,
	// relative to the directory of chain.yaml. Empty when not given.
	Gentx string
	// Pubkey is the ed25519 consensus public key, nil when not given.
	Pubkey []byte
	// Moniker and Commission apply to a Pubkey validator.
	Moniker    string
	Commission ResolvedCommission
}

// ResolvedCommission is a commission with parsed rates.
type ResolvedCommission struct {
	Rate, MaxRate, MaxChangeRate sdkmath.LegacyDec
}

// Resolve validates the spec and returns it reduced to one network. An empty
// network name means "local".
func (s *Spec) Resolve(network string) (*Resolved, error) {
	if network == "" {
		network = LocalNetwork
	}
	if err := s.Validate(); err != nil {
		return nil, err
	}
	chainID, accounts, validators := s.effective(network)
	if chainID == "" {
		names := s.NetworkNames()
		return nil, fmt.Errorf("spec: unknown network %q, available: %s", network, strings.Join(names, ", "))
	}
	md, err := s.Coin.metadata()
	if err != nil {
		return nil, err // unreachable after Validate, kept for safety
	}
	r := &Resolved{
		Network: network, ChainID: chainID,
		Name: s.Chain.Name, Prefix: s.Chain.Prefix, Description: s.Chain.Description,
		Coin: md, Modules: s.Modules,
	}
	if network != LocalNetwork {
		n := s.Networks[network]
		r.Modules = MergeModules(s.Modules, n.Modules)
		if n.GenesisTime != "" {
			r.GenesisTime, _ = parseGenesisTime(n.GenesisTime)
		}
		if n.TotalSupply != "" {
			r.TotalSupply, _ = md.ToBase(n.TotalSupply)
		}
	}
	addrs := map[string]string{}
	for _, a := range accounts {
		bal, _ := md.ToBase(a.Balance)
		r.Accounts = append(r.Accounts, ResolvedAccount{Name: a.Name, Address: a.Address, Balance: bal})
		addrs[a.Name] = a.Address
	}
	for _, val := range validators {
		bonded, _ := md.ToBase(val.Bonded)
		rv := ResolvedValidator{Name: val.Name, Address: addrs[val.Name], Bonded: bonded, Gentx: val.Gentx, Moniker: val.Moniker}
		if val.Pubkey != "" {
			rv.Pubkey, _ = base64.StdEncoding.DecodeString(val.Pubkey)
			if rv.Moniker == "" {
				rv.Moniker = val.Name
			}
			c := DefaultCommission
			if val.Commission != nil {
				c = *val.Commission
			}
			rv.Commission.Rate, _ = sdkmath.LegacyNewDecFromStr(c.Rate)
			rv.Commission.MaxRate, _ = sdkmath.LegacyNewDecFromStr(c.MaxRate)
			rv.Commission.MaxChangeRate, _ = sdkmath.LegacyNewDecFromStr(c.MaxChangeRate)
		}
		r.Validators = append(r.Validators, rv)
	}
	return r, nil
}

// MergeModules returns the module parameters of base with those of over
// merged on top. Nested objects merge key by key; any other value, lists
// included, is replaced. Neither input is changed.
func MergeModules(base, over map[string]map[string]any) map[string]map[string]any {
	if len(base) == 0 && len(over) == 0 {
		return nil
	}
	out := map[string]map[string]any{}
	for m, p := range base {
		out[m] = mergeMap(nil, p)
	}
	for m, p := range over {
		out[m] = mergeMap(out[m], p)
	}
	return out
}

func mergeMap(base, over map[string]any) map[string]any {
	out := make(map[string]any, len(base)+len(over))
	for k, v := range base {
		out[k] = v
	}
	for k, v := range over {
		if om, ok := v.(map[string]any); ok {
			if bm, ok := out[k].(map[string]any); ok {
				out[k] = mergeMap(bm, om)
				continue
			}
			out[k] = mergeMap(nil, om)
			continue
		}
		out[k] = v
	}
	return out
}

// NetworkNames returns "local" followed by the other networks in
// alphabetical order.
func (s *Spec) NetworkNames() []string {
	names := make([]string, 0, len(s.Networks))
	for n := range s.Networks {
		names = append(names, n)
	}
	sort.Strings(names)
	return append([]string{LocalNetwork}, names...)
}

// effective returns the chain ID, accounts and validators that apply to a
// network, or an empty chain ID for an unknown network.
func (s *Spec) effective(network string) (string, []Account, []Validator) {
	if network == LocalNetwork {
		return s.Chain.ID, s.Accounts, s.Validators
	}
	n, ok := s.Networks[network]
	if !ok {
		return "", nil, nil
	}
	accounts, validators := s.Accounts, s.Validators
	if len(n.Accounts) > 0 {
		accounts = n.Accounts
	}
	if len(n.Validators) > 0 {
		validators = n.Validators
	}
	return n.ChainID, accounts, validators
}

// metadata builds the coin metadata, deriving the base denom when it is empty.
func (c Coin) metadata() (coin.Metadata, error) {
	if c.Base == "" {
		return coin.New(c.Name, c.Symbol, c.Display, c.Exponent)
	}
	m := coin.Metadata{
		Name: c.Name, Symbol: c.Symbol, Description: c.Description,
		Base: c.Base, Display: c.Display, Exponent: c.Exponent,
	}
	return m, m.Validate()
}

// parseGenesisTime reads an RFC 3339 time and returns it in UTC.
func parseGenesisTime(s string) (time.Time, error) {
	t, err := time.Parse(time.RFC3339Nano, s)
	if err != nil {
		return time.Time{}, err
	}
	return t.UTC(), nil
}

type validator struct{ issues []Issue }

func (v *validator) add(path, format string, args ...any) {
	v.issues = append(v.issues, Issue{Path: path, Message: fmt.Sprintf(format, args...)})
}

func (v *validator) err() error {
	if len(v.issues) == 0 {
		return nil
	}
	return &Error{Issues: v.issues}
}

func (v *validator) spec(s *Spec) {
	if s.Version != Version {
		v.add("version", "must be %d, got %d", Version, s.Version)
	}

	// chain
	v.chainID("chain.id", s.Chain.ID)
	if strings.TrimSpace(s.Chain.Name) == "" {
		v.add("chain.name", "is required")
	}
	prefix := address.Prefix(s.Chain.Prefix)
	if err := prefix.Validate(); err != nil {
		v.add("chain.prefix", "%s", strings.TrimPrefix(err.Error(), "address: "))
	}

	// coin
	var md coin.Metadata
	var coinOK bool
	if c := s.Coin; c.Exponent > coin.MaxExponent {
		v.add("coin.exponent", "must be at most %d, got %d", coin.MaxExponent, c.Exponent)
	} else if m, err := c.metadata(); err != nil {
		v.add("coin", "%s", strings.TrimPrefix(err.Error(), "coin: "))
	} else {
		md, coinOK = m, true
	}

	// local network: needs at least one validator
	v.people("", s.Accounts, s.Validators, md, coinOK, prefix, false, false)
	if len(s.Validators) == 0 {
		v.add("validators", "at least one validator is required for the local network")
	}
	for i, val := range s.Validators {
		if val.Gentx != "" || val.Pubkey != "" || val.Moniker != "" || val.Commission != nil {
			v.add(fmt.Sprintf("validators[%d]", i), "gentx, pubkey, moniker and commission are for networks under networks:, "+
				"Ignite creates the validators of the local network")
		}
	}

	// modules
	v.modules("modules", s.Modules)

	// other networks
	for _, name := range sortedKeys(s.Networks) {
		n := s.Networks[name]
		path := "networks." + name
		switch {
		case name == LocalNetwork:
			v.add(path, "%q is built in, put its accounts and validators at the top level", LocalNetwork)
			continue
		case !networkNameRe.MatchString(name):
			v.add(path, "network name must be 2 to 16 lower case letters or digits starting with a letter")
		}
		v.chainID(path+".chain_id", n.ChainID)
		if n.ChainID != "" && n.ChainID == s.Chain.ID {
			v.add(path+".chain_id", "must differ from the local chain ID %q", s.Chain.ID)
		}
		if n.GenesisTime != "" {
			if t, err := parseGenesisTime(n.GenesisTime); err != nil {
				v.add(path+".genesis_time", "%q must be an RFC 3339 time such as 2027-01-15T12:00:00Z", n.GenesisTime)
			} else if t.Year() < 2000 {
				v.add(path+".genesis_time", "%q is too far in the past", n.GenesisTime)
			}
		}
		_, accounts, validators := s.effective(name)
		// Without its own accounts and validators the network reuses the top
		// level ones, which were checked above; only the rule that real
		// networks need explicit addresses is new.
		reused := len(n.Accounts) == 0 && len(n.Validators) == 0
		v.people(path, accounts, validators, md, coinOK, prefix, reused, true)
		if len(n.Validators) > 0 {
			v.networkValidators(path, n.Validators)
		}
		if n.TotalSupply != "" && coinOK {
			v.totalSupply(path, n.TotalSupply, accounts, md)
		}
		v.modules(path+".modules", n.Modules)
	}
}

func (v *validator) modules(path string, modules map[string]map[string]any) {
	for _, name := range sortedKeys(modules) {
		if err := conventions.ValidateModuleName(name); err != nil {
			v.add(path+"."+name, "%s", strings.TrimPrefix(err.Error(), "conventions: "))
		}
		if modules[name] == nil {
			v.add(path+"."+name, "has no parameters, remove it or add some")
		}
	}
}

// networkValidators checks the genesis fields of the validators of a real
// network: how each one joins (gentx or pubkey) and its commission.
func (v *validator) networkValidators(base string, validators []Validator) {
	var gentxs, pubkeys int
	seenGentx := map[string]bool{}
	seenKey := map[string]bool{}
	for i, val := range validators {
		path := fmt.Sprintf("%s.validators[%d]", base, i)
		if val.Gentx != "" && val.Pubkey != "" {
			v.add(path, "give either gentx or pubkey, not both")
		}
		if val.Gentx != "" {
			gentxs++
			if seenGentx[val.Gentx] {
				v.add(path+".gentx", "%q is used twice", val.Gentx)
			}
			seenGentx[val.Gentx] = true
			if val.Moniker != "" || val.Commission != nil {
				v.add(path, "moniker and commission are part of the gentx, remove them here")
			}
		}
		if val.Pubkey == "" {
			if val.Gentx == "" && (val.Moniker != "" || val.Commission != nil) {
				v.add(path, "moniker and commission need a pubkey")
			}
			continue
		}
		pubkeys++
		if key, err := base64.StdEncoding.DecodeString(val.Pubkey); err != nil || len(key) != Ed25519PubKeySize {
			v.add(path+".pubkey", "must be a base64 ed25519 key of %d bytes, the \"key\" of `<binary> comet show-validator`", Ed25519PubKeySize)
		} else if seenKey[val.Pubkey] {
			v.add(path+".pubkey", "is used twice: two validators cannot share a consensus key")
		}
		seenKey[val.Pubkey] = true
		if val.Commission != nil {
			v.commission(path+".commission", *val.Commission)
		}
	}
	if gentxs > 0 && pubkeys > 0 {
		v.add(base+".validators", "use gentx for every validator or pubkey for every validator, not both in one network")
	}
}

func (v *validator) commission(path string, c Commission) {
	parse := func(field, s string) (sdkmath.LegacyDec, bool) {
		d, err := sdkmath.LegacyNewDecFromStr(s)
		if err != nil {
			v.add(path+"."+field, "%q must be a decimal fraction such as 0.10", s)
			return d, false
		}
		if d.IsNegative() || d.GT(sdkmath.LegacyOneDec()) {
			v.add(path+"."+field, "%q must be between 0 and 1", s)
			return d, false
		}
		return d, true
	}
	rate, ok1 := parse("rate", c.Rate)
	maxRate, ok2 := parse("max_rate", c.MaxRate)
	change, ok3 := parse("max_change_rate", c.MaxChangeRate)
	if ok1 && ok2 && rate.GT(maxRate) {
		v.add(path+".rate", "must not exceed max_rate")
	}
	if ok2 && ok3 && change.GT(maxRate) {
		v.add(path+".max_change_rate", "must not exceed max_rate")
	}
}

func (v *validator) totalSupply(base, total string, accounts []Account, md coin.Metadata) {
	want, err := md.ToBase(total)
	if err != nil {
		v.add(base+".total_supply", "%s", strings.TrimPrefix(err.Error(), "coin: "))
		return
	}
	if !want.IsPositive() {
		v.add(base+".total_supply", "must be greater than zero")
		return
	}
	sum := sdkmath.ZeroInt()
	for _, a := range accounts {
		bal, err := md.ToBase(a.Balance)
		if err != nil {
			return // reported with the account
		}
		sum = sum.Add(bal)
	}
	if !sum.Equal(want) {
		v.add(base+".total_supply", "is %s but the accounts add up to %s", total, md.ToDisplay(sum))
	}
}

func (v *validator) chainID(path, id string) {
	switch {
	case id == "":
		v.add(path, "is required")
	case len(id) > 48:
		v.add(path, "must be at most 48 characters, got %d", len(id))
	case !chainIDRe.MatchString(id):
		v.add(path, "%q must look like <name>-<revision>, lower case, for example demo-local-1", id)
	}
}

// people checks accounts and validators. base is the path of the section,
// "" for the top level. strictKeys is true for real networks, where every
// account needs an address because the tooling must not generate keys.
// onlyAddresses limits the check to that one rule, for a network that reuses
// the top level lists which were already checked in full.
func (v *validator) people(base string, accounts []Account, validators []Validator,
	md coin.Metadata, coinOK bool, prefix address.Prefix, onlyAddresses, strictKeys bool) {

	at := func(format string, i int, field string) string {
		p := fmt.Sprintf(format, i)
		if field != "" {
			p += "." + field
		}
		if base != "" {
			return base + "." + p
		}
		return p
	}

	if onlyAddresses {
		for i, a := range accounts {
			if strictKeys && a.Address == "" {
				v.add(at("accounts[%d]", i, "address"), "is required on this network: give the network its own accounts with addresses")
			}
		}
		return
	}

	names := map[string]Account{}
	addrs := map[string]bool{}
	for i, a := range accounts {
		switch {
		case !accountNameRe.MatchString(a.Name):
			v.add(at("accounts[%d]", i, "name"), "%q must be 2 to 32 lower case letters, digits, '_' or '-', starting with a letter", a.Name)
		default:
			if _, dup := names[a.Name]; dup {
				v.add(at("accounts[%d]", i, "name"), "%q is used twice", a.Name)
			}
			names[a.Name] = a
		}
		if a.Address != "" && prefix.Validate() == nil {
			if err := prefix.Check(a.Address); err != nil {
				v.add(at("accounts[%d]", i, "address"), "%s", strings.TrimPrefix(err.Error(), "address: "))
			}
		}
		if a.Address != "" {
			if addrs[a.Address] {
				v.add(at("accounts[%d]", i, "address"), "%q is used twice", a.Address)
			}
			addrs[a.Address] = true
		}
		if strictKeys && a.Address == "" {
			v.add(at("accounts[%d]", i, "address"), "is required on this network: keys are never generated for a real network")
		}
		if coinOK {
			if bal, err := md.ToBase(a.Balance); err != nil {
				v.add(at("accounts[%d]", i, "balance"), "%s", strings.TrimPrefix(err.Error(), "coin: "))
			} else if !bal.IsPositive() {
				v.add(at("accounts[%d]", i, "balance"), "must be greater than zero")
			}
		}
	}

	seen := map[string]bool{}
	for i, val := range validators {
		acc, ok := names[val.Name]
		if !ok {
			v.add(at("validators[%d]", i, "name"), "%q is not in the accounts list", val.Name)
		}
		if seen[val.Name] {
			v.add(at("validators[%d]", i, "name"), "%q is used twice", val.Name)
		}
		seen[val.Name] = true
		if !coinOK {
			continue
		}
		bonded, err := md.ToBase(val.Bonded)
		if err != nil {
			v.add(at("validators[%d]", i, "bonded"), "%s", strings.TrimPrefix(err.Error(), "coin: "))
			continue
		}
		if !bonded.IsPositive() {
			v.add(at("validators[%d]", i, "bonded"), "must be greater than zero")
			continue
		}
		if ok {
			if bal, err := md.ToBase(acc.Balance); err == nil && bonded.GTE(bal) {
				v.add(at("validators[%d]", i, "bonded"), "must be less than the balance of account %q (%s), the account also needs funds for fees", val.Name, acc.Balance)
			}
		}
	}
}

func sortedKeys[V any](m map[string]V) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}
