package store

import (
	"database/sql"
	"testing"

	"go.uber.org/zap"

	"canette.dev/controller/internal/storetest"
)

// testStore returns a store on a new copy of the migrated test database, with
// storetest.SeedProject's rows (see storetest for how to run these tests).
func testStore(t *testing.T) (*Store, *sql.DB) {
	t.Helper()
	db := storetest.DB(t)
	return New(db, zap.NewNop()), db
}

func deploymentState(t *testing.T, db *sql.DB, id string) (status, errMsg string, claimedAt sql.NullTime) {
	t.Helper()
	var msg sql.NullString
	if err := db.QueryRow(`SELECT status, error_message, claimed_at FROM deployments WHERE id = $1`, id).
		Scan(&status, &msg, &claimedAt); err != nil {
		t.Fatal(err)
	}
	return status, msg.String, claimedAt
}

func manifestOf(t *testing.T, db *sql.DB, id string) string {
	t.Helper()
	var manifest sql.NullString
	if err := db.QueryRow(`SELECT applied_manifest FROM deployments WHERE id = $1`, id).Scan(&manifest); err != nil {
		t.Fatal(err)
	}
	return manifest.String
}
