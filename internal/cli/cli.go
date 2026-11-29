// Package cli is the command line of blockchain-chain. It is separate from
// main so the commands can be tested without starting a process.
package cli

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/IT-Kamianets/blockchain-chain/spec"
)

// Version is set at build time with -ldflags "-X .../internal/cli.Version=v1.2.3".
var Version = "dev"

// DefaultFile is the spec file used when -f is not given.
const DefaultFile = "chain.yaml"

// Exit codes.
const (
	ExitOK      = 0
	ExitInvalid = 1 // the chain spec has problems, or a command failed
	ExitUsage   = 2 // wrong command line or an unreadable file
)

type command struct {
	name    string
	summary string
	run     func(args []string, out, errOut io.Writer) int
}

func commands() []command {
	return []command{
		{"validate", "check chain.yaml and report every problem", runValidate},
		{"ignite", "write the Ignite config and the Go constants of the chain from chain.yaml", runIgnite},
		{"site", "write the settings of the chain's website (docs/chain.json) from chain.yaml", runSite},
		{"genesis", "build the genesis file of a testnet or mainnet from chain.yaml", runGenesis},
		{"version", "print the version", runVersion},
	}
}

// Run executes the command line (without the program name) and returns the
// exit code.
func Run(args []string, out, errOut io.Writer) int {
	if len(args) == 0 {
		usage(errOut)
		return ExitUsage
	}
	switch args[0] {
	case "-h", "--help", "help":
		usage(out)
		return ExitOK
	case "-v", "--version":
		return runVersion(nil, out, errOut)
	}
	for _, c := range commands() {
		if c.name == args[0] {
			return c.run(args[1:], out, errOut)
		}
	}
	fmt.Fprintf(errOut, "blockchain-chain: unknown command %q\n\n", args[0])
	usage(errOut)
	return ExitUsage
}

func usage(w io.Writer) {
	fmt.Fprintln(w, "blockchain-chain creates and configures a chain from one chain spec file.")
	fmt.Fprintln(w)
	fmt.Fprintln(w, "Usage:")
	fmt.Fprintln(w, "  blockchain-chain <command> [flags]")
	fmt.Fprintln(w)
	fmt.Fprintln(w, "Commands:")
	for _, c := range commands() {
		fmt.Fprintf(w, "  %-10s %s\n", c.name, c.summary)
	}
	fmt.Fprintln(w)
	fmt.Fprintf(w, "Every command reads %s from the current directory; use -f to read another file.\n", DefaultFile)
}

// newFlags makes a flag set that reports errors to errOut and does not exit.
func newFlags(name string, errOut io.Writer) (*flag.FlagSet, *string) {
	fs := flag.NewFlagSet("blockchain-chain "+name, flag.ContinueOnError)
	fs.SetOutput(errOut)
	file := fs.String("f", DefaultFile, "path of the chain spec file")
	return fs, file
}

// parse parses the flags and maps the outcome to an exit code. The bool is
// false when the command must stop with the returned code.
func parse(fs *flag.FlagSet, args []string) (int, bool) {
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return ExitOK, false
		}
		return ExitUsage, false
	}
	if fs.NArg() > 0 {
		fmt.Fprintf(fs.Output(), "unexpected argument %q\n", fs.Arg(0))
		return ExitUsage, false
	}
	return ExitOK, true
}

func runVersion(_ []string, out, _ io.Writer) int {
	fmt.Fprintf(out, "blockchain-chain %s\n", Version)
	return ExitOK
}

func runValidate(args []string, out, errOut io.Writer) int {
	fs, file := newFlags("validate", errOut)
	if code, ok := parse(fs, args); !ok {
		return code
	}
	s, err := spec.Load(*file)
	if err != nil {
		fmt.Fprintln(errOut, err)
		return ExitUsage
	}
	r, err := s.Resolve(spec.LocalNetwork)
	if err != nil {
		fmt.Fprintf(errOut, "%s is not valid\n", *file)
		fmt.Fprintln(errOut, err)
		return ExitInvalid
	}
	fmt.Fprintf(out, "%s is valid\n", *file)
	fmt.Fprintf(out, "  chain ID   %s\n", r.ChainID)
	fmt.Fprintf(out, "  prefix     %s\n", r.Prefix)
	fmt.Fprintf(out, "  coin       %s (%s), 1 %s = 10^%d %s\n", r.Coin.Symbol, r.Coin.Base, r.Coin.Display, r.Coin.Exponent, r.Coin.Base)
	fmt.Fprintf(out, "  networks   %s\n", strings.Join(s.NetworkNames(), ", "))
	// A gentx file that does not exist yet is normal before a launch, while
	// the validators make theirs, so it is a note and not a problem.
	for _, name := range s.NetworkNames()[1:] {
		for i, v := range s.Networks[name].Validators {
			if v.Gentx == "" {
				continue
			}
			if _, err := os.Stat(specPath(*file, v.Gentx)); err != nil {
				fmt.Fprintf(out, "  note       networks.%s.validators[%d].gentx: %s is not there yet\n", name, i, v.Gentx)
			}
		}
	}
	return ExitOK
}
