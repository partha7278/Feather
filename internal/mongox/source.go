package mongox

import (
	"context"
	"log/slog"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"

	"github.com/unifers/feather/internal/source"
)

// Source is the collection-shaped surface a MongoDB run needs. The runner
// drives it through Bind, which applies the run's filter and presents it as a
// source.Source.
//
// It exists so the runner can be tested. The pipeline's central promise —
// nothing is deleted until every copy is stored and verified — was checked by a
// comment and nothing else, because exercising it meant a real MongoDB and a
// real bucket. Behind this interface a test can make an upload fail on demand
// and assert that DeleteByIDs is never reached.
//
// It is deliberately narrow: four operations, the ones a retention run performs.
type Source interface {
	// MaxID is the largest _id in the collection at this instant, used to fence
	// the run off from documents written after it started.
	MaxID(ctx context.Context) (bson.RawValue, bool, error)

	// Count is how many documents the filter matches.
	Count(ctx context.Context, filter bson.D) (int64, error)

	// OpenCursor streams matching documents, in no particular order.
	OpenCursor(ctx context.Context, filter, projection bson.D, fetchSize int32, timestampField string) (Stream, error)

	// DeleteByIDs removes documents by id, re-applying the filter so a document
	// that stopped matching is left alone.
	DeleteByIDs(ctx context.Context, log *slog.Logger, filter bson.D, ids []bson.RawValue, chunkSize, parallel int) (int64, error)
}

// Stream is an open cursor over matching documents.
type Stream = source.Stream

// CollectionSource adapts a real MongoDB collection to Source.
type CollectionSource struct {
	coll *mongo.Collection
}

// NewSource wraps a collection.
func NewSource(coll *mongo.Collection) *CollectionSource {
	return &CollectionSource{coll: coll}
}

func (c *CollectionSource) MaxID(ctx context.Context) (bson.RawValue, bool, error) {
	return MaxID(ctx, c.coll)
}

func (c *CollectionSource) Count(ctx context.Context, filter bson.D) (int64, error) {
	return Count(ctx, c.coll, filter)
}

func (c *CollectionSource) OpenCursor(ctx context.Context, filter, projection bson.D, fetchSize int32, timestampField string) (Stream, error) {
	return OpenCursor(ctx, c.coll, filter, projection, fetchSize, timestampField)
}

func (c *CollectionSource) DeleteByIDs(ctx context.Context, log *slog.Logger, filter bson.D, ids []bson.RawValue, chunkSize, parallel int) (int64, error) {
	return DeleteByIDs(ctx, log, c.coll, filter, ids, chunkSize, parallel)
}

// Bound is a Source with one run's filter applied: the adapter from the
// collection-shaped surface above to the engine-neutral source.Source the
// runner drives.
type Bound struct {
	src    Source
	filter bson.D
	// fenced is filter plus the _id bound. Everything that reads or deletes
	// documents uses it; only Count uses the bare filter.
	fenced         bson.D
	projection     bson.D
	timestampField string
}

// Bind applies a resolved filter and projection to a collection for one run.
func Bind(src Source, filter, projection bson.D, timestampField string) *Bound {
	return &Bound{src: src, filter: filter, fenced: filter, projection: projection, timestampField: timestampField}
}

var _ source.Source = (*Bound)(nil)

// Fence narrows the filter to the _ids that exist now. See MaxID.
func (b *Bound) Fence(ctx context.Context) (bool, error) {
	maxID, found, err := b.src.MaxID(ctx)
	if err != nil || !found {
		return false, err
	}
	b.fenced = FenceAtID(b.filter, maxID)
	return true, nil
}

// Count uses the filter without the fence. The fence is on _id, which an index
// on the filtered fields does not hold, so including it would make the server
// fetch every matching document instead of counting index keys. The count is for
// progress and for skipping empty runs, so including a few late arrivals is fine.
func (b *Bound) Count(ctx context.Context) (int64, error) {
	return b.src.Count(ctx, b.filter)
}

func (b *Bound) OpenCursor(ctx context.Context, fetchSize int32) (source.Stream, error) {
	return b.src.OpenCursor(ctx, b.fenced, b.projection, fetchSize, b.timestampField)
}

func (b *Bound) DeleteByIDs(ctx context.Context, log *slog.Logger, ids []bson.RawValue, chunkSize, parallel int) (int64, error) {
	return b.src.DeleteByIDs(ctx, log, b.fenced, ids, chunkSize, parallel)
}
