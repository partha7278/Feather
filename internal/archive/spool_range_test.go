package archive

import (
	"io"
	"strings"
	"testing"

	"go.mongodb.org/mongo-driver/v2/bson"

	"github.com/unifers/feather/internal/config"
	"github.com/unifers/feather/internal/mongox"
)

func docWithID(t testing.TB, id any, fields ...bson.E) mongox.Document {
	t.Helper()
	raw, err := bson.Marshal(append(bson.D{{Key: "_id", Value: id}}, fields...))
	if err != nil {
		t.Fatal(err)
	}
	return mongox.Document{Raw: raw, ID: bson.Raw(raw).Lookup("_id")}
}

// Documents arrive in the order of whichever index the server used, so the
// catalogue's id range cannot be read off the first and last of them.
func TestIDRangeDoesNotDependOnArrivalOrder(t *testing.T) {
	low, mid, high := bson.NewObjectID(), bson.NewObjectID(), bson.NewObjectID()
	for name, tc := range map[string]struct {
		ids      []any
		min, max string
	}{
		"object ids": {[]any{mid, high, low}, low.Hex(), high.Hex()},
		"strings":    {[]any{"m", "z", "a"}, "a", "z"},
	} {
		t.Run(name, func(t *testing.T) {
			spool, err := NewSpool(t.TempDir(), "range", config.Compression{Codec: config.CodecGzip, Level: 6})
			if err != nil {
				t.Fatal(err)
			}
			for _, id := range tc.ids {
				if err := spool.Add(docWithID(t, id)); err != nil {
					t.Fatal(err)
				}
			}
			result, err := spool.Finish("range")
			if err != nil {
				t.Fatal(err)
			}
			if result.MinID != tc.min || result.MaxID != tc.max {
				t.Errorf("range %s..%s, want %s..%s", result.MinID, result.MaxID, tc.min, tc.max)
			}
		})
	}
}

// An API log is a few KB of nested, repetitive JSON; this measures how fast a
// batch of them can be encoded and compressed.
func BenchmarkSpoolAdd(b *testing.B) {
	owner := bson.D{{Key: "name", Value: "OWNER NAME"}, {Key: "address", Value: strings.Repeat("12 MG ROAD PUNE ", 6)}}
	var fields bson.D
	for i := range 45 {
		fields = append(fields, bson.E{Key: "vehicle_field_" + string(rune('a'+i%26)) + string(rune('a'+i/26)), Value: bson.NewObjectID().Hex()})
	}
	doc := docWithID(b, bson.NewObjectID(), bson.E{Key: "sourceId", Value: 78}, bson.E{Key: "response", Value: append(fields, bson.E{Key: "owner", Value: owner})})
	for name, comp := range map[string]config.Compression{
		"gzip6": {Codec: config.CodecGzip, Level: 6},
		"gzip1": {Codec: config.CodecGzip, Level: 1},
		"zstd2": {Codec: config.CodecZstd, Level: 2},
	} {
		b.Run(name, func(b *testing.B) {
			spool, err := NewSpool(b.TempDir(), "bench", comp)
			if err != nil {
				b.Fatal(err)
			}
			b.SetBytes(int64(len(doc.Raw)))
			for b.Loop() {
				if err := spool.Add(doc); err != nil {
					b.Fatal(err)
				}
			}
			_ = spool.Discard()
		})
	}
	b.Run("encode only", func(b *testing.B) {
		b.SetBytes(int64(len(doc.Raw)))
		for b.Loop() {
			line, err := bson.MarshalExtJSON(doc.Raw, true, false)
			if err != nil {
				b.Fatal(err)
			}
			_, _ = io.Discard.Write(line)
		}
	})
}
