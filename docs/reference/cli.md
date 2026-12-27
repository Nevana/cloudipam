# Command line (`ipamctl`)

`ipamctl` is the command-line client of cloudipam: look up an address, get the
next free prefix, allocate subnetworks and stages, import and export estates,
all without hand-written `curl` and `jq`. It is built and released with `ipamd`
and has the same version.

## Install

Download the binary for your system from the
[GitHub release](https://github.com/Nevana/cloudipam/releases) (linux, darwin
and windows on amd64 and arm64; `SHA256SUMS` lists the checksums), or build it
from a checkout:

```sh
make build-cli    # bin/ipamctl
```

## Sign in

Create an API token under your avatar → *Settings* → *API tokens* (a token
cannot create tokens, so use the UI, or ask an admin for a
[service account](../how-to/automate-with-tokens.md#service-accounts) token). Then:

```sh
echo "$TOKEN" | ipamctl login --url https://ipam.example.com
```

`login` checks the token, then stores the URL and the token in
`~/.config/ipamctl/config.yaml` with mode `0600` (`$XDG_CONFIG_HOME` is
honoured; `IPAMCTL_CONFIG` names another file). The token is never printed.

Without `login`, pass `--url` and `--token`, or set `IPAM_URL` and `IPAM_TOKEN`.
Flags win over the environment, and the environment wins over the file.

## Commands

| Command | What it does |
| --- | --- |
| `ipamctl lookup 10.0.4.17` | Where the address or CIDR lives, in every org that contains it |
| `ipamctl search payments [--limit 50]` | Resources with this text in their name, or whose CIDR starts with it |
| `ipamctl next-available --block ID --prefix 24 [--count 3]` | Free prefixes in a block (or `--stage ID`) |
| `ipamctl allocate subnetwork --stage ID --prefix 24 --name app --type internal [--label team=payments] [--region R]` | Allocate a subnetwork from free space (`--cidr` for an explicit one) |
| `ipamctl allocate stage --block ID --prefix 20 --type prod [--name N]` | Allocate a stage |
| `ipamctl get KIND ID` | Show one resource |
| `ipamctl list KIND [--org ID \| --block ID \| --stage ID \| --subnetwork ID]` | List all resources below a parent (follows every page) |
| `ipamctl delete KIND ID [--revision N] [--recursive] [--yes]` | Delete after confirmation; `--revision` sends `If-Match` |
| `ipamctl import -f estate.yaml [--dry-run] [--on-existing update] [--include-iam]` | Import YAML, JSON or CSV; `--dry-run` prints the plan and changes nothing |
| `ipamctl export [--org ID] [-o yaml\|json]` | Print an export (see [Import and export](../how-to/import-and-export.md)) |
| `ipamctl version` | The client version |

`KIND` is `org`, `block`, `stage`, `subnetwork` or `secondary-range`. Every
command has `--help`.

An import with more than 1,000 resources runs in the background on the server.
The command waits for it and prints the progress on standard error. If you stop
the command, the import goes on.

## Output and exit codes

The default output is a table or `name: value` lines. `-o json` prints the API
response body unchanged (indented) and `-o yaml` the same as YAML, so scripts
can rely on the [API contract](api.md). Exit codes:

- `0`: success.
- `1`: an API or network error; the problem `detail`, code and HTTP status go to
  stderr.
- `2`: a usage error.

```sh
cidr=$(ipamctl allocate subnetwork --stage "$STAGE" --prefix 24 --name app \
  --type internal -o json | jq -r .cidr)
```

## Next steps

- [API reference](api.md)
