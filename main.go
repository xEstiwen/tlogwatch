// Command tlogwatch follows the Go checksum database, proves that each run
// extends what the last run saw, and reports new versions of the modules
// it is told to watch, flagging versions with no matching tag.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/signal"
	"time"

	"github.com/xEstiwen/tlogwatch/internal/watch"
)

const (
	defaultURL = "https://sum.golang.org"
	defaultKey = "sum.golang.org+033de0ae+Ac4zctda0e5eza+HJyk9SxEdh+s3Ux18htTTAD8OuAn8"
)

func main() {
	cfg, err := parseFlags(os.Args[1:], os.Stderr)
	if errors.Is(err, flag.ErrHelp) {
		os.Exit(0)
	}
	if err != nil {
		os.Exit(exitError)
	}
	cfg.Tags = watch.GitTags{}
	cfg.HTTP = &http.Client{Timeout: time.Minute}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	code := run(ctx, cfg, os.Stdout, os.Stderr)
	stop()
	os.Exit(code)
}

func parseFlags(args []string, stderr io.Writer) (config, error) {
	fs := flag.NewFlagSet("tlogwatch", flag.ContinueOnError)
	fs.SetOutput(stderr)
	fs.Usage = func() {
		fmt.Fprintln(stderr, "usage: tlogwatch [-state file] [-url url] [-key vkey] [-json] -module path[=repo[,tagprefix]] ...")
		fs.PrintDefaults()
	}
	var cfg config
	fs.StringVar(&cfg.State, "state", "tlogwatch.state", "`file` holding the last verified checkpoint")
	fs.StringVar(&cfg.URL, "url", defaultURL, "checksum database `url`")
	fs.StringVar(&cfg.Key, "key", defaultKey, "checksum database verifier `key`")
	fs.BoolVar(&cfg.JSON, "json", false, "print one JSON object per line")
	fs.Func("module", "watch `path[=repo[,tagprefix]]` (repeatable)", func(s string) error {
		m, err := watch.ParseModule(s)
		cfg.Modules = append(cfg.Modules, m)
		return err
	})
	if err := fs.Parse(args); err != nil {
		return config{}, err
	}
	if fs.NArg() > 0 {
		fs.Usage()
		return config{}, fmt.Errorf("unexpected argument %q", fs.Arg(0))
	}
	return cfg, nil
}
