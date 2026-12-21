// Command concordia checks architecture conformance: CALM intent versus the
// observed code graph.
package main

import (
	"context"
	"os"

	"github.com/inclaro/concordia/internal/cli"
)

var (
	version  = "dev"
	revision = "unknown"
	date     = "unknown"
)

func main() {
	os.Exit(cli.Main(context.Background(), &cli.MainInput{
		Args:   os.Args[1:],
		Stdin:  os.Stdin,
		Stdout: os.Stdout,
		Stderr: os.Stderr,
		Build: cli.BuildInfo{
			Version:  version,
			Revision: revision,
			Date:     date,
		},
	}))
}
