// Command blockchain-chain creates and configures a chain from one chain spec
// file. See the README for the commands.
package main

import (
	"os"

	"github.com/IT-Kamianets/blockchain-chain/internal/cli"
)

func main() {
	os.Exit(cli.Run(os.Args[1:], os.Stdout, os.Stderr))
}
