// Package transfer reads and writes the import/export formats of the
// hierarchy: one nested document shape for YAML and JSON, and a flat CSV
// with one row per resource. All three reduce to the same list of Items,
// which the service applies.
//
// Resources are identified by their path of names (org / block / stage type /
// subnetwork / secondary range), never by id, so a file stays readable and
// can be imported into another installation or imported again.
package transfer

import (
	"fmt"
	"reflect"
	"strings"

	"gopkg.in/yaml.v3"

	"github.com/Nevana/cloudipam/internal/domain"
)

// Version is the document version this package reads and writes.
const Version = 1

// LevelBinding marks an Item that grants a role on the node at its path.
const LevelBinding domain.Level = "binding"

// MaxItems bounds the size of one import so that it finishes inside the 30 s
// write timeout: measured 9 s for 1000 resources that allocate by
// prefix_length, 25 s for 2000 and 98 s for 5000 (it grows faster than linearly).
const MaxItems = 1000

// ─── Document (YAML and JSON) ───────────────────────────────────────────────

type Document struct {
	Version int    `json:"version" yaml:"version"`
	Orgs    []*Org `json:"orgs" yaml:"orgs"`
	line    int
}

// Binding grants a role to members written as user:<email> or group:<name>
// (an id works for either).
type Binding struct {
	Role    string   `json:"role" yaml:"role"`
	Members []string `json:"members" yaml:"members,flow"`
	line    int
}

type Org struct {
	Name               string        `json:"name" yaml:"name"`
	DisplayName        *string       `json:"display_name,omitempty" yaml:"display_name,omitempty"`
	Hyperscaler        *string       `json:"hyperscaler,omitempty" yaml:"hyperscaler,omitempty"`
	Description        *string       `json:"description,omitempty" yaml:"description,omitempty"`
	DeletionProtection *bool         `json:"deletion_protection,omitempty" yaml:"deletion_protection,omitempty"`
	Labels             domain.Labels `json:"labels,omitempty" yaml:"labels,omitempty"`
	IAM                []*Binding    `json:"iam,omitempty" yaml:"iam,omitempty"`
	Blocks             []*Block      `json:"blocks,omitempty" yaml:"blocks,omitempty"`
	line               int
}

type Block struct {
	Name               string        `json:"name" yaml:"name"`
	CIDR               *string       `json:"cidr,omitempty" yaml:"cidr,omitempty"`
	Description        *string       `json:"description,omitempty" yaml:"description,omitempty"`
	DeletionProtection *bool         `json:"deletion_protection,omitempty" yaml:"deletion_protection,omitempty"`
	Labels             domain.Labels `json:"labels,omitempty" yaml:"labels,omitempty"`
	IAM                []*Binding    `json:"iam,omitempty" yaml:"iam,omitempty"`
	Stages             []*Stage      `json:"stages,omitempty" yaml:"stages,omitempty"`
	line               int
}

// Stage: name defaults to stage_type, and stage_type to name, so files from
// before stages had names still import.
type Stage struct {
	Name               string        `json:"name,omitempty" yaml:"name,omitempty"`
	StageType          string        `json:"stage_type,omitempty" yaml:"stage_type,omitempty"`
	CIDR               *string       `json:"cidr,omitempty" yaml:"cidr,omitempty"`
	PrefixLength       *int          `json:"prefix_length,omitempty" yaml:"prefix_length,omitempty"`
	Description        *string       `json:"description,omitempty" yaml:"description,omitempty"`
	DeletionProtection *bool         `json:"deletion_protection,omitempty" yaml:"deletion_protection,omitempty"`
	Labels             domain.Labels `json:"labels,omitempty" yaml:"labels,omitempty"`
	IAM                []*Binding    `json:"iam,omitempty" yaml:"iam,omitempty"`
	Subnetworks        []*Subnetwork `json:"subnetworks,omitempty" yaml:"subnetworks,omitempty"`
	line               int
}

type Subnetwork struct {
	Name            string            `json:"name" yaml:"name"`
	SubnetType      *string           `json:"subnet_type,omitempty" yaml:"subnet_type,omitempty"`
	CIDR            *string           `json:"cidr,omitempty" yaml:"cidr,omitempty"`
	PrefixLength    *int              `json:"prefix_length,omitempty" yaml:"prefix_length,omitempty"`
	Region          *string           `json:"region,omitempty" yaml:"region,omitempty"`
	CloudRef        *string           `json:"cloud_ref,omitempty" yaml:"cloud_ref,omitempty"`
	Description     *string           `json:"description,omitempty" yaml:"description,omitempty"`
	Labels          domain.Labels     `json:"labels,omitempty" yaml:"labels,omitempty"`
	IAM             []*Binding        `json:"iam,omitempty" yaml:"iam,omitempty"`
	SecondaryRanges []*SecondaryRange `json:"secondary_ranges,omitempty" yaml:"secondary_ranges,omitempty"`
	line            int
}

type SecondaryRange struct {
	Name        string        `json:"name" yaml:"name"`
	Kind        *string       `json:"kind,omitempty" yaml:"kind,omitempty"`
	CIDR        *string       `json:"cidr,omitempty" yaml:"cidr,omitempty"`
	Description *string       `json:"description,omitempty" yaml:"description,omitempty"`
	Labels      domain.Labels `json:"labels,omitempty" yaml:"labels,omitempty"`
	line        int
}

// Each type records its line and rejects unknown keys, so a typo such as
// "prefix_lenght" is an error instead of a silently ignored field.

func (d *Document) UnmarshalYAML(n *yaml.Node) error {
	type plain Document
	return decodeStrict(n, (*plain)(d), &d.line)
}

func (b *Binding) UnmarshalYAML(n *yaml.Node) error {
	type plain Binding
	return decodeStrict(n, (*plain)(b), &b.line)
}

func (o *Org) UnmarshalYAML(n *yaml.Node) error {
	type plain Org
	return decodeStrict(n, (*plain)(o), &o.line)
}

func (b *Block) UnmarshalYAML(n *yaml.Node) error {
	type plain Block
	return decodeStrict(n, (*plain)(b), &b.line)
}

func (s *Stage) UnmarshalYAML(n *yaml.Node) error {
	type plain Stage
	return decodeStrict(n, (*plain)(s), &s.line)
}

func (s *Subnetwork) UnmarshalYAML(n *yaml.Node) error {
	type plain Subnetwork
	return decodeStrict(n, (*plain)(s), &s.line)
}

func (s *SecondaryRange) UnmarshalYAML(n *yaml.Node) error {
	type plain SecondaryRange
	return decodeStrict(n, (*plain)(s), &s.line)
}

func decodeStrict(n *yaml.Node, v any, line *int) error {
	if n.Kind != yaml.MappingNode {
		return fmt.Errorf("line %d: expected an object", n.Line)
	}
	t := reflect.TypeOf(v).Elem()
	known := map[string]bool{}
	for i := 0; i < t.NumField(); i++ {
		if tag := t.Field(i).Tag.Get("yaml"); tag != "" {
			known[strings.Split(tag, ",")[0]] = true
		}
	}
	for i := 0; i < len(n.Content); i += 2 {
		if k := n.Content[i]; !known[k.Value] {
			return fmt.Errorf("line %d: unknown field %q", k.Line, k.Value)
		}
	}
	*line = n.Line
	return n.Decode(v)
}

// ─── Items ──────────────────────────────────────────────────────────────────

// Item is one resource or binding to import, in a format-neutral shape.
// Nil fields were not given, which matters when updating existing resources.
type Item struct {
	Line  int          // where the item starts in the file
	Level domain.Level // org … secondary_range, or LevelBinding
	Path  []string     // names from the org down to the node (for bindings, the bound node)

	DisplayName, Hyperscaler, Description *string
	CIDR, Type, Region, CloudRef          *string // Type: stage type, subnet_type or secondary range kind
	PrefixLength                          *int
	DeletionProtection                    *bool // orgs, blocks and stages
	Labels                                domain.Labels

	Role    string   // bindings only
	Members []string // bindings only
}

// Name is the item's own name.
func (it Item) Name() string { return it.Path[len(it.Path)-1] }

// PathString joins the path the way CSV writes it.
func PathString(path []string) string { return strings.Join(path, "/") }

// LevelAt is the hierarchy level of a node whose path has n names.
var LevelAt = []domain.Level{1: domain.LevelOrg, 2: domain.LevelBlock, 3: domain.LevelStage, 4: domain.LevelSubnetwork, 5: domain.LevelSecondaryRange}

// Items flattens a document, parents before their children.
func (d *Document) Items() []Item {
	var out []Item
	bind := func(path []string, bs []*Binding) {
		for _, b := range bs {
			out = append(out, Item{Line: b.line, Level: LevelBinding, Path: path, Role: b.Role, Members: b.Members})
		}
	}
	sub := func(path []string, name string) []string { return append(append([]string{}, path...), name) }
	for _, o := range d.Orgs {
		op := []string{o.Name}
		out = append(out, Item{Line: o.line, Level: domain.LevelOrg, Path: op, DisplayName: o.DisplayName,
			Hyperscaler: o.Hyperscaler, Description: o.Description, DeletionProtection: o.DeletionProtection, Labels: o.Labels})
		bind(op, o.IAM)
		for _, b := range o.Blocks {
			bp := sub(op, b.Name)
			out = append(out, Item{Line: b.line, Level: domain.LevelBlock, Path: bp, CIDR: b.CIDR,
				Description: b.Description, DeletionProtection: b.DeletionProtection, Labels: b.Labels})
			bind(bp, b.IAM)
			for _, s := range b.Stages {
				// Without a name the type is the name, which is also the default
				// type, so only a named stage carries its type explicitly.
				name, typ := s.Name, &s.StageType
				if name == "" || s.StageType == "" {
					name, typ = name+s.StageType, nil
				}
				sp := sub(bp, name)
				out = append(out, Item{Line: s.line, Level: domain.LevelStage, Path: sp, CIDR: s.CIDR, Type: typ,
					PrefixLength: s.PrefixLength, Description: s.Description, DeletionProtection: s.DeletionProtection, Labels: s.Labels})
				bind(sp, s.IAM)
				for _, n := range s.Subnetworks {
					np := sub(sp, n.Name)
					out = append(out, Item{Line: n.line, Level: domain.LevelSubnetwork, Path: np, Type: n.SubnetType,
						CIDR: n.CIDR, PrefixLength: n.PrefixLength, Region: n.Region, CloudRef: n.CloudRef,
						Description: n.Description, Labels: n.Labels})
					bind(np, n.IAM)
					for _, x := range n.SecondaryRanges {
						out = append(out, Item{Line: x.line, Level: domain.LevelSecondaryRange, Path: sub(np, x.Name),
							Type: x.Kind, CIDR: x.CIDR, Description: x.Description, Labels: x.Labels})
					}
				}
			}
		}
	}
	return out
}
