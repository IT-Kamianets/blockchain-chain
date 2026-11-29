package cli

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/IT-Kamianets/blockchain-chain/genesis"
	"github.com/IT-Kamianets/blockchain-chain/spec"
)

// binaryTimeout bounds every run of the chain binary.
const binaryTimeout = 2 * time.Minute

// runGenesis builds the genesis file of a network from the chain spec.
func runGenesis(args []string, out, errOut io.Writer) int {
	fs, file := newFlags("genesis", errOut)
	network := fs.String("network", "", "network to build the genesis of: a network named under networks: in chain.yaml")
	base := fs.String("base", "", "genesis to start from, as written by `<binary> init`")
	binary := fs.String("binary", "", "chain binary: makes the base genesis with `init` when -base is not given, and checks the result with `genesis validate`")
	o := fs.String("o", "", "file to write (default genesis.<network>.json)")
	check := fs.Bool("check", false, "write nothing; fail when the file differs from what chain.yaml gives (for CI)")
	prelaunch := fs.Bool("prelaunch", false, "leave the validators out: the genesis the genesis validators make their gentxs from")
	if code, ok := parse(fs, args); !ok {
		return code
	}
	if *network == "" {
		fmt.Fprintln(errOut, "-network is required: the genesis is built for one network under networks: in chain.yaml")
		return ExitUsage
	}
	if *base == "" && *binary == "" {
		fmt.Fprintln(errOut, "give -base (a genesis written by `<binary> init`) or -binary (the chain binary to make it with)")
		return ExitUsage
	}
	target := *o
	if target == "" {
		target = "genesis." + *network + ".json"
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
	if r.Network == spec.LocalNetwork {
		fmt.Fprintln(errOut, "the local network is created by Ignite (ignite cosmos chain serve); "+
			"build a genesis for a network under networks:")
		return ExitUsage
	}

	var baseJSON []byte
	if *base != "" {
		if baseJSON, err = os.ReadFile(*base); err != nil {
			fmt.Fprintf(errOut, "cannot read the base genesis: %v\n", err)
			return ExitUsage
		}
	} else if baseJSON, err = initGenesis(*binary, r); err != nil {
		fmt.Fprintln(errOut, err)
		return ExitUsage
	}

	in := genesis.Inputs{Base: baseJSON, Prelaunch: *prelaunch, Gentxs: map[string][]byte{}}
	if !*prelaunch {
		for _, v := range r.Validators {
			if v.Gentx == "" {
				continue
			}
			bz, err := os.ReadFile(specPath(*file, v.Gentx))
			if err != nil {
				fmt.Fprintf(errOut, "cannot read the gentx of validator %q: %v\n", v.Name, err)
				return ExitUsage
			}
			in.Gentxs[v.Name] = bz
		}
	}
	res, err := genesis.Build(r, in)
	if err != nil {
		fmt.Fprintf(errOut, "cannot build the genesis of network %q\n", r.Network)
		fmt.Fprintln(errOut, err)
		return ExitInvalid
	}
	if *binary != "" {
		if err := validateWithBinary(*binary, res.JSON); err != nil {
			fmt.Fprintf(errOut, "%s rejects the genesis of network %q\n", *binary, r.Network)
			fmt.Fprintln(errOut, err)
			return ExitInvalid
		}
	}

	if *check {
		existing, err := os.ReadFile(target)
		switch {
		case err != nil:
			fmt.Fprintf(errOut, "%s cannot be checked: %v\n", target, err)
			return ExitInvalid
		case !bytes.Equal(existing, res.JSON):
			fmt.Fprintf(errOut, "%s is out of date: chain.yaml gives another genesis; run blockchain-chain genesis -network %s\n", target, r.Network)
			return ExitInvalid
		}
		fmt.Fprintf(out, "%s is up to date (sha256 %s)\n", target, res.Summary.SHA256)
		return ExitOK
	}

	if _, err := os.Stat(filepath.Dir(target)); err != nil {
		fmt.Fprintf(errOut, "cannot write %s: directory %s does not exist\n", target, filepath.Dir(target))
		return ExitUsage
	}
	if err := os.WriteFile(target, res.JSON, 0o644); err != nil {
		fmt.Fprintf(errOut, "cannot write %s: %v\n", target, err)
		return ExitUsage
	}
	printSummary(out, r, res, target)
	return ExitOK
}

func printSummary(out io.Writer, r *spec.Resolved, res *genesis.Result, target string) {
	sm := res.Summary
	fmt.Fprintf(out, "network    %s (chain ID %s)\n", r.Network, sm.ChainID)
	fmt.Fprintf(out, "starts     %s\n", sm.GenesisTime.UTC().Format(time.RFC3339))
	fmt.Fprintf(out, "accounts   %d, total supply %s %s\n", sm.Accounts, r.Coin.ToDisplay(sm.Supply), r.Coin.Display)
	switch sm.Mode {
	case genesis.ModePrelaunch:
		fmt.Fprintln(out, "validators none yet: this is the pre-launch genesis, send it to the genesis validators for their gentxs")
	case genesis.ModeNone:
		fmt.Fprintln(out, "validators none: the network cannot start until validators are added")
	default:
		fmt.Fprintf(out, "validators %d (%s)\n", sm.Validators, sm.Mode)
	}
	fmt.Fprintf(out, "wrote      %s\n", target)
	fmt.Fprintf(out, "sha256     %s\n", sm.SHA256)
}

// specPath resolves a path written in chain.yaml against the file's directory.
func specPath(specFile, p string) string {
	if filepath.IsAbs(p) {
		return p
	}
	return filepath.Join(filepath.Dir(specFile), p)
}

// initGenesis runs `<binary> init` in a temporary home and returns the
// default genesis it writes. Nothing outside the temporary home is touched.
func initGenesis(binary string, r *spec.Resolved) ([]byte, error) {
	home, err := os.MkdirTemp("", "blockchain-chain-genesis-")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(home)
	if _, err := runBinary(binary, "init", "genesis", "--chain-id", r.ChainID,
		"--default-denom", r.Coin.Base, "--home", home); err != nil {
		return nil, fmt.Errorf("cannot make the base genesis: %w", err)
	}
	bz, err := os.ReadFile(filepath.Join(home, "config", "genesis.json"))
	if err != nil {
		return nil, fmt.Errorf("cannot make the base genesis: %w", err)
	}
	return bz, nil
}

// validateWithBinary runs `<binary> genesis validate` on the genesis.
func validateWithBinary(binary string, genesisJSON []byte) error {
	home, err := os.MkdirTemp("", "blockchain-chain-genesis-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(home)
	path := filepath.Join(home, "genesis.json")
	if err := os.WriteFile(path, genesisJSON, 0o600); err != nil {
		return err
	}
	_, err = runBinary(binary, "genesis", "validate", path, "--home", home)
	return err
}

func runBinary(binary string, args ...string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(context.Background(), binaryTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, binary, args...)
	outBz, err := cmd.CombinedOutput()
	if err != nil {
		msg := strings.TrimSpace(string(outBz))
		// Cobra prints the usage before the error; keep only the error.
		if i := strings.LastIndex(msg, "\n\n"); i >= 0 && strings.Contains(msg[:i], "Usage:") {
			msg = msg[i+2:]
		}
		if len(msg) > 2000 {
			msg = msg[len(msg)-2000:]
		}
		return outBz, fmt.Errorf("%s %s: %v\n%s", binary, strings.Join(args, " "), err, msg)
	}
	return outBz, nil
}
