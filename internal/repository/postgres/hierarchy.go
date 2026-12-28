package postgres

import (
	"context"
	"errors"
	"math/big"
	"net/netip"
	"strconv"
	"strings"

	"github.com/jackc/pgx/v5"

	"github.com/Nevana/cloudipam/internal/cidr"
	"github.com/Nevana/cloudipam/internal/domain"
)

// scopeArgs turns the page's Scope into the arguments of the visibility
// clause `($n OR id = ANY($m::uuid[]))`.
func scopeArgs(p domain.PageRequest) (bool, []string) {
	if p.Scope == nil || p.Scope.All {
		return true, []string{}
	}
	return false, append([]string{}, p.Scope.IDs...)
}

// filterCols says which columns of a list's table a ListFilter may use.
type filterCols struct{ cidr, region, stageType bool }

// filterSQL returns the ` AND …` clauses for f on the table aliased a and
// appends their arguments to *args. Only the filters that are set add a clause,
// so the GIN index on labels serves the `@>` and `?&` forms.
func filterSQL(f domain.ListFilter, a string, cols filterCols, args *[]any) string {
	var sb strings.Builder
	arg := func(v any) string {
		*args = append(*args, v)
		return "$" + strconv.Itoa(len(*args))
	}
	if len(f.Labels.Equals) > 0 {
		sb.WriteString(" AND " + a + ".labels @> " + arg(f.Labels.EqualsJSON()) + "::jsonb")
	}
	if len(f.Labels.Exists) > 0 {
		sb.WriteString(" AND " + a + ".labels ?& " + arg(f.Labels.Exists) + "::text[]")
	}
	if len(f.Labels.Not) > 0 {
		sb.WriteString(" AND NOT (" + a + ".labels @> ANY(" + arg(f.Labels.Not) + "::text[]::jsonb[]))")
	}
	if f.Family != 0 && cols.cidr {
		sb.WriteString(" AND family(" + a + ".cidr) = " + arg(f.Family))
	}
	if f.Region != "" && cols.region {
		sb.WriteString(" AND " + a + ".region = " + arg(f.Region))
	}
	if f.StageType != "" && cols.stageType {
		sb.WriteString(" AND " + a + ".stage_type::text = " + arg(f.StageType))
	}
	return sb.String()
}

// limitArg appends the page limit (plus one, to detect a next page) as the last argument.
func limitArg(args *[]any, limit int) string {
	*args = append(*args, limit+1)
	return "$" + strconv.Itoa(len(*args))
}

// getOne scans a single row and turns "no rows" into NOT_FOUND for level.
func getOne[T any](row pgx.Row, scan func(pgx.Row) (*T, error), level domain.Level, id string) (*T, error) {
	v, err := scan(row)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, domain.NotFound(level, id)
	}
	return v, mapErr(err)
}

func insertID(ctx context.Context, q querier, sql string, args ...any) (string, error) {
	var id string
	err := q.QueryRow(ctx, sql, args...).Scan(&id)
	return id, mapErr(err)
}

// ─── Orgs ───────────────────────────────────────────────────────────────────

const orgSelect = `
	SELECT o.id::text, o.name::text, o.display_name, o.description, o.hyperscaler::text, o.labels::jsonb,
	       o.revision, o.created_at, o.updated_at, o.deletion_protection,
	       coalesce(v4.child_count, 0) + coalesce(v6.child_count, 0),
	       v4.total::text, v4.allocated::text, v6.total::text, v6.allocated::text
	FROM ipam.orgs o
	LEFT JOIN ipam.org_capacity_by_family v4 ON v4.org_id = o.id AND v4.family = 4
	LEFT JOIN ipam.org_capacity_by_family v6 ON v6.org_id = o.id AND v6.family = 6`

func scanOrg(row pgx.Row) (*domain.Org, error) {
	var o domain.Org
	var t4, a4, t6, a6 *string
	if err := row.Scan(&o.ID, &o.Name, &o.DisplayName, &o.Description, &o.Hyperscaler, &o.Labels,
		&o.Revision, &o.CreatedAt, &o.UpdatedAt, &o.DeletionProtection, &o.BlockCount, &t4, &a4, &t6, &a6); err != nil {
		return nil, err
	}
	o.CapacityByFamily = &domain.FamilyCapacity{IPv4: familyCapacity("ipv4", t4, a4), IPv6: familyCapacity("ipv6", t6, a6)}
	return &o, nil
}

// familyCapacity is nil when the org has no block of that family.
func familyCapacity(family string, total, alloc *string) *domain.Capacity {
	if total == nil {
		return nil
	}
	c := domain.CapacityForFamily(family, bigOf(*total), bigOf(*alloc))
	return &c
}

func (r *Repo) ListOrgs(ctx context.Context, p domain.PageRequest, hyperscaler string) (domain.Page[*domain.Org], error) {
	after, err := decodeCursor(p.Cursor)
	if err != nil {
		return domain.Page[*domain.Org]{}, err
	}
	all, ids := scopeArgs(p)
	args := []any{after, nilIfEmpty(p.Query), nilIfEmpty(hyperscaler), all, ids}
	rows, err := r.q.Query(ctx, orgSelect+`
		WHERE o.name::text > $1
		  AND ($2::text IS NULL OR o.name::text ILIKE '%' || $2 || '%' OR o.display_name ILIKE '%' || $2 || '%')
		  AND ($3::text IS NULL OR o.hyperscaler::text = $3)
		  AND ($4 OR o.id = ANY($5::uuid[]))`+filterSQL(p.Filter, "o", filterCols{}, &args)+`
		ORDER BY o.name LIMIT `+limitArg(&args, p.Limit), args...)
	items, err := collect(rows, err, scanOrg)
	if err != nil {
		return domain.Page[*domain.Org]{}, err
	}
	return paginate(items, p.Limit, func(o *domain.Org) string { return o.Name }), nil
}

func (r *Repo) GetOrg(ctx context.Context, id string) (*domain.Org, error) {
	return getOne(r.q.QueryRow(ctx, orgSelect+` WHERE o.id = $1::uuid`, id), scanOrg, domain.LevelOrg, id)
}

func (r *Repo) CreateOrg(ctx context.Context, o *domain.Org) (string, error) {
	return insertID(ctx, r.q, `
		INSERT INTO ipam.orgs (name, display_name, description, hyperscaler, labels, deletion_protection)
		VALUES ($1, $2, $3, $4, $5::jsonb, $6) RETURNING id::text`,
		o.Name, o.DisplayName, o.Description, o.Hyperscaler, labelsOrEmpty(o.Labels), o.DeletionProtection)
}

func (r *Repo) UpdateOrg(ctx context.Context, o *domain.Org) error {
	_, err := r.q.Exec(ctx, `
		UPDATE ipam.orgs SET name = $2, display_name = $3, description = $4, hyperscaler = $5, labels = $6::jsonb,
		  deletion_protection = $7
		WHERE id = $1::uuid`,
		o.ID, o.Name, o.DisplayName, o.Description, o.Hyperscaler, labelsOrEmpty(o.Labels), o.DeletionProtection)
	return mapErr(err)
}

// ─── Blocks ─────────────────────────────────────────────────────────────────

const blockSelect = `
	SELECT b.id::text, b.org_id::text, b.name::text, b.cidr::text, b.description, b.labels::jsonb,
	       b.revision, b.created_at, b.updated_at, b.deletion_protection
	FROM ipam.ip_blocks b`

func scanBlock(row pgx.Row) (*domain.Block, error) {
	var b domain.Block
	var c string
	if err := row.Scan(&b.ID, &b.OrgID, &b.Name, &c, &b.Description, &b.Labels,
		&b.Revision, &b.CreatedAt, &b.UpdatedAt, &b.DeletionProtection); err != nil {
		return nil, err
	}
	b.CIDR = netip.MustParsePrefix(c)
	return &b, nil
}

func (r *Repo) ListBlocks(ctx context.Context, orgID string, p domain.PageRequest) (domain.Page[*domain.Block], error) {
	after, err := decodeCursor(p.Cursor)
	if err != nil {
		return domain.Page[*domain.Block]{}, err
	}
	name, overlap := queryFilter(p.Query)
	all, ids := scopeArgs(p)
	args := []any{orgID, nilIfEmpty(after), name, overlap, all, ids}
	rows, err := r.q.Query(ctx, blockSelect+`
		WHERE b.org_id = $1::uuid
		  AND ($2::text IS NULL OR b.cidr > $2::cidr)
		  AND ($3::text IS NULL OR b.name::text ILIKE '%' || $3 || '%')
		  AND ($4::cidr IS NULL OR b.cidr && $4::cidr)
		  AND ($5 OR b.id = ANY($6::uuid[]))`+filterSQL(p.Filter, "b", filterCols{cidr: true}, &args)+`
		ORDER BY b.cidr LIMIT `+limitArg(&args, p.Limit), args...)
	items, err := collect(rows, err, scanBlock)
	if err != nil {
		return domain.Page[*domain.Block]{}, err
	}
	if err := r.fillBlockCapacity(ctx, items); err != nil {
		return domain.Page[*domain.Block]{}, err
	}
	return paginate(items, p.Limit, func(b *domain.Block) string { return b.CIDR.String() }), nil
}

func (r *Repo) GetBlock(ctx context.Context, id string) (*domain.Block, error) {
	b, err := getOne(r.q.QueryRow(ctx, blockSelect+` WHERE b.id = $1::uuid`, id), scanBlock, domain.LevelBlock, id)
	if err != nil {
		return nil, err
	}
	return b, r.fillBlockCapacity(ctx, []*domain.Block{b})
}

func (r *Repo) CreateBlock(ctx context.Context, b *domain.Block) (string, error) {
	return insertID(ctx, r.q, `
		INSERT INTO ipam.ip_blocks (org_id, name, cidr, description, labels, deletion_protection)
		VALUES ($1::uuid, $2, $3::cidr, $4, $5::jsonb, $6) RETURNING id::text`,
		b.OrgID, b.Name, b.CIDR.String(), b.Description, labelsOrEmpty(b.Labels), b.DeletionProtection)
}

func (r *Repo) UpdateBlock(ctx context.Context, b *domain.Block) error {
	_, err := r.q.Exec(ctx, `
		UPDATE ipam.ip_blocks SET name = $2, cidr = $3::cidr, description = $4, labels = $5::jsonb,
		  deletion_protection = $6
		WHERE id = $1::uuid`,
		b.ID, b.Name, b.CIDR.String(), b.Description, labelsOrEmpty(b.Labels), b.DeletionProtection)
	return mapErr(err)
}

func (r *Repo) fillBlockCapacity(ctx context.Context, blocks []*domain.Block) error {
	ids := make([]string, len(blocks))
	for i, b := range blocks {
		ids[i] = b.ID
	}
	kids, err := r.Children(ctx, domain.LevelStage, ids)
	if err != nil {
		return err
	}
	fc, err := r.Forecasts(ctx, ids)
	if err != nil {
		return err
	}
	for _, b := range blocks {
		c := domain.NewCapacity(b.CIDR, prefixes(kids[b.ID]))
		c.Forecast = fc[b.ID]
		b.Capacity = &c
	}
	return nil
}

// ─── Stages ─────────────────────────────────────────────────────────────────

const stageSelect = `
	SELECT s.id::text, s.block_id::text, s.name::text, s.stage_type::text, s.cidr::text, s.description, s.labels::jsonb,
	       s.revision, s.created_at, s.updated_at, s.deletion_protection
	FROM ipam.stages s`

func scanStage(row pgx.Row) (*domain.Stage, error) {
	var s domain.Stage
	var c string
	if err := row.Scan(&s.ID, &s.BlockID, &s.Name, &s.StageType, &c, &s.Description, &s.Labels,
		&s.Revision, &s.CreatedAt, &s.UpdatedAt, &s.DeletionProtection); err != nil {
		return nil, err
	}
	s.CIDR = netip.MustParsePrefix(c)
	return &s, nil
}

func (r *Repo) ListStages(ctx context.Context, blockID string, p domain.PageRequest) (domain.Page[*domain.Stage], error) {
	after, err := decodeCursor(p.Cursor)
	if err != nil {
		return domain.Page[*domain.Stage]{}, err
	}
	all, ids := scopeArgs(p)
	args := []any{blockID, nilIfEmpty(after), all, ids}
	rows, err := r.q.Query(ctx, stageSelect+`
		WHERE s.block_id = $1::uuid AND ($2::text IS NULL OR s.cidr > $2::cidr)
		  AND ($3 OR s.id = ANY($4::uuid[]))`+filterSQL(p.Filter, "s", filterCols{cidr: true, stageType: true}, &args)+`
		ORDER BY s.cidr LIMIT `+limitArg(&args, p.Limit), args...)
	items, err := collect(rows, err, scanStage)
	if err != nil {
		return domain.Page[*domain.Stage]{}, err
	}
	if err := r.fillStageCapacity(ctx, items); err != nil {
		return domain.Page[*domain.Stage]{}, err
	}
	return paginate(items, p.Limit, func(s *domain.Stage) string { return s.CIDR.String() }), nil
}

func (r *Repo) GetStage(ctx context.Context, id string) (*domain.Stage, error) {
	s, err := getOne(r.q.QueryRow(ctx, stageSelect+` WHERE s.id = $1::uuid`, id), scanStage, domain.LevelStage, id)
	if err != nil {
		return nil, err
	}
	return s, r.fillStageCapacity(ctx, []*domain.Stage{s})
}

func (r *Repo) CreateStage(ctx context.Context, s *domain.Stage) (string, error) {
	return insertID(ctx, r.q, `
		INSERT INTO ipam.stages (block_id, name, stage_type, cidr, description, labels, deletion_protection)
		VALUES ($1::uuid, $2, $3, $4::cidr, $5, $6::jsonb, $7) RETURNING id::text`,
		s.BlockID, s.Name, s.StageType, s.CIDR.String(), s.Description, labelsOrEmpty(s.Labels), s.DeletionProtection)
}

func (r *Repo) UpdateStage(ctx context.Context, s *domain.Stage) error {
	_, err := r.q.Exec(ctx, `
		UPDATE ipam.stages SET name = $2, stage_type = $3, cidr = $4::cidr, description = $5, labels = $6::jsonb,
		  deletion_protection = $7
		WHERE id = $1::uuid`,
		s.ID, s.Name, s.StageType, s.CIDR.String(), s.Description, labelsOrEmpty(s.Labels), s.DeletionProtection)
	return mapErr(err)
}

// FreeStageName returns base if no stage of the block is called that, else
// the first free base-2, base-3 …. base is shortened so the suffixed name
// still fits a slug (63 characters, no trailing hyphen before the suffix).
func (r *Repo) FreeStageName(ctx context.Context, blockID, base string) (string, error) {
	var name string
	err := r.q.QueryRow(ctx, `
		SELECT c FROM (SELECT $2::text AS c, 1 AS n
		               UNION ALL SELECT rtrim(left($2, 63 - length('-' || g)), '-') || '-' || g, g
		                 FROM generate_series(2, 1000) g) x
		WHERE NOT EXISTS (SELECT 1 FROM ipam.stages s WHERE s.block_id = $1::uuid AND s.name::text = x.c)
		ORDER BY n LIMIT 1`, blockID, base).Scan(&name)
	return name, mapErr(err)
}

func (r *Repo) fillStageCapacity(ctx context.Context, stages []*domain.Stage) error {
	ids := make([]string, len(stages))
	for i, s := range stages {
		ids[i] = s.ID
	}
	kids, err := r.Children(ctx, domain.LevelSubnetwork, ids)
	if err != nil {
		return err
	}
	fc, err := r.Forecasts(ctx, ids)
	if err != nil {
		return err
	}
	released, err := r.ReleasedRanges(ctx, ids)
	if err != nil {
		return err
	}
	for _, s := range stages {
		used := prefixes(kids[s.ID])
		c := domain.NewCapacity(s.CIDR, used)
		c.Forecast = fc[s.ID]
		c.Waiting = domain.NewWaiting(domain.FreeWaiting(s.CIDR, used, released[s.ID]))
		s.Capacity = &c
	}
	return nil
}

// ─── Subnetworks ────────────────────────────────────────────────────────────

const subnetworkSelect = `
	SELECT n.id::text, n.stage_id::text, n.name::text, n.subnet_type::text, n.cidr::text, n.region, n.cloud_ref,
	       n.description, n.labels::jsonb, n.revision, n.created_at, n.updated_at,
	       h.reserved_ips_per_subnet,
	       (SELECT count(*) FROM ipam.secondary_ranges r WHERE r.subnetwork_id = n.id)
	FROM ipam.subnetworks n
	JOIN ipam.stages       s ON s.id   = n.stage_id
	JOIN ipam.ip_blocks    b ON b.id   = s.block_id
	JOIN ipam.orgs         o ON o.id   = b.org_id
	JOIN ipam.hyperscalers h ON h.slug = o.hyperscaler`

func scanSubnetwork(row pgx.Row) (*domain.Subnetwork, error) {
	var n domain.Subnetwork
	var c string
	var reserved int64
	if err := row.Scan(&n.ID, &n.StageID, &n.Name, &n.SubnetType, &c, &n.Region, &n.CloudRef,
		&n.Description, &n.Labels, &n.Revision, &n.CreatedAt, &n.UpdatedAt,
		&reserved, &n.SecondaryRangeCount); err != nil {
		return nil, err
	}
	n.CIDR = netip.MustParsePrefix(c)
	total := cidr.Size(n.CIDR)
	usable := new(big.Int).Sub(total, big.NewInt(reserved))
	if usable.Sign() < 0 {
		usable.SetInt64(0)
	}
	n.TotalAddresses, n.UsableAddresses = total.String(), usable.String()
	return &n, nil
}

func (r *Repo) ListSubnetworks(ctx context.Context, stageID string, p domain.PageRequest, subnetType string) (domain.Page[*domain.Subnetwork], error) {
	after, err := decodeCursor(p.Cursor)
	if err != nil {
		return domain.Page[*domain.Subnetwork]{}, err
	}
	name, overlap := queryFilter(p.Query)
	all, ids := scopeArgs(p)
	args := []any{stageID, nilIfEmpty(after), name, overlap, nilIfEmpty(subnetType), all, ids}
	rows, err := r.q.Query(ctx, subnetworkSelect+`
		WHERE n.stage_id = $1::uuid
		  AND ($2::text IS NULL OR n.cidr > $2::cidr)
		  AND ($3::text IS NULL OR n.name::text ILIKE '%' || $3 || '%')
		  AND ($4::cidr IS NULL OR n.cidr && $4::cidr)
		  AND ($5::text IS NULL OR n.subnet_type::text = $5)
		  AND ($6 OR n.id = ANY($7::uuid[]))`+filterSQL(p.Filter, "n", filterCols{cidr: true, region: true}, &args)+`
		ORDER BY n.cidr LIMIT `+limitArg(&args, p.Limit), args...)
	items, err := collect(rows, err, scanSubnetwork)
	if err != nil {
		return domain.Page[*domain.Subnetwork]{}, err
	}
	return paginate(items, p.Limit, func(n *domain.Subnetwork) string { return n.CIDR.String() }), nil
}

func (r *Repo) GetSubnetwork(ctx context.Context, id string) (*domain.Subnetwork, error) {
	return getOne(r.q.QueryRow(ctx, subnetworkSelect+` WHERE n.id = $1::uuid`, id), scanSubnetwork, domain.LevelSubnetwork, id)
}

func (r *Repo) CreateSubnetwork(ctx context.Context, n *domain.Subnetwork) (string, error) {
	return insertID(ctx, r.q, `
		INSERT INTO ipam.subnetworks (stage_id, name, subnet_type, cidr, region, cloud_ref, description, labels)
		VALUES ($1::uuid, $2, $3, $4::cidr, $5, $6, $7, $8::jsonb) RETURNING id::text`,
		n.StageID, n.Name, n.SubnetType, n.CIDR.String(), n.Region, n.CloudRef, n.Description, labelsOrEmpty(n.Labels))
}

func (r *Repo) UpdateSubnetwork(ctx context.Context, n *domain.Subnetwork) error {
	_, err := r.q.Exec(ctx, `
		UPDATE ipam.subnetworks
		SET name = $2, subnet_type = $3, cidr = $4::cidr, region = $5, cloud_ref = $6, description = $7, labels = $8::jsonb
		WHERE id = $1::uuid`,
		n.ID, n.Name, n.SubnetType, n.CIDR.String(), n.Region, n.CloudRef, n.Description, labelsOrEmpty(n.Labels))
	return mapErr(err)
}

// ─── Secondary ranges ───────────────────────────────────────────────────────

const secondarySelect = `
	SELECT r.id::text, r.subnetwork_id::text, r.name::text, r.kind::text, r.cidr::text, r.description, r.labels::jsonb,
	       r.revision, r.created_at, r.updated_at
	FROM ipam.secondary_ranges r`

func scanSecondary(row pgx.Row) (*domain.SecondaryRange, error) {
	var s domain.SecondaryRange
	var c string
	if err := row.Scan(&s.ID, &s.SubnetworkID, &s.Name, &s.Kind, &c, &s.Description, &s.Labels,
		&s.Revision, &s.CreatedAt, &s.UpdatedAt); err != nil {
		return nil, err
	}
	s.CIDR = netip.MustParsePrefix(c)
	s.TotalAddresses = cidr.Size(s.CIDR).String()
	return &s, nil
}

func (r *Repo) ListSecondaryRanges(ctx context.Context, subnetworkID string, p domain.PageRequest, kind string) (domain.Page[*domain.SecondaryRange], error) {
	after, err := decodeCursor(p.Cursor)
	if err != nil {
		return domain.Page[*domain.SecondaryRange]{}, err
	}
	args := []any{subnetworkID, nilIfEmpty(after), nilIfEmpty(kind)}
	rows, err := r.q.Query(ctx, secondarySelect+`
		WHERE r.subnetwork_id = $1::uuid
		  AND ($2::text IS NULL OR r.cidr > $2::cidr)
		  AND ($3::text IS NULL OR r.kind::text = $3)`+filterSQL(p.Filter, "r", filterCols{}, &args)+`
		ORDER BY r.cidr LIMIT `+limitArg(&args, p.Limit), args...)
	items, err := collect(rows, err, scanSecondary)
	if err != nil {
		return domain.Page[*domain.SecondaryRange]{}, err
	}
	return paginate(items, p.Limit, func(s *domain.SecondaryRange) string { return s.CIDR.String() }), nil
}

func (r *Repo) GetSecondaryRange(ctx context.Context, id string) (*domain.SecondaryRange, error) {
	return getOne(r.q.QueryRow(ctx, secondarySelect+` WHERE r.id = $1::uuid`, id), scanSecondary, domain.LevelSecondaryRange, id)
}

func (r *Repo) CreateSecondaryRange(ctx context.Context, s *domain.SecondaryRange) (string, error) {
	return insertID(ctx, r.q, `
		INSERT INTO ipam.secondary_ranges (subnetwork_id, name, kind, cidr, description, labels)
		VALUES ($1::uuid, $2, $3::text::ipam.secondary_range_kind, $4::cidr, $5, $6::jsonb) RETURNING id::text`,
		s.SubnetworkID, s.Name, s.Kind, s.CIDR.String(), s.Description, labelsOrEmpty(s.Labels))
}

func (r *Repo) UpdateSecondaryRange(ctx context.Context, s *domain.SecondaryRange) error {
	_, err := r.q.Exec(ctx, `
		UPDATE ipam.secondary_ranges
		SET name = $2, kind = $3::text::ipam.secondary_range_kind, cidr = $4::cidr, description = $5, labels = $6::jsonb
		WHERE id = $1::uuid`,
		s.ID, s.Name, s.Kind, s.CIDR.String(), s.Description, labelsOrEmpty(s.Labels))
	return mapErr(err)
}

func labelsOrEmpty(l domain.Labels) domain.Labels {
	if l == nil {
		return domain.Labels{}
	}
	return l
}
