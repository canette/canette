# Template examples

Ready-to-use [`canette-template.yaml`](https://canette.dev/docs/configuration/templates) files. To use one, open a project in the dashboard, click **From template**, and paste the file's contents.

| File | What it creates |
|------|-----------------|
| [`postgres.yaml`](./postgres.yaml) | Private PostgreSQL 16 in hardened mode |
| [`mariadb.yaml`](./mariadb.yaml) | Private MariaDB 11.8 (MySQL-compatible) in hardened mode |
| [`valkey.yaml`](./valkey.yaml) | Private Valkey 8 (Redis-compatible) in hardened mode, with a password |
| [`web-app-postgres.yaml`](./web-app-postgres.yaml) | A web app built from Git plus a hardened PostgreSQL, wired together with a `DATABASE_URL` secret built from the database's password |

Each database template declares its persistent volume, which the wizard creates together with the app. Review the size there: it can't be changed later.

See [Databases](https://canette.dev/docs/configuration/templates#databases) in the docs for the details, and for backup and restore.

`apps/api/tests/examples/templates.test.ts` and `apps/controller/internal/config/examples_test.go` check that every file here parses as a template and has a valid `security` block.
