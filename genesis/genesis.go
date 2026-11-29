// Package genesis builds the genesis file of a network from the chain spec.
//
// It starts from a base genesis, the default genesis of the chain binary
// (what `<binary> init` writes), and applies the spec to it: chain ID and
// genesis time, the native coin everywhere a denom is set, funded accounts,
// module parameters, the genesis validators and a total supply that matches
// the balances. Everything works on the JSON of the genesis, so no chain has
// to run and the same inputs always give the same bytes.
package genesis

import (
	"bytes"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"

	sdkmath "cosmossdk.io/math"
	"github.com/cosmos/cosmos-sdk/types/bech32"

	"github.com/IT-Kamianets/blockchain-chain/spec"
)

// Type URLs of the messages and keys the genesis contains.
const (
	MsgCreateValidatorType = "/cosmos.staking.v1beta1.MsgCreateValidator"
	BaseAccountType        = "/cosmos.auth.v1beta1.BaseAccount"
	Ed25519PubKeyType      = "/cosmos.crypto.ed25519.PubKey"
)

// NotBondedPoolName is the module account that holds the stake of validators
// that are not bonded yet. Pubkey validators start there and staking bonds
// them in its InitGenesis.
const NotBondedPoolName = "not_bonded_tokens_pool"

// Inputs are what Build needs besides the resolved spec.
type Inputs struct {
	// Base is the genesis to start from, usually what `<binary> init` writes.
	Base []byte
	// Gentxs are the genesis transactions of the validators, by validator
	// name. Only used when the network's validators give a gentx.
	Gentxs map[string][]byte
	// Prelaunch builds the genesis without validators: the file a
	// coordinator sends to the genesis validators so they can create their
	// gentxs.
	Prelaunch bool
}

// Mode says how the validators of a genesis were added.
type Mode string

// The modes of Summary.Mode.
const (
	ModeNone      Mode = "none"
	ModeGentx     Mode = "gentx"
	ModePubkey    Mode = "pubkey"
	ModePrelaunch Mode = "prelaunch"
)

// Summary describes a built genesis.
type Summary struct {
	ChainID     string
	GenesisTime time.Time
	Accounts    int
	Validators  int
	Mode        Mode
	// Supply is the total supply of the native coin in base units.
	Supply sdkmath.Int
	// SHA256 is the hex checksum of the file, which node operators compare
	// before they start (deploy/scripts/init-node.sh of the constructor).
	SHA256 string
}

// Result is a built genesis.
type Result struct {
	// JSON is the genesis file, indented, ending in a newline.
	JSON    []byte
	Summary Summary
}

// Error lists every problem found while building, so they can be fixed in one pass.
type Error struct {
	Problems []string
}

func (e *Error) Error() string {
	return fmt.Sprintf("genesis: %d problem(s):\n  %s", len(e.Problems), strings.Join(e.Problems, "\n  "))
}

type builder struct {
	r        *spec.Resolved
	in       Inputs
	doc      map[string]any
	app      map[string]any
	problems []string
	// balances by address, coins by denom
	balances map[string]map[string]sdkmath.Int
}

func (b *builder) fail(format string, args ...any) {
	b.problems = append(b.problems, fmt.Sprintf(format, args...))
}

// Build makes the genesis of a resolved network. It returns an *Error that
// lists every problem when the inputs do not give a valid genesis.
func Build(r *spec.Resolved, in Inputs) (*Result, error) {
	if r == nil {
		return nil, errors.New("genesis: nothing to build, the spec was not resolved")
	}
	if r.Network == spec.LocalNetwork {
		return nil, errors.New("genesis: the local network is created by Ignite (ignite cosmos chain serve); " +
			"build a genesis for a network under networks:")
	}
	b := &builder{r: r, in: in}
	if r.GenesisTime.IsZero() {
		b.fail("networks.%s.genesis_time is required: the genesis must say when the network starts", r.Network)
	}
	for _, a := range r.Accounts {
		if a.Address == "" {
			b.fail("account %q has no address", a.Name)
		}
	}
	doc, err := decode(in.Base)
	if err != nil {
		return nil, fmt.Errorf("genesis: the base genesis is not valid JSON: %w", err)
	}
	b.doc = doc
	app, ok := doc["app_state"].(map[string]any)
	if !ok {
		return nil, errors.New("genesis: the base genesis has no app_state; make it with `<binary> init`")
	}
	b.app = app
	if len(b.problems) > 0 {
		return nil, &Error{Problems: b.problems}
	}

	b.doc["chain_id"] = r.ChainID
	b.doc["genesis_time"] = r.GenesisTime.UTC().Format(time.RFC3339Nano)
	b.nativeCoin()
	b.params()
	b.loadBalances()
	b.accounts()
	mode := b.validators()
	b.writeBalances()
	b.check()
	if len(b.problems) > 0 {
		return nil, &Error{Problems: b.problems}
	}

	out, err := encode(b.doc)
	if err != nil {
		return nil, err
	}
	sum := sha256.Sum256(out)
	supply := sdkmath.ZeroInt()
	for _, coins := range b.balances {
		if amt, ok := coins[r.Coin.Base]; ok {
			supply = supply.Add(amt)
		}
	}
	nvals := len(r.Validators)
	if mode == ModePrelaunch || mode == ModeNone {
		nvals = 0
	}
	return &Result{JSON: out, Summary: Summary{
		ChainID: r.ChainID, GenesisTime: r.GenesisTime, Accounts: len(r.Accounts),
		Validators: nvals, Mode: mode, Supply: supply, SHA256: hex.EncodeToString(sum[:]),
	}}, nil
}

// nativeCoin puts the native coin wherever the base genesis uses its default
// bond denom, such as "stake" in a plain SDK chain, and sets the coin metadata.
func (b *builder) nativeCoin() {
	base := b.r.Coin.Base
	old := ""
	if st := obj(b.app, "staking"); st != nil {
		if p := obj(st, "params"); p != nil {
			old, _ = p["bond_denom"].(string)
		}
	}
	if old != "" && old != base {
		replaceDenom(b.app, old, base)
	}
	bank := obj(b.app, "bank")
	if bank == nil {
		b.fail("the base genesis has no bank module")
		return
	}
	var metas []any
	if list, ok := bank["denom_metadata"].([]any); ok {
		for _, m := range list {
			if mm, ok := m.(map[string]any); ok && mm["base"] == base {
				continue
			}
			metas = append(metas, m)
		}
	}
	metas = append(metas, bankMetadata(b.r))
	sort.SliceStable(metas, func(i, j int) bool { return baseOf(metas[i]) < baseOf(metas[j]) })
	bank["denom_metadata"] = metas
}

func baseOf(m any) string {
	if mm, ok := m.(map[string]any); ok {
		s, _ := mm["base"].(string)
		return s
	}
	return ""
}

// replaceDenom changes every denom field (a key named denom or ending in
// _denom) whose value is old.
func replaceDenom(v any, old, now string) {
	switch t := v.(type) {
	case map[string]any:
		for k, val := range t {
			if s, ok := val.(string); ok && s == old && (k == "denom" || strings.HasSuffix(k, "_denom")) {
				t[k] = now
				continue
			}
			replaceDenom(val, old, now)
		}
	case []any:
		for _, val := range t {
			replaceDenom(val, old, now)
		}
	}
}

func bankMetadata(r *spec.Resolved) map[string]any {
	m := r.Coin
	units := []any{map[string]any{"denom": m.Base, "exponent": json.Number("0"), "aliases": []any{}}}
	if m.Exponent > 0 {
		units = append(units, map[string]any{"denom": m.Display, "exponent": json.Number(fmt.Sprint(m.Exponent)), "aliases": []any{}})
	}
	return map[string]any{
		"description": m.Description,
		"denom_units": units,
		"base":        m.Base,
		"display":     m.Display,
		"name":        m.Name,
		"symbol":      m.Symbol,
		"uri":         "",
		"uri_hash":    "",
	}
}

// params merges the module parameters of the spec into the params of each
// module. Every key must already exist in the base genesis and keep its kind,
// so a typo or a wrong type is reported instead of reaching the chain.
func (b *builder) params() {
	for _, module := range sortedKeys(b.r.Modules) {
		path := "modules." + module
		state := obj(b.app, module)
		if state == nil {
			b.fail("%s: the chain has no module %q; its modules are %s", path, module, strings.Join(sortedKeys(b.app), ", "))
			continue
		}
		params := obj(state, "params")
		if params == nil {
			b.fail("%s: module %q has no params in genesis", path, module)
			continue
		}
		b.merge(params, b.r.Modules[module], path)
	}
}

func (b *builder) merge(dst, over map[string]any, path string) {
	for _, k := range sortedKeys(over) {
		p := path + "." + k
		cur, ok := dst[k]
		if !ok {
			b.fail("%s: unknown parameter; known: %s", p, strings.Join(sortedKeys(dst), ", "))
			continue
		}
		if cm, ok := cur.(map[string]any); ok {
			om, ok := over[k].(map[string]any)
			if !ok {
				b.fail("%s: must be an object", p)
				continue
			}
			b.merge(cm, om, p)
			continue
		}
		v, err := coerce(cur, over[k], p)
		if err != nil {
			b.fail("%s", err)
			continue
		}
		dst[k] = v
	}
}

// coerce converts a value from chain.yaml into the JSON kind of tmpl, the
// value in the base genesis. Numbers become strings where the genesis has a
// string (protobuf JSON writes 64 bit integers and decimals as strings).
func coerce(tmpl, v any, path string) (any, error) {
	if v == nil {
		return nil, fmt.Errorf("%s: has no value", path)
	}
	switch t := tmpl.(type) {
	case string:
		if s, ok := scalar(v); ok {
			return s, nil
		}
		return nil, fmt.Errorf("%s: must be a string or a number", path)
	case json.Number:
		s, ok := scalar(v)
		if !ok {
			return nil, fmt.Errorf("%s: must be a number", path)
		}
		if _, err := json.Number(s).Float64(); err != nil {
			return nil, fmt.Errorf("%s: %q is not a number", path, s)
		}
		return json.Number(s), nil
	case bool:
		if bv, ok := v.(bool); ok {
			return bv, nil
		}
		return nil, fmt.Errorf("%s: must be true or false", path)
	case []any:
		list, ok := v.([]any)
		if !ok {
			return nil, fmt.Errorf("%s: must be a list", path)
		}
		var elem any
		if len(t) > 0 {
			elem = t[0]
		}
		out := make([]any, 0, len(list))
		for i, item := range list {
			c, err := coerceElem(elem, item, fmt.Sprintf("%s[%d]", path, i))
			if err != nil {
				return nil, err
			}
			out = append(out, c)
		}
		return out, nil
	case map[string]any:
		m, ok := v.(map[string]any)
		if !ok {
			return nil, fmt.Errorf("%s: must be an object", path)
		}
		out := map[string]any{}
		for _, k := range sortedKeys(m) {
			sub, known := t[k]
			if !known {
				return nil, fmt.Errorf("%s.%s: unknown field; known: %s", path, k, strings.Join(sortedKeys(t), ", "))
			}
			c, err := coerce(sub, m[k], path+"."+k)
			if err != nil {
				return nil, err
			}
			out[k] = c
		}
		return out, nil
	default: // null in the base genesis: take the value as it is
		return plain(v), nil
	}
}

// coerceElem converts a list element. Without an example element in the base
// genesis, scalars become strings except for booleans, which fits the
// protobuf JSON of lists of coins, addresses and decimals.
func coerceElem(tmpl, v any, path string) (any, error) {
	if tmpl != nil {
		return coerce(tmpl, v, path)
	}
	switch v.(type) {
	case map[string]any, []any, bool:
		return plain(v), nil
	}
	if s, ok := scalar(v); ok {
		return s, nil
	}
	return nil, fmt.Errorf("%s: has no value", path)
}

// scalar writes a YAML string or number as a string.
func scalar(v any) (string, bool) {
	switch n := v.(type) {
	case string:
		return n, true
	case int:
		return fmt.Sprint(n), true
	case int64:
		return fmt.Sprint(n), true
	case uint64:
		return fmt.Sprint(n), true
	case float64:
		return strconv.FormatFloat(n, 'f', -1, 64), true
	case json.Number:
		return n.String(), true
	}
	return "", false
}

// plain turns YAML values into JSON values with exact numbers.
func plain(v any) any {
	switch t := v.(type) {
	case map[string]any:
		out := make(map[string]any, len(t))
		for k, val := range t {
			out[k] = plain(val)
		}
		return out
	case []any:
		out := make([]any, len(t))
		for i, val := range t {
			out[i] = plain(val)
		}
		return out
	case int, int64, uint64, float64:
		s, _ := scalar(t)
		return json.Number(s)
	}
	return v
}

// loadBalances reads the balances already in the base genesis.
func (b *builder) loadBalances() {
	b.balances = map[string]map[string]sdkmath.Int{}
	bank := obj(b.app, "bank")
	if bank == nil {
		return
	}
	list, _ := bank["balances"].([]any)
	for _, e := range list {
		m, _ := e.(map[string]any)
		addr, _ := m["address"].(string)
		coins, _ := m["coins"].([]any)
		for _, c := range coins {
			cm, _ := c.(map[string]any)
			denom, _ := cm["denom"].(string)
			amt, ok := sdkmath.NewIntFromString(fmt.Sprint(cm["amount"]))
			if addr == "" || denom == "" || !ok {
				b.fail("bank.balances in the base genesis has an entry that cannot be read")
				continue
			}
			b.addBalance(addr, denom, amt)
		}
	}
}

func (b *builder) addBalance(addr, denom string, amt sdkmath.Int) {
	if b.balances[addr] == nil {
		b.balances[addr] = map[string]sdkmath.Int{}
	}
	cur, ok := b.balances[addr][denom]
	if !ok {
		cur = sdkmath.ZeroInt()
	}
	b.balances[addr][denom] = cur.Add(amt)
}

// accounts adds the accounts of the spec to auth and funds them in bank.
func (b *builder) accounts() {
	auth := obj(b.app, "auth")
	if auth == nil {
		b.fail("the base genesis has no auth module")
		return
	}
	list, _ := auth["accounts"].([]any)
	existing := map[string]bool{}
	for _, a := range list {
		if addr := accountAddress(a); addr != "" {
			existing[addr] = true
		}
	}
	for _, a := range b.r.Accounts {
		if existing[a.Address] {
			b.fail("account %q (%s) is already in the base genesis", a.Name, a.Address)
			continue
		}
		existing[a.Address] = true
		// Account numbers are assigned in this order when the chain starts,
		// the same as `<binary> genesis add-genesis-account` does.
		list = append(list, map[string]any{
			"@type":          BaseAccountType,
			"address":        a.Address,
			"pub_key":        nil,
			"account_number": "0",
			"sequence":       "0",
		})
		b.addBalance(a.Address, b.r.Coin.Base, a.Balance)
	}
	if list == nil {
		list = []any{}
	}
	auth["accounts"] = list
}

func accountAddress(a any) string {
	m, _ := a.(map[string]any)
	if s, ok := m["address"].(string); ok {
		return s
	}
	for _, k := range []string{"base_account", "base_vesting_account"} {
		if s := accountAddress(m[k]); s != "" {
			return s
		}
	}
	return ""
}

// validators adds the genesis validators, as gentxs or directly into the
// staking genesis, and returns the mode used.
func (b *builder) validators() Mode {
	vals := b.r.Validators
	if len(vals) == 0 {
		return ModeNone
	}
	if b.in.Prelaunch {
		return ModePrelaunch
	}
	var missing []string
	gentx, pubkey := 0, 0
	for _, v := range vals {
		switch {
		case v.Pubkey != nil:
			pubkey++
		case v.Gentx != "":
			gentx++
		default:
			missing = append(missing, v.Name)
		}
	}
	if len(missing) > 0 {
		b.fail("validator(s) %s give neither gentx nor pubkey; add one to networks.%s.validators, "+
			"or build the pre-launch genesis with --prelaunch so the validators can make their gentxs",
			strings.Join(missing, ", "), b.r.Network)
		return ModeNone
	}
	if gentx > 0 && pubkey > 0 {
		b.fail("validators mix gentx and pubkey; use one of the two for every validator")
		return ModeNone
	}
	if gentx > 0 {
		b.gentxs()
		return ModeGentx
	}
	b.pubkeyValidators()
	return ModePubkey
}

// gentx is the part of a genesis transaction that is checked.
type gentx struct {
	Body struct {
		Messages []map[string]any `json:"messages"`
	} `json:"body"`
	AuthInfo struct {
		SignerInfos []any `json:"signer_infos"`
	} `json:"auth_info"`
	Signatures []string `json:"signatures"`
}

func (b *builder) gentxs() {
	genutil := obj(b.app, "genutil")
	if genutil == nil {
		b.fail("the base genesis has no genutil module, which gentxs need")
		return
	}
	if list, _ := genutil["gen_txs"].([]any); len(list) > 0 {
		b.fail("the base genesis already has %d gentx(s); start from a genesis without validators", len(list))
		return
	}
	valoperPrefix := b.r.Prefix + "valoper"
	keys := map[string]string{}
	var txs []any
	for _, v := range b.r.Validators {
		where := fmt.Sprintf("validator %q (gentx %s)", v.Name, v.Gentx)
		raw, ok := b.in.Gentxs[v.Name]
		if !ok {
			b.fail("%s: the file was not read", where)
			continue
		}
		var tx gentx
		if err := json.Unmarshal(raw, &tx); err != nil {
			b.fail("%s: not a genesis transaction: %v", where, err)
			continue
		}
		if len(tx.Body.Messages) != 1 || tx.Body.Messages[0]["@type"] != MsgCreateValidatorType {
			b.fail("%s: must hold exactly one %s", where, MsgCreateValidatorType)
			continue
		}
		if len(tx.Signatures) != 1 || tx.Signatures[0] == "" || len(tx.AuthInfo.SignerInfos) != 1 {
			b.fail("%s: is not signed", where)
		}
		msg := tx.Body.Messages[0]
		valAddr, _ := msg["validator_address"].(string)
		hrp, bz, err := bech32.DecodeAndConvert(valAddr)
		switch {
		case err != nil || hrp != valoperPrefix:
			b.fail("%s: validator_address %q is not a %s address", where, valAddr, valoperPrefix)
		default:
			_, accBz, err := bech32.DecodeAndConvert(v.Address)
			if err != nil || !bytes.Equal(bz, accBz) {
				b.fail("%s: signed by %s, which is not the account %s of %q", where, valAddr, v.Address, v.Name)
			}
		}
		if del, _ := msg["delegator_address"].(string); del != "" && del != v.Address {
			b.fail("%s: delegator_address %s is not the account %s", where, del, v.Address)
		}
		value, _ := msg["value"].(map[string]any)
		denom, _ := value["denom"].(string)
		amt, ok := sdkmath.NewIntFromString(fmt.Sprint(value["amount"]))
		switch {
		case denom != b.r.Coin.Base:
			b.fail("%s: stakes %q, the native coin is %q", where, denom, b.r.Coin.Base)
		case !ok || !amt.Equal(v.Bonded):
			b.fail("%s: stakes %v%s, chain.yaml says bonded %s%s", where, value["amount"], denom, v.Bonded, b.r.Coin.Base)
		}
		pk, _ := msg["pubkey"].(map[string]any)
		key, _ := pk["key"].(string)
		if key == "" {
			b.fail("%s: has no consensus pubkey", where)
		} else if other, dup := keys[key]; dup {
			b.fail("%s: uses the same consensus key as validator %q", where, other)
		}
		keys[key] = v.Name
		var doc any
		if err := json.Unmarshal(raw, &doc); err != nil {
			b.fail("%s: %v", where, err)
			continue
		}
		txs = append(txs, doc)
	}
	genutil["gen_txs"] = txs
}

// pubkeyValidators writes the validators into the staking genesis as
// unbonded validators with their self delegation. Staking bonds them in its
// InitGenesis, which also runs the hooks of distribution and slashing.
func (b *builder) pubkeyValidators() {
	staking := obj(b.app, "staking")
	if staking == nil {
		b.fail("the base genesis has no staking module")
		return
	}
	if list, _ := staking["validators"].([]any); len(list) > 0 {
		b.fail("the base genesis already has %d validator(s); start from a genesis without validators", len(list))
		return
	}
	minRate := sdkmath.LegacyZeroDec()
	if p := obj(staking, "params"); p != nil {
		if s, ok := p["min_commission_rate"].(string); ok {
			if d, err := sdkmath.LegacyNewDecFromStr(s); err == nil {
				minRate = d
			}
		}
	}
	pool, err := moduleAddress(b.r.Prefix, NotBondedPoolName)
	if err != nil {
		b.fail("%v", err)
		return
	}
	var validators, delegations []any
	for _, v := range b.r.Validators {
		_, accBz, err := bech32.DecodeAndConvert(v.Address)
		if err != nil {
			b.fail("validator %q: account address %q: %v", v.Name, v.Address, err)
			continue
		}
		valoper, err := bech32.ConvertAndEncode(b.r.Prefix+"valoper", accBz)
		if err != nil {
			b.fail("validator %q: %v", v.Name, err)
			continue
		}
		if v.Commission.Rate.LT(minRate) {
			b.fail("validator %q: commission rate %s is below the chain's min_commission_rate %s", v.Name, v.Commission.Rate, minRate)
		}
		shares := sdkmath.LegacyNewDecFromInt(v.Bonded).String()
		validators = append(validators, map[string]any{
			"operator_address": valoper,
			"consensus_pubkey": map[string]any{"@type": Ed25519PubKeyType, "key": base64.StdEncoding.EncodeToString(v.Pubkey)},
			"jailed":           false,
			"status":           "BOND_STATUS_UNBONDED",
			"tokens":           v.Bonded.String(),
			"delegator_shares": shares,
			"description": map[string]any{
				"moniker": v.Moniker, "identity": "", "website": "", "security_contact": "", "details": "",
			},
			"unbonding_height": "0",
			"unbonding_time":   "1970-01-01T00:00:00Z",
			"commission": map[string]any{
				"commission_rates": map[string]any{
					"rate":            v.Commission.Rate.String(),
					"max_rate":        v.Commission.MaxRate.String(),
					"max_change_rate": v.Commission.MaxChangeRate.String(),
				},
				"update_time": b.r.GenesisTime.UTC().Format(time.RFC3339Nano),
			},
			"min_self_delegation":         "1",
			"unbonding_on_hold_ref_count": "0",
			"unbonding_ids":               []any{},
		})
		delegations = append(delegations, map[string]any{
			"delegator_address": v.Address,
			"validator_address": valoper,
			"shares":            shares,
		})
		// The stake leaves the account for the pool, as a gentx would do.
		bal := b.balances[v.Address][b.r.Coin.Base]
		if bal.IsNil() || bal.LT(v.Bonded) {
			b.fail("validator %q: the account cannot pay the stake of %s%s", v.Name, v.Bonded, b.r.Coin.Base)
			continue
		}
		b.balances[v.Address][b.r.Coin.Base] = bal.Sub(v.Bonded)
		b.addBalance(pool, b.r.Coin.Base, v.Bonded)
	}
	staking["validators"] = validators
	staking["delegations"] = delegations
}

// moduleAddress is the account address of a module account, as the SDK
// derives it: the first 20 bytes of the sha256 of the module name.
func moduleAddress(prefix, name string) (string, error) {
	h := sha256.Sum256([]byte(name))
	return bech32.ConvertAndEncode(prefix, h[:20])
}

// writeBalances writes the balances and the total supply, both sorted.
func (b *builder) writeBalances() {
	bank := obj(b.app, "bank")
	if bank == nil {
		return
	}
	supply := map[string]sdkmath.Int{}
	var list []any
	for _, addr := range sortedKeys(b.balances) {
		var coins []any
		for _, denom := range sortedKeys(b.balances[addr]) {
			amt := b.balances[addr][denom]
			if !amt.IsPositive() {
				continue
			}
			coins = append(coins, map[string]any{"denom": denom, "amount": amt.String()})
			if cur, ok := supply[denom]; ok {
				supply[denom] = cur.Add(amt)
			} else {
				supply[denom] = amt
			}
		}
		if len(coins) > 0 {
			list = append(list, map[string]any{"address": addr, "coins": coins})
		}
	}
	if list == nil {
		list = []any{}
	}
	bank["balances"] = list
	var sup []any
	for _, denom := range sortedKeys(supply) {
		sup = append(sup, map[string]any{"denom": denom, "amount": supply[denom].String()})
	}
	if sup == nil {
		sup = []any{}
	}
	bank["supply"] = sup
}

// check runs the rules a chain would otherwise only report when it starts.
func (b *builder) check() {
	base := b.r.Coin.Base
	if p := obj(obj(b.app, "staking"), "params"); p != nil {
		if d, _ := p["bond_denom"].(string); d != base {
			b.fail("staking.params.bond_denom is %q, the native coin is %q", d, base)
		}
		if fee := obj(p, "key_rotation_fee"); fee != nil {
			if d, _ := fee["denom"].(string); d != "" && d != base {
				b.fail("staking.params.key_rotation_fee.denom is %q, it must equal bond_denom %q", d, base)
			}
		}
	}
	if p := obj(obj(b.app, "mint"), "params"); p != nil {
		if d, ok := p["mint_denom"].(string); ok && d != base {
			b.fail("mint.params.mint_denom is %q, the native coin is %q", d, base)
		}
	}
	if !b.r.TotalSupply.IsNil() {
		got := sdkmath.ZeroInt()
		for _, coins := range b.balances {
			if amt, ok := coins[base]; ok {
				got = got.Add(amt)
			}
		}
		if !got.Equal(b.r.TotalSupply) {
			b.fail("the total supply is %s%s, networks.%s.total_supply says %s%s", got, base, b.r.Network, b.r.TotalSupply, base)
		}
	}
}

func obj(m map[string]any, key string) map[string]any {
	if m == nil {
		return nil
	}
	v, _ := m[key].(map[string]any)
	return v
}

func sortedKeys[V any](m map[string]V) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

func decode(bz []byte) (map[string]any, error) {
	dec := json.NewDecoder(bytes.NewReader(bz))
	dec.UseNumber()
	var doc map[string]any
	if err := dec.Decode(&doc); err != nil {
		return nil, err
	}
	if doc == nil {
		return nil, errors.New("the file is empty")
	}
	return doc, nil
}

// encode writes the genesis with sorted keys and two space indent, so the
// same content always gives the same bytes.
func encode(doc map[string]any) ([]byte, error) {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	if err := enc.Encode(doc); err != nil {
		return nil, fmt.Errorf("genesis: cannot write: %w", err)
	}
	return buf.Bytes(), nil
}
