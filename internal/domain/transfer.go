package domain

// ─── Import ─────────────────────────────────────────────────────────────────

// ImportAction is what an import did, or would do, with one item.
type ImportAction string

const (
	ImportCreate    ImportAction = "create"    // new resource, or new members of a role
	ImportUpdate    ImportAction = "update"    // existing resource changed (on_existing=update)
	ImportUnchanged ImportAction = "unchanged" // exists and already matches the file
	ImportSkip      ImportAction = "skip"      // exists and differs, left as is (on_existing=skip)
	ImportIgnored   ImportAction = "ignored"   // a binding, while include_iam is off
	ImportError     ImportAction = "error"
)

// ImportOptions control one import.
type ImportOptions struct {
	DryRun     bool // validate and report, write nothing
	Update     bool // change existing resources that differ (default: skip them)
	IncludeIAM bool // apply the file's bindings (default: ignore them)
}

type ImportResult struct {
	DryRun    bool                 `json:"dry_run"`
	Applied   bool                 `json:"applied"`
	Format    string               `json:"format"`
	RequestID string               `json:"request_id,omitempty"`
	Summary   map[ImportAction]int `json:"summary"`
	Items     []ImportItem         `json:"items"`
}

type ImportItem struct {
	Line    int          `json:"line"`
	Kind    Level        `json:"kind"`
	Path    string       `json:"path"`
	Role    string       `json:"role,omitempty"`
	Action  ImportAction `json:"action"`
	ID      string       `json:"id,omitempty"`
	CIDR    string       `json:"cidr,omitempty"`
	Changes []string     `json:"changes,omitempty"` // differing fields, or added members
	Error   *ImportFault `json:"error,omitempty"`
}

// ImportFault is the error of one item, shaped like the Problem body.
type ImportFault struct {
	Code      Code         `json:"code"`
	Detail    string       `json:"detail"`
	Errors    []FieldError `json:"errors,omitempty"`
	Conflicts []Conflict   `json:"conflicts,omitempty"`
}
