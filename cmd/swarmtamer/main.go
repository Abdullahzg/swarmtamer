// Command swarmtamer is the governor: one small binary for every subcommand.
package main

import (
	"os"

	"github.com/Abdullahzg/swarmtamer/internal/cli"
)

func main() {
	os.Exit(cli.Run(os.Args[1:]))
}
