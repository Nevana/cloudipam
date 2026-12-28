# Import and export formats

This page describes the YAML, JSON and CSV formats and the rules for imports and
exports.

Resources can be imported from, and exported to, YAML, JSON or CSV. A file names
every resource by its path of names (org / block / stage / subnetwork /
secondary range), never by id. A stage's name defaults to its type, so
`stage_type: prod` alone is a stage named `prod`; give `name` as well for a
second stage of the same type (`name: prod-b`, `stage_type: prod`; in CSV the
`type` column). Files stay readable, can be imported again, and move between
installations.

```yaml
version: 1
orgs:
  - name: eu.region.acme
    hyperscaler: gcp
    blocks:
      - name: core
        cidr: 10.0.0.0/12
        deletion_protection: true
        stages:
          - stage_type: prod
            cidr: 10.0.0.0/14
            subnetworks:
              - name: web
                subnet_type: internal
                prefix_length: 24          # allocated on import
                labels: {team: platform}
                secondary_ranges:
                  - {name: pods, kind: pods, cidr: 10.4.0.0/16}
            iam:                           # only with include_iam=true
              - role: roles/ipam.viewer
                members: [user:alice@acme.test, group:netops]
```

JSON uses the same shape. CSV has one row per resource, with the parent's path
in its own column:

```csv
kind,parent,name,cidr,prefix_length,type,labels
block,eu.region.acme,core,10.0.0.0/12,,,
subnetwork,eu.region.acme/core/prod,web,,24,internal,team=platform
```

## Behaviour

- **Size:** at most 20 MB and 100,000 resources per file. CSV is the smallest
  format. For orientation, 55,000 resources with explicit CIDRs took 75 seconds
  on a small machine; `prefix_length` with thousands of resources in one parent
  takes longer.
- **Large imports:** above 1,000 resources the import runs in the background.
  `POST /v1/import` answers `202` with a job, and `GET /v1/import/{id}` returns
  its progress and then the report, which is kept for a day. The web UI and
  `ipamctl` wait for it. The job goes on when the client disconnects. If the
  server stops, the job fails and nothing is written. One large import runs at a
  time. Only the user who started it and super admins can read it.
- **While it runs:** changes to the orgs, blocks and stages it touches wait
  until it ends, and so do the audit export and webhooks. Dry runs hold them up
  in the same way.
- **Atomic:** `POST /v1/import` applies the whole file in one transaction.
  Either every item succeeds or nothing is written.
- **Every problem at once:** each item is checked even after an earlier one
  failed, and the report lists every problem with its line number.
- **Dry run:** `?dry_run=true` does the same work and rolls back. Its report is
  exactly what the import would do, including the CIDRs that `prefix_length`
  allocates.
- **Existing resources:** they are skipped and reported with the fields that
  differ. `?on_existing=update` writes those fields instead. Fields the file
  leaves out are kept, and nothing is ever deleted.
- **Deletion protection:** exports carry `deletion_protection` for orgs, blocks
  and stages. When a file leaves it out, new blocks follow Global settings →
  *Protect new blocks* and new orgs and stages are unprotected. Changing it on an
  existing resource needs the permission to delete that resource.
- **Bindings:** ignored unless `?include_iam=true`. Even then they only add
  members, never remove any.
- **Export:** `GET /v1/export?resource_kind=stage&resource_id=…&format=csv`
  returns a subtree, or everything without a resource. The ancestors come along
  so the file imports into the same place. Add `&include_iam=true` for the
  bindings.
- **CSV and formulas:** spreadsheets run cells that start with `=`, `+`, `-`,
  `@`, a tab or a carriage return as formulas. The CSV export therefore puts a
  `'` in front of such `description`, `display_name`, `region` and `cloud_ref`
  values (also when they already start with `'` before that character), and the
  CSV import removes one leading `'` in that case, so values survive a round
  trip unchanged. Your spreadsheet may show the `'`.
- **Rights:** both follow IAM, so you import only where you may create and
  export only what you can see.

## Next steps

- [Import and export in the web UI](../how-to/import-and-export.md)
- [Command line reference](cli.md)
