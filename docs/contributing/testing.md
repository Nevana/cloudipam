# Tests

This page lists the test suites, when to run each and how to run them by hand.
It is for contributors.

## Run the tests

`make check` runs gofmt, `go vet` and the unit tests, and fails below the
coverage floor `COVER_MIN`. Add `make test-godb` after changes to Go code that
uses the database: it starts PostgreSQL and runs the tests that give each test
its own freshly migrated database (`internal/testdb`; without
`IPAM_TEST_DATABASE_URL` those tests skip), with its own floor `COVER_DB_MIN`.
Add `make test-sql` after
changes to migrations, SQL or the database layer, `make test-e2e` after changes
to the API, IAM, audit or import/export, `make test-backup` after changes to the
schema or the backup setup, and `make test-ui` after UI changes (Playwright,
screenshots in `./shots`). `make helm-lint` checks the chart and `make
test-helm` installs it into a kind cluster. `make test-all` runs everything
except the UI test. `make test-integrations` starts real Elasticsearch, Splunk
and Alertmanager from `docker-compose.integrations.yml` and checks that each
integration delivers (slow: Splunk takes minutes to start; it is not part of
`test-all`).

`make test-load` fills a database with 1,000 blocks, 10,000 stages and 50,000
subnetworks (`test/e2e/load.sql`), times the tree, status, alerts, lookup,
search, `next-available`, allocation and the export, prints time and size and
fails when a call is over its limit. The limits in `test/e2e/load_test.py` are
about ten times what a small machine needs. Run it after changes to queries, the
alert evaluation or the tree. CI runs it on every push to `main`, not on pull
requests, and it is not part of `test-all`.

The same suites by hand:

```sh
go test ./...                                          # CIDR math, access evaluation, credentials
psql "$DB" -qtA -f test/sql/invariants.sql     | grep -E '^(PASS|FAIL)'   # fresh, empty DB
psql "$DB" -qtA -f test/sql/iam_invariants.sql | grep -E '^(PASS|FAIL)'
psql "$DB" -qtA -f test/sql/audit_invariants.sql | grep -E '^(PASS|FAIL)'
psql "$DB" -qtA -f test/sql/capacity_invariants.sql | grep -E '^(PASS|FAIL)'
PSQL="psql $DB" ./test/sql/super_admin_race.sh         # concurrent demotion of two admins
PSQL="psql $DB" ./test/sql/secondary_overlap_race.sh  # overlapping networks created at once

# end-to-end, each against a fresh database:
python3 test/e2e/api_test.py http://localhost:8080 "$ADMIN_PASSWORD"
python3 test/e2e/audit_test.py http://localhost:8080 "$ADMIN_PASSWORD"
python3 test/e2e/transfer_test.py http://localhost:8080 "$ADMIN_PASSWORD"
IPAM_LOG_EXPORT_E2E_SPLUNK_TOKEN=e2e-hec-token ipamd …   # then (runs its own stub sink):
python3 test/e2e/logexport_test.py http://localhost:8080 "$ADMIN_PASSWORD"
# webhook_test.py needs ipamd started with IPAM_WEBHOOK_E2E_{SLACK,TEAMS,JSON,BAD}_URL pointing at
# http://127.0.0.1:<port>/{slack,teams,json,fail} and IPAM_WEBHOOK_E2E_SECRET=whsec-e2e; make test-e2e does this
# webhook, iam and ui also need IPAM_SMTP_HOST=127.0.0.1 IPAM_SMTP_PORT=<smtp port> IPAM_SMTP_TLS=none
# IPAM_SMTP_FROM=ipam@acme.test; each test runs the mailbox itself (E2E_SMTP_PORT for ui)
python3 test/e2e/webhook_test.py http://localhost:8080 "$ADMIN_PASSWORD" <port> <smtp port>
go run ./test/fakeidp &                                 # fake OIDC provider on 127.0.0.1:9999
FAKE_IDP_SECRET=s3cret ipamd …                          # then:
python3 test/e2e/iam_test.py http://localhost:8080 "$ADMIN_PASSWORD" http://127.0.0.1:9999 <smtp port>
IPAM_ADMIN_PASSWORD=… ./scripts/seed-demo.sh && ADMIN_PASSWORD=… node test/e2e/ui_test.js http://localhost:8080 /tmp/shots
```

Unit tests live next to the code they cover. SQL invariants are in `test/sql/`,
end-to-end suites in `test/e2e/`, and the fake OIDC provider in `test/fakeidp/`.

## Next steps

- [Development](development.md)
- [Test the Helm chart locally](kubernetes-locally.md)
