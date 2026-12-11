package store

import (
	"context"
	"database/sql"
	"testing"
	"time"
)

func TestUpdateRuntimeHealth(t *testing.T) {
	s, db := testStore(t)
	ctx := context.Background()
	before := time.Now().Add(-time.Second)

	// The status reader created the row first: the verdict joins it.
	if err := s.UpdateKubernetesStatus(ctx, "a1", `{"workload":"present"}`); err != nil {
		t.Fatal(err)
	}
	if err := s.UpdateRuntimeHealth(ctx, "a1", "unhealthy", "CrashLoopBackOff"); err != nil {
		t.Fatal(err)
	}
	if err := s.UpdateRuntimeHealth(ctx, "a1", "healthy", ""); err != nil {
		t.Fatal(err)
	}
	var health string
	var reason, k8s sql.NullString
	var updatedAt sql.NullTime
	if err := db.QueryRow(`SELECT runtime_health, runtime_health_reason, runtime_health_updated_at, kubernetes_status
		FROM app_observed_status WHERE app_id = 'a1'`).Scan(&health, &reason, &updatedAt, &k8s); err != nil {
		t.Fatal(err)
	}
	if health != "healthy" || reason.Valid {
		t.Errorf("verdict = %q, reason %v, want healthy with no reason", health, reason)
	}
	if !updatedAt.Valid || updatedAt.Time.Before(before) {
		t.Errorf("runtime_health_updated_at = %v, want now", updatedAt)
	}
	if k8s.String != `{"workload":"present"}` {
		t.Errorf("kubernetes_status = %v, want it kept", k8s)
	}

	// A verdict creates the row when it comes first.
	if _, err := db.Exec(`DELETE FROM app_observed_status`); err != nil {
		t.Fatal(err)
	}
	if err := s.UpdateRuntimeHealth(ctx, "a1", "unhealthy", "OOMKilled"); err != nil {
		t.Fatal(err)
	}
	if err := db.QueryRow(`SELECT runtime_health, runtime_health_reason FROM app_observed_status WHERE app_id = 'a1'`).
		Scan(&health, &reason); err != nil || health != "unhealthy" || reason.String != "OOMKilled" {
		t.Errorf("first write: %q %v, err %v", health, reason, err)
	}

	// An app deleted since it was read gets no row, and no FK error.
	if err := s.UpdateRuntimeHealth(ctx, "deleted-app", "healthy", ""); err != nil {
		t.Fatalf("deleted app: %v", err)
	}
	var n int
	if err := db.QueryRow(`SELECT count(*) FROM app_observed_status WHERE app_id = 'deleted-app'`).Scan(&n); err != nil || n != 0 {
		t.Errorf("deleted app: %d rows, err %v", n, err)
	}
}
