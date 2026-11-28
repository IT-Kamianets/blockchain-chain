package gen

import (
	"encoding/json"
	"fmt"

	"github.com/IT-Kamianets/blockchain-chain/spec"
)

// SiteOptions are the values of the website settings that are not in the spec.
type SiteOptions struct {
	// RPC and REST are the public node addresses the website calls.
	RPC, REST string
	// GasPrice in the native coin, for wallets, such as "0.025".
	GasPrice string
	// Repository is the URL of the chain's repository.
	Repository string
}

// SiteCoin is the native coin in the website settings.
type SiteCoin struct {
	Name     string `json:"name"`
	Symbol   string `json:"symbol"`
	Base     string `json:"base"`
	Display  string `json:"display"`
	Exponent uint32 `json:"exponent"`
}

// SiteConfig is docs/chain.json, read by the chain's website.
type SiteConfig struct {
	ChainID     string   `json:"chainId"`
	Name        string   `json:"name"`
	Description string   `json:"description"`
	Prefix      string   `json:"prefix"`
	Coin        SiteCoin `json:"coin"`
	RPC         string   `json:"rpc"`
	REST        string   `json:"rest"`
	GasPrice    string   `json:"gasPrice"`
	Repository  string   `json:"repository"`
	Network     string   `json:"network"`
}

// Site returns the website settings of a resolved network as indented JSON.
// The output is deterministic: the same spec and options give the same bytes.
func Site(r *spec.Resolved, o SiteOptions) ([]byte, error) {
	if r == nil {
		return nil, fmt.Errorf("gen: nothing to generate, the spec was not resolved")
	}
	if o.RPC == "" || o.REST == "" {
		return nil, fmt.Errorf("gen: the website needs an RPC and a REST address")
	}
	if o.GasPrice == "" {
		o.GasPrice = "0.025"
	}
	bz, err := json.MarshalIndent(SiteConfig{
		ChainID:     r.ChainID,
		Name:        r.Name,
		Description: r.Description,
		Prefix:      r.Prefix,
		Coin:        SiteCoin{Name: r.Coin.Name, Symbol: r.Coin.Symbol, Base: r.Coin.Base, Display: r.Coin.Display, Exponent: r.Coin.Exponent},
		RPC:         o.RPC,
		REST:        o.REST,
		GasPrice:    o.GasPrice,
		Repository:  o.Repository,
		Network:     r.Network,
	}, "", "  ")
	if err != nil {
		return nil, err
	}
	return append(bz, '\n'), nil
}
