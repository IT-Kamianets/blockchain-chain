package cli

import (
	"fmt"
	"io"
	"os"
	"path/filepath"

	"github.com/IT-Kamianets/blockchain-chain/gen"
	"github.com/IT-Kamianets/blockchain-chain/spec"
)

// runSite writes the settings of the chain's website (docs/chain.json in the
// chain constructor) from the chain spec.
func runSite(args []string, out, errOut io.Writer) int {
	fs, file := newFlags("site", errOut)
	network := fs.String("network", spec.LocalNetwork, "network to describe: local or a network named in chain.yaml")
	o := fs.String("o", filepath.Join("docs", "chain.json"), "file to write")
	rpc := fs.String("rpc", "http://localhost:26657", "public CometBFT RPC address")
	rest := fs.String("rest", "http://localhost:1317", "public REST address")
	gas := fs.String("gas-price", "0.025", "gas price in the native coin, for wallets")
	repo := fs.String("repo", "", "URL of the chain's repository")
	if code, ok := parse(fs, args); !ok {
		return code
	}
	s, err := spec.Load(*file)
	if err != nil {
		fmt.Fprintln(errOut, err)
		return ExitUsage
	}
	r, err := s.Resolve(*network)
	if err != nil {
		fmt.Fprintf(errOut, "%s is not valid for network %q\n", *file, *network)
		fmt.Fprintln(errOut, err)
		return ExitInvalid
	}
	bz, err := gen.Site(r, gen.SiteOptions{RPC: *rpc, REST: *rest, GasPrice: *gas, Repository: *repo})
	if err != nil {
		fmt.Fprintln(errOut, err)
		return ExitUsage
	}
	if _, err := os.Stat(filepath.Dir(*o)); err != nil {
		fmt.Fprintf(errOut, "cannot write %s: directory %s does not exist\n", *o, filepath.Dir(*o))
		return ExitUsage
	}
	if err := os.WriteFile(*o, bz, 0o644); err != nil {
		fmt.Fprintf(errOut, "cannot write %s: %v\n", *o, err)
		return ExitUsage
	}
	fmt.Fprintf(out, "network    %s (chain ID %s)\nwrote      %s\n", r.Network, r.ChainID, *o)
	return ExitOK
}
