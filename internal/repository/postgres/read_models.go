package postgres

import (
	"context"
	"errors"
	"math/big"
	"net/netip"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/Nevana/cloudipam/internal/domain"
)

// ─── Tree ───────────────────────────────────────────────────────────────────

// TreeRow is one node of any level, flattened for tree assembly.
type TreeRow struct {
	ID     string
	Parent string
	Name   string
	CIDR   netip.Prefix // zero for orgs
	Tag    string
}

type TreeRows struct {
	Orgs, Blocks, Stages, Subnetworks, SecondaryRanges []TreeRow
}

// TreeData loads the nodes of the subtree at path in five queries: everything
// when path is empty, one org's estate when only Org is set, and so on down to
// one subnetwork. The chain of ancestors of the deepest id comes along, so the
// service can build and check the path.
func (r *Repo) TreeData(ctx context.Context, path domain.NodePath) (*TreeRows, error) {
	org, block, stage, subnet := nilIfEmpty(path.Org), nilIfEmpty(path.Block), nilIfEmpty(path.Stage), nilIfEmpty(path.Subnetwork)
	var t TreeRows
	var err error
	if t.Orgs, err = r.treeRows(ctx, `
		SELECT o.id::text, '', o.name::text, NULL, o.hyperscaler::text FROM ipam.orgs o
		WHERE $1::uuid IS NULL OR o.id = $1::uuid ORDER BY o.name`, org); err != nil {
		return nil, err
	}
	if t.Blocks, err = r.treeRows(ctx, `
		SELECT b.id::text, b.org_id::text, b.name::text, b.cidr::text, NULL FROM ipam.ip_blocks b
		WHERE ($1::uuid IS NULL OR b.org_id = $1::uuid) AND ($2::uuid IS NULL OR b.id = $2::uuid)
		ORDER BY b.cidr`, org, block); err != nil {
		return nil, err
	}
	if t.Stages, err = r.treeRows(ctx, `
		SELECT s.id::text, s.block_id::text, s.name::text, s.cidr::text, s.stage_type::text
		FROM ipam.stages s JOIN ipam.ip_blocks b ON b.id = s.block_id
		WHERE ($1::uuid IS NULL OR b.org_id = $1::uuid) AND ($2::uuid IS NULL OR b.id = $2::uuid)
		  AND ($3::uuid IS NULL OR s.id = $3::uuid)
		ORDER BY s.cidr`, org, block, stage); err != nil {
		return nil, err
	}
	if t.Subnetworks, err = r.treeRows(ctx, `
		SELECT n.id::text, n.stage_id::text, n.name::text, n.cidr::text, n.subnet_type::text
		FROM ipam.subnetworks n JOIN ipam.stages s ON s.id = n.stage_id JOIN ipam.ip_blocks b ON b.id = s.block_id
		WHERE ($1::uuid IS NULL OR b.org_id = $1::uuid) AND ($2::uuid IS NULL OR b.id = $2::uuid)
		  AND ($3::uuid IS NULL OR s.id = $3::uuid) AND ($4::uuid IS NULL OR n.id = $4::uuid)
		ORDER BY n.cidr`, org, block, stage, subnet); err != nil {
		return nil, err
	}
	if t.SecondaryRanges, err = r.treeRows(ctx, `
		SELECT x.id::text, x.subnetwork_id::text, x.name::text, x.cidr::text, x.kind::text
		FROM ipam.secondary_ranges x JOIN ipam.subnetworks n ON n.id = x.subnetwork_id
		JOIN ipam.stages s ON s.id = n.stage_id JOIN ipam.ip_blocks b ON b.id = s.block_id
		WHERE ($1::uuid IS NULL OR b.org_id = $1::uuid) AND ($2::uuid IS NULL OR b.id = $2::uuid)
		  AND ($3::uuid IS NULL OR s.id = $3::uuid) AND ($4::uuid IS NULL OR n.id = $4::uuid)
		ORDER BY x.cidr`, org, block, stage, subnet); err != nil {
		return nil, err
	}
	return &t, nil
}

func (r *Repo) treeRows(ctx context.Context, sql string, args ...any) ([]TreeRow, error) {
	rows, err := r.q.Query(ctx, sql, args...)
	if err != nil {
		return nil, mapErr(err)
	}
	defer rows.Close()
	var out []TreeRow
	for rows.Next() {
		var t TreeRow
		var c, tag *string
		if err := rows.Scan(&t.ID, &t.Parent, &t.Name, &c, &tag); err != nil {
			return nil, mapErr(err)
		}
		if c != nil {
			t.CIDR = netip.MustParsePrefix(*c)
		}
		if tag != nil {
			t.Tag = *tag
		}
		out = append(out, t)
	}
	return out, mapErr(rows.Err())
}

// ─── Lookup ─────────────────────────────────────────────────────────────────

// Lookup finds the deepest block/stage/subnetwork chain containing q in every
// org, plus every secondary range containing q (which may sit outside its
// subnetwork, so it is reported as its own ownership path).
func (r *Repo) Lookup(ctx context.Context, q netip.Prefix) ([]domain.LookupMatch, error) {
	rows, err := r.q.Query(ctx, `
		SELECT o.id::text, o.name::text, b.id::text, b.name::text, b.cidr::text,
		       s.id::text, s.name::text, s.cidr::text,
		       n.id::text, n.name::text, n.cidr::text
		FROM ipam.ip_blocks b
		JOIN ipam.orgs o ON o.id = b.org_id
		LEFT JOIN ipam.stages s      ON s.block_id = b.id AND s.cidr >>= $1::cidr
		LEFT JOIN ipam.subnetworks n ON n.stage_id = s.id AND n.cidr >>= $1::cidr
		WHERE b.cidr >>= $1::cidr
		ORDER BY o.name, b.cidr`, q.String())
	if err != nil {
		return nil, mapErr(err)
	}
	defer rows.Close()
	matches := []domain.LookupMatch{}
	for rows.Next() {
		var orgID, orgName, bID, bName, bCIDR string
		var sID, sName, sCIDR, nID, nName, nCIDR *string
		if err := rows.Scan(&orgID, &orgName, &bID, &bName, &bCIDR, &sID, &sName, &sCIDR, &nID, &nName, &nCIDR); err != nil {
			return nil, mapErr(err)
		}
		path := []domain.NodeRef{
			{Kind: domain.LevelOrg, ID: orgID, Name: orgName},
			{Kind: domain.LevelBlock, ID: bID, Name: bName, CIDR: &bCIDR},
		}
		if sID != nil {
			path = append(path, domain.NodeRef{Kind: domain.LevelStage, ID: *sID, Name: *sName, CIDR: sCIDR})
		}
		if nID != nil {
			path = append(path, domain.NodeRef{Kind: domain.LevelSubnetwork, ID: *nID, Name: *nName, CIDR: nCIDR})
		}
		matches = append(matches, domain.LookupMatch{Path: path})
	}
	if err := rows.Err(); err != nil {
		return nil, mapErr(err)
	}

	rows, err = r.q.Query(ctx, `
		SELECT o.id::text, o.name::text, b.id::text, b.name::text, b.cidr::text,
		       s.id::text, s.name::text, s.cidr::text,
		       n.id::text, n.name::text, n.cidr::text,
		       x.id::text, x.name::text, x.cidr::text
		FROM ipam.secondary_ranges x
		JOIN ipam.subnetworks n ON n.id = x.subnetwork_id
		JOIN ipam.stages s      ON s.id = n.stage_id
		JOIN ipam.ip_blocks b   ON b.id = s.block_id
		JOIN ipam.orgs o        ON o.id = b.org_id
		WHERE x.cidr >>= $1::cidr
		ORDER BY o.name, x.cidr`, q.String())
	if err != nil {
		return nil, mapErr(err)
	}
	defer rows.Close()
	for rows.Next() {
		var v [14]string
		ptrs := make([]any, len(v))
		for i := range v {
			ptrs[i] = &v[i]
		}
		if err := rows.Scan(ptrs...); err != nil {
			return nil, mapErr(err)
		}
		matches = append(matches, domain.LookupMatch{Path: []domain.NodeRef{
			{Kind: domain.LevelOrg, ID: v[0], Name: v[1]},
			{Kind: domain.LevelBlock, ID: v[2], Name: v[3], CIDR: &v[4]},
			{Kind: domain.LevelStage, ID: v[5], Name: v[6], CIDR: &v[7]},
			{Kind: domain.LevelSubnetwork, ID: v[8], Name: v[9], CIDR: &v[10]},
			{Kind: domain.LevelSecondaryRange, ID: v[11], Name: v[12], CIDR: &v[13]},
		}})
	}
	return matches, mapErr(rows.Err())
}

// Search visits the nodes of all levels whose name contains q or whose CIDR
// starts with it, ignoring case: exact names first, then names starting with
// q, then the rest, each from the org down. It stops when visit returns false.
func (r *Repo) Search(ctx context.Context, q string, visit func(domain.LookupMatch) bool) error {
	rows, err := r.q.Query(ctx, `
		WITH node AS (
			SELECT 1 AS depth, name::text AS name, NULL::cidr AS cidr, id AS org_id, NULL::uuid AS block_id,
			       NULL::uuid AS stage_id, NULL::uuid AS subnetwork_id, NULL::uuid AS range_id
			FROM ipam.orgs
			UNION ALL
			SELECT 2, name::text, cidr, org_id, id, NULL, NULL, NULL FROM ipam.ip_blocks
			UNION ALL
			SELECT 3, s.name::text, s.cidr, b.org_id, b.id, s.id, NULL, NULL
			FROM ipam.stages s JOIN ipam.ip_blocks b ON b.id = s.block_id
			UNION ALL
			SELECT 4, n.name::text, n.cidr, b.org_id, b.id, s.id, n.id, NULL
			FROM ipam.subnetworks n JOIN ipam.stages s ON s.id = n.stage_id JOIN ipam.ip_blocks b ON b.id = s.block_id
			UNION ALL
			SELECT 5, x.name::text, x.cidr, b.org_id, b.id, s.id, n.id, x.id
			FROM ipam.secondary_ranges x JOIN ipam.subnetworks n ON n.id = x.subnetwork_id
			JOIN ipam.stages s ON s.id = n.stage_id JOIN ipam.ip_blocks b ON b.id = s.block_id
		)
		SELECT o.id::text, o.name::text, b.id::text, b.name::text, b.cidr::text, s.id::text, s.name::text, s.cidr::text,
		       n.id::text, n.name::text, n.cidr::text, x.id::text, x.name::text, x.cidr::text
		FROM (SELECT * FROM node WHERE strpos(lower(name), lower($1)) > 0 OR starts_with(cidr::text, lower($1))) m
		JOIN ipam.orgs o ON o.id = m.org_id
		LEFT JOIN ipam.ip_blocks b ON b.id = m.block_id
		LEFT JOIN ipam.stages s ON s.id = m.stage_id
		LEFT JOIN ipam.subnetworks n ON n.id = m.subnetwork_id
		LEFT JOIN ipam.secondary_ranges x ON x.id = m.range_id
		ORDER BY lower(m.name) <> lower($1), NOT starts_with(lower(m.name), lower($1)), m.depth, lower(m.name), o.name, m.cidr`, q)
	if err != nil {
		return mapErr(err)
	}
	defer rows.Close()
	for rows.Next() {
		var orgID, orgName string
		var v [12]*string // id, name and cidr of block, stage, subnetwork and secondary range
		ptrs := []any{&orgID, &orgName}
		for i := range v {
			ptrs = append(ptrs, &v[i])
		}
		if err := rows.Scan(ptrs...); err != nil {
			return mapErr(err)
		}
		path := []domain.NodeRef{{Kind: domain.LevelOrg, ID: orgID, Name: orgName}}
		for i, l := range []domain.Level{domain.LevelBlock, domain.LevelStage, domain.LevelSubnetwork, domain.LevelSecondaryRange} {
			if v[3*i] != nil {
				path = append(path, domain.NodeRef{Kind: l, ID: *v[3*i], Name: *v[3*i+1], CIDR: v[3*i+2]})
			}
		}
		if !visit(domain.LookupMatch{Path: path}) {
			return nil
		}
	}
	return mapErr(rows.Err())
}

// ─── Evaluation data (metrics + alerts) ──────────────────────────────────────

func (r *Repo) EvaluationData(ctx context.Context) (*domain.EvaluationInput, error) {
	snap := &domain.EvaluationInput{
		SubnetAllocated: map[[2]string]*big.Int{},
		Counts:          map[domain.Level]int{},
	}

	rows, err := r.q.Query(ctx, `
		SELECT 'block', o.id::text, b.id::text, '', o.name::text, b.name::text, '', b.cidr::text, c.total::text, c.allocated::text
		FROM ipam.block_capacity c JOIN ipam.ip_blocks b ON b.id = c.block_id JOIN ipam.orgs o ON o.id = b.org_id
		UNION ALL
		SELECT 'stage', o.id::text, b.id::text, s.id::text, o.name::text, b.name::text, s.name::text, s.cidr::text, c.total::text, c.allocated::text
		FROM ipam.stage_capacity c JOIN ipam.stages s ON s.id = c.stage_id
		JOIN ipam.ip_blocks b ON b.id = s.block_id JOIN ipam.orgs o ON o.id = b.org_id`)
	if err != nil {
		return nil, mapErr(err)
	}
	for rows.Next() {
		var row domain.CapacityRow
		var level, total, alloc string
		if err := rows.Scan(&level, &row.Path.Org, &row.Path.Block, &row.Path.Stage,
			&row.Org, &row.Block, &row.Stage, &row.CIDR, &total, &alloc); err != nil {
			rows.Close()
			return nil, mapErr(err)
		}
		row.Level, row.Total, row.Allocated = domain.Level(level), bigOf(total), bigOf(alloc)
		if p, err := netip.ParsePrefix(row.CIDR); err == nil {
			row.Family = domain.FamilyOf(p)
		}
		snap.Rows = append(snap.Rows, row)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, mapErr(err)
	}
	ids := make([]string, 0, len(snap.Rows))
	for _, row := range snap.Rows {
		ids = append(ids, row.NodeID())
	}
	fc, err := r.Forecasts(ctx, ids)
	if err != nil {
		return nil, err
	}
	for i := range snap.Rows {
		snap.Rows[i].Forecast = fc[snap.Rows[i].NodeID()]
	}

	rows, err = r.q.Query(ctx, `
		SELECT o.name::text, b.name::text, coalesce(sum(ipam.cidr_size(n.cidr)), 0)::text
		FROM ipam.ip_blocks b JOIN ipam.orgs o ON o.id = b.org_id
		LEFT JOIN ipam.stages s ON s.block_id = b.id
		LEFT JOIN ipam.subnetworks n ON n.stage_id = s.id
		GROUP BY o.name, b.name`)
	if err != nil {
		return nil, mapErr(err)
	}
	for rows.Next() {
		var org, block, alloc string
		if err := rows.Scan(&org, &block, &alloc); err != nil {
			rows.Close()
			return nil, mapErr(err)
		}
		snap.SubnetAllocated[[2]string{org, block}] = bigOf(alloc)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, mapErr(err)
	}

	var blocks, stages, subnets, secondaries int
	if err := r.q.QueryRow(ctx, `SELECT
		(SELECT count(*) FROM ipam.ip_blocks), (SELECT count(*) FROM ipam.stages),
		(SELECT count(*) FROM ipam.subnetworks), (SELECT count(*) FROM ipam.secondary_ranges)`).
		Scan(&blocks, &stages, &subnets, &secondaries); err != nil {
		return nil, mapErr(err)
	}
	snap.Counts[domain.LevelBlock] = blocks
	snap.Counts[domain.LevelStage] = stages
	snap.Counts[domain.LevelSubnetwork] = subnets
	snap.Counts[domain.LevelSecondaryRange] = secondaries

	if snap.SharedBlocks, err = r.sharedBlocks(ctx); err != nil {
		return nil, err
	}
	if snap.SecondaryNodes, err = r.secondaryNodes(ctx); err != nil {
		return nil, err
	}
	snap.Silences, err = r.activeSilences(ctx)
	return snap, err
}

// sharedBlocks returns every block that overlaps a block of another org.
func (r *Repo) sharedBlocks(ctx context.Context) ([]domain.OverlapNode, error) {
	rows, err := r.q.Query(ctx, `
		SELECT b.id::text, o.id::text, b.id::text, '', '', o.name::text, b.name::text, b.cidr::text
		FROM ipam.ip_blocks b JOIN ipam.orgs o ON o.id = b.org_id
		WHERE EXISTS (SELECT 1 FROM ipam.ip_blocks x WHERE x.cidr && b.cidr AND x.org_id <> b.org_id)`)
	return overlapNodes(rows, err, domain.LevelBlock)
}

const (
	blockSubnetworks = `
		SELECT n.id::text, o.id::text, b.id::text, s.id::text, n.id::text, o.name::text, concat_ws('/', b.name, s.name, n.name), n.cidr::text
		FROM ipam.subnetworks n JOIN ipam.stages s ON s.id = n.stage_id
		JOIN ipam.ip_blocks b ON b.id = s.block_id JOIN ipam.orgs o ON o.id = b.org_id `
	blockSecondaries = `
		SELECT x.id::text, o.id::text, b.id::text, s.id::text, n.id::text, o.name::text, concat_ws('/', b.name, s.name, n.name, x.name), x.cidr::text
		FROM ipam.secondary_ranges x JOIN ipam.subnetworks n ON n.id = x.subnetwork_id JOIN ipam.stages s ON s.id = n.stage_id
		JOIN ipam.ip_blocks b ON b.id = s.block_id JOIN ipam.orgs o ON o.id = b.org_id `
)

// secondaryNodes returns every secondary range, and every subnetwork that a
// secondary range of the same block overlaps.
func (r *Repo) secondaryNodes(ctx context.Context) ([]domain.OverlapNode, error) {
	rows, err := r.q.Query(ctx, blockSecondaries)
	out, err := overlapNodes(rows, err, domain.LevelSecondaryRange)
	if err != nil || len(out) == 0 {
		return nil, err
	}
	rows, err = r.q.Query(ctx, blockSubnetworks+`
		WHERE EXISTS (SELECT 1 FROM ipam.secondary_ranges x JOIN ipam.subnetworks xn ON xn.id = x.subnetwork_id
			JOIN ipam.stages xs ON xs.id = xn.stage_id
			WHERE x.cidr && n.cidr AND x.subnetwork_id <> n.id AND xs.block_id = s.block_id)`)
	nets, err := overlapNodes(rows, err, domain.LevelSubnetwork)
	return append(out, nets...), err
}

// OverlapsInBlock returns the networks of a stage's block that a subnetwork
// (or, with secondary, a secondary range) with CIDR p must not overlap. The
// subnetwork netID and its own secondary ranges are left out.
func (r *Repo) OverlapsInBlock(ctx context.Context, stageID, netID string, p netip.Prefix, secondary bool) ([]domain.OverlapNode, error) {
	const inBlock = ` AND s.block_id = (SELECT block_id FROM ipam.stages WHERE id = $1::uuid)`
	rows, err := r.q.Query(ctx, blockSecondaries+`WHERE x.cidr && $3::text::cidr AND x.subnetwork_id::text <> $2`+inBlock+` ORDER BY x.cidr, x.id`, stageID, netID, p.String())
	out, err := overlapNodes(rows, err, domain.LevelSecondaryRange)
	if err != nil || !secondary {
		return out, err
	}
	rows, err = r.q.Query(ctx, blockSubnetworks+`WHERE s.cidr && $3::text::cidr AND n.cidr && $3::text::cidr AND n.id::text <> $2`+inBlock+` ORDER BY n.cidr, n.id`, stageID, netID, p.String())
	nets, err := overlapNodes(rows, err, domain.LevelSubnetwork)
	return append(nets, out...), err
}

// RejectsSecondaryOverlap reports whether secondary_range_overlap is "reject".
func (r *Repo) RejectsSecondaryOverlap(ctx context.Context) (bool, error) {
	var mode string
	err := r.q.QueryRow(ctx, `SELECT secondary_range_overlap FROM ipam.settings WHERE id`).Scan(&mode)
	return mode == domain.OverlapReject, mapErr(err)
}

// StageOf returns the stage of a subnetwork.
func (r *Repo) StageOf(ctx context.Context, subnetworkID string) (string, error) {
	var id string
	err := r.q.QueryRow(ctx, `SELECT stage_id::text FROM ipam.subnetworks WHERE id = $1::uuid`, subnetworkID).Scan(&id)
	return id, mapErr(err)
}

// overlapNodes reads rows of (id, org, block, stage and subnetwork id, org name, name, cidr).
func overlapNodes(rows pgx.Rows, err error, level domain.Level) ([]domain.OverlapNode, error) {
	if err != nil {
		return nil, mapErr(err)
	}
	defer rows.Close()
	var out []domain.OverlapNode
	for rows.Next() {
		n := domain.OverlapNode{Level: level}
		var cidr string
		if err := rows.Scan(&n.ID, &n.Path.Org, &n.Path.Block, &n.Path.Stage, &n.Path.Subnetwork, &n.Org, &n.Name, &cidr); err != nil {
			return nil, mapErr(err)
		}
		if n.CIDR, err = netip.ParsePrefix(cidr); err != nil {
			return nil, err
		}
		out = append(out, n)
	}
	return out, mapErr(rows.Err())
}

// EvaluationData and Settings on the Store satisfy alerting.Source. The
// queries share one transaction, so rows, counts and overlaps agree.
func (s *Store) EvaluationData(ctx context.Context) (*domain.EvaluationInput, error) {
	var in *domain.EvaluationInput
	err := s.ReadConsistent(ctx, func(r *Repo) error {
		var err error
		in, err = r.EvaluationData(ctx)
		return err
	})
	return in, err
}

func (s *Store) Settings(ctx context.Context) (*domain.Settings, error) {
	return s.Read().GetSettings(ctx, false)
}

// Ping checks database connectivity for /readyz.
func (s *Store) Ping(ctx context.Context) error { return s.pool.Ping(ctx) }

// Evaluation returns the stored alert evaluation as JSON, or nil when none is stored.
func (s *Store) Evaluation(ctx context.Context) ([]byte, error) {
	var res []byte
	err := s.pool.QueryRow(ctx, `SELECT result::text FROM ipam.evaluation`).Scan(&res)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	return res, mapErr(err)
}

// SaveEvaluation replaces the stored alert evaluation.
func (s *Store) SaveEvaluation(ctx context.Context, evaluatedAt time.Time, result []byte) error {
	_, err := s.pool.Exec(ctx, `INSERT INTO ipam.evaluation (result, evaluated_at) VALUES ($1::text::jsonb, $2)
		ON CONFLICT (id) DO UPDATE SET result = EXCLUDED.result, evaluated_at = EXCLUDED.evaluated_at, updated_at = now()`,
		string(result), evaluatedAt)
	return mapErr(err)
}

// FilterRow holds what the tree filter needs to know about one node.
type FilterRow struct {
	ID        string
	Level     domain.Level
	Parent    string
	Labels    map[string]string
	Region    string
	StageType string
	Family    int
}

// TreeFilterRows returns every node's labels, region, stage type and address
// family, for pruning the tree by a filter.
func (r *Repo) TreeFilterRows(ctx context.Context) ([]*FilterRow, error) {
	rows, err := r.q.Query(ctx, `
		SELECT 'org', id::text, '', labels::jsonb, '', '', 0 FROM ipam.orgs
		UNION ALL SELECT 'block', id::text, org_id::text, labels::jsonb, '', '', family(cidr) FROM ipam.ip_blocks
		UNION ALL SELECT 'stage', id::text, block_id::text, labels::jsonb, '', stage_type::text, family(cidr) FROM ipam.stages
		UNION ALL SELECT 'subnetwork', id::text, stage_id::text, labels::jsonb, coalesce(region, ''), '', family(cidr) FROM ipam.subnetworks
		UNION ALL SELECT 'secondary_range', id::text, subnetwork_id::text, labels::jsonb, '', '', family(cidr) FROM ipam.secondary_ranges`)
	return collect(rows, err, func(row pgx.Row) (*FilterRow, error) {
		var f FilterRow
		var lvl string
		err := row.Scan(&lvl, &f.ID, &f.Parent, &f.Labels, &f.Region, &f.StageType, &f.Family)
		f.Level = domain.Level(lvl)
		return &f, err
	})
}
