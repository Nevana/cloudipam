package postgres

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/Nevana/cloudipam/internal/domain"
)

// ─── Identity providers ─────────────────────────────────────────────────────

const providerSelect = `
	SELECT p.id::text, p.kind, p.display_name, p.issuer, p.client_id, p.client_secret_env, p.tenant_id,
	       p.allowed_domains, p.groups_claim, p.auto_provision, p.enabled,
	       (SELECT count(*) FROM ipam.users u WHERE u.provider = p.id),
	       p.revision, p.created_at, p.updated_at
	FROM ipam.identity_providers p`

func scanProvider(row pgx.Row) (*domain.IdentityProvider, error) {
	var p domain.IdentityProvider
	err := row.Scan(&p.ID, &p.Kind, &p.DisplayName, &p.Issuer, &p.ClientID, &p.ClientSecretEnv, &p.TenantID,
		&p.AllowedDomains, &p.GroupsClaim, &p.AutoProvision, &p.Enabled, &p.UserCount,
		&p.Revision, &p.CreatedAt, &p.UpdatedAt)
	if p.AllowedDomains == nil {
		p.AllowedDomains = []string{}
	}
	return &p, err
}

func (r *Repo) ListProviders(ctx context.Context) ([]*domain.IdentityProvider, error) {
	rows, err := r.q.Query(ctx, providerSelect+` ORDER BY p.kind <> 'local', p.id`)
	return collect(rows, err, scanProvider)
}

func (r *Repo) GetProvider(ctx context.Context, id string, forUpdate bool) (*domain.IdentityProvider, error) {
	if forUpdate {
		if err := r.lockByID(ctx, "ipam.identity_providers", "id", id, "identity provider"); err != nil {
			return nil, err
		}
	}
	p, err := scanProvider(r.q.QueryRow(ctx, providerSelect+` WHERE p.id = $1`, id))
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, domain.Errorf(domain.CodeNotFound, "identity provider %q not found", id)
	}
	return p, mapErr(err)
}

func (r *Repo) CreateProvider(ctx context.Context, p *domain.IdentityProvider) error {
	_, err := r.q.Exec(ctx, `
		INSERT INTO ipam.identity_providers (id, kind, display_name, issuer, client_id, client_secret_env, tenant_id,
		                                     allowed_domains, groups_claim, auto_provision, enabled)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11)`,
		p.ID, p.Kind, p.DisplayName, p.Issuer, p.ClientID, p.ClientSecretEnv, p.TenantID,
		p.AllowedDomains, p.GroupsClaim, p.AutoProvision, p.Enabled)
	return mapErr(err)
}

func (r *Repo) UpdateProvider(ctx context.Context, p *domain.IdentityProvider) error {
	_, err := r.q.Exec(ctx, `
		UPDATE ipam.identity_providers
		SET display_name = $2, issuer = $3, client_id = $4, client_secret_env = $5, tenant_id = $6,
		    allowed_domains = $7, groups_claim = $8, auto_provision = $9, enabled = $10
		WHERE id = $1`,
		p.ID, p.DisplayName, p.Issuer, p.ClientID, p.ClientSecretEnv, p.TenantID,
		p.AllowedDomains, p.GroupsClaim, p.AutoProvision, p.Enabled)
	return mapErr(err)
}

func (r *Repo) DeleteProvider(ctx context.Context, id string) error {
	_, err := r.q.Exec(ctx, `DELETE FROM ipam.identity_providers WHERE id = $1`, id)
	return mapErr(err)
}

// ─── Users ──────────────────────────────────────────────────────────────────

const userSelect = `
	SELECT u.id::text, u.provider::text, u.email, u.display_name, u.external_subject, u.is_super_admin, u.disabled,
	       u.password_hash IS NOT NULL, u.last_login_at, u.revision, u.created_at, u.updated_at, u.is_service_account,
	       EXISTS (SELECT 1 FROM ipam.user_mfa m WHERE m.user_id = u.id AND m.confirmed), u.invite_expires_at
	FROM ipam.users u`

func scanUser(row pgx.Row) (*domain.User, error) {
	var u domain.User
	err := row.Scan(&u.ID, &u.Provider, &u.Email, &u.DisplayName, &u.ExternalSubject, &u.IsSuperAdmin, &u.Disabled,
		&u.HasPassword, &u.LastLoginAt, &u.Revision, &u.CreatedAt, &u.UpdatedAt, &u.IsServiceAccount, &u.MFAEnabled, &u.InviteExpiresAt)
	u.Groups = []domain.GroupRef{}
	return &u, err
}

// ListUsers lists people, or with serviceAccounts the automation principals.
func (r *Repo) ListUsers(ctx context.Context, p domain.PageRequest, provider string, serviceAccounts bool) (domain.Page[*domain.User], error) {
	after, err := decodeCursor(p.Cursor)
	if err != nil {
		return domain.Page[*domain.User]{}, err
	}
	rows, err := r.q.Query(ctx, userSelect+`
		WHERE ($1::text IS NULL OR (lower(u.email), u.id::text) > (split_part($1, '|', 1), split_part($1, '|', 2)))
		  AND ($2::text IS NULL OR u.email ILIKE '%' || $2 || '%' OR u.display_name ILIKE '%' || $2 || '%')
		  AND ($3::text IS NULL OR u.provider::text = $3)
		  AND u.is_service_account = $4
		ORDER BY lower(u.email), u.id LIMIT $5`,
		nilIfEmpty(after), nilIfEmpty(p.Query), nilIfEmpty(provider), serviceAccounts, p.Limit+1)
	items, err := collect(rows, err, scanUser)
	if err != nil {
		return domain.Page[*domain.User]{}, err
	}
	if err := r.fillUserGroups(ctx, items); err != nil {
		return domain.Page[*domain.User]{}, err
	}
	return paginate(items, p.Limit, func(u *domain.User) string { return strings.ToLower(u.Email) + "|" + u.ID }), nil
}

func (r *Repo) GetUser(ctx context.Context, id string, forUpdate bool) (*domain.User, error) {
	if forUpdate {
		if err := r.lockByID(ctx, "ipam.users", "id", id, "user"); err != nil {
			return nil, err
		}
	}
	u, err := getOne(r.q.QueryRow(ctx, userSelect+` WHERE u.id = $1::uuid`, id), scanUser, "user", id)
	if err != nil {
		return nil, err
	}
	return u, r.fillUserGroups(ctx, []*domain.User{u})
}

// LocalCredentials returns a local user's id and password hash by email.
func (r *Repo) LocalCredentials(ctx context.Context, email string) (id, hash string, disabled bool, err error) {
	var h *string
	err = r.q.QueryRow(ctx, `
		SELECT id::text, password_hash, disabled FROM ipam.users
		WHERE provider = 'local' AND NOT is_service_account AND lower(email) = lower($1)`, email).Scan(&id, &h, &disabled)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", "", false, nil
	}
	if h != nil {
		hash = *h
	}
	return id, hash, disabled, mapErr(err)
}

// FindFederatedUser looks up a federated user by subject, then falls back to
// a pre-provisioned (not yet linked) user with the same email.
func (r *Repo) FindFederatedUser(ctx context.Context, provider, subject, email string) (*domain.User, bool, error) {
	u, err := scanUser(r.q.QueryRow(ctx, userSelect+` WHERE u.provider = $1 AND u.external_subject = $2`, provider, subject))
	if err == nil {
		return u, true, nil
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return nil, false, mapErr(err)
	}
	u, err = scanUser(r.q.QueryRow(ctx, userSelect+`
		WHERE u.provider = $1 AND u.external_subject IS NULL AND lower(u.email) = lower($2)`, provider, email))
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, false, nil
	}
	return u, false, mapErr(err)
}

func (r *Repo) CreateUser(ctx context.Context, u *domain.User, passwordHash *string) (string, error) {
	return insertID(ctx, r.q, `
		INSERT INTO ipam.users (provider, email, display_name, external_subject, password_hash, is_super_admin, disabled, is_service_account)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8) RETURNING id::text`,
		u.Provider, u.Email, u.DisplayName, u.ExternalSubject, passwordHash, u.IsSuperAdmin, u.Disabled, u.IsServiceAccount)
}

func (r *Repo) UpdateUser(ctx context.Context, u *domain.User) error {
	_, err := r.q.Exec(ctx, `
		UPDATE ipam.users SET email = $2, display_name = $3, is_super_admin = $4, disabled = $5, external_subject = $6
		WHERE id = $1::uuid`, u.ID, u.Email, u.DisplayName, u.IsSuperAdmin, u.Disabled, u.ExternalSubject)
	return mapErr(err)
}

// SetPassword stores a new password hash; reset links and invitations mailed before stop working.
func (r *Repo) SetPassword(ctx context.Context, userID, hash string) error {
	if _, err := r.q.Exec(ctx, `UPDATE ipam.users SET password_hash = $2, invite_expires_at = NULL WHERE id = $1::uuid`, userID, hash); err != nil {
		return mapErr(err)
	}
	_, err := r.q.Exec(ctx, `DELETE FROM ipam.password_resets WHERE user_id = $1::uuid`, userID)
	return mapErr(err)
}

// StartInvite marks a user without a password as invited; links mailed before stop working.
func (r *Repo) StartInvite(ctx context.Context, userID string, expires time.Time) error {
	if _, err := r.q.Exec(ctx, `UPDATE ipam.users SET invite_expires_at = $2 WHERE id = $1::uuid`, userID, expires); err != nil {
		return mapErr(err)
	}
	_, err := r.q.Exec(ctx, `DELETE FROM ipam.password_resets WHERE user_id = $1::uuid`, userID)
	return mapErr(err)
}

func (r *Repo) CreatePasswordReset(ctx context.Context, hash []byte, userID, email string, expires time.Time) error {
	_, err := r.q.Exec(ctx, `INSERT INTO ipam.password_resets (token_hash, user_id, email, expires_at) VALUES ($1, $2::uuid, $3, $4)`,
		hash, userID, email, expires)
	return mapErr(err)
}

// TakePasswordReset consumes a reset token and returns its user, or "" when it
// is unknown or expired, or the account was disabled or got another email since.
// invited: the user has an open invitation, so this is their first password.
func (r *Repo) TakePasswordReset(ctx context.Context, hash []byte) (userID, email string, invited bool, err error) {
	err = r.q.QueryRow(ctx, `
		DELETE FROM ipam.password_resets p USING ipam.users u
		WHERE p.token_hash = $1 AND p.expires_at > now() AND u.id = p.user_id AND u.email = p.email
		  AND u.provider = 'local' AND NOT u.disabled
		RETURNING u.id::text, u.email, u.invite_expires_at IS NOT NULL`, hash).Scan(&userID, &email, &invited)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", "", false, nil
	}
	return userID, email, invited, mapErr(err)
}

func (r *Repo) TouchLogin(ctx context.Context, userID string) error {
	_, err := r.q.Exec(ctx, `UPDATE ipam.users SET last_login_at = now() WHERE id = $1::uuid`, userID)
	return mapErr(err)
}

func (r *Repo) DeleteUser(ctx context.Context, id string) error {
	tag, err := r.q.Exec(ctx, `DELETE FROM ipam.users WHERE id = $1::uuid`, id)
	if err != nil {
		return mapErr(err)
	}
	if tag.RowsAffected() == 0 {
		return domain.Errorf(domain.CodeNotFound, "user %q not found", id)
	}
	return nil
}

func (r *Repo) ActiveSuperAdmins(ctx context.Context) (int, error) {
	var n int
	err := r.q.QueryRow(ctx, `SELECT count(*) FROM ipam.users WHERE is_super_admin AND NOT disabled`).Scan(&n)
	return n, mapErr(err)
}

func (r *Repo) fillUserGroups(ctx context.Context, users []*domain.User) error {
	if len(users) == 0 {
		return nil
	}
	byID := map[string]*domain.User{}
	ids := make([]string, len(users))
	for i, u := range users {
		ids[i], byID[u.ID] = u.ID, u
	}
	rows, err := r.q.Query(ctx, `
		SELECT m.user_id::text, g.id::text, g.name::text, m.source
		FROM ipam.group_members m JOIN ipam.groups g ON g.id = m.group_id
		WHERE m.user_id = ANY($1::text[]::uuid[]) ORDER BY g.name`, ids)
	if err != nil {
		return mapErr(err)
	}
	defer rows.Close()
	for rows.Next() {
		var uid string
		var g domain.GroupRef
		if err := rows.Scan(&uid, &g.ID, &g.Name, &g.Source); err != nil {
			return mapErr(err)
		}
		byID[uid].Groups = append(byID[uid].Groups, g)
	}
	return mapErr(rows.Err())
}

// GroupIDsForUser returns every group the user belongs to, from any source.
func (r *Repo) GroupIDsForUser(ctx context.Context, userID string) ([]string, error) {
	rows, err := r.q.Query(ctx, `SELECT DISTINCT group_id::text FROM ipam.group_members WHERE user_id = $1::uuid`, userID)
	if err != nil {
		return nil, mapErr(err)
	}
	ids, err := pgx.CollectRows(rows, pgx.RowTo[string])
	return ids, mapErr(err)
}

// ─── Groups ─────────────────────────────────────────────────────────────────

const groupSelect = `
	SELECT g.id::text, g.name::text, g.display_name, g.description, g.revision, g.created_at, g.updated_at
	FROM ipam.groups g`

func scanGroup(row pgx.Row) (*domain.Group, error) {
	var g domain.Group
	err := row.Scan(&g.ID, &g.Name, &g.DisplayName, &g.Description, &g.Revision, &g.CreatedAt, &g.UpdatedAt)
	g.Members, g.Mappings = []domain.GroupMember{}, []domain.GroupMapping{}
	return &g, err
}

func (r *Repo) ListGroups(ctx context.Context) ([]*domain.Group, error) {
	rows, err := r.q.Query(ctx, groupSelect+` ORDER BY g.name`)
	groups, err := collect(rows, err, scanGroup)
	if err != nil {
		return nil, err
	}
	return groups, r.fillGroups(ctx, groups)
}

func (r *Repo) GetGroup(ctx context.Context, id string, forUpdate bool) (*domain.Group, error) {
	if forUpdate {
		if err := r.lockByID(ctx, "ipam.groups", "id", id, "group"); err != nil {
			return nil, err
		}
	}
	g, err := getOne(r.q.QueryRow(ctx, groupSelect+` WHERE g.id = $1::uuid`, id), scanGroup, "group", id)
	if err != nil {
		return nil, err
	}
	return g, r.fillGroups(ctx, []*domain.Group{g})
}

func (r *Repo) fillGroups(ctx context.Context, groups []*domain.Group) error {
	if len(groups) == 0 {
		return nil
	}
	byID := map[string]*domain.Group{}
	ids := make([]string, len(groups))
	for i, g := range groups {
		ids[i], byID[g.ID] = g.ID, g
	}
	rows, err := r.q.Query(ctx, `
		SELECT m.group_id::text, u.id::text, u.email, u.display_name, m.source
		FROM ipam.group_members m JOIN ipam.users u ON u.id = m.user_id
		WHERE m.group_id = ANY($1::text[]::uuid[]) ORDER BY lower(u.email)`, ids)
	if err != nil {
		return mapErr(err)
	}
	for rows.Next() {
		var gid string
		var m domain.GroupMember
		if err := rows.Scan(&gid, &m.UserID, &m.Email, &m.DisplayName, &m.Source); err != nil {
			rows.Close()
			return mapErr(err)
		}
		byID[gid].Members = append(byID[gid].Members, m)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return mapErr(err)
	}
	rows, err = r.q.Query(ctx, `
		SELECT group_id::text, provider::text, external_group FROM ipam.group_mappings
		WHERE group_id = ANY($1::text[]::uuid[]) ORDER BY provider, external_group`, ids)
	if err != nil {
		return mapErr(err)
	}
	defer rows.Close()
	for rows.Next() {
		var gid string
		var m domain.GroupMapping
		if err := rows.Scan(&gid, &m.Provider, &m.ExternalGroup); err != nil {
			return mapErr(err)
		}
		byID[gid].Mappings = append(byID[gid].Mappings, m)
	}
	return mapErr(rows.Err())
}

func (r *Repo) CreateGroup(ctx context.Context, g *domain.Group) (string, error) {
	return insertID(ctx, r.q, `INSERT INTO ipam.groups (name, display_name, description) VALUES ($1, $2, $3) RETURNING id::text`,
		g.Name, g.DisplayName, g.Description)
}

func (r *Repo) UpdateGroup(ctx context.Context, g *domain.Group) error {
	_, err := r.q.Exec(ctx, `UPDATE ipam.groups SET name = $2, display_name = $3, description = $4 WHERE id = $1::uuid`,
		g.ID, g.Name, g.DisplayName, g.Description)
	return mapErr(err)
}

func (r *Repo) DeleteGroup(ctx context.Context, id string) error {
	tag, err := r.q.Exec(ctx, `DELETE FROM ipam.groups WHERE id = $1::uuid`, id)
	if err != nil {
		return mapErr(err)
	}
	if tag.RowsAffected() == 0 {
		return domain.Errorf(domain.CodeNotFound, "group %q not found", id)
	}
	return nil
}

// SetManualMembers replaces the manually managed members of a group.
func (r *Repo) SetManualMembers(ctx context.Context, groupID string, userIDs []string) error {
	if _, err := r.q.Exec(ctx, `DELETE FROM ipam.group_members WHERE group_id = $1::uuid AND source = 'manual'`, groupID); err != nil {
		return mapErr(err)
	}
	_, err := r.q.Exec(ctx, `
		INSERT INTO ipam.group_members (group_id, user_id, source)
		SELECT $1::uuid, u::uuid, 'manual' FROM unnest($2::text[]) AS u ON CONFLICT DO NOTHING`, groupID, userIDs)
	return mapErr(err)
}

func (r *Repo) SetMappings(ctx context.Context, groupID string, mappings []domain.GroupMapping) error {
	if _, err := r.q.Exec(ctx, `DELETE FROM ipam.group_mappings WHERE group_id = $1::uuid`, groupID); err != nil {
		return mapErr(err)
	}
	for _, m := range mappings {
		if _, err := r.q.Exec(ctx, `
			INSERT INTO ipam.group_mappings (group_id, provider, external_group) VALUES ($1::uuid, $2, $3)
			ON CONFLICT DO NOTHING`, groupID, m.Provider, m.ExternalGroup); err != nil {
			return mapErr(err)
		}
	}
	return nil
}

// SyncIdPMemberships makes the user's memberships sourced from provider match
// the groups mapped from the IdP claim values seen at sign-in.
func (r *Repo) SyncIdPMemberships(ctx context.Context, userID, provider string, externalGroups []string) error {
	if _, err := r.q.Exec(ctx, `DELETE FROM ipam.group_members WHERE user_id = $1::uuid AND source = $2`, userID, provider); err != nil {
		return mapErr(err)
	}
	_, err := r.q.Exec(ctx, `
		INSERT INTO ipam.group_members (group_id, user_id, source)
		SELECT DISTINCT m.group_id, $1::uuid, $2 FROM ipam.group_mappings m
		WHERE m.provider = $2 AND m.external_group = ANY($3::text[])
		ON CONFLICT DO NOTHING`, userID, provider, externalGroups)
	return mapErr(err)
}

// ─── Roles ──────────────────────────────────────────────────────────────────

func (r *Repo) GetRole(ctx context.Context, id string) (*domain.Role, error) {
	var x domain.Role
	err := r.q.QueryRow(ctx, `SELECT id, title, description, permissions, builtin FROM ipam.roles WHERE id = $1`, id).
		Scan(&x.ID, &x.Title, &x.Description, &x.Permissions, &x.Builtin)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, domain.Errorf(domain.CodeNotFound, "role %q not found", id)
	}
	return &x, mapErr(err)
}

func (r *Repo) CreateRole(ctx context.Context, x *domain.Role) error {
	_, err := r.q.Exec(ctx, `INSERT INTO ipam.roles (id, title, description, permissions) VALUES ($1, $2, $3, $4)`,
		x.ID, x.Title, x.Description, x.Permissions)
	return mapErr(err)
}

func (r *Repo) UpdateRole(ctx context.Context, x *domain.Role) error {
	_, err := r.q.Exec(ctx, `UPDATE ipam.roles SET title = $2, description = $3, permissions = $4 WHERE id = $1`,
		x.ID, x.Title, x.Description, x.Permissions)
	return mapErr(err)
}

func (r *Repo) DeleteRole(ctx context.Context, id string) error {
	_, err := r.q.Exec(ctx, `DELETE FROM ipam.roles WHERE id = $1`, id)
	return mapErr(err)
}

// RoleBindingCount is the number of bindings that use a role.
func (r *Repo) RoleBindingCount(ctx context.Context, id string) (int, error) {
	var n int
	err := r.q.QueryRow(ctx, `SELECT count(*) FROM ipam.iam_bindings WHERE role = $1`, id).Scan(&n)
	return n, mapErr(err)
}

func (r *Repo) ListRoles(ctx context.Context) ([]*domain.Role, error) {
	rows, err := r.q.Query(ctx, `SELECT id, title, description, permissions, builtin FROM ipam.roles ORDER BY builtin DESC, cardinality(permissions), id`)
	return collect(rows, err, func(row pgx.Row) (*domain.Role, error) {
		var x domain.Role
		err := row.Scan(&x.ID, &x.Title, &x.Description, &x.Permissions, &x.Builtin)
		return &x, err
	})
}

// ─── Bindings and paths ─────────────────────────────────────────────────────

// AccessRow is one binding that applies to a principal, with the bound
// resource's level, id, path and the role's permissions.
type AccessRow struct {
	Level       domain.Level
	ID          string
	Path        domain.NodePath
	Permissions []string
}

func (r *Repo) BindingsForPrincipal(ctx context.Context, userID string, groupIDs []string) ([]AccessRow, error) {
	rows, err := r.q.Query(ctx, `
		SELECT CASE WHEN b.org_id IS NOT NULL THEN 'org' WHEN b.block_id IS NOT NULL THEN 'block'
		            WHEN b.stage_id IS NOT NULL THEN 'stage' WHEN b.subnetwork_id IS NOT NULL THEN 'subnetwork'
		            ELSE 'root' END,
		       coalesce(b.org_id, b.block_id, b.stage_id, b.subnetwork_id)::text,
		       np.org_id::text, np.block_id::text, np.stage_id::text, np.subnetwork_id::text,
		       r.permissions
		FROM ipam.iam_bindings b
		JOIN ipam.roles r ON r.id = b.role
		LEFT JOIN ipam.node_paths np ON np.node_id = coalesce(b.org_id, b.block_id, b.stage_id, b.subnetwork_id)
		WHERE b.user_id = $1::uuid OR b.group_id = ANY($2::text[]::uuid[])`, userID, groupIDs)
	if err != nil {
		return nil, mapErr(err)
	}
	defer rows.Close()
	var out []AccessRow
	for rows.Next() {
		var a AccessRow
		var level string
		var id, org, block, stage, subnet *string
		if err := rows.Scan(&level, &id, &org, &block, &stage, &subnet, &a.Permissions); err != nil {
			return nil, mapErr(err)
		}
		a.Level = domain.Level(level)
		a.ID = deref(id)
		a.Path = domain.NodePath{Org: deref(org), Block: deref(block), Stage: deref(stage), Subnetwork: deref(subnet)}
		out = append(out, a)
	}
	return out, mapErr(rows.Err())
}

// PathOf returns a node's path; NOT_FOUND if it does not exist.
func (r *Repo) PathOf(ctx context.Context, level domain.Level, id string) (domain.NodePath, error) {
	if level == domain.LevelRoot {
		return domain.NodePath{}, nil
	}
	var org, block, stage, subnet *string
	err := r.q.QueryRow(ctx, `
		SELECT org_id::text, block_id::text, stage_id::text, subnetwork_id::text
		FROM ipam.node_paths WHERE kind = $1 AND node_id = $2::uuid`, string(level), id).Scan(&org, &block, &stage, &subnet)
	if errors.Is(err, pgx.ErrNoRows) {
		return domain.NodePath{}, domain.NotFound(level, id)
	}
	return domain.NodePath{Org: deref(org), Block: deref(block), Stage: deref(stage), Subnetwork: deref(subnet)}, mapErr(err)
}

// ResourceName returns the display name of a bindable resource.
func (r *Repo) ResourceName(ctx context.Context, level domain.Level, id string) (string, error) {
	if level == domain.LevelRoot {
		return "root", nil
	}
	m := levels[level]
	var name string
	err := r.q.QueryRow(ctx, `SELECT `+m.nameExpr+` FROM `+m.table+` WHERE id = $1::uuid`, id).Scan(&name)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", domain.NotFound(level, id)
	}
	return name, mapErr(err)
}

// BindingRow is one stored binding with display data for its member.
type BindingRow struct {
	Level  domain.Level
	ID     string
	Role   string
	Member domain.Member
}

const bindingCols = `
	SELECT CASE WHEN b.org_id IS NOT NULL THEN 'org' WHEN b.block_id IS NOT NULL THEN 'block'
	            WHEN b.stage_id IS NOT NULL THEN 'stage' WHEN b.subnetwork_id IS NOT NULL THEN 'subnetwork'
	            ELSE 'root' END,
	       coalesce(b.org_id, b.block_id, b.stage_id, b.subnetwork_id)::text, b.role,
	       CASE WHEN u.is_service_account THEN 'serviceAccount' WHEN b.user_id IS NOT NULL THEN 'user' ELSE 'group' END,
	       coalesce(b.user_id, b.group_id)::text,
	       coalesce(u.email, g.name::text)
	FROM ipam.iam_bindings b
	LEFT JOIN ipam.users u ON u.id = b.user_id
	LEFT JOIN ipam.groups g ON g.id = b.group_id`

// BindingsOnPath returns the bindings on the root and on every node of path.
func (r *Repo) BindingsOnPath(ctx context.Context, p domain.NodePath) ([]BindingRow, error) {
	rows, err := r.q.Query(ctx, bindingCols+`
		WHERE num_nonnulls(b.org_id, b.block_id, b.stage_id, b.subnetwork_id) = 0
		   OR b.org_id::text = $1 OR b.block_id::text = $2 OR b.stage_id::text = $3 OR b.subnetwork_id::text = $4
		ORDER BY b.role, 6`, p.Org, p.Block, p.Stage, p.Subnetwork)
	if err != nil {
		return nil, mapErr(err)
	}
	defer rows.Close()
	var out []BindingRow
	for rows.Next() {
		var b BindingRow
		var level string
		var id *string
		if err := rows.Scan(&level, &id, &b.Role, &b.Member.Type, &b.Member.ID, &b.Member.Display); err != nil {
			return nil, mapErr(err)
		}
		b.Level, b.ID = domain.Level(level), deref(id)
		out = append(out, b)
	}
	return out, mapErr(rows.Err())
}

var anchorCol = map[domain.Level]string{
	domain.LevelOrg: "org_id", domain.LevelBlock: "block_id", domain.LevelStage: "stage_id", domain.LevelSubnetwork: "subnetwork_id",
}

// ReplaceBindings sets the direct bindings of one resource. Only the
// difference is written, so the audit log shows real grants and revocations.
func (r *Repo) ReplaceBindings(ctx context.Context, level domain.Level, id string, bindings []domain.Binding) error {
	where, args := `num_nonnulls(org_id, block_id, stage_id, subnetwork_id) = 0`, []any{}
	if level != domain.LevelRoot {
		where, args = anchorCol[level]+` = $1::uuid`, []any{id}
	}
	type key struct{ role, typ, id string }
	want := map[key]bool{}
	for _, b := range bindings {
		for _, m := range b.Members {
			if m.Type == "serviceAccount" { // stored as a user binding
				m.Type = "user"
			}
			want[key{b.Role, m.Type, m.ID}] = true
		}
	}
	rows, err := r.q.Query(ctx, `
		SELECT id::text, role, CASE WHEN user_id IS NOT NULL THEN 'user' ELSE 'group' END, coalesce(user_id, group_id)::text
		FROM ipam.iam_bindings WHERE `+where, args...)
	if err != nil {
		return mapErr(err)
	}
	have := map[key]string{}
	for rows.Next() {
		var bid string
		var k key
		if err := rows.Scan(&bid, &k.role, &k.typ, &k.id); err != nil {
			rows.Close()
			return mapErr(err)
		}
		have[k] = bid
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return mapErr(err)
	}
	for k, bid := range have {
		if !want[k] {
			if _, err := r.q.Exec(ctx, `DELETE FROM ipam.iam_bindings WHERE id = $1::uuid`, bid); err != nil {
				return mapErr(err)
			}
		}
	}
	for k := range want {
		if _, ok := have[k]; ok {
			continue
		}
		col := "user_id"
		if k.typ == "group" {
			col = "group_id"
		}
		var err error
		if level == domain.LevelRoot {
			_, err = r.q.Exec(ctx, `INSERT INTO ipam.iam_bindings (role, `+col+`) VALUES ($1, $2::uuid)`, k.role, k.id)
		} else {
			_, err = r.q.Exec(ctx, `INSERT INTO ipam.iam_bindings (`+anchorCol[level]+`, role, `+col+`) VALUES ($1::uuid, $2, $3::uuid)`, id, k.role, k.id)
		}
		if err != nil {
			return mapErr(err)
		}
	}
	return nil
}

// LockPolicy serialises concurrent setPolicy calls on one resource.
func (r *Repo) LockPolicy(ctx context.Context, level domain.Level, id string) error {
	_, err := r.q.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext('ipam.policy/' || $1 || '/' || $2))`, string(level), id)
	return mapErr(err)
}

// ─── Sessions and tokens ────────────────────────────────────────────────────

type SessionRow struct {
	ID        string
	UserID    string
	Kind      string
	ExpiresAt time.Time
	LastUsed  *time.Time
}

// CreateSession stores a session or API token; createdBy is the session that
// created the token, or "".
func (r *Repo) CreateSession(ctx context.Context, userID, kind string, name *string, createdBy string, hash []byte, expires time.Time) (string, error) {
	return insertID(ctx, r.q, `
		INSERT INTO ipam.sessions (token_hash, user_id, kind, name, expires_at, created_by) VALUES ($1, $2::uuid, $3, $4, $5, nullif($6, '')::uuid)
		RETURNING id::text`, hash, userID, kind, name, expires, createdBy)
}

// SessionByHash returns a live (unexpired, unrevoked) session or nil.
func (r *Repo) SessionByHash(ctx context.Context, hash []byte) (*SessionRow, error) {
	var s SessionRow
	err := r.q.QueryRow(ctx, `
		SELECT id::text, user_id::text, kind, expires_at, last_used_at FROM ipam.sessions
		WHERE token_hash = $1 AND revoked_at IS NULL AND expires_at > now()`, hash).
		Scan(&s.ID, &s.UserID, &s.Kind, &s.ExpiresAt, &s.LastUsed)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	return &s, mapErr(err)
}

func (r *Repo) TouchSession(ctx context.Context, id string) error {
	_, err := r.q.Exec(ctx, `UPDATE ipam.sessions SET last_used_at = now() WHERE id = $1::uuid`, id)
	return mapErr(err)
}

func (r *Repo) RevokeSession(ctx context.Context, id string) error {
	_, err := r.q.Exec(ctx, `UPDATE ipam.sessions SET revoked_at = now() WHERE id = $1::uuid AND revoked_at IS NULL`, id)
	return mapErr(err)
}

// RevokeOtherSessions ends a user's browser sessions except keepID; API tokens stay.
func (r *Repo) RevokeOtherSessions(ctx context.Context, userID, keepID string) error {
	_, err := r.q.Exec(ctx, `UPDATE ipam.sessions SET revoked_at = now()
		WHERE user_id = $1::uuid AND id <> $2::uuid AND kind = 'session' AND revoked_at IS NULL`, userID, keepID)
	return mapErr(err)
}

// RevokeUserSessions ends every session and token of a user (on disable or delete).
func (r *Repo) RevokeUserSessions(ctx context.Context, userID string) error {
	_, err := r.q.Exec(ctx, `UPDATE ipam.sessions SET revoked_at = now() WHERE user_id = $1::uuid AND revoked_at IS NULL`, userID)
	return mapErr(err)
}

// ListTokens returns a user's live API tokens; a scope (a session id) limits them
// to that token itself and those the session created.
func (r *Repo) ListTokens(ctx context.Context, userID, scope string) ([]*domain.APIToken, error) {
	rows, err := r.q.Query(ctx, `
		SELECT id::text, coalesce(name, ''), created_at, expires_at, last_used_at FROM ipam.sessions
		WHERE user_id = $1::uuid AND kind = 'api_token' AND revoked_at IS NULL AND expires_at > now()
		  AND ($2 = '' OR id = nullif($2, '')::uuid OR created_by = nullif($2, '')::uuid)
		ORDER BY created_at DESC`, userID, scope)
	return collect(rows, err, func(row pgx.Row) (*domain.APIToken, error) {
		var t domain.APIToken
		err := row.Scan(&t.ID, &t.Name, &t.CreatedAt, &t.ExpiresAt, &t.LastUsedAt)
		return &t, err
	})
}

func (r *Repo) RevokeToken(ctx context.Context, userID, id, scope string) error {
	tag, err := r.q.Exec(ctx, `
		UPDATE ipam.sessions SET revoked_at = now()
		WHERE id = $1::uuid AND user_id = $2::uuid AND kind = 'api_token' AND revoked_at IS NULL
		  AND ($3 = '' OR id = nullif($3, '')::uuid OR created_by = nullif($3, '')::uuid)`, id, userID, scope)
	if err != nil {
		return mapErr(err)
	}
	if tag.RowsAffected() == 0 {
		return domain.Errorf(domain.CodeNotFound, "token %q not found", id)
	}
	return nil
}

// PurgeExpired removes dead sessions and stale OIDC states.
func (r *Repo) PurgeExpired(ctx context.Context) error {
	if _, err := r.q.Exec(ctx, `DELETE FROM ipam.sessions WHERE expires_at < now() - interval '7 days' OR revoked_at < now() - interval '7 days'`); err != nil {
		return mapErr(err)
	}
	if _, err := r.q.Exec(ctx, `DELETE FROM ipam.login_failures WHERE failed_at < now() - interval '1 hour'`); err != nil {
		return mapErr(err)
	}
	if _, err := r.q.Exec(ctx, `DELETE FROM ipam.oidc_states WHERE created_at < now() - interval '15 minutes'`); err != nil {
		return mapErr(err)
	}
	if _, err := r.q.Exec(ctx, `DELETE FROM ipam.password_resets WHERE expires_at < now()`); err != nil {
		return mapErr(err)
	}
	_, err := r.q.Exec(ctx, `DELETE FROM ipam.mfa_challenges WHERE expires_at < now()`)
	return mapErr(err)
}

// ─── Login throttling ───────────────────────────────────────────────────────

// ReserveLoginAttempt records an attempt for key unless it already has max
// inside window; then it returns false and when the oldest one drops out.
// Call it inside a transaction: the advisory lock serialises parallel
// attempts on one key, so the limit cannot be passed by racing requests.
func (r *Repo) ReserveLoginAttempt(ctx context.Context, key []byte, window time.Duration, max int) (bool, time.Time, error) {
	if _, err := r.q.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtextextended(encode($1, 'hex'), 0))`, key); err != nil {
		return false, time.Time{}, mapErr(err)
	}
	var n int
	var oldest *time.Time
	if err := r.q.QueryRow(ctx, `SELECT count(*), min(failed_at) FROM ipam.login_failures
		WHERE key = $1 AND failed_at > now() - $2::interval`, key, window).Scan(&n, &oldest); err != nil {
		return false, time.Time{}, mapErr(err)
	}
	if n >= max {
		return false, *oldest, nil
	}
	_, err := r.q.Exec(ctx, `INSERT INTO ipam.login_failures (key) VALUES ($1)`, key)
	return true, time.Time{}, mapErr(err)
}

func (r *Repo) ClearLoginFailures(ctx context.Context, key []byte) error {
	_, err := r.q.Exec(ctx, `DELETE FROM ipam.login_failures WHERE key = $1`, key)
	return mapErr(err)
}

// ─── OIDC states ────────────────────────────────────────────────────────────

// PutOIDCState stores a pending sign-in unless max live (under 10 minutes old) are already waiting.
func (r *Repo) PutOIDCState(ctx context.Context, state, provider, nonce, verifier, redirect string, max int) error {
	tag, err := r.q.Exec(ctx, `
		INSERT INTO ipam.oidc_states (state, provider, nonce, code_verifier, redirect_to)
		SELECT $1, $2, $3, $4, $5 WHERE (SELECT count(*) FROM ipam.oidc_states WHERE created_at > now() - interval '10 minutes') < $6`,
		state, provider, nonce, verifier, redirect, max)
	if err == nil && tag.RowsAffected() == 0 {
		return domain.Errorf(domain.CodeTooManyRequests, "too many sign-ins in progress; try again shortly")
	}
	return mapErr(err)
}

// TakeOIDCState consumes a state (single use) if it is fresh and matches provider.
func (r *Repo) TakeOIDCState(ctx context.Context, state, provider string) (nonce, verifier, redirect string, ok bool, err error) {
	err = r.q.QueryRow(ctx, `
		DELETE FROM ipam.oidc_states WHERE state = $1 AND provider = $2 AND created_at > now() - interval '10 minutes'
		RETURNING nonce, code_verifier, redirect_to`, state, provider).Scan(&nonce, &verifier, &redirect)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", "", "", false, nil
	}
	return nonce, verifier, redirect, err == nil, mapErr(err)
}

// ─── Helpers ────────────────────────────────────────────────────────────────

func (r *Repo) lockByID(ctx context.Context, table, col, id, what string) error {
	var one int
	cast := ""
	if col == "id" && table != "ipam.identity_providers" {
		cast = "::uuid"
	}
	err := r.q.QueryRow(ctx, `SELECT 1 FROM `+table+` WHERE `+col+` = $1`+cast+` FOR UPDATE`, id).Scan(&one)
	if errors.Is(err, pgx.ErrNoRows) {
		return domain.Errorf(domain.CodeNotFound, "%s %q not found", what, id)
	}
	return mapErr(err)
}

func deref(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}

// GetDashboard returns a user's saved dashboard layout as JSON, or nil when none is saved.
func (r *Repo) GetDashboard(ctx context.Context, userID string) ([]byte, error) {
	var layout []byte
	err := r.q.QueryRow(ctx, `SELECT layout::text FROM ipam.user_dashboards WHERE user_id = $1::uuid`, userID).Scan(&layout)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	return layout, mapErr(err)
}

// SetDashboard saves a user's layout; a nil layout deletes it (back to the default).
func (r *Repo) SetDashboard(ctx context.Context, userID string, layout []byte) error {
	var err error
	if layout == nil {
		_, err = r.q.Exec(ctx, `DELETE FROM ipam.user_dashboards WHERE user_id = $1::uuid`, userID)
	} else {
		_, err = r.q.Exec(ctx, `INSERT INTO ipam.user_dashboards (user_id, layout) VALUES ($1::uuid, $2::text::jsonb)
			ON CONFLICT (user_id) DO UPDATE SET layout = EXCLUDED.layout, updated_at = now()`, userID, string(layout))
	}
	return mapErr(err)
}
