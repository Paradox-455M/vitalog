package repository

import (
	"context"
	"os"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/vitalog/backend/internal/crypto"
	"github.com/vitalog/backend/internal/model"
)

// These tests need a throwaway database: they create tables in it.
func testRepo(t *testing.T) (*HealthValueRepository, *pgxpool.Pool) {
	t.Helper()
	url := os.Getenv("TEST_DATABASE_URL")
	if url == "" {
		t.Skip("TEST_DATABASE_URL not set")
	}
	ctx := context.Background()
	pool, err := pgxpool.New(ctx, url)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	_, err = pool.Exec(ctx, `
		CREATE TABLE IF NOT EXISTS user_keys (user_id uuid PRIMARY KEY, encrypted_dek bytea NOT NULL);
		CREATE TABLE IF NOT EXISTS documents (id uuid PRIMARY KEY, owner_id uuid NOT NULL, deleted_at timestamptz);
		CREATE TABLE IF NOT EXISTS health_values (
			id uuid PRIMARY KEY, document_id uuid NOT NULL REFERENCES documents(id), family_member_id uuid,
			canonical_name text NOT NULL, display_name text NOT NULL, value bytea NOT NULL, unit text,
			reference_low bytea, reference_high bytea, is_flagged boolean NOT NULL, report_date date NOT NULL,
			created_at timestamptz NOT NULL DEFAULT now());
	`)
	if err != nil {
		t.Fatal(err)
	}
	return NewHealthValueRepository(pool, crypto.NewService(pool, make([]byte, 32))), pool
}

func newDoc(t *testing.T, pool *pgxpool.Pool, owner uuid.UUID) uuid.UUID {
	t.Helper()
	id := uuid.New()
	if _, err := pool.Exec(context.Background(), `INSERT INTO documents (id, owner_id) VALUES ($1, $2)`, id, owner); err != nil {
		t.Fatal(err)
	}
	return id
}

func value(doc uuid.UUID, name string, v float64, day string) model.HealthValue {
	date, _ := time.Parse("2006-01-02", day)
	return model.HealthValue{DocumentID: doc, CanonicalName: name, DisplayName: name, Value: v, ReportDate: date}
}

func TestCreateBatchRollsBackOnFailure(t *testing.T) {
	repo, pool := testRepo(t)
	ctx := context.Background()
	owner := uuid.New()
	doc := newDoc(t, pool, owner)

	err := repo.CreateBatch(ctx, owner, []model.HealthValue{
		value(doc, "ferritin", 10, "2026-01-01"),
		value(uuid.New(), "hba1c", 5, "2026-01-01"), // no such document
	})
	if err == nil {
		t.Fatal("expected an error")
	}
	var n int
	if err := pool.QueryRow(ctx, `SELECT COUNT(*) FROM health_values WHERE document_id = $1`, doc).Scan(&n); err != nil {
		t.Fatal(err)
	}
	if n != 0 {
		t.Fatalf("saved %d values, want 0", n)
	}
}

func TestGetPreviousValuesLatestPerNameAndOwnerIsolation(t *testing.T) {
	repo, pool := testRepo(t)
	ctx := context.Background()
	owner, other := uuid.New(), uuid.New()
	doc, otherDoc := newDoc(t, pool, owner), newDoc(t, pool, other)
	member := uuid.New()
	memberValue := value(doc, "ferritin", 77, "2026-03-01")
	memberValue.FamilyMemberID = &member

	if err := repo.CreateBatch(ctx, owner, []model.HealthValue{
		value(doc, "ferritin", 10, "2026-01-01"),
		value(doc, "ferritin", 20, "2026-02-01"),
		value(doc, "hba1c", 5.5, "2026-01-01"),
		value(doc, "tsh", 3, "2026-06-01"), // not before the cutoff
		memberValue,
	}); err != nil {
		t.Fatal(err)
	}
	if err := repo.CreateBatch(ctx, other, []model.HealthValue{value(otherDoc, "ferritin", 999, "2026-04-01")}); err != nil {
		t.Fatal(err)
	}

	cutoff, _ := time.Parse("2006-01-02", "2026-05-01")
	names := []string{"ferritin", "hba1c", "tsh"}
	got, err := repo.GetPreviousValues(ctx, owner, names, nil, cutoff)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || got["ferritin"] != 20 || got["hba1c"] != 5.5 {
		t.Fatalf("self: got %v", got)
	}
	got, err = repo.GetPreviousValues(ctx, owner, names, &member, cutoff)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got["ferritin"] != 77 {
		t.Fatalf("family member: got %v", got)
	}
}
