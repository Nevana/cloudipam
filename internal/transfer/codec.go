package transfer

import (
	"bytes"
	"encoding/csv"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"path"
	"slices"
	"sort"
	"strconv"
	"strings"

	"gopkg.in/yaml.v3"

	"github.com/Nevana/cloudipam/internal/domain"
)

// Formats are the supported file formats, by their usual extension.
var Formats = []string{"yaml", "json", "csv"}

// ContentType is the media type served for each format.
var ContentType = map[string]string{"yaml": "application/yaml", "json": "application/json", "csv": "text/csv; charset=utf-8"}

// DetectFormat picks the format from an explicit name, the file name, the
// media type, and finally the content itself.
func DetectFormat(explicit, filename, contentType string, data []byte) (string, error) {
	if explicit != "" {
		f := strings.ToLower(explicit)
		if f == "yml" {
			f = "yaml"
		}
		if !slices.Contains(Formats, f) {
			return "", fmt.Errorf("format must be one of yaml, json, csv")
		}
		return f, nil
	}
	switch strings.ToLower(path.Ext(filename)) {
	case ".yaml", ".yml":
		return "yaml", nil
	case ".json":
		return "json", nil
	case ".csv":
		return "csv", nil
	}
	if mt, _, err := mime.ParseMediaType(contentType); err == nil {
		switch mt {
		case "application/yaml", "application/x-yaml", "text/yaml", "text/x-yaml":
			return "yaml", nil
		case "application/json":
			return "json", nil
		case "text/csv":
			return "csv", nil
		}
	}
	trimmed := bytes.TrimLeft(bytes.TrimPrefix(data, utf8BOM), " \t\r\n")
	switch {
	case len(trimmed) > 0 && trimmed[0] == '{':
		return "json", nil
	case bytes.HasPrefix(bytes.ToLower(trimmed), []byte("kind,")), bytes.HasPrefix(bytes.ToLower(trimmed), []byte("kind;")):
		return "csv", nil
	}
	return "yaml", nil
}

var utf8BOM = []byte("\xef\xbb\xbf")

// Parse reads a file in the given format. Errors name the line.
func Parse(format string, data []byte) ([]Item, error) {
	data = bytes.TrimPrefix(data, utf8BOM)
	var items []Item
	var err error
	switch format {
	case "csv":
		items, err = parseCSV(data)
	case "json", "yaml":
		items, err = parseDocument(format, data)
	default:
		return nil, fmt.Errorf("unknown format %q", format)
	}
	if err != nil {
		return nil, err
	}
	if len(items) == 0 {
		return nil, errors.New("the file contains no resources")
	}
	if len(items) > MaxItems {
		return nil, fmt.Errorf("the file contains %d resources; at most %d can be imported at once", len(items), MaxItems)
	}
	return items, nil
}

// parseDocument reads YAML, and JSON through the YAML parser (JSON is a
// subset of YAML), so both report line numbers.
func parseDocument(format string, data []byte) ([]Item, error) {
	if format == "json" && !json.Valid(data) {
		var x any
		err := json.Unmarshal(data, &x)
		return nil, fmt.Errorf("invalid JSON: %v", err)
	}
	var doc Document
	dec := yaml.NewDecoder(bytes.NewReader(data))
	if err := dec.Decode(&doc); err != nil {
		if errors.Is(err, io.EOF) {
			return nil, errors.New("the file is empty")
		}
		return nil, errors.New(strings.TrimPrefix(err.Error(), "yaml: "))
	}
	if doc.Version != 0 && doc.Version != Version {
		return nil, fmt.Errorf("version %d is not supported; use version: %d", doc.Version, Version)
	}
	return doc.Items(), nil
}

// ─── CSV ────────────────────────────────────────────────────────────────────

// csvColumns are the columns in the order exports write them. An import may
// use any subset in any order, as long as kind and name are present.
var csvColumns = []string{"kind", "parent", "name", "cidr", "prefix_length", "type", "region", "cloud_ref",
	"display_name", "hyperscaler", "description", "labels", "deletion_protection", "members"}

// csvAllowed lists, per kind, the columns that may hold a value besides
// kind, parent and name.
var csvAllowed = map[domain.Level][]string{
	domain.LevelOrg:            {"display_name", "hyperscaler", "description", "labels", "deletion_protection"},
	domain.LevelBlock:          {"cidr", "description", "labels", "deletion_protection"},
	domain.LevelStage:          {"cidr", "prefix_length", "type", "description", "labels", "deletion_protection"},
	domain.LevelSubnetwork:     {"cidr", "prefix_length", "type", "region", "cloud_ref", "description", "labels"},
	domain.LevelSecondaryRange: {"cidr", "type", "description", "labels"},
	LevelBinding:               {"members"},
}

func parseCSV(data []byte) ([]Item, error) {
	r := csv.NewReader(bytes.NewReader(data))
	r.Comment = '#'
	r.FieldsPerRecord = -1
	r.TrimLeadingSpace = true
	// Spreadsheets in many locales save with semicolons.
	if first, _, _ := bytes.Cut(data, []byte("\n")); bytes.Count(first, []byte(";")) > bytes.Count(first, []byte(",")) {
		r.Comma = ';'
	}
	header, err := r.Read()
	if err != nil {
		if errors.Is(err, io.EOF) {
			return nil, errors.New("the file is empty")
		}
		return nil, csvErr(err)
	}
	col := map[string]int{}
	for i, h := range header {
		h = strings.ToLower(strings.TrimSpace(h))
		if !slices.Contains(csvColumns, h) {
			return nil, fmt.Errorf("line 1: unknown column %q; columns are %s", h, strings.Join(csvColumns, ", "))
		}
		if _, dup := col[h]; dup {
			return nil, fmt.Errorf("line 1: column %q appears twice", h)
		}
		col[h] = i
	}
	for _, need := range []string{"kind", "name"} {
		if _, ok := col[need]; !ok {
			return nil, fmt.Errorf("line 1: the %q column is required", need)
		}
	}
	var items []Item
	for {
		rec, err := r.Read()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return nil, csvErr(err)
		}
		line, _ := r.FieldPos(0)
		if len(rec) > len(header) {
			return nil, fmt.Errorf("line %d: %d values for %d columns", line, len(rec), len(header))
		}
		cell := func(name string) string {
			if i, ok := col[name]; ok && i < len(rec) {
				return strings.TrimSpace(rec[i])
			}
			return ""
		}
		if strings.Join(rec, "") == "" {
			continue
		}
		it, err := csvItem(line, cell)
		if err != nil {
			return nil, fmt.Errorf("line %d: %v", line, err)
		}
		items = append(items, it)
	}
	return items, nil
}

// csvTrigger reports whether s, ignoring leading apostrophes, starts with a
// character spreadsheets run as a formula.
func csvTrigger(s string) bool {
	t := strings.TrimLeft(s, "'")
	return t != "" && strings.ContainsRune("=+-@\t\r", rune(t[0]))
}

// csvEscape stops spreadsheets running free text as a formula (CSV injection).
// Leading apostrophes are counted too, so csvUnescape undoes exactly one.
func csvEscape(s string) string {
	if csvTrigger(s) {
		return "'" + s
	}
	return s
}

func csvUnescape(s string) string {
	if strings.HasPrefix(s, "'") && csvTrigger(s) {
		return s[1:]
	}
	return s
}

func csvErr(err error) error {
	var pe *csv.ParseError
	if errors.As(err, &pe) {
		return fmt.Errorf("line %d: %v", pe.Line, pe.Err)
	}
	return err
}

func csvItem(line int, cell func(string) string) (Item, error) {
	kind := domain.Level(strings.ToLower(cell("kind")))
	allowed, ok := csvAllowed[kind]
	if !ok {
		return Item{}, fmt.Errorf("kind %q must be one of org, block, stage, subnetwork, secondary_range, binding", kind)
	}
	for _, c := range csvColumns[3:] {
		if cell(c) != "" && !slices.Contains(allowed, c) {
			return Item{}, fmt.Errorf("%s does not apply to a %s", c, kind)
		}
	}
	var parent []string
	if p := cell("parent"); p != "" {
		parent = strings.Split(p, "/")
		for i := range parent {
			parent[i] = strings.TrimSpace(parent[i])
		}
	}
	name := cell("name")
	if name == "" {
		return Item{}, errors.New("name is required")
	}
	it := Item{Line: line, Level: kind}
	if kind == LevelBinding {
		if len(parent) < 1 || len(parent) > 4 {
			return Item{}, errors.New("parent must be the path of an org, block, stage or subnetwork")
		}
		it.Path, it.Role = parent, name
		for _, m := range strings.Split(cell("members"), ";") {
			if m = strings.TrimSpace(m); m != "" {
				it.Members = append(it.Members, m)
			}
		}
		if len(it.Members) == 0 {
			return Item{}, errors.New("members is required, e.g. user:alice@example.com;group:netops")
		}
		return it, nil
	}
	if want := domain.Depth[kind] - 1; len(parent) != want {
		return Item{}, fmt.Errorf("parent of a %s must name %s", kind, parentHint[kind])
	}
	it.Path = append(parent, name)
	opt := func(c string) *string {
		if v := cell(c); v != "" {
			if c == "description" || c == "display_name" || c == "region" || c == "cloud_ref" {
				v = csvUnescape(v)
			}
			return &v
		}
		return nil
	}
	it.DisplayName, it.Hyperscaler, it.Description = opt("display_name"), opt("hyperscaler"), opt("description")
	it.CIDR, it.Type, it.Region, it.CloudRef = opt("cidr"), opt("type"), opt("region"), opt("cloud_ref")
	if v := cell("prefix_length"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil {
			return Item{}, fmt.Errorf("prefix_length %q is not a number", v)
		}
		it.PrefixLength = &n
	}
	if v := cell("deletion_protection"); v != "" {
		on, err := strconv.ParseBool(strings.ToLower(v))
		if err != nil {
			return Item{}, fmt.Errorf("deletion_protection %q must be true or false", v)
		}
		it.DeletionProtection = &on
	}
	if v := cell("labels"); v != "" {
		it.Labels = domain.Labels{}
		for _, kv := range strings.Split(v, ";") {
			if kv = strings.TrimSpace(kv); kv == "" {
				continue
			}
			k, val, ok := strings.Cut(kv, "=")
			if !ok {
				return Item{}, fmt.Errorf("labels must be written key=value;key=value, not %q", kv)
			}
			it.Labels[strings.TrimSpace(k)] = strings.TrimSpace(val)
		}
	}
	return it, nil
}

var parentHint = map[domain.Level]string{
	domain.LevelOrg:            "nothing (leave it empty)",
	domain.LevelBlock:          "the org, e.g. eu.region.acme",
	domain.LevelStage:          "org/block, e.g. eu.region.acme/core",
	domain.LevelSubnetwork:     "org/block/stage, e.g. eu.region.acme/core/prod",
	domain.LevelSecondaryRange: "org/block/stage/subnetwork, e.g. eu.region.acme/core/prod/gke-a",
}

// ─── Encoding ───────────────────────────────────────────────────────────────

// Encode writes a document in the given format.
func Encode(format string, d *Document) ([]byte, error) {
	switch format {
	case "yaml":
		var buf bytes.Buffer
		enc := yaml.NewEncoder(&buf)
		enc.SetIndent(2)
		if err := enc.Encode(d); err != nil {
			return nil, err
		}
		return buf.Bytes(), enc.Close()
	case "json":
		out, err := json.MarshalIndent(d, "", "  ")
		return append(out, '\n'), err
	case "csv":
		return encodeCSV(d.Items())
	}
	return nil, fmt.Errorf("unknown format %q", format)
}

func encodeCSV(items []Item) ([]byte, error) {
	cols := csvColumns
	if !slices.ContainsFunc(items, func(it Item) bool { return it.Level == LevelBinding }) {
		cols = cols[:len(cols)-1]
	}
	var buf bytes.Buffer
	w := csv.NewWriter(&buf)
	if err := w.Write(cols); err != nil {
		return nil, err
	}
	for _, it := range items {
		v := map[string]string{"kind": string(it.Level)}
		if it.Level == LevelBinding {
			v["parent"], v["name"], v["members"] = PathString(it.Path), it.Role, strings.Join(it.Members, ";")
		} else {
			v["parent"], v["name"] = PathString(it.Path[:len(it.Path)-1]), it.Name()
		}
		for c, p := range map[string]*string{"display_name": it.DisplayName, "hyperscaler": it.Hyperscaler,
			"description": it.Description, "cidr": it.CIDR, "type": it.Type, "region": it.Region, "cloud_ref": it.CloudRef} {
			if p != nil {
				v[c] = *p
				if c == "description" || c == "display_name" || c == "region" || c == "cloud_ref" {
					v[c] = csvEscape(*p)
				}
			}
		}
		if it.PrefixLength != nil {
			v["prefix_length"] = strconv.Itoa(*it.PrefixLength)
		}
		if it.DeletionProtection != nil {
			v["deletion_protection"] = strconv.FormatBool(*it.DeletionProtection)
		}
		v["labels"] = FormatLabels(it.Labels)
		row := make([]string, len(cols))
		for i, c := range cols {
			row[i] = v[c]
		}
		if err := w.Write(row); err != nil {
			return nil, err
		}
	}
	w.Flush()
	return buf.Bytes(), w.Error()
}

// FormatLabels writes labels as key=value;key=value, sorted by key.
func FormatLabels(l domain.Labels) string {
	keys := make([]string, 0, len(l))
	for k := range l {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	parts := make([]string, len(keys))
	for i, k := range keys {
		parts[i] = k + "=" + l[k]
	}
	return strings.Join(parts, ";")
}
