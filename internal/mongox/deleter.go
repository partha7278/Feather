package mongox

import (
	"context"
	"fmt"
	"log/slog"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"

	"github.com/unifers/feather/internal/retry"
	"github.com/unifers/feather/internal/source"
)

// DeleteByIDs removes exactly the documents that were archived, in chunks,
// with up to parallel chunks in flight.
//
// The original filter is re-applied alongside the id list. That is the point of
// this function: between the read and the delete a document may have been
// updated so that it no longer matches the retention condition, and such a
// document must survive even though its id is in the archive. The archive then
// holds a copy of a row that still exists, which is harmless; the reverse —
// deleting a row that no longer qualified — is not.
// A chunk that fails is retried. DeleteMany with an explicit id list is
// idempotent — a document deleted by a first attempt that then lost its
// response simply does not match the second — so the only cost of a retry is
// that the redelivered ids contribute nothing to the count, which is the same
// undercount a lost response produces anyway.
func DeleteByIDs(ctx context.Context, log *slog.Logger, coll *mongo.Collection, filter bson.D, ids []bson.RawValue, chunkSize, parallel int) (int64, error) {
	// The ids say exactly which documents to visit. Without the hint the planner
	// may pick an index on the filter instead, and scan every matching document
	// again for each chunk.
	opts := options.DeleteMany().SetHint(bson.D{{Key: "_id", Value: 1}})

	deleted, err := source.DeleteChunks(ctx, len(ids), chunkSize, parallel, func(ctx context.Context, start, end int) (int64, error) {
		chunk := make(bson.A, 0, end-start)
		for _, id := range ids[start:end] {
			chunk = append(chunk, id)
		}

		var n int64
		err := retry.Do(ctx, log, retry.DefaultPolicy, "delete archived documents", func(ctx context.Context) error {
			result, err := coll.DeleteMany(ctx, guardedFilter(filter, chunk), opts)
			if err != nil {
				return err
			}
			n = result.DeletedCount
			return nil
		})
		return n, err
	})
	if err != nil {
		return deleted, fmt.Errorf("deleting archived documents: %w", err)
	}
	return deleted, nil
}

func guardedFilter(filter bson.D, ids bson.A) bson.D {
	idClause := bson.D{{Key: "_id", Value: bson.D{{Key: "$in", Value: ids}}}}
	if len(filter) == 0 {
		return idClause
	}
	return bson.D{{Key: "$and", Value: bson.A{filter, idClause}}}
}
