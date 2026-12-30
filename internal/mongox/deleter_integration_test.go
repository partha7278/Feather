//go:build integration

package mongox

import (
	"io"
	"log/slog"
	"testing"

	"go.mongodb.org/mongo-driver/v2/bson"
)

// Chunks are deleted in parallel. Every archived document must still go exactly
// once, one that stopped matching must stay, and the count must be exact.
func TestParallelDeleteRemovesExactlyTheArchivedDocuments(t *testing.T) {
	coll := integrationDB(t).Collection("parallel")
	ctx := t.Context()

	const total = 5_003
	docs := make([]any, 0, total)
	for i := range total {
		docs = append(docs, bson.D{{Key: "_id", Value: i}, {Key: "old", Value: true}})
	}
	if _, err := coll.InsertMany(ctx, docs); err != nil {
		t.Fatal(err)
	}
	b := Bind(NewSource(coll), bson.D{{Key: "old", Value: true}}, nil, "")
	ids := drain(t, b)
	if len(ids) != total {
		t.Fatalf("read %d documents, want %d", len(ids), total)
	}

	// Changed after being read, so it no longer qualifies.
	if _, err := coll.UpdateByID(ctx, 2_500, bson.D{{Key: "$set", Value: bson.D{{Key: "old", Value: false}}}}); err != nil {
		t.Fatal(err)
	}

	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	deleted, err := b.DeleteByIDs(ctx, log, ids, 100, 4)
	if err != nil || deleted != total-1 {
		t.Fatalf("DeleteByIDs = %d, %v, want %d", deleted, err, total-1)
	}
	if left, err := coll.CountDocuments(ctx, bson.D{}); err != nil || left != 1 {
		t.Errorf("%d documents left, %v, want only the one that changed", left, err)
	}
}

// A chunk that fails must not lose the count of the chunks that succeeded.
func TestParallelDeleteCountsWhatSucceededBeforeAFailure(t *testing.T) {
	coll := integrationDB(t).Collection("partial")
	ctx := t.Context()

	const total = 2_000
	docs := make([]any, 0, total)
	for i := range total {
		docs = append(docs, bson.D{{Key: "_id", Value: i}})
	}
	if _, err := coll.InsertMany(ctx, docs); err != nil {
		t.Fatal(err)
	}
	b := Bind(NewSource(coll), bson.D{}, nil, "")
	ids := drain(t, b)

	// An _id type byte the server does not know makes the middle chunk fail.
	ids[1_000] = bson.RawValue{Type: bson.Type(0x20)}

	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	deleted, err := b.DeleteByIDs(ctx, log, ids, 100, 4)
	if err == nil {
		t.Fatal("DeleteByIDs succeeded with an invalid id")
	}
	left, countErr := coll.CountDocuments(ctx, bson.D{})
	if countErr != nil {
		t.Fatal(countErr)
	}
	if deleted == 0 || deleted != total-left {
		t.Errorf("reported %d deleted, but %d are gone", deleted, total-left)
	}
	if left < 100 {
		t.Errorf("%d documents left, but the failed chunk held 100", left)
	}
}
