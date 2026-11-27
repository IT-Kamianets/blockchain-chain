package spec

import (
	"fmt"
	"regexp"
	"sort"
	"strings"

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
	// Name, Prefix and Description come from the chain section.
	Name, Prefix, Description string
	// Coin is the native coin.
	Coin coin.Metadata
	// Accounts and Validators are the ones in effect on this network.
	Accounts   []ResolvedAccount
	Validators []ResolvedValidator
	// Modules are the module parameters, with module names in order.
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
	Name   string
	Bonded sdkmath.Int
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
	for _, a := range accounts {
		bal, _ := md.ToBase(a.Balance)
		r.Accounts = append(r.Accounts, ResolvedAccount{Name: a.Name, Address: a.Address, Balance: bal})
	}
	for _, val := range validators {
		bonded, _ := md.ToBase(val.Bonded)
		r.Validators = append(r.Validators, ResolvedValidator{Name: val.Name, Bonded: bonded})
	}
	return r, nil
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

	// modules
	for _, name := range sortedKeys(s.Modules) {
		if err := conventions.ValidateModuleName(name); err != nil {
			v.add("modules."+name, "%s", strings.TrimPrefix(err.Error(), "conventions: "))
		}
		if s.Modules[name] == nil {
			v.add("modules."+name, "has no parameters, remove it or add some")
		}
	}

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
		_, accounts, validators := s.effective(name)
		// Without its own accounts and validators the network reuses the top
		// level ones, which were checked above; only the rule that real
		// networks need explicit addresses is new.
		reused := len(n.Accounts) == 0 && len(n.Validators) == 0
		v.people(path, accounts, validators, md, coinOK, prefix, reused, true)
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
