//go:build integration

package mongox

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"os"
	"testing"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"
)

func integrationDB(t *testing.T) *mongo.Database {
	t.Helper()
	uri := os.Getenv("FEATHER_TEST_MONGO_URI")
	if uri == "" {
		t.Skip("FEATHER_TEST_MONGO_URI is not set")
	}
	client, err := mongo.Connect(options.Client().ApplyURI(uri))
	if err != nil {
		t.Fatal(err)
	}
	db := client.Database(fmt.Sprintf("feather_mongox_%d", time.Now().UnixNano()))
	t.Cleanup(func() {
		_ = db.Drop(context.Background())
		_ = client.Disconnect(context.Background())
	})
	return db
}

func drain(t *testing.T, b *Bound) []bson.RawValue {
	t.Helper()
	stream, err := b.OpenCursor(t.Context(), 1000)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = stream.Close(context.Background()) }()
	var ids []bson.RawValue
	for {
		doc, ok, err := stream.Next(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		if !ok {
			return ids
		}
		ids = append(ids, doc.ID)
	}
}

// The shape that made exports slow: a filter for old records of one source, in
// a collection where most documents are newer or belong to other sources. Each
// step must touch only the matching documents.
func TestSelectiveExportDoesNotScanTheCollection(t *testing.T) {
	db := integrationDB(t)
	coll := db.Collection("logs")
	ctx := t.Context()

	const total, matching = 60_000, 600
	base := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	docs := make([]any, 0, total)
	for i := range total {
		// Old half: 1 in 50 is source 78. New half: never old enough to match.
		docs = append(docs, bson.D{
			{Key: "createdAt", Value: base.Add(time.Duration(i) * time.Minute)},
			{Key: "sourceId", Value: i % 50},
			{Key: "payload", Value: "xxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxx"},
		})
	}
	if _, err := coll.InsertMany(ctx, docs); err != nil {
		t.Fatal(err)
	}
	if _, err := coll.Indexes().CreateOne(ctx, mongo.IndexModel{Keys: bson.D{{Key: "sourceId", Value: 1}, {Key: "createdAt", Value: 1}}}); err != nil {
		t.Fatal(err)
	}
	cutoff := base.Add(total / 2 * time.Minute)
	filter := bson.D{
		{Key: "createdAt", Value: bson.D{{Key: "$lt", Value: cutoff}}},
		{Key: "sourceId", Value: bson.D{{Key: "$in", Value: bson.A{7}}}},
	}

	if err := db.RunCommand(ctx, bson.D{{Key: "profile", Value: 2}}).Err(); err != nil {
		t.Fatal(err)
	}
	b := Bind(NewSource(coll), filter, nil, "")
	if found, err := b.Fence(ctx); err != nil || !found {
		t.Fatalf("Fence = %v, %v", found, err)
	}
	count, err := b.Count(ctx)
	if err != nil || count != matching {
		t.Fatalf("Count = %d, %v, want %d", count, err, matching)
	}
	ids := drain(t, b)
	if len(ids) != matching {
		t.Fatalf("read %d documents, want %d", len(ids), matching)
	}
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	deleted, err := b.DeleteByIDs(ctx, log, ids, 200, 4)
	if err != nil || deleted != matching {
		t.Fatalf("DeleteByIDs = %d, %v, want %d", deleted, err, matching)
	}
	if err := db.RunCommand(ctx, bson.D{{Key: "profile", Value: 0}}).Err(); err != nil {
		t.Fatal(err)
	}

	cursor, err := db.Collection("system.profile").Find(ctx, bson.D{{Key: "ns", Value: coll.Database().Name() + ".logs"}})
	if err != nil {
		t.Fatal(err)
	}
	var ops []struct {
		Op   string `bson:"op"`
		Docs int64  `bson:"docsExamined"`
		Keys int64  `bson:"keysExamined"`
		Plan string `bson:"planSummary"`
	}
	if err := cursor.All(ctx, &ops); err != nil {
		t.Fatal(err)
	}
	if len(ops) < 6 {
		t.Fatalf("profiled %d operations, want the fence, count, read and three deletes", len(ops))
	}
	for _, op := range ops {
		t.Logf("%-8s keys=%d docs=%d %s", op.Op, op.Keys, op.Docs, op.Plan)
		if op.Docs > matching || op.Keys > 2*matching {
			t.Errorf("%s examined %d keys and %d documents for %d matches", op.Op, op.Keys, op.Docs, matching)
		}
	}
	left, err := coll.CountDocuments(ctx, bson.D{})
	if err != nil || left != total-matching {
		t.Errorf("%d documents left, %v, want %d", left, err, total-matching)
	}
}

func TestFenceKeepsLateArrivalsOutOfReadsAndDeletes(t *testing.T) {
	coll := integrationDB(t).Collection("late")
	ctx := t.Context()
	filter := bson.D{{Key: "old", Value: true}}

	// Matching ids of two types, and a newest document that does not match.
	if _, err := coll.InsertMany(ctx, []any{
		bson.D{{Key: "_id", Value: "text-id"}, {Key: "old", Value: true}},
		bson.D{{Key: "_id", Value: bson.NewObjectID()}, {Key: "old", Value: true}},
		bson.D{{Key: "_id", Value: bson.NewObjectID()}, {Key: "old", Value: false}},
	}); err != nil {
		t.Fatal(err)
	}
	b := Bind(NewSource(coll), filter, nil, "")
	if found, err := b.Fence(ctx); err != nil || !found {
		t.Fatalf("Fence = %v, %v", found, err)
	}
	late := bson.NewObjectID()
	if _, err := coll.InsertOne(ctx, bson.D{{Key: "_id", Value: late}, {Key: "old", Value: true}}); err != nil {
		t.Fatal(err)
	}

	ids := drain(t, b)
	if len(ids) != 2 {
		t.Fatalf("read %d documents, want the 2 present at the start", len(ids))
	}
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	// Even handed the late id outright, the fence keeps it.
	deleted, err := b.DeleteByIDs(ctx, log, append(ids, rawObjectID(t, late)), 0, 4)
	if err != nil || deleted != 2 {
		t.Fatalf("DeleteByIDs = %d, %v, want 2", deleted, err)
	}
	if n, err := coll.CountDocuments(ctx, bson.D{{Key: "_id", Value: late}}); err != nil || n != 1 {
		t.Errorf("the late arrival is gone (%d, %v)", n, err)
	}
}

func TestFenceOnAnEmptyCollection(t *testing.T) {
	b := Bind(NewSource(integrationDB(t).Collection("empty")), bson.D{}, nil, "")
	if found, err := b.Fence(t.Context()); err != nil || found {
		t.Fatalf("Fence = %v, %v, want nothing found", found, err)
	}
}
