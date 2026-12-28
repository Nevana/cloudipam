// Package postgres is the repository layer: SQL access to the ipam schema.
//
// Columns of SQL domain/enum types are cast to their base types (::text,
// ::jsonb) in every query, so pgx never has to know the custom OIDs.
package postgres

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"math/big"
	"net/netip"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/Nevana/cloudipam/internal/domain"
	"github.com/Nevana/cloudipam/internal/reqctx"
)

// Store owns the connection pool and hands out Repos.
type Store struct {
	pool *pgxpool.Pool
}

func New(pool *pgxpool.Pool) *Store { return &Store{pool: pool} }

type querier interface {
	Exec(ctx context.Context, sql string, args ...any) (pgconn.CommandTag, error)
	Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error)
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
}

// Repo runs queries either directly on the pool or inside a transaction.
type Repo struct {
	q querier
}

// Read returns a Repo for non-transactional reads.
func (s *Store) Read() *Repo { return &Repo{q: s.pool} }

// InTx runs fn in a transaction tagged with the request's actor and id, which
// the audit trigger records. The transaction commits only if fn returns nil.
func (s *Store) InTx(ctx context.Context, fn func(*Repo) error) error {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return mapErr(err)
	}
	defer tx.Rollback(context.WithoutCancel(ctx)) //nolint:errcheck

	if _, err := tx.Exec(ctx,
		`SELECT set_config('ipam.actor', $1, true), set_config('ipam.request_id', $2, true)`,
		reqctx.Actor(ctx), reqctx.RequestID(ctx)); err != nil {
		return mapErr(err)
	}
	if err := fn(&Repo{q: tx}); err != nil {
		return err
	}
	return mapErr(tx.Commit(ctx))
}

// ReadConsistent runs fn in a read-only REPEATABLE READ transaction, so all
// its queries see the database at one point in time. It sets no audit actor,
// because nothing is written.
func (s *Store) ReadConsistent(ctx context.Context, fn func(*Repo) error) error {
	tx, err := s.pool.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly})
	if err != nil {
		return mapErr(err)
	}
	defer tx.Rollback(context.WithoutCancel(ctx)) //nolint:errcheck
	if err := fn(&Repo{q: tx}); err != nil {
		return err
	}
	return mapErr(tx.Commit(ctx))
}

// Node is the minimal view of a CIDR-bearing row used for rule checks.
type Node struct {
	ID   string
	Name string
	CIDR netip.Prefix
}

type levelMeta struct {
	table     string
	parentCol string
	nameExpr  string
}

var levels = map[domain.Level]levelMeta{
	domain.LevelOrg:            {table: "ipam.orgs", nameExpr: "name::text"},
	domain.LevelBlock:          {table: "ipam.ip_blocks", parentCol: "org_id", nameExpr: "name::text"},
	domain.LevelStage:          {table: "ipam.stages", parentCol: "block_id", nameExpr: "name::text"},
	domain.LevelSubnetwork:     {table: "ipam.subnetworks", parentCol: "stage_id", nameExpr: "name::text"},
	domain.LevelSecondaryRange: {table: "ipam.secondary_ranges", parentCol: "subnetwork_id", nameExpr: "name::text"},
}

// Lock takes a row lock on a hierarchy node for the rest of the transaction.
// Locking the parent serialises child creation and auto-allocation under it.
func (r *Repo) Lock(ctx context.Context, level domain.Level, id string) error {
	var one int
	err := r.q.QueryRow(ctx, fmt.Sprintf(`SELECT 1 FROM %s WHERE id = $1::uuid FOR UPDATE`, levels[level].table), id).Scan(&one)
	if errors.Is(err, pgx.ErrNoRows) {
		return domain.NotFound(level, id)
	}
	return mapErr(err)
}

// NodeByID returns the name and CIDR of a node (orgs have no CIDR). It costs the
// same however many children the node has, unlike GetBlock and GetStage, which
// also compute the capacity.
func (r *Repo) NodeByID(ctx context.Context, level domain.Level, id string) (Node, error) {
	m := levels[level]
	col := "cidr::text"
	if level == domain.LevelOrg {
		col = "NULL::text"
	}
	n := Node{ID: id}
	var c *string
	err := r.q.QueryRow(ctx, fmt.Sprintf(`SELECT %s, %s FROM %s WHERE id = $1::uuid`, m.nameExpr, col, m.table), id).Scan(&n.Name, &c)
	if errors.Is(err, pgx.ErrNoRows) {
		return n, domain.NotFound(level, id)
	}
	if err == nil && c != nil {
		n.CIDR = netip.MustParsePrefix(*c)
	}
	return n, mapErr(err)
}

// Overlapping returns the nodes of level under parentID whose CIDR overlaps p.
func (r *Repo) Overlapping(ctx context.Context, level domain.Level, parentID string, p netip.Prefix, excludeID string) ([]Node, error) {
	m := levels[level]
	rows, err := r.q.Query(ctx, fmt.Sprintf(`
		SELECT id::text, %s, cidr::text FROM %s
		WHERE %s = $1::uuid AND cidr && $2::cidr AND id::text <> $3
		ORDER BY cidr`, m.nameExpr, m.table, m.parentCol),
		parentID, p.String(), excludeID)
	return collectNodes(rows, err)
}

// Children returns the nodes of level grouped by parent id.
func (r *Repo) Children(ctx context.Context, level domain.Level, parentIDs []string) (map[string][]Node, error) {
	out := make(map[string][]Node, len(parentIDs))
	if len(parentIDs) == 0 {
		return out, nil
	}
	m := levels[level]
	rows, err := r.q.Query(ctx, fmt.Sprintf(`
		SELECT %s::text, id::text, %s, cidr::text FROM %s
		WHERE %s = ANY($1::text[]::uuid[])
		ORDER BY cidr`, m.parentCol, m.nameExpr, m.table, m.parentCol), parentIDs)
	if err != nil {
		return nil, mapErr(err)
	}
	defer rows.Close()
	for rows.Next() {
		var parent, cidrText string
		var n Node
		if err := rows.Scan(&parent, &n.ID, &n.Name, &cidrText); err != nil {
			return nil, mapErr(err)
		}
		n.CIDR = netip.MustParsePrefix(cidrText)
		out[parent] = append(out[parent], n)
	}
	return out, mapErr(rows.Err())
}

// Delete removes a node; ON DELETE CASCADE removes its subtree.
func (r *Repo) Delete(ctx context.Context, level domain.Level, id string) error {
	tag, err := r.q.Exec(ctx, fmt.Sprintf(`DELETE FROM %s WHERE id = $1::uuid`, levels[level].table), id)
	if err != nil {
		return mapErr(err)
	}
	if tag.RowsAffected() == 0 {
		return domain.NotFound(level, id)
	}
	return nil
}

func collectNodes(rows pgx.Rows, err error) ([]Node, error) {
	if err != nil {
		return nil, mapErr(err)
	}
	defer rows.Close()
	var out []Node
	for rows.Next() {
		var n Node
		var c string
		if err := rows.Scan(&n.ID, &n.Name, &c); err != nil {
			return nil, mapErr(err)
		}
		n.CIDR = netip.MustParsePrefix(c)
		out = append(out, n)
	}
	return out, mapErr(rows.Err())
}

func prefixes(nodes []Node) []netip.Prefix {
	out := make([]netip.Prefix, len(nodes))
	for i, n := range nodes {
		out[i] = n.CIDR
	}
	return out
}

func bigOf(s string) *big.Int {
	n, ok := new(big.Int).SetString(s, 10)
	if !ok {
		return new(big.Int)
	}
	return n
}

// ─── Pagination ─────────────────────────────────────────────────────────────

func decodeCursor(c string) (string, error) {
	if c == "" {
		return "", nil
	}
	b, err := base64.RawURLEncoding.DecodeString(c)
	if err != nil {
		return "", domain.Errorf(domain.CodeMalformed, "invalid cursor")
	}
	return string(b), nil
}

// paginate trims a limit+1 result to limit items and derives the next cursor.
func paginate[T any](items []T, limit int, key func(T) string) domain.Page[T] {
	p := domain.Page[T]{Items: items}
	if p.Items == nil {
		p.Items = []T{}
	}
	if len(items) > limit {
		p.Items = items[:limit]
		c := base64.RawURLEncoding.EncodeToString([]byte(key(items[limit-1])))
		p.NextCursor = &c
	}
	return p
}

// queryFilter splits ?q= into a name substring or a CIDR overlap filter.
func queryFilter(q string) (name, cidr *string) {
	if q == "" {
		return nil, nil
	}
	if p, err := netip.ParsePrefix(q); err == nil {
		s := p.Masked().String()
		return nil, &s
	}
	return &q, nil
}

func nilIfEmpty(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}
