package main

import (
	"os"

	"github.com/AbrahamCete/correos-cli/internal/cli"
	"github.com/AbrahamCete/correos-cli/internal/mcp"
)

var (
	version = "dev"
	commit  = "none"
	date    = "unknown"
)

func main() {
	app := cli.NewApp(cli.AppConfig{
		Version: cli.BuildInfo{
			Version: version,
			Commit:  commit,
			Date:    date,
		},
		MCPRunner: mcp.ServeStdio,
	})
	os.Exit(app.Run(os.Args[1:]))
}
