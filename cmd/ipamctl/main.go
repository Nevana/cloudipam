// Command ipamctl is the command-line client of cloudipam.
//
//	ipamctl login --url https://ipam.example.com
//	ipamctl lookup 10.0.4.17
//	ipamctl next-available --block <id> --prefix 24
//	ipamctl allocate subnetwork --stage <id> --prefix 24 --name app --type internal
//	ipamctl get|list|delete <org|block|stage|subnetwork|secondary-range> [<id>]
//	ipamctl import --dry-run -f estate.yaml
//	ipamctl export [--org <id>] [-o yaml|json]
//
// Exit codes: 0 success, 1 API or network error, 2 usage error.
package main

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"strings"
)

// version is set at build time with -ldflags "-X main.version=...".
var version = "dev"

const usage = `ipamctl talks to a cloudipam server.

Usage:
  ipamctl login --url URL [--token TOKEN]     store the URL and an API token (token from stdin if omitted)
  ipamctl lookup ADDRESS|CIDR                 where does it live
  ipamctl search TEXT [--limit N]             find resources by a part of their name or CIDR
  ipamctl next-available --block ID|--stage ID --prefix N [--count N]
  ipamctl allocate subnetwork --stage ID --prefix N --name NAME --type TYPE [--label k=v ...] [--region R]
  ipamctl allocate stage --block ID --prefix N --type TYPE [--name NAME]
  ipamctl get KIND ID
  ipamctl list KIND [--org ID|--block ID|--stage ID|--subnetwork ID]
  ipamctl delete KIND ID [--revision N] [--recursive] [--yes]
  ipamctl import -f FILE [--dry-run] [--on-existing update] [--include-iam]
  ipamctl export [--org ID] [-o yaml|json]
  ipamctl version

KIND is org, block, stage, subnetwork or secondary-range.
Global flags: --url, --token (or IPAM_URL, IPAM_TOKEN, or the config file), -o table|json|yaml.
Exit codes: 0 success, 1 API or network error, 2 usage error.
`

// usageError makes main exit with 2.
type usageError string

func (e usageError) Error() string { return string(e) }

func main() {
	err := run(os.Args[1:], os.Stdin, os.Stdout, os.Stderr)
	var ue usageError
	switch {
	case err == nil:
	case errors.Is(err, flag.ErrHelp):
	case errors.As(err, &ue):
		_, _ = fmt.Fprintln(os.Stderr, "ipamctl:", err)
		_, _ = fmt.Fprintln(os.Stderr, "Run `ipamctl help` for usage.")
		os.Exit(2)
	default:
		_, _ = fmt.Fprintln(os.Stderr, "error:", err)
		os.Exit(1)
	}
}

// opts are the flags every command shares.
type opts struct {
	url, token, output string
}

func (o *opts) bind(fs *flag.FlagSet) {
	fs.StringVar(&o.url, "url", "", "server URL (or IPAM_URL, or the config file)")
	fs.StringVar(&o.token, "token", "", "API token (or IPAM_TOKEN, or the config file)")
	fs.StringVar(&o.output, "o", "table", "output format: table, json or yaml")
}

// parse reads flags that may come before or after the positional arguments.
func parse(fs *flag.FlagSet, args []string) ([]string, error) {
	fs.SetOutput(io.Discard)
	var pos []string
	for {
		if err := fs.Parse(args); err != nil {
			if errors.Is(err, flag.ErrHelp) {
				return nil, err
			}
			return nil, usageError(err.Error())
		}
		args = fs.Args()
		if len(args) == 0 {
			return pos, nil
		}
		pos = append(pos, args[0])
		args = args[1:]
	}
}

func run(args []string, stdin io.Reader, stdout, stderr io.Writer) error {
	if len(args) == 0 {
		return usageError("a command is required")
	}
	cmd, rest := args[0], args[1:]
	for _, a := range rest {
		if a == "-h" || a == "--help" {
			_, _ = fmt.Fprint(stdout, usage)
			return flag.ErrHelp
		}
	}
	switch cmd {
	case "help", "-h", "--help":
		_, _ = fmt.Fprint(stdout, usage)
		return nil
	case "version", "--version":
		_, _ = fmt.Fprintln(stdout, "ipamctl", version)
		return nil
	case "login":
		return cmdLogin(rest, stdin, stdout)
	}
	c := &cli{stdin: stdin, stdout: stdout, stderr: stderr}
	switch cmd {
	case "lookup":
		return c.lookup(rest)
	case "search":
		return c.search(rest)
	case "next-available":
		return c.nextAvailable(rest)
	case "allocate":
		return c.allocate(rest)
	case "get":
		return c.get(rest)
	case "list":
		return c.list(rest)
	case "delete":
		return c.delete(rest)
	case "import":
		return c.importFile(rest)
	case "export":
		return c.export(rest)
	}
	return usageError(fmt.Sprintf("unknown command %q", cmd))
}

// labels collects repeated --label k=v flags.
type labels map[string]string

func (l labels) String() string { return fmt.Sprint(map[string]string(l)) }
func (l labels) Set(s string) error {
	k, v, ok := strings.Cut(s, "=")
	if !ok || k == "" {
		return fmt.Errorf("label %q must look like key=value", s)
	}
	l[k] = v
	return nil
}
