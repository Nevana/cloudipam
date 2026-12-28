package service

import (
	"context"
	"encoding/json"
	"fmt"
	"net/netip"
	"testing"
	"time"

	"github.com/Nevana/cloudipam/internal/domain"
	"github.com/Nevana/cloudipam/internal/repository/postgres"
	"github.com/Nevana/cloudipam/internal/reqctx"
	"github.com/Nevana/cloudipam/internal/testdb"
	"github.com/Nevana/cloudipam/internal/transfer"
)

func TestAuditRecordsHierarchyChanges(t *testing.T) {
	s := newTestService(t)
	ctx := context.Background()
	org, _, _ := tree(t, s)
	if _, err := s.UpdateOrg(ctx, org.ID, 0, domain.OrgUpdate{DisplayName: domain.Optional[string]{Set: true, Value: "Corp 2"}}); err != nil {
		t.Fatal(err)
	}

	page, err := s.ListAudit(ctx, domain.AuditQuery{Limit: 100})
	if err != nil || len(page.Items) < 4 {
		t.Fatalf("want org, block, stage and the update, got %d: %v", len(page.Items), err)
	}
	if page.Items[0].ID < page.Items[1].ID {
		t.Error("history must be newest first")
	}
	var upd *domain.AuditEvent
	for _, e := range page.Items {
		if e.Action == "update" && e.Resource.Kind == "org" {
			upd = e
		}
		if e.Before != nil || e.After != nil {
			t.Fatal("list must not carry snapshots")
		}
	}
	if upd == nil || len(upd.Changes) == 0 {
		t.Fatalf("the org update must be listed with its field changes: %+v", upd)
	}
	full, err := s.GetAudit(ctx, upd.ID)
	if err != nil || full.Before == nil || full.After == nil {
		t.Fatalf("get must carry snapshots: %+v, %v", full, err)
	}

	// Paging walks the same history without repeats.
	p1, err := s.ListAudit(ctx, domain.AuditQuery{Limit: 2})
	if err != nil || p1.NextCursor == nil || len(p1.Items) != 2 {
		t.Fatalf("page 1: %+v, %v", p1, err)
	}
	p2, err := s.ListAudit(ctx, domain.AuditQuery{Limit: 2, Cursor: *p1.NextCursor})
	if err != nil || len(p2.Items) == 0 || p2.Items[0].ID >= p1.Items[1].ID {
		t.Fatalf("page 2 must continue after page 1: %+v, %v", p2, err)
	}

	var n int
	if err := s.ExportAudit(ctx, domain.AuditQuery{}, func(e *domain.AuditEvent) error {
		n++
		return nil
	}); err != nil || n < 4 {
		t.Errorf("export streamed %d events: %v", n, err)
	}
	if _, err := s.GetAudit(ctx, 1<<40); !domain.IsCode(err, domain.CodeNotFound) {
		t.Errorf("unknown event: %v", err)
	}
	if _, err := s.ListAudit(ctx, domain.AuditQuery{Limit: 5, Kinds: []string{"bogus"}}); !domain.IsCode(err, domain.CodeValidation) {
		t.Errorf("bad filter: %v", err)
	}
}

func TestExportThenImportRoundTrips(t *testing.T) {
	src := newTestService(t)
	ctx := context.Background()
	_, _, stg := tree(t, src)
	if _, err := src.CreateSubnetwork(ctx, stg.ID, domain.SubnetworkCreate{SubnetType: "internal", Name: "app", CIDR: "10.0.1.0/24"}); err != nil {
		t.Fatal(err)
	}
	doc, err := src.Export(ctx, domain.LevelRoot, "", false)
	if err != nil {
		t.Fatal(err)
	}

	for _, format := range []string{"json", "yaml", "csv"} {
		data, err := transfer.Encode(format, doc)
		if err != nil {
			t.Fatalf("%s encode: %v", format, err)
		}
		items, err := transfer.Parse(format, data)
		if err != nil {
			t.Fatalf("%s parse: %v", format, err)
		}
		dst := newTestService(t)
		dry, err := dst.Import(ctx, format, items, domain.ImportOptions{DryRun: true})
		if err != nil || dry.Applied || dry.Summary[domain.ImportError] != 0 || dry.Summary[domain.ImportCreate] != 4 {
			t.Fatalf("%s dry run: %+v, %v", format, dry, err)
		}
		if orgs, _ := dst.ListOrgs(ctx, domain.PageRequest{Limit: 10}, ""); len(orgs.Items) != 0 {
			t.Fatalf("%s: a dry run must write nothing", format)
		}
		res, err := dst.Import(ctx, format, items, domain.ImportOptions{})
		if err != nil || !res.Applied || res.Summary[domain.ImportCreate] != 4 {
			t.Fatalf("%s import: %+v, %v", format, res, err)
		}
		again, err := dst.Import(ctx, format, items, domain.ImportOptions{})
		if err != nil || again.Summary[domain.ImportCreate] != 0 || again.Summary[domain.ImportUnchanged] != 4 {
			t.Errorf("%s re-import must leave what exists unchanged: %+v, %v", format, again, err)
		}
	}
}

func TestImportRollsBackOnAnyError(t *testing.T) {
	s := newTestService(t)
	ctx := context.Background()
	str := func(v string) *string { return &v }
	items := []transfer.Item{
		{Level: domain.LevelOrg, Path: []string{"corp"}, DisplayName: str("Corp"), Hyperscaler: str("aws")},
		{Level: domain.LevelBlock, Path: []string{"corp", "main"}, CIDR: str("not-a-cidr")},
	}
	res, err := s.Import(ctx, "json", items, domain.ImportOptions{})
	if err != nil || res.Applied || res.Summary[domain.ImportError] != 1 {
		t.Fatalf("one bad item must fail the file: %+v, %v", res, err)
	}
	if orgs, _ := s.ListOrgs(ctx, domain.PageRequest{Limit: 10}, ""); len(orgs.Items) != 0 {
		t.Error("the valid org must not survive a failed import")
	}
}

func TestImportKeepsDeletionProtection(t *testing.T) {
	ctx := context.Background()
	src := newTestService(t)
	org, blk, stg := tree(t, src)
	on, off := domain.Optional[bool]{Set: true, Value: true}, domain.Optional[bool]{Set: true}
	if _, err := src.UpdateOrg(ctx, org.ID, 0, domain.OrgUpdate{DeletionProtection: on}); err != nil {
		t.Fatal(err)
	}
	if _, err := src.UpdateBlock(ctx, blk.ID, 0, domain.BlockUpdate{DeletionProtection: off}); err != nil {
		t.Fatal(err)
	}
	if _, err := src.UpdateStage(ctx, stg.ID, 0, domain.StageUpdate{DeletionProtection: on}); err != nil {
		t.Fatal(err)
	}
	doc, err := src.Export(ctx, domain.LevelRoot, "", false)
	if err != nil {
		t.Fatal(err)
	}
	for _, format := range transfer.Formats {
		file, err := transfer.Encode(format, doc)
		if err != nil {
			t.Fatal(err)
		}
		items, err := transfer.Parse(format, file)
		if err != nil {
			t.Fatal(err)
		}
		dst := newTestService(t) // protects new blocks, so false has to come from the file
		if res, err := dst.Import(ctx, format, items, domain.ImportOptions{}); err != nil || !res.Applied {
			t.Fatalf("%s: %+v, %v", format, res, err)
		}
		got, err := dst.Export(ctx, domain.LevelRoot, "", false)
		if err != nil {
			t.Fatal(err)
		}
		o := got.Orgs[0]
		if b := o.Blocks[0]; !*o.DeletionProtection || *b.DeletionProtection || !*b.Stages[0].DeletionProtection {
			t.Errorf("%s: protection of org, block and stage must be true, false, true", format)
		}

		// The report names the field; only an update writes it.
		no := false
		change := []transfer.Item{{Line: 1, Level: domain.LevelOrg, Path: []string{"corp"}, DeletionProtection: &no}}
		res, err := dst.Import(ctx, format, change, domain.ImportOptions{Update: true, DryRun: true})
		if err != nil || res.Items[0].Action != domain.ImportUpdate || len(res.Items[0].Changes) != 1 || res.Items[0].Changes[0] != "deletion_protection" {
			t.Errorf("%s: dry run %+v, %v", format, res, err)
		}
		change[0].DeletionProtection = nil
		if res, err = dst.Import(ctx, format, change, domain.ImportOptions{Update: true}); err != nil || res.Items[0].Action != domain.ImportUnchanged {
			t.Errorf("%s: a file without the field must change nothing: %+v, %v", format, res, err)
		}
	}
}

// waitJob polls a background import until it ends.
func waitJob(t *testing.T, s *Service, ctx context.Context, id string) *domain.ImportJob {
	t.Helper()
	for range 600 {
		j, err := s.ImportJob(ctx, id)
		if err != nil {
			t.Fatal(err)
		}
		if j.Status != "running" {
			return j
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Fatal("the import does not end")
	return nil
}

func blockItems(n int) []transfer.Item {
	hyperscaler := "aws"
	items := []transfer.Item{{Line: 1, Level: domain.LevelOrg, Path: []string{"corp"}, Hyperscaler: &hyperscaler}}
	for i := range n {
		c := netip.PrefixFrom(netip.AddrFrom4([4]byte{10, byte(i >> 8), byte(i), 0}), 24).String()
		items = append(items, transfer.Item{Line: i + 2, Level: domain.LevelBlock, Path: []string{"corp", fmt.Sprintf("b%d", i)}, CIDR: &c})
	}
	return items
}

func TestBackgroundImport(t *testing.T) {
	s := newTestService(t)
	alice := reqctx.WithPrincipal(context.Background(), &domain.Principal{UserID: "", Email: "alice@acme.test", SuperAdmin: true})
	started := func(ctx context.Context, items []transfer.Item, opt domain.ImportOptions) *domain.ImportJob {
		t.Helper()
		req, cancel := context.WithCancel(ctx)
		j, err := s.StartImport(req, "csv", items, opt)
		cancel() // the client is gone
		if err != nil || j.Status != "running" || j.Total != len(items) {
			t.Fatalf("%+v, %v", j, err)
		}
		return j
	}
	blocks := func() int {
		t.Helper()
		page, err := s.ListOrgs(alice, domain.PageRequest{Limit: 10}, "")
		if err != nil {
			t.Fatal(err)
		}
		if len(page.Items) == 0 {
			return 0
		}
		return page.Items[0].BlockCount
	}

	// An error keeps everything out, and the report still has every item.
	bad := blockItems(50)
	bad[30].CIDR = bad[20].CIDR
	j := waitJob(t, s, alice, started(alice, bad, domain.ImportOptions{}).ID)
	var res domain.ImportResult
	if err := json.Unmarshal(j.Result, &res); err != nil || j.Status != domain.ImportFailed || res.Applied || len(res.Items) != 51 || res.Summary[domain.ImportError] != 1 {
		t.Errorf("failed import: %s %+v, %v", j.Status, res.Summary, err)
	}
	if j = waitJob(t, s, alice, started(alice, blockItems(50), domain.ImportOptions{DryRun: true}).ID); j.Status != domain.ImportSucceeded || blocks() != 0 {
		t.Errorf("a dry run succeeds and writes nothing: %s", j.Status)
	}

	// Only one runs at a time.
	first := started(alice, blockItems(300), domain.ImportOptions{})
	if _, err := s.StartImport(alice, "csv", blockItems(5), domain.ImportOptions{}); !domain.IsCode(err, domain.CodeInUse) {
		t.Errorf("a second import at the same time: %v", err)
	}
	if j = waitJob(t, s, alice, first.ID); j.Status != domain.ImportSucceeded || j.Done != 301 || blocks() != 300 {
		t.Errorf("import: %+v, %d blocks", j, blocks())
	}

	// The server stops in the middle.
	more := blockItems(3000)[1:]
	for i := range more {
		c := netip.PrefixFrom(netip.AddrFrom4([4]byte{11, byte(i >> 8), byte(i), 0}), 24).String()
		more[i].Path, more[i].CIDR = []string{"corp", fmt.Sprintf("c%d", i)}, &c
	}
	j = started(alice, more, domain.ImportOptions{})
	s.StopImports()
	if j, err := s.ImportJob(alice, j.ID); err != nil || j.Status != domain.ImportFailed || j.Error == nil || blocks() != 300 {
		t.Errorf("interrupted import: %+v, %v, %d blocks", j, err, blocks())
	}
}

func TestImportJobIsPrivateAndLostJobsFail(t *testing.T) {
	pool := testdb.New(t)
	s := New(postgres.New(pool), nil, nil, nil)
	ctx := context.Background()
	var userID, id string
	if err := pool.QueryRow(ctx, `INSERT INTO ipam.users (provider, email) VALUES ('local', 'a@acme.test') RETURNING id::text`).Scan(&userID); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx, `INSERT INTO ipam.import_jobs (user_id, dry_run, total, heartbeat_at)
		VALUES ($1::uuid, false, 5, now() - interval '2 minutes') RETURNING id::text`, userID).Scan(&id); err != nil {
		t.Fatal(err)
	}
	as := func(user string, super bool) context.Context {
		return reqctx.WithPrincipal(ctx, &domain.Principal{UserID: user, SuperAdmin: super})
	}
	if _, err := s.ImportJob(as("00000000-0000-0000-0000-000000000001", false), id); !domain.IsCode(err, domain.CodeNotFound) {
		t.Errorf("someone else's job: %v", err)
	}
	for _, c := range []context.Context{as(userID, false), as("00000000-0000-0000-0000-000000000001", true)} {
		if j, err := s.ImportJob(c, id); err != nil || j.Status != domain.ImportFailed || j.Error == nil {
			t.Errorf("a job without a heartbeat must count as failed: %+v, %v", j, err)
		}
	}
	if _, err := pool.Exec(ctx, `UPDATE ipam.import_jobs SET finished_at = now() - interval '2 days'`); err != nil {
		t.Fatal(err)
	}
	if err := s.PurgeImportJobs(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := s.ImportJob(as(userID, false), id); !domain.IsCode(err, domain.CodeNotFound) {
		t.Errorf("an old report must be gone: %v", err)
	}
}
