package main

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// importPoll is how often import asks for the progress of a background import.
const importPoll = 2 * time.Second

type cli struct {
	stdin          io.Reader
	stdout, stderr io.Writer
}

// kinds maps the KIND argument to its API path and the parent flag a list needs.
var kinds = map[string]struct{ plural, parentFlag, parentPath, listPath string }{
	"org":             {plural: "orgs", listPath: "/v1/orgs"},
	"block":           {plural: "blocks", parentFlag: "org", listPath: "/v1/orgs/%s/blocks"},
	"stage":           {plural: "stages", parentFlag: "block", listPath: "/v1/blocks/%s/stages"},
	"subnetwork":      {plural: "subnetworks", parentFlag: "stage", listPath: "/v1/stages/%s/subnetworks"},
	"secondary-range": {plural: "secondary-ranges", parentFlag: "subnetwork", listPath: "/v1/subnetworks/%s/secondary-ranges"},
}

func kindArg(pos []string) (string, error) {
	if len(pos) == 0 {
		return "", usageError("a kind is required: org, block, stage, subnetwork or secondary-range")
	}
	if _, ok := kinds[pos[0]]; !ok {
		return "", usageError(fmt.Sprintf("unknown kind %q: use org, block, stage, subnetwork or secondary-range", pos[0]))
	}
	return pos[0], nil
}

func cmdLogin(args []string, stdin io.Reader, stdout io.Writer) error {
	var o opts
	fs := flag.NewFlagSet("login", flag.ContinueOnError)
	o.bind(fs)
	if _, err := parse(fs, args); err != nil {
		return err
	}
	if o.url == "" {
		o.url = os.Getenv("IPAM_URL")
	}
	if o.url == "" {
		return usageError("login needs --url")
	}
	if o.token == "" {
		o.token = os.Getenv("IPAM_TOKEN")
	}
	if o.token == "" { // read it from stdin so it stays out of the process list and shell history
		line, _ := bufio.NewReader(stdin).ReadString('\n')
		o.token = strings.TrimSpace(line)
	}
	if o.token == "" {
		return usageError("login needs a token: --token, IPAM_TOKEN or one line on stdin")
	}
	c := &client{base: strings.TrimRight(o.url, "/"), token: o.token, http: http.DefaultClient}
	body, err := c.getJSON("/v1/auth/me", nil)
	if err != nil {
		return err
	}
	var me struct {
		User struct{ Email string } `json:"user"`
	}
	_ = json.Unmarshal(body, &me)
	path, err := saveConfig(config{URL: c.base, Token: o.token})
	if err != nil {
		return err
	}
	_, _ = fmt.Fprintf(stdout, "Signed in to %s as %s. Saved %s.\n", c.base, me.User.Email, path)
	return nil
}

func (c *cli) client(o opts) (*client, error) {
	if o.output != "table" && o.output != "json" && o.output != "yaml" {
		return nil, usageError("-o must be table, json or yaml")
	}
	return newClient(o)
}

func (c *cli) lookup(args []string) error {
	var o opts
	fs := flag.NewFlagSet("lookup", flag.ContinueOnError)
	o.bind(fs)
	pos, err := parse(fs, args)
	if err != nil {
		return err
	}
	if len(pos) != 1 {
		return usageError("lookup takes one address or CIDR")
	}
	cl, err := c.client(o)
	if err != nil {
		return err
	}
	body, err := cl.getJSON("/v1/lookup", url.Values{"q": {pos[0]}})
	if err != nil {
		return err
	}
	return c.print(o.output, body, func() { c.matches(body) })
}

func (c *cli) search(args []string) error {
	var o opts
	var limit int
	fs := flag.NewFlagSet("search", flag.ContinueOnError)
	o.bind(fs)
	fs.IntVar(&limit, "limit", 50, "how many results at most (1 to 500)")
	pos, err := parse(fs, args)
	if err != nil {
		return err
	}
	if len(pos) != 1 {
		return usageError("search takes one text; quote it when it contains spaces")
	}
	cl, err := c.client(o)
	if err != nil {
		return err
	}
	body, err := cl.getJSON("/v1/search", url.Values{"q": {pos[0]}, "limit": {strconv.Itoa(limit)}})
	if err != nil {
		return err
	}
	return c.print(o.output, body, func() {
		c.matches(body)
		var res struct{ Truncated bool }
		if _ = json.Unmarshal(body, &res); res.Truncated {
			_, _ = fmt.Fprintf(c.stderr, "Only the first %d results are shown. Search for more of the name, or raise --limit.\n", limit)
		}
	})
}

// matches prints the paths of a lookup or search result, one per line.
func (c *cli) matches(body []byte) {
	var res struct {
		Matches []struct {
			Path []struct{ Kind, Name, CIDR string } `json:"path"`
		} `json:"matches"`
	}
	_ = json.Unmarshal(body, &res)
	if len(res.Matches) == 0 {
		_, _ = fmt.Fprintln(c.stdout, "No match.")
	}
	for _, m := range res.Matches {
		var parts []string
		for _, n := range m.Path {
			parts = append(parts, n.Name)
		}
		last := m.Path[len(m.Path)-1]
		_, _ = fmt.Fprintf(c.stdout, "%-16s %s  %s\n", last.Kind, strings.Join(parts, " / "), last.CIDR)
	}
}

func (c *cli) nextAvailable(args []string) error {
	var o opts
	var block, stage string
	var prefix, count int
	fs := flag.NewFlagSet("next-available", flag.ContinueOnError)
	o.bind(fs)
	fs.StringVar(&block, "block", "", "block id")
	fs.StringVar(&stage, "stage", "", "stage id")
	fs.IntVar(&prefix, "prefix", 0, "prefix length")
	fs.IntVar(&count, "count", 1, "how many candidates")
	if _, err := parse(fs, args); err != nil {
		return err
	}
	if (block == "") == (stage == "") || prefix == 0 {
		return usageError("next-available needs --prefix and exactly one of --block or --stage")
	}
	path := "/v1/blocks/" + block + "/next-available"
	if stage != "" {
		path = "/v1/stages/" + stage + "/next-available"
	}
	cl, err := c.client(o)
	if err != nil {
		return err
	}
	body, err := cl.getJSON(path, url.Values{"prefix_length": {strconv.Itoa(prefix)}, "count": {strconv.Itoa(count)}})
	if err != nil {
		return err
	}
	return c.print(o.output, body, func() {
		var res struct {
			Candidates []string `json:"candidates"`
		}
		_ = json.Unmarshal(body, &res)
		for _, cidr := range res.Candidates {
			_, _ = fmt.Fprintln(c.stdout, cidr)
		}
	})
}

func (c *cli) allocate(args []string) error {
	if len(args) == 0 || (args[0] != "subnetwork" && args[0] != "stage") {
		return usageError("allocate needs subnetwork or stage")
	}
	what := args[0]
	var o opts
	var parent, name, typ, cidr, region string
	var prefix int
	lab := labels{}
	fs := flag.NewFlagSet("allocate "+what, flag.ContinueOnError)
	o.bind(fs)
	if what == "subnetwork" {
		fs.StringVar(&parent, "stage", "", "stage id")
		fs.StringVar(&region, "region", "", "region")
	} else {
		fs.StringVar(&parent, "block", "", "block id")
	}
	fs.IntVar(&prefix, "prefix", 0, "prefix length, allocated from free space")
	fs.StringVar(&cidr, "cidr", "", "an explicit CIDR instead of --prefix")
	fs.StringVar(&name, "name", "", "name")
	fs.StringVar(&typ, "type", "", "subnet type or stage type")
	fs.Var(lab, "label", "label key=value, repeatable")
	if _, err := parse(fs, args[1:]); err != nil {
		return err
	}
	if parent == "" || typ == "" || (prefix == 0) == (cidr == "") {
		return usageError("allocate " + what + " needs its parent, --type and exactly one of --prefix or --cidr")
	}
	in := map[string]any{}
	if name != "" {
		in["name"] = name
	}
	if prefix != 0 {
		in["prefix_length"] = prefix
	} else {
		in["cidr"] = cidr
	}
	if len(lab) > 0 {
		in["labels"] = lab
	}
	path := "/v1/blocks/" + parent + "/stages"
	in["stage_type"] = typ
	if what == "subnetwork" {
		path = "/v1/stages/" + parent + "/subnetworks"
		delete(in, "stage_type")
		in["subnet_type"] = typ
		if name == "" {
			return usageError("allocate subnetwork needs --name")
		}
		if region != "" {
			in["region"] = region
		}
	}
	cl, err := c.client(o)
	if err != nil {
		return err
	}
	body, err := cl.postJSON(path, in)
	if err != nil {
		return err
	}
	return c.print(o.output, body, func() {
		var n struct{ ID, Name, CIDR string }
		_ = json.Unmarshal(body, &n)
		_, _ = fmt.Fprintf(c.stdout, "Created %s %s %s (%s)\n", what, n.Name, n.CIDR, n.ID)
	})
}

func (c *cli) get(args []string) error {
	var o opts
	fs := flag.NewFlagSet("get", flag.ContinueOnError)
	o.bind(fs)
	pos, err := parse(fs, args)
	if err != nil {
		return err
	}
	kind, err := kindArg(pos)
	if err != nil {
		return err
	}
	if len(pos) != 2 {
		return usageError("get needs a kind and an id")
	}
	cl, err := c.client(o)
	if err != nil {
		return err
	}
	body, err := cl.getJSON("/v1/"+kinds[kind].plural+"/"+pos[1], nil)
	if err != nil {
		return err
	}
	return c.print(o.output, body, func() { c.fields(body) })
}

func (c *cli) list(args []string) error {
	var o opts
	parents := map[string]*string{}
	fs := flag.NewFlagSet("list", flag.ContinueOnError)
	o.bind(fs)
	for _, f := range []string{"org", "block", "stage", "subnetwork"} {
		parents[f] = fs.String(f, "", "parent "+f+" id")
	}
	pos, err := parse(fs, args)
	if err != nil {
		return err
	}
	kind, err := kindArg(pos)
	if err != nil {
		return err
	}
	k := kinds[kind]
	path := k.listPath
	if k.parentFlag != "" {
		id := *parents[k.parentFlag]
		if id == "" {
			return usageError("list " + kind + " needs --" + k.parentFlag)
		}
		path = fmt.Sprintf(path, id)
	}
	cl, err := c.client(o)
	if err != nil {
		return err
	}
	var items []json.RawMessage
	cursor := ""
	for {
		q := url.Values{"limit": {"500"}}
		if cursor != "" {
			q.Set("cursor", cursor)
		}
		body, err := cl.getJSON(path, q)
		if err != nil {
			return err
		}
		var page struct {
			Items      []json.RawMessage `json:"items"`
			NextCursor *string           `json:"next_cursor"`
		}
		if err := json.Unmarshal(body, &page); err != nil {
			return err
		}
		items = append(items, page.Items...)
		if page.NextCursor == nil || *page.NextCursor == "" {
			break
		}
		cursor = *page.NextCursor
	}
	all, _ := json.Marshal(map[string]any{"items": items})
	return c.print(o.output, all, func() {
		_, _ = fmt.Fprintf(c.stdout, "%-36s  %-24s  %s\n", "ID", "NAME", "CIDR")
		for _, raw := range items {
			var n struct{ ID, Name, CIDR string }
			_ = json.Unmarshal(raw, &n)
			_, _ = fmt.Fprintf(c.stdout, "%-36s  %-24s  %s\n", n.ID, n.Name, n.CIDR)
		}
	})
}

func (c *cli) delete(args []string) error {
	var o opts
	var revision int
	var recursive, yes bool
	fs := flag.NewFlagSet("delete", flag.ContinueOnError)
	o.bind(fs)
	fs.IntVar(&revision, "revision", 0, "send If-Match with this revision")
	fs.BoolVar(&recursive, "recursive", false, "delete everything below as well")
	fs.BoolVar(&yes, "yes", false, "do not ask for confirmation")
	pos, err := parse(fs, args)
	if err != nil {
		return err
	}
	kind, err := kindArg(pos)
	if err != nil {
		return err
	}
	if len(pos) != 2 {
		return usageError("delete needs a kind and an id")
	}
	cl, err := c.client(o)
	if err != nil {
		return err
	}
	if !yes {
		_, _ = fmt.Fprintf(c.stderr, "Delete %s %s? [y/N] ", kind, pos[1])
		line, _ := bufio.NewReader(c.stdin).ReadString('\n')
		if a := strings.ToLower(strings.TrimSpace(line)); a != "y" && a != "yes" {
			return fmt.Errorf("not deleted")
		}
	}
	header := map[string]string{}
	if revision != 0 {
		header["If-Match"] = `"` + strconv.Itoa(revision) + `"`
	}
	q := url.Values{}
	if recursive {
		q.Set("recursive", "true")
	}
	if _, _, err := cl.do(http.MethodDelete, "/v1/"+kinds[kind].plural+"/"+pos[1], q, nil, "", header); err != nil {
		return err
	}
	_, _ = fmt.Fprintf(c.stdout, "Deleted %s %s\n", kind, pos[1])
	return nil
}

func (c *cli) importFile(args []string) error {
	var o opts
	var file, onExisting string
	var dry, iam bool
	fs := flag.NewFlagSet("import", flag.ContinueOnError)
	o.bind(fs)
	fs.StringVar(&file, "f", "", "YAML, JSON or CSV file ('-' for stdin)")
	fs.BoolVar(&dry, "dry-run", false, "report what would change and change nothing")
	fs.StringVar(&onExisting, "on-existing", "", "skip (default) or update")
	fs.BoolVar(&iam, "include-iam", false, "also add the bindings in the file")
	if _, err := parse(fs, args); err != nil {
		return err
	}
	if file == "" {
		return usageError("import needs -f FILE")
	}
	var data []byte
	var err error
	if file == "-" {
		data, err = io.ReadAll(c.stdin)
	} else {
		data, err = os.ReadFile(file) //nolint:gosec // the user names the file to import
	}
	if err != nil {
		return err
	}
	cl, err := c.client(o)
	if err != nil {
		return err
	}
	q := url.Values{"filename": {filepath.Base(file)}}
	if dry {
		q.Set("dry_run", "true")
	}
	if onExisting != "" {
		q.Set("on_existing", onExisting)
	}
	if iam {
		q.Set("include_iam", "true")
	}
	body, _, err := cl.do(http.MethodPost, "/v1/import", q, data, "application/octet-stream", nil)
	if err == nil {
		body, err = c.waitImport(cl, body)
	}
	var report struct {
		Applied bool `json:"applied"`
		DryRun  bool `json:"dry_run"`
		Summary map[string]int
		Items   []struct {
			Kind, Path, Action string
			Error              *struct{ Detail string }
		} `json:"items"`
	}
	if jerr := json.Unmarshal(body, &report); jerr == nil && len(report.Items) > 0 {
		// A refused import still comes with its report: print it, then fail.
		perr := c.print(o.output, body, func() {
			for _, it := range report.Items {
				line := fmt.Sprintf("%-8s %-16s %s", it.Action, it.Kind, it.Path)
				if it.Error != nil {
					line += "  " + it.Error.Detail
				}
				_, _ = fmt.Fprintln(c.stdout, line)
			}
			_, _ = fmt.Fprintf(c.stdout, "%v\n", report.Summary)
		})
		if err == nil {
			err = perr
		}
		return err
	}
	if err != nil {
		return err
	}
	return c.print(o.output, body, func() { _, _ = fmt.Fprintln(c.stdout, "Imported.") })
}

// waitImport follows an import that the server runs in the background and
// returns its report. The report of a direct import is returned as it is.
func (c *cli) waitImport(cl *client, body []byte) ([]byte, error) {
	var job struct {
		ID, Status, Error string
		Total, Done       int
		Result            json.RawMessage
	}
	if json.Unmarshal(body, &job) != nil || job.ID == "" {
		return body, nil
	}
	path, failures := "/v1/import/"+job.ID, 0
	_, _ = fmt.Fprintf(c.stderr, "Importing %d resources in the background (%s).\n", job.Total, path)
	for job.Status == "running" {
		time.Sleep(importPoll)
		next, err := cl.getJSON(path, nil)
		if err != nil {
			if failures++; failures == 5 { // a short network problem does not matter to the job
				return nil, fmt.Errorf("lost sight of the import, which may still be running; see GET %s: %w", path, err)
			}
			continue
		}
		failures = 0
		if err := json.Unmarshal(next, &job); err != nil {
			return nil, err
		}
		_, _ = fmt.Fprintf(c.stderr, "%d of %d\n", job.Done, job.Total)
	}
	switch {
	case job.Error != "":
		return nil, errors.New(job.Error)
	case job.Status == "failed":
		return job.Result, errors.New("the import failed and nothing was written; see the errors above")
	}
	return job.Result, nil
}

func (c *cli) export(args []string) error {
	var o opts
	var org string
	fs := flag.NewFlagSet("export", flag.ContinueOnError)
	o.bind(fs)
	fs.StringVar(&org, "org", "", "export only this org")
	if _, err := parse(fs, args); err != nil {
		return err
	}
	format := o.output
	if format == "table" {
		format = "yaml"
	}
	if format != "yaml" && format != "json" {
		return usageError("export -o must be yaml or json")
	}
	cl, err := c.client(o)
	if err != nil {
		return err
	}
	q := url.Values{"format": {format}}
	if org != "" {
		q.Set("resource_kind", "org")
		q.Set("resource_id", org)
	}
	body, err := cl.getJSON("/v1/export", q)
	if err != nil {
		return err
	}
	_, err = c.stdout.Write(body)
	return err
}

// print writes the API body as json or yaml, or calls table for the human form.
func (c *cli) print(format string, body []byte, table func()) error {
	switch format {
	case "table", "":
		table()
	case "json":
		var out bytes.Buffer
		if err := json.Indent(&out, body, "", "  "); err != nil {
			return err
		}
		_, _ = fmt.Fprintln(c.stdout, out.String())
	case "yaml":
		return writeYAML(c.stdout, body)
	default:
		return usageError("-o must be table, json or yaml")
	}
	return nil
}
