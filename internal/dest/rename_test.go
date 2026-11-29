package dest

import (
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"testing"
)

// --- a stand-in for the S3 API, just enough to rename ----------------------

type fakeS3 struct {
	mu        sync.Mutex
	objects   map[string]string // key below the bucket -> body
	classes   map[string]string
	failCopy  bool
	corrupt   bool // a copy lands with different bytes
	failDel   bool
	deletions []string
}

func newFakeS3(t *testing.T, objects map[string]string) (*fakeS3, *S3Destination) {
	t.Helper()
	hermeticAWS(t)
	fake := &fakeS3{objects: objects, classes: map[string]string{}}
	server := httptest.NewServer(http.HandlerFunc(fake.serve))
	t.Cleanup(server.Close)
	d, err := NewS3Destination(t.Context(), s3Config("cold", server.URL))
	if err != nil {
		t.Fatal(err)
	}
	return fake, d
}

func (f *fakeS3) serve(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	_, _ = io.Copy(io.Discard, r.Body)

	key, ok := strings.CutPrefix(r.URL.Path, "/archives/")
	if !ok {
		http.Error(w, "wrong bucket", http.StatusNotFound)
		return
	}
	notFound := func() {
		w.Header().Set("Content-Type", "application/xml")
		w.WriteHeader(http.StatusNotFound)
		if r.Method != http.MethodHead {
			_, _ = io.WriteString(w, `<Error><Code>NoSuchKey</Code><Message>missing</Message></Error>`)
		}
	}

	switch r.Method {
	case http.MethodHead, http.MethodGet:
		body, ok := f.objects[key]
		if !ok {
			notFound()
			return
		}
		w.Header().Set("Content-Length", strconv.Itoa(len(body)))
		if class := f.classes[key]; class != "" {
			w.Header().Set("x-amz-storage-class", class)
		}
		w.WriteHeader(http.StatusOK)
		if r.Method == http.MethodGet {
			_, _ = io.WriteString(w, body)
		}
	case http.MethodPut:
		source := r.Header.Get("x-amz-copy-source")
		if source == "" || f.failCopy {
			http.Error(w, `<Error><Code>InternalError</Code><Message>no</Message></Error>`, http.StatusInternalServerError)
			return
		}
		decoded, _ := url.PathUnescape(source)
		from := strings.TrimPrefix(strings.TrimPrefix(decoded, "/"), "archives/")
		body, ok := f.objects[from]
		if !ok {
			notFound()
			return
		}
		if f.corrupt {
			body += "!"
		}
		f.objects[key] = body
		f.classes[key] = r.Header.Get("x-amz-storage-class")
		w.Header().Set("Content-Type", "application/xml")
		_, _ = io.WriteString(w, `<CopyObjectResult><ETag>"new-etag"</ETag></CopyObjectResult>`)
	case http.MethodDelete:
		if f.failDel {
			http.Error(w, `<Error><Code>AccessDenied</Code><Message>no</Message></Error>`, http.StatusForbidden)
			return
		}
		f.deletions = append(f.deletions, key)
		delete(f.objects, key)
		w.WriteHeader(http.StatusNoContent)
	default:
		http.Error(w, "unsupported", http.StatusMethodNotAllowed)
	}
}

func storedObject(key, body string) StoredObject {
	return StoredObject{Key: key, Handle: `"old"`, Size: int64(len(body)), SHA256: sum(body)}
}

func TestS3RenameCopiesVerifiesThenDeletes(t *testing.T) {
	const body = "archive-bytes"
	fake, d := newFakeS3(t, map[string]string{"shop/old.ndjson.gz": body})
	fake.classes["shop/old.ndjson.gz"] = "STANDARD_IA"

	handle, err := d.Rename(t.Context(), storedObject("shop/old.ndjson.gz", body), "shop/new.ndjson.gz")
	if err != nil {
		t.Fatal(err)
	}
	if handle != `"new-etag"` {
		t.Errorf("handle %q, want the copy's ETag", handle)
	}
	if fake.objects["shop/new.ndjson.gz"] != body {
		t.Errorf("new object holds %q", fake.objects["shop/new.ndjson.gz"])
	}
	if _, still := fake.objects["shop/old.ndjson.gz"]; still {
		t.Error("the original was not removed")
	}
	if got := fake.classes["shop/new.ndjson.gz"]; got != "STANDARD_IA" {
		t.Errorf("copy landed in storage class %q, want the original's", got)
	}
}

func TestS3RenameKeepsTheOriginalWhenTheCopyIsWrong(t *testing.T) {
	const body = "archive-bytes"
	fake, d := newFakeS3(t, map[string]string{"old.ndjson.gz": body})
	fake.corrupt = true

	if _, err := d.Rename(t.Context(), storedObject("old.ndjson.gz", body), "new.ndjson.gz"); err == nil {
		t.Fatal("a copy that hashes differently was accepted")
	}
	if fake.objects["old.ndjson.gz"] != body {
		t.Error("the original was touched")
	}
	if _, left := fake.objects["new.ndjson.gz"]; left {
		t.Error("the bad copy was left behind")
	}
}

func TestS3RenameRefusesToOverwrite(t *testing.T) {
	fake, d := newFakeS3(t, map[string]string{"a.ndjson.gz": "one", "b.ndjson.gz": "two"})

	if _, err := d.Rename(t.Context(), storedObject("a.ndjson.gz", "one"), "b.ndjson.gz"); err == nil {
		t.Fatal("renamed over another object")
	}
	if fake.objects["b.ndjson.gz"] != "two" || fake.objects["a.ndjson.gz"] != "one" {
		t.Errorf("objects changed: %v", fake.objects)
	}
}

func TestS3RenameRefusesArchivalClasses(t *testing.T) {
	fake, d := newFakeS3(t, map[string]string{"a.ndjson.gz": "one"})
	fake.classes["a.ndjson.gz"] = "GLACIER"

	if _, err := d.Rename(t.Context(), storedObject("a.ndjson.gz", "one"), "b.ndjson.gz"); err == nil ||
		!strings.Contains(err.Error(), "GLACIER") {
		t.Fatalf("err = %v, want a storage class refusal", err)
	}
}

func TestS3RenameReportsALeftoverOriginal(t *testing.T) {
	fake, d := newFakeS3(t, map[string]string{"a.ndjson.gz": "one"})
	fake.failDel = true

	handle, err := d.Rename(t.Context(), storedObject("a.ndjson.gz", "one"), "b.ndjson.gz")
	var leftover *LeftoverError
	if !errors.As(err, &leftover) {
		t.Fatalf("err = %v, want a LeftoverError", err)
	}
	if handle == "" || fake.objects["b.ndjson.gz"] != "one" {
		t.Error("the renamed copy should still be reported")
	}
}

func TestRenameStaysInItsFolder(t *testing.T) {
	_, d := newFakeS3(t, map[string]string{"shop/a.ndjson.gz": "one"})
	for _, target := range []string{"other/a2.ndjson.gz", "a2.ndjson.gz", "shop/../a2.ndjson.gz", "shop/"} {
		if _, err := d.Rename(t.Context(), storedObject("shop/a.ndjson.gz", "one"), target); err == nil {
			t.Errorf("rename to %q was allowed", target)
		}
	}
}

func TestCopySourceEncodesEachSegment(t *testing.T) {
	got := copySource("archives", "shop/orders 2026+01.ndjson.gz")
	want := "archives/shop/orders%202026+01.ndjson.gz"
	if got != want {
		t.Errorf("copySource = %q, want %q", got, want)
	}
}

func TestGDriveRenameChangesOnlyTheName(t *testing.T) {
	fake, d := newFakeDrive(t)
	const body = "archive"
	handle, err := d.Upload(t.Context(), "shop/old.ndjson.gz", strings.NewReader(body), int64(len(body)), Metadata{SHA256: sum(body)})
	if err != nil {
		t.Fatal(err)
	}

	got, err := d.Rename(t.Context(), StoredObject{Key: "shop/old.ndjson.gz", Handle: handle}, "shop/new.ndjson.gz")
	if err != nil {
		t.Fatal(err)
	}
	if got != handle {
		t.Errorf("handle changed from %q to %q", handle, got)
	}
	if path := fake.pathOf(handle); path != "shop/new.ndjson.gz" {
		t.Errorf("file is now at %q", path)
	}
	if content := fake.files[handle].content; content != body {
		t.Errorf("content became %q", content)
	}
}

func TestGDriveRenameRefusesATakenName(t *testing.T) {
	_, d := newFakeDrive(t)
	upload := func(key string) string {
		id, err := d.Upload(t.Context(), key, strings.NewReader(key), int64(len(key)), Metadata{SHA256: sum(key)})
		if err != nil {
			t.Fatal(err)
		}
		return id
	}
	first := upload("shop/a.ndjson.gz")
	upload("shop/b.ndjson.gz")

	_, err := d.Rename(t.Context(), StoredObject{Key: "shop/a.ndjson.gz", Handle: first}, "shop/b.ndjson.gz")
	if err == nil || !strings.Contains(err.Error(), "already") {
		t.Fatalf("err = %v, want a name clash", err)
	}
}
