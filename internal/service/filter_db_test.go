package service

import (
	"context"
	"strings"
	"testing"

	"github.com/Nevana/cloudIPAM/internal/domain"
	"github.com/Nevana/cloudIPAM/internal/testdb"
)

func TestListFiltersRunBeforeThePageLimit(t *testing.T) {
	s := newTestService(t)
	ctx := context.Background()
	_, _, stg := tree(t, s)
	eu, us := "eu-west-1", "us-east-1"
	prefix := 28
	for _, n := range []struct {
		name, region string
		labels       domain.Labels
	}{
		{"a", eu, domain.Labels{"team": "payments", "env": "prod"}},
		{"b", eu, domain.Labels{"team": "payments", "env": "dev"}},
		{"c", us, domain.Labels{"team": "search", "env": "prod"}},
		{"d", us, domain.Labels{"owner": "x"}},
	} {
		region := n.region
		if _, err := s.CreateSubnetwork(ctx, stg.ID, domain.SubnetworkCreate{Name: n.name, SubnetType: "internal", Region: &region,
			Labels: n.labels, PrefixLength: &prefix}); err != nil {
			t.Fatal(err)
		}
	}
	names := func(f domain.ListFilter, limit int) string {
		t.Helper()
		page, err := s.ListSubnetworks(ctx, stg.ID, domain.PageRequest{Limit: limit, Filter: f}, "")
		if err != nil {
			t.Fatal(err)
		}
		var out []string
		for _, n := range page.Items {
			out = append(out, n.Name)
		}
		return strings.Join(out, ",")
	}
	sel := func(q string) domain.ListFilter {
		l, err := domain.ParseLabelSelector(q)
		if err != nil {
			t.Fatal(err)
		}
		return domain.ListFilter{Labels: l}
	}
	for q, want := range map[string]string{
		"team=payments":          "a,b",
		"team=payments,env=prod": "a",
		"team":                   "a,b,c",
		"env!=dev":               "a,c,d", // also nodes without the label
		"team=payments,env!=dev": "a",
		"nope":                   "",
	} {
		if got := names(sel(q), 10); got != want {
			t.Errorf("label=%s: %q, want %q", q, got, want)
		}
	}
	if got := names(domain.ListFilter{Region: eu}, 10); got != "a,b" {
		t.Errorf("region: %q", got)
	}
	if got := names(domain.ListFilter{Family: 6}, 10); got != "" {
		t.Errorf("family 6: %q", got)
	}
	if got := names(domain.ListFilter{Family: 4}, 10); got != "a,b,c,d" {
		t.Errorf("family 4: %q", got)
	}
	// The filter applies before the limit: a page of one still finds the match.
	if got := names(sel("team=search"), 1); got != "c" {
		t.Errorf("limit 1: %q", got)
	}
	// Cursor paging goes on within the filtered rows.
	page, err := s.ListSubnetworks(ctx, stg.ID, domain.PageRequest{Limit: 1, Filter: sel("team=payments")}, "")
	if err != nil || len(page.Items) != 1 || page.NextCursor == nil {
		t.Fatalf("first page: %+v %v", page, err)
	}
	next, err := s.ListSubnetworks(ctx, stg.ID, domain.PageRequest{Limit: 1, Cursor: *page.NextCursor, Filter: sel("team=payments")}, "")
	if err != nil || len(next.Items) != 1 || next.Items[0].Name != "b" || next.NextCursor != nil {
		t.Fatalf("second page: %+v %v", next, err)
	}
}

func TestLabelQueriesCanUseTheGINIndexes(t *testing.T) {
	pool := testdb.New(t)
	ctx := context.Background()
	if _, err := pool.Exec(ctx, `SET enable_seqscan = off`); err != nil {
		t.Fatal(err)
	}
	for table, where := range map[string]string{
		"orgs":             `labels @> '{"a":"b"}'::jsonb`,
		"ip_blocks":        `labels ?& array['a']`,
		"stages":           `labels @> '{"a":"b"}'::jsonb`,
		"subnetworks":      `labels ?& array['a']`,
		"secondary_ranges": `labels @> '{"a":"b"}'::jsonb`,
	} {
		conn, err := pool.Acquire(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := conn.Exec(ctx, `SET enable_seqscan = off`); err != nil {
			t.Fatal(err)
		}
		rows, err := conn.Query(ctx, `EXPLAIN SELECT 1 FROM ipam.`+table+` WHERE `+where)
		if err != nil {
			t.Fatal(err)
		}
		var plan strings.Builder
		for rows.Next() {
			var line string
			_ = rows.Scan(&line)
			plan.WriteString(line + "\n")
		}
		rows.Close()
		conn.Release()
		if !strings.Contains(plan.String(), table+"_labels_gin") {
			t.Errorf("%s: plan does not use the GIN index:\n%s", table, plan.String())
		}
	}
}
