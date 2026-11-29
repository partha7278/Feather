package web

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/unifers/feather/internal/dest"
	"github.com/unifers/feather/internal/store"
)

// renamingDestination is a fakeDestination that can also rename.
type renamingDestination struct {
	fakeDestination
	renameErr error
	calls     int
}

func (f *renamingDestination) Rename(_ context.Context, obj dest.StoredObject, newKey string) (string, error) {
	f.calls++
	if f.renameErr != nil {
		return "", f.renameErr
	}
	f.objects[newKey] = f.objects[obj.Key]
	delete(f.objects, obj.Key)
	return "renamed-handle", nil
}

// verifiedSeededArtifact is the seeded archive with its one copy verified,
// which is the state a finished run leaves it in.
func verifiedSeededArtifact(t *testing.T, server *Server) store.ArtifactWithCopies {
	t.Helper()
	artifact := seededArtifact(t, server)
	if err := server.app.Store.MarkDestinationVerified(context.Background(), artifact.Copies[0].ID); err != nil {
		t.Fatal(err)
	}
	return seededArtifact(t, server)
}

func TestSplitArchiveNameKeepsTheExtension(t *testing.T) {
	cases := map[string][2]string{
		"orders-00001.ndjson.gz": {"orders-00001", ".ndjson.gz"},
		"orders.2026.ndjson.zst": {"orders.2026", ".ndjson.zst"},
		"plain.gz":               {"plain", ".gz"},
		"no-extension":           {"no-extension", ""},
		".ndjson.gz":             {".ndjson", ".gz"},
	}
	for name, want := range cases {
		stem, suffix := splitArchiveName(name)
		if stem != want[0] || suffix != want[1] {
			t.Errorf("%q split into %q + %q, want %q + %q", name, stem, suffix, want[0], want[1])
		}
	}
}

func TestNewArchiveNameValidates(t *testing.T) {
	good := map[string]string{
		"orders-jan":           "orders-jan.ndjson.gz",
		"  orders_jan.v2  ":    "orders_jan.v2.ndjson.gz",
		"orders-jan.ndjson.gz": "orders-jan.ndjson.gz",
	}
	for typed, want := range good {
		got, err := newArchiveName(typed, ".ndjson.gz")
		if err != nil || got != want {
			t.Errorf("%q gave %q, %v; want %q", typed, got, err, want)
		}
	}
	for _, typed := range []string{"", "   ", "../escape", "a/b", `a\b`, ".hidden", "-dash", "has space", "tab\there", strings.Repeat("a", 201)} {
		if got, err := newArchiveName(typed, ".ndjson.gz"); err == nil {
			t.Errorf("%q was accepted as %q", typed, got)
		}
	}
}

func TestRenamingAnArchiveRenamesEveryCopyAndTheCatalogue(t *testing.T) {
	server := testServer(t)
	createAdmin(t, server)
	session := signIn(t, server)
	seedData(t, server)
	artifact := verifiedSeededArtifact(t, server)

	cold := &renamingDestination{fakeDestination: fakeDestination{alias: "cold",
		objects: map[string][]byte{seededObjectKey: []byte("bytes")}}}
	server.app.Registry = dest.NewRegistryWith(map[string]dest.Destination{"cold": cold})

	if code := get(t, server, "/backups/"+artifact.ID.String()+"/rename", session).Code; code != http.StatusOK {
		t.Fatalf("rename form: status %d", code)
	}

	response := post(t, server, "/backups/"+artifact.ID.String()+"/rename", url.Values{"name": {"orders-january"}}, session)
	if response.Code != http.StatusSeeOther || response.Header().Get("Location") != "/backups" {
		t.Fatalf("status %d, location %q", response.Code, response.Header().Get("Location"))
	}

	after := seededArtifact(t, server)
	if after.FileName != "orders-january.ndjson.gz" {
		t.Errorf("file name is %q", after.FileName)
	}
	copy := after.Copies[0]
	if copy.ObjectKey != "archive/orders-january.ndjson.gz" {
		t.Errorf("object key is %q", copy.ObjectKey)
	}
	if !strings.HasSuffix(copy.LocationURL, "/archive/orders-january.ndjson.gz") {
		t.Errorf("location is %q", copy.LocationURL)
	}
	if copy.ETag != "renamed-handle" {
		t.Errorf("handle is %q", copy.ETag)
	}
	if _, ok := cold.objects["archive/orders-january.ndjson.gz"]; !ok {
		t.Error("the destination was not asked to rename")
	}
	assertAudited(t, server, store.AuditArchiveRenamed, artifact.ID.String())

	// Downloads now go out under the new name.
	download := get(t, server, "/backups/"+artifact.ID.String()+"/download", session)
	if cd := download.Header().Get("Content-Disposition"); cd != `attachment; filename="orders-january.ndjson.gz"` {
		t.Errorf("content disposition %q", cd)
	}
}

func TestAnInvalidNameChangesNothing(t *testing.T) {
	server := testServer(t)
	createAdmin(t, server)
	session := signIn(t, server)
	seedData(t, server)
	artifact := verifiedSeededArtifact(t, server)

	cold := &renamingDestination{fakeDestination: fakeDestination{alias: "cold", objects: map[string][]byte{}}}
	server.app.Registry = dest.NewRegistryWith(map[string]dest.Destination{"cold": cold})

	response := post(t, server, "/backups/"+artifact.ID.String()+"/rename", url.Values{"name": {"../../etc"}}, session)
	if response.Code != http.StatusOK {
		t.Fatalf("status %d, want the form shown again", response.Code)
	}
	if cold.calls != 0 {
		t.Error("the destination was touched")
	}
	if got := seededArtifact(t, server).FileName; got != artifact.FileName {
		t.Errorf("file name changed to %q", got)
	}
}

func TestAFailedCopyLeavesTheCatalogueNameAlone(t *testing.T) {
	server := testServer(t)
	createAdmin(t, server)
	session := signIn(t, server)
	seedData(t, server)
	artifact := verifiedSeededArtifact(t, server)

	cold := &renamingDestination{renameErr: errors.New("AccessDenied: no"),
		fakeDestination: fakeDestination{alias: "cold", objects: map[string][]byte{}}}
	server.app.Registry = dest.NewRegistryWith(map[string]dest.Destination{"cold": cold})

	response := post(t, server, "/backups/"+artifact.ID.String()+"/rename", url.Values{"name": {"orders-january"}}, session)
	if response.Code != http.StatusSeeOther || !strings.HasSuffix(response.Header().Get("Location"), "/rename") {
		t.Fatalf("status %d, location %q", response.Code, response.Header().Get("Location"))
	}
	after := seededArtifact(t, server)
	if after.FileName != artifact.FileName || after.Copies[0].ObjectKey != seededObjectKey {
		t.Errorf("catalogue changed: %q at %q", after.FileName, after.Copies[0].ObjectKey)
	}
}

func TestADestinationThatCannotRenameIsReported(t *testing.T) {
	server := testServer(t)
	createAdmin(t, server)
	session := signIn(t, server)
	seedData(t, server)
	artifact := verifiedSeededArtifact(t, server)

	server.app.Registry = dest.NewRegistryWith(map[string]dest.Destination{
		"cold": &fakeDestination{alias: "cold", objects: map[string][]byte{}},
	})

	post(t, server, "/backups/"+artifact.ID.String()+"/rename", url.Values{"name": {"orders-january"}}, session)
	if got := seededArtifact(t, server).FileName; got != artifact.FileName {
		t.Errorf("file name changed to %q", got)
	}
}

func TestACopyThatIsNotStoredIsSkipped(t *testing.T) {
	server := testServer(t)
	createAdmin(t, server)
	session := signIn(t, server)
	seedData(t, server)
	artifact := seededArtifact(t, server) // its copy is still pending

	cold := &renamingDestination{fakeDestination: fakeDestination{alias: "cold", objects: map[string][]byte{}}}
	server.app.Registry = dest.NewRegistryWith(map[string]dest.Destination{"cold": cold})

	post(t, server, "/backups/"+artifact.ID.String()+"/rename", url.Values{"name": {"orders-january"}}, session)
	if cold.calls != 0 {
		t.Error("a pending copy was renamed")
	}
	after := seededArtifact(t, server)
	if after.Copies[0].ObjectKey != seededObjectKey {
		t.Errorf("pending copy's key changed to %q", after.Copies[0].ObjectKey)
	}
}

func TestRenameNeedsASignedInPost(t *testing.T) {
	server := testServer(t)
	createAdmin(t, server)
	seedData(t, server)
	artifact := seededArtifact(t, server)

	response := get(t, server, "/backups/"+artifact.ID.String()+"/rename", "")
	if response.Code == http.StatusOK {
		t.Error("the rename form was served without a session")
	}
}
