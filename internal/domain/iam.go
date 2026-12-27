package domain

import (
	"strings"
	"time"
	"unicode"
)

// LevelRoot is the IAM root above all orgs. Bindings there apply everywhere.
const LevelRoot Level = "root"

// ─── Permissions ────────────────────────────────────────────────────────────

type Permission string

const (
	PermIAMGetPolicy Permission = "ipam.iam.getPolicy"
	PermIAMSetPolicy Permission = "ipam.iam.setPolicy"
)

// LevelPerms are the CRUD permissions for one resource level.
type LevelPerms struct {
	Get, Create, Update, Delete Permission
}

func levelPerms(plural string) LevelPerms {
	p := "ipam." + plural + "."
	return LevelPerms{Get: Permission(p + "get"), Create: Permission(p + "create"),
		Update: Permission(p + "update"), Delete: Permission(p + "delete")}
}

// PermsFor maps each level to its permissions, e.g. PermsFor[LevelBlock].Create
// is "ipam.blocks.create" (checked on the parent org).
var PermsFor = map[Level]LevelPerms{
	LevelOrg:            levelPerms("orgs"),
	LevelBlock:          levelPerms("blocks"),
	LevelStage:          levelPerms("stages"),
	LevelSubnetwork:     levelPerms("subnetworks"),
	LevelSecondaryRange: levelPerms("secondaryRanges"),
}

// AllPermissions lists every permission a role may contain.
func AllPermissions() []Permission {
	out := []Permission{PermIAMGetPolicy, PermIAMSetPolicy, PermAuditList, PermAlertsSilence}
	for _, l := range []Level{LevelOrg, LevelBlock, LevelStage, LevelSubnetwork, LevelSecondaryRange} {
		p := PermsFor[l]
		out = append(out, p.Get, p.Create, p.Update, p.Delete)
	}
	return out
}

// BindableLevels are the resources a binding can be attached to.
var BindableLevels = map[Level]bool{LevelRoot: true, LevelOrg: true, LevelBlock: true, LevelStage: true, LevelSubnetwork: true}

// ─── Identity ───────────────────────────────────────────────────────────────

// Principal is the authenticated caller of a request.
type Principal struct {
	UserID      string
	Email       string
	DisplayName string
	Provider    string
	SuperAdmin  bool
	GroupIDs    []string
	SessionID   string
	ViaToken    bool
	// MFASetupRequired: the policy asks this local super admin for two-factor sign-in and none is set up.
	MFASetupRequired bool
	// Demo: a visitor of the public demo (IPAM_DEMO); the HTTP layer refuses their writes.
	Demo bool
}

// ServiceAccount is a principal for automation: it has no password, owns API
// tokens and receives IAM bindings like a user. Its audit actor is
// `serviceAccount:<name>`.
type ServiceAccount struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	Disabled bool   `json:"disabled"`
	Managed  bool   `json:"managed"` // declared by the deployment (IPAM_MANAGED_IAM): read-only
	Meta
}

type ServiceAccountCreate struct {
	Name string `json:"name"`
}

type ServiceAccountUpdate struct {
	Disabled Optional[bool] `json:"disabled"`
}

// ProviderKinds are the identity provider kinds, local first; at most one provider per kind.
var ProviderKinds = []string{"local", "google", "entra", "okta", "auth0", "keycloak", "gitlab", "oidc"}

type IdentityProvider struct {
	ID               string   `json:"id"`
	Kind             string   `json:"kind"`
	DisplayName      string   `json:"display_name"`
	Issuer           *string  `json:"issuer"`
	ClientID         *string  `json:"client_id"`
	ClientSecretEnv  *string  `json:"client_secret_env"`
	TenantID         *string  `json:"tenant_id"`
	AllowedDomains   []string `json:"allowed_domains"`
	GroupsClaim      string   `json:"groups_claim"`
	AutoProvision    bool     `json:"auto_provision"`
	Enabled          bool     `json:"enabled"`
	SecretConfigured bool     `json:"secret_configured"`
	RedirectURI      string   `json:"redirect_uri,omitempty"`
	UserCount        int      `json:"user_count"`
	Managed          bool     `json:"managed"` // declared by the deployment (IPAM_MANAGED_IAM): read-only
	Meta
}

// PublicProvider is what the login page may see.
type PublicProvider struct {
	ID          string `json:"id"`
	Kind        string `json:"kind"`
	DisplayName string `json:"display_name"`
	LoginURL    string `json:"login_url,omitempty"`
	// PasswordReset: the local form offers a reset by mail.
	PasswordReset bool `json:"password_reset,omitempty"`
}

type GroupRef struct {
	ID     string `json:"id"`
	Name   string `json:"name"`
	Source string `json:"source"`
}

type User struct {
	ID               string     `json:"id"`
	Provider         string     `json:"provider"`
	Email            string     `json:"email"`
	DisplayName      string     `json:"display_name"`
	ExternalSubject  *string    `json:"external_subject"`
	IsSuperAdmin     bool       `json:"is_super_admin"`
	Disabled         bool       `json:"disabled"`
	HasPassword      bool       `json:"has_password"`
	LastLoginAt      *time.Time `json:"last_login_at"`
	Groups           []GroupRef `json:"groups"`
	MFAEnabled       bool       `json:"mfa_enabled"`
	InviteExpiresAt  *time.Time `json:"invite_expires_at"` // set while an invitation by mail is open
	IsServiceAccount bool       `json:"-"`                 // listed under /v1/iam/service-accounts instead
	Meta
}

type GroupMember struct {
	UserID      string `json:"user_id"`
	Email       string `json:"email"`
	DisplayName string `json:"display_name"`
	Source      string `json:"source"`
}

type GroupMapping struct {
	Provider      string `json:"provider"`
	ExternalGroup string `json:"external_group"`
}

type Group struct {
	ID          string         `json:"id"`
	Name        string         `json:"name"`
	DisplayName string         `json:"display_name"`
	Description string         `json:"description"`
	Members     []GroupMember  `json:"members"`
	Mappings    []GroupMapping `json:"mappings"`
	Managed     bool           `json:"managed"` // declared by the deployment (IPAM_MANAGED_IAM): read-only
	Meta
}

// PermissionInfo is a permission with a short description, for role editors.
type PermissionInfo struct {
	Name        Permission `json:"name"`
	Description string     `json:"description"`
}

// Describe returns "Create secondary ranges" for ipam.secondaryRanges.create.
func (p Permission) Describe() string {
	switch p {
	case PermIAMGetPolicy:
		return "Read the access policy of a resource"
	case PermIAMSetPolicy:
		return "Change the access policy of a resource"
	case PermAuditList:
		return "Read the change history of a resource"
	case PermAlertsSilence:
		return "Silence the alerts of a block or stage"
	}
	parts := strings.Split(string(p), ".")
	if len(parts) != 3 {
		return string(p)
	}
	var words []string
	for i, r := range parts[1] { // secondaryRanges -> secondary ranges
		if i > 0 && unicode.IsUpper(r) {
			words = append(words, " ")
		}
		words = append(words, string(unicode.ToLower(r)))
	}
	verb := map[string]string{"get": "Read", "create": "Create", "update": "Change", "delete": "Delete"}[parts[2]]
	return verb + " " + strings.Join(words, "")
}

type RoleCreate struct {
	Name        string   `json:"name"` // the role id is roles/custom.<name>
	Title       string   `json:"title"`
	Description string   `json:"description"`
	Permissions []string `json:"permissions"`
}

type RoleUpdate struct {
	Title       Optional[string]   `json:"title"`
	Description Optional[string]   `json:"description"`
	Permissions Optional[[]string] `json:"permissions"`
}

type Role struct {
	ID          string   `json:"id"`
	Title       string   `json:"title"`
	Description string   `json:"description"`
	Permissions []string `json:"permissions"`
	Builtin     bool     `json:"builtin"`
}

// ─── Policies ───────────────────────────────────────────────────────────────

type ResourceRef struct {
	Kind Level  `json:"kind"`
	ID   string `json:"id,omitempty"`
	Name string `json:"name,omitempty"`
}

// Member is a principal in a binding: {"type":"user","id":"…"}.
type Member struct {
	Type    string `json:"type"`
	ID      string `json:"id"`
	Display string `json:"display,omitempty"`
}

type Binding struct {
	Role    string   `json:"role"`
	Members []Member `json:"members"`
}

type InheritedBinding struct {
	From    ResourceRef `json:"from"`
	Role    string      `json:"role"`
	Members []Member    `json:"members"`
}

type Policy struct {
	Resource  ResourceRef        `json:"resource"`
	Etag      string             `json:"etag"`
	Bindings  []Binding          `json:"bindings"`
	Inherited []InheritedBinding `json:"inherited"`
}

type PolicyUpdate struct {
	Resource ResourceRef `json:"resource"`
	Etag     string      `json:"etag"`
	Bindings []Binding   `json:"bindings"`
}

type TestPermissionsRequest struct {
	Resource    ResourceRef  `json:"resource"`
	Permissions []Permission `json:"permissions"`
}

type TestPermissionsResult struct {
	Resource    ResourceRef  `json:"resource"`
	SuperAdmin  bool         `json:"super_admin"`
	Permissions []Permission `json:"permissions"`
}

// ─── Tokens & sessions ──────────────────────────────────────────────────────

type APIToken struct {
	ID         string     `json:"id"`
	Name       string     `json:"name"`
	CreatedAt  time.Time  `json:"created_at"`
	ExpiresAt  time.Time  `json:"expires_at"`
	LastUsedAt *time.Time `json:"last_used_at"`
	Token      string     `json:"token,omitempty"` // only in the create response
}

type Me struct {
	User       *User  `json:"user"`
	AuthMethod string `json:"auth_method"` // session | api_token
	// MFASetupRequired tells the UI to send this person to the authenticator setup before anything else.
	MFASetupRequired bool `json:"mfa_setup_required"`
	// CanSilenceAlerts: the caller holds ipam.alerts.silence somewhere, so the UI offers the silences view.
	CanSilenceAlerts bool `json:"can_silence_alerts"`
	// Demo: this is the shared read-only demo account.
	Demo bool `json:"demo"`
}

// ─── Inputs ─────────────────────────────────────────────────────────────────

type LoginRequest struct {
	Email    string `json:"email"`
	Password string `json:"password"`
	Remember bool   `json:"remember"`
}

// MFALoginRequest is the second step of a sign-in with two-factor.
type MFALoginRequest struct {
	Challenge string `json:"challenge"`
	Code      string `json:"code"` // the authenticator's 6 digits, or a recovery code
	Remember  bool   `json:"remember"`
}

// TOTPSetup is what an authenticator app needs.
type TOTPSetup struct {
	Secret string `json:"secret"`
	URI    string `json:"uri"`
}

type MFAStatus struct {
	Available         bool `json:"available"` // the server has an IPAM_MFA_KEY
	Enabled           bool `json:"enabled"`
	RecoveryCodesLeft int  `json:"recovery_codes_left"`
}

type UserCreate struct {
	Provider     string  `json:"provider"`
	Email        string  `json:"email"`
	DisplayName  string  `json:"display_name"`
	Password     *string `json:"password"`
	Invite       bool    `json:"invite"` // mail a link to set the password instead
	IsSuperAdmin bool    `json:"is_super_admin"`
	// ExternalSubject links a pre-created federated user to its identity (Entra: the oid).
	ExternalSubject *string `json:"external_subject"`
}

type UserUpdate struct {
	Email        Optional[string] `json:"email"`
	DisplayName  Optional[string] `json:"display_name"`
	Password     Optional[string] `json:"password"`
	IsSuperAdmin Optional[bool]   `json:"is_super_admin"`
	Disabled     Optional[bool]   `json:"disabled"`
}

type PasswordChange struct {
	Current string `json:"current_password"`
	New     string `json:"new_password"`
}

type PasswordResetRequest struct {
	Email string `json:"email"`
}

type PasswordResetConfirm struct {
	Token string `json:"token"`
	New   string `json:"new_password"`
}

type GroupCreate struct {
	Name        string         `json:"name"`
	DisplayName string         `json:"display_name"`
	Description string         `json:"description"`
	Members     []string       `json:"members"`
	Mappings    []GroupMapping `json:"mappings"`
}

type GroupUpdate struct {
	Name        Optional[string]         `json:"name"`
	DisplayName Optional[string]         `json:"display_name"`
	Description Optional[string]         `json:"description"`
	Members     Optional[[]string]       `json:"members"`
	Mappings    Optional[[]GroupMapping] `json:"mappings"`
}

type ProviderCreate struct {
	ID              string   `json:"id"`
	Kind            string   `json:"kind"`
	DisplayName     string   `json:"display_name"`
	Issuer          *string  `json:"issuer"`
	ClientID        *string  `json:"client_id"`
	ClientSecretEnv *string  `json:"client_secret_env"`
	TenantID        *string  `json:"tenant_id"`
	AllowedDomains  []string `json:"allowed_domains"`
	GroupsClaim     string   `json:"groups_claim"`
	AutoProvision   *bool    `json:"auto_provision"`
	Enabled         *bool    `json:"enabled"`
}

type ProviderUpdate struct {
	DisplayName     Optional[string]   `json:"display_name"`
	Issuer          Optional[string]   `json:"issuer"`
	ClientID        Optional[string]   `json:"client_id"`
	ClientSecretEnv Optional[string]   `json:"client_secret_env"`
	TenantID        Optional[string]   `json:"tenant_id"`
	AllowedDomains  Optional[[]string] `json:"allowed_domains"`
	GroupsClaim     Optional[string]   `json:"groups_claim"`
	AutoProvision   Optional[bool]     `json:"auto_provision"`
	Enabled         Optional[bool]     `json:"enabled"`
}

type TokenCreate struct {
	Name          string `json:"name"`
	ExpiresInDays int    `json:"expires_in_days"`
}

// NodePath holds a node's own id and the ids of its ancestors, one per level.
// Inheritance is "the binding's resource id appears in the node's path".
type NodePath struct {
	Org, Block, Stage, Subnetwork string
}

// At returns the id at the given level ("" for root or unset levels).
func (p NodePath) At(l Level) string {
	switch l {
	case LevelOrg:
		return p.Org
	case LevelBlock:
		return p.Block
	case LevelStage:
		return p.Stage
	case LevelSubnetwork:
		return p.Subnetwork
	}
	return ""
}

// Depth orders levels from the root (0) down to secondary ranges (5).
var Depth = map[Level]int{LevelRoot: 0, LevelOrg: 1, LevelBlock: 2, LevelStage: 3, LevelSubnetwork: 4, LevelSecondaryRange: 5}
