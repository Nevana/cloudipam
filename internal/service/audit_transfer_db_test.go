package service

import (
	"context"
	"testing"

	"github.com/Nevana/cloudipam/internal/domain"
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
