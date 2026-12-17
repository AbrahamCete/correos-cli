package main

import (
	"os"

	"github.com/abraham/correos-cli/internal/cli"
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
	})
	os.Exit(app.Run(os.Args[1:]))
}
