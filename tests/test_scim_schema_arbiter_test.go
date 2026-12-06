package task

import (
	"errors"
	"sync"
	"testing"
	"time"

	impl "gsb/batch64-go-safety-auth-04"
)

var scimNow = time.Date(2026, 11, 20, 8, 0, 0, 0, time.UTC)

func newSchema() *impl.ScimSchemaArbiter {
	a := impl.NewScimSchemaArbiter()
	a.SetNow(scimNow)
	return a
}

func defineAttr(t *testing.T, a *impl.ScimSchemaArbiter, spec impl.AttributeSpec) {
	t.Helper()
	if err := a.DefineAttribute(spec); err != nil {
		t.Fatalf("DefineAttribute(%q) failed: %v", spec.Path, err)
	}
}

func mustCreate(t *testing.T, a *impl.ScimSchemaArbiter, attributes map[string]string) impl.Resource {
	t.Helper()
	resource, err := a.Create(attributes)
	if err != nil {
		t.Fatalf("Create(%v) failed: %v", attributes, err)
	}
	return resource
}

func TestDefineAttributeValidatesSpec(t *testing.T) {
	a := newSchema()
	if err := a.DefineAttribute(impl.AttributeSpec{Path: " ", Mutability: impl.MutabilityReadWrite, Uniqueness: impl.UniquenessNone, Returned: impl.ReturnedDefault}); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank path error = %v, want ErrInvalidRequest", err)
	}
	if err := a.DefineAttribute(impl.AttributeSpec{Path: "userName", Mutability: "sometimes", Uniqueness: impl.UniquenessNone, Returned: impl.ReturnedDefault}); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("bad mutability error = %v, want ErrInvalidRequest", err)
	}
	if err := a.DefineAttribute(impl.AttributeSpec{Path: "userName", Mutability: impl.MutabilityReadWrite, Uniqueness: "maybe", Returned: impl.ReturnedDefault}); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("bad uniqueness error = %v, want ErrInvalidRequest", err)
	}
	if err := a.DefineAttribute(impl.AttributeSpec{Path: "userName", Mutability: impl.MutabilityReadWrite, Uniqueness: impl.UniquenessNone, Returned: "sometimes"}); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("bad return policy error = %v, want ErrInvalidRequest", err)
	}
	defineAttr(t, a, impl.AttributeSpec{Path: "userName", Mutability: impl.MutabilityReadWrite, Uniqueness: impl.UniquenessServer, Returned: impl.ReturnedDefault})
	if err := a.DefineAttribute(impl.AttributeSpec{Path: "userName", Mutability: impl.MutabilityReadWrite, Uniqueness: impl.UniquenessNone, Returned: impl.ReturnedDefault}); !errors.Is(err, impl.ErrAttributeExists) {
		t.Fatalf("duplicate attribute error = %v, want ErrAttributeExists", err)
	}
	if stats := a.Stats(); stats.Attributes != 1 || stats.Resources != 0 {
		t.Fatalf("stats = %+v, want one attribute and no resources", stats)
	}
}

func TestCreateStoresResourceAndGeneratesID(t *testing.T) {
	a := newSchema()
	defineAttr(t, a, impl.AttributeSpec{Path: "userName", Mutability: impl.MutabilityReadWrite, Uniqueness: impl.UniquenessServer, Returned: impl.ReturnedDefault})
	defineAttr(t, a, impl.AttributeSpec{Path: "displayName", Mutability: impl.MutabilityReadWrite, Uniqueness: impl.UniquenessNone, Returned: impl.ReturnedDefault})
	first := mustCreate(t, a, map[string]string{"userName": "alice", "displayName": "Alice"})
	if first.ID == "" {
		t.Fatal("created resource has an empty id")
	}
	if first.Version != 1 {
		t.Fatalf("version = %d, want 1", first.Version)
	}
	if !first.UpdatedAt.Equal(scimNow) {
		t.Fatalf("updated at = %v, want %v", first.UpdatedAt, scimNow)
	}
	if first.Attrs["userName"] != "alice" || first.Attrs["displayName"] != "Alice" {
		t.Fatalf("attrs = %+v, want alice/Alice", first.Attrs)
	}
	second := mustCreate(t, a, map[string]string{"userName": "bob", "displayName": "Bob"})
	if second.ID == first.ID {
		t.Fatalf("two resources share the id %q", first.ID)
	}
	stored, ok := a.Get(first.ID)
	if !ok || stored.Attrs["userName"] != "alice" {
		t.Fatalf("Get = %+v/%v, want the stored alice resource", stored, ok)
	}
	if stats := a.Stats(); stats.Resources != 2 || stats.ReservedValues != 2 {
		t.Fatalf("stats = %+v, want two resources and two reservations", stats)
	}
}

func TestCreateRejectsUnknownAttribute(t *testing.T) {
	a := newSchema()
	defineAttr(t, a, impl.AttributeSpec{Path: "userName", Mutability: impl.MutabilityReadWrite, Uniqueness: impl.UniquenessServer, Returned: impl.ReturnedDefault})
	if _, err := a.Create(map[string]string{"userName": "alice", "nickName": "ally"}); !errors.Is(err, impl.ErrUnknownAttribute) {
		t.Fatalf("unknown attribute error = %v, want ErrUnknownAttribute", err)
	}
	if stats := a.Stats(); stats.Resources != 0 || stats.ReservedValues != 0 {
		t.Fatalf("stats after rejected create = %+v, want empty", stats)
	}
}

func TestCreateRejectsUniqueConflict(t *testing.T) {
	a := newSchema()
	defineAttr(t, a, impl.AttributeSpec{Path: "userName", Mutability: impl.MutabilityReadWrite, Uniqueness: impl.UniquenessServer, Returned: impl.ReturnedDefault})
	mustCreate(t, a, map[string]string{"userName": "alice"})
	if _, err := a.Create(map[string]string{"userName": "alice"}); !errors.Is(err, impl.ErrUniquenessConflict) {
		t.Fatalf("duplicate unique value error = %v, want ErrUniquenessConflict", err)
	}
	if stats := a.Stats(); stats.Resources != 1 || stats.ReservedValues != 1 {
		t.Fatalf("stats after conflict = %+v, want one resource", stats)
	}
	mustCreate(t, a, map[string]string{"userName": "bob"})
}

func TestCreateAcceptsImmutableAttribute(t *testing.T) {
	a := newSchema()
	defineAttr(t, a, impl.AttributeSpec{Path: "externalId", Mutability: impl.MutabilityImmutable, Uniqueness: impl.UniquenessNone, Returned: impl.ReturnedDefault})
	resource := mustCreate(t, a, map[string]string{"externalId": "e-1"})
	if resource.Attrs["externalId"] != "e-1" {
		t.Fatalf("attrs = %+v, want externalId e-1", resource.Attrs)
	}
	if resource.Version != 1 {
		t.Fatalf("version = %d, want 1", resource.Version)
	}
}

func TestReplaceRejectsImmutableAttribute(t *testing.T) {
	a := newSchema()
	defineAttr(t, a, impl.AttributeSpec{Path: "externalId", Mutability: impl.MutabilityImmutable, Uniqueness: impl.UniquenessNone, Returned: impl.ReturnedDefault})
	resource := mustCreate(t, a, map[string]string{"externalId": "e-1"})
	if _, err := a.Replace(resource.ID, map[string]string{"externalId": "e-2"}); !errors.Is(err, impl.ErrImmutableAttribute) {
		t.Fatalf("changed immutable error = %v, want ErrImmutableAttribute", err)
	}
	if _, err := a.Replace(resource.ID, map[string]string{"externalId": "e-1"}); !errors.Is(err, impl.ErrImmutableAttribute) {
		t.Fatalf("repeated immutable error = %v, want ErrImmutableAttribute", err)
	}
	stored, ok := a.Get(resource.ID)
	if !ok || stored.Version != 1 || stored.Attrs["externalId"] != "e-1" {
		t.Fatalf("resource after rejected replaces = %+v/%v, want unchanged", stored, ok)
	}
}

func TestReplaceIsAtomicOnUniqueConflict(t *testing.T) {
	a := newSchema()
	defineAttr(t, a, impl.AttributeSpec{Path: "userName", Mutability: impl.MutabilityReadWrite, Uniqueness: impl.UniquenessServer, Returned: impl.ReturnedDefault})
	defineAttr(t, a, impl.AttributeSpec{Path: "displayName", Mutability: impl.MutabilityReadWrite, Uniqueness: impl.UniquenessNone, Returned: impl.ReturnedDefault})
	alice := mustCreate(t, a, map[string]string{"userName": "alice", "displayName": "Alice"})
	mustCreate(t, a, map[string]string{"userName": "bob", "displayName": "Bob"})
	if _, err := a.Replace(alice.ID, map[string]string{"userName": "bob", "displayName": "Changed"}); !errors.Is(err, impl.ErrUniquenessConflict) {
		t.Fatalf("conflicting replace error = %v, want ErrUniquenessConflict", err)
	}
	stored, ok := a.Get(alice.ID)
	if !ok || stored.Version != 1 {
		t.Fatalf("resource after rejected replace = %+v/%v, want version 1", stored, ok)
	}
	if stored.Attrs["userName"] != "alice" || stored.Attrs["displayName"] != "Alice" {
		t.Fatalf("attrs after rejected replace = %+v, want alice/Alice", stored.Attrs)
	}
}

func TestReplaceRemovesMissingAttributesAndBumpsVersion(t *testing.T) {
	a := newSchema()
	defineAttr(t, a, impl.AttributeSpec{Path: "userName", Mutability: impl.MutabilityReadWrite, Uniqueness: impl.UniquenessServer, Returned: impl.ReturnedDefault})
	defineAttr(t, a, impl.AttributeSpec{Path: "displayName", Mutability: impl.MutabilityReadWrite, Uniqueness: impl.UniquenessNone, Returned: impl.ReturnedDefault})
	resource := mustCreate(t, a, map[string]string{"userName": "alice", "displayName": "Alice"})
	a.SetNow(scimNow.Add(time.Hour))
	updated, err := a.Replace(resource.ID, map[string]string{"userName": "alice"})
	if err != nil {
		t.Fatalf("Replace failed: %v", err)
	}
	if updated.Version != 2 {
		t.Fatalf("version = %d, want 2", updated.Version)
	}
	if !updated.UpdatedAt.Equal(scimNow.Add(time.Hour)) {
		t.Fatalf("updated at = %v, want %v", updated.UpdatedAt, scimNow.Add(time.Hour))
	}
	if _, present := updated.Attrs["displayName"]; present {
		t.Fatalf("attrs = %+v, want displayName removed", updated.Attrs)
	}
	stored, ok := a.Get(resource.ID)
	if !ok || stored.Version != 2 {
		t.Fatalf("stored resource = %+v/%v, want version 2", stored, ok)
	}
	if _, present := stored.Attrs["displayName"]; present {
		t.Fatalf("stored attrs = %+v, want displayName removed", stored.Attrs)
	}
}

func TestPatchAppliesOperationsInOrder(t *testing.T) {
	a := newSchema()
	defineAttr(t, a, impl.AttributeSpec{Path: "userName", Mutability: impl.MutabilityReadWrite, Uniqueness: impl.UniquenessServer, Returned: impl.ReturnedDefault})
	defineAttr(t, a, impl.AttributeSpec{Path: "displayName", Mutability: impl.MutabilityReadWrite, Uniqueness: impl.UniquenessNone, Returned: impl.ReturnedDefault})
	defineAttr(t, a, impl.AttributeSpec{Path: "title", Mutability: impl.MutabilityReadWrite, Uniqueness: impl.UniquenessNone, Returned: impl.ReturnedDefault})
	resource := mustCreate(t, a, map[string]string{"userName": "alice", "displayName": "Alice"})
	patched, err := a.Patch(resource.ID, []impl.PatchOp{
		{Path: "displayName", Value: "A."},
		{Path: "title", Value: "Dev"},
	})
	if err != nil {
		t.Fatalf("Patch failed: %v", err)
	}
	if patched.Version != 2 {
		t.Fatalf("version = %d, want 2", patched.Version)
	}
	if patched.Attrs["displayName"] != "A." || patched.Attrs["title"] != "Dev" {
		t.Fatalf("attrs = %+v, want the patched values", patched.Attrs)
	}
	final, err := a.Patch(resource.ID, []impl.PatchOp{{Path: "title", Value: "SRE"}})
	if err != nil {
		t.Fatalf("second Patch failed: %v", err)
	}
	if final.Version != 3 || final.Attrs["title"] != "SRE" {
		t.Fatalf("resource = %+v, want version 3 with title SRE", final)
	}
	if _, err := a.Patch(resource.ID, []impl.PatchOp{{Path: "nickName", Value: "ally"}}); !errors.Is(err, impl.ErrUnknownAttribute) {
		t.Fatalf("unknown patch path error = %v, want ErrUnknownAttribute", err)
	}
	stored, ok := a.Get(resource.ID)
	if !ok || stored.Version != 3 || stored.Attrs["title"] != "SRE" {
		t.Fatalf("resource after rejected patch = %+v/%v, want version 3", stored, ok)
	}
}

func TestPatchRejectsImmutablePath(t *testing.T) {
	a := newSchema()
	defineAttr(t, a, impl.AttributeSpec{Path: "externalId", Mutability: impl.MutabilityImmutable, Uniqueness: impl.UniquenessNone, Returned: impl.ReturnedDefault})
	defineAttr(t, a, impl.AttributeSpec{Path: "displayName", Mutability: impl.MutabilityReadWrite, Uniqueness: impl.UniquenessNone, Returned: impl.ReturnedDefault})
	resource := mustCreate(t, a, map[string]string{"externalId": "e-1", "displayName": "Alice"})
	if _, err := a.Patch(resource.ID, []impl.PatchOp{{Path: "externalId", Value: "e-2"}}); !errors.Is(err, impl.ErrImmutableAttribute) {
		t.Fatalf("immutable patch error = %v, want ErrImmutableAttribute", err)
	}
	stored, ok := a.Get(resource.ID)
	if !ok || stored.Version != 1 || stored.Attrs["externalId"] != "e-1" {
		t.Fatalf("resource after rejected patch = %+v/%v, want unchanged", stored, ok)
	}
}

func TestGetTrimsNeverReturned(t *testing.T) {
	a := newSchema()
	defineAttr(t, a, impl.AttributeSpec{Path: "userName", Mutability: impl.MutabilityReadWrite, Uniqueness: impl.UniquenessNone, Returned: impl.ReturnedDefault})
	defineAttr(t, a, impl.AttributeSpec{Path: "secret", Mutability: impl.MutabilityReadWrite, Uniqueness: impl.UniquenessNone, Returned: impl.ReturnedNever})
	created := mustCreate(t, a, map[string]string{"userName": "alice", "secret": "s-1"})
	if _, present := created.Attrs["secret"]; present {
		t.Fatalf("created attrs = %+v, want secret trimmed", created.Attrs)
	}
	stored, ok := a.Get(created.ID)
	if !ok || stored.Attrs["userName"] != "alice" {
		t.Fatalf("Get = %+v/%v, want the alice resource", stored, ok)
	}
	if _, present := stored.Attrs["secret"]; present {
		t.Fatalf("Get attrs = %+v, want secret trimmed", stored.Attrs)
	}
	replaced, err := a.Replace(created.ID, map[string]string{"userName": "alice", "secret": "s-2"})
	if err != nil {
		t.Fatalf("Replace failed: %v", err)
	}
	if _, present := replaced.Attrs["secret"]; present {
		t.Fatalf("replaced attrs = %+v, want secret trimmed", replaced.Attrs)
	}
}

func TestDeleteReleasesServerUniqueButKeepsGlobal(t *testing.T) {
	a := newSchema()
	defineAttr(t, a, impl.AttributeSpec{Path: "userName", Mutability: impl.MutabilityReadWrite, Uniqueness: impl.UniquenessServer, Returned: impl.ReturnedDefault})
	defineAttr(t, a, impl.AttributeSpec{Path: "externalId", Mutability: impl.MutabilityReadWrite, Uniqueness: impl.UniquenessGlobal, Returned: impl.ReturnedDefault})
	alice := mustCreate(t, a, map[string]string{"userName": "alice", "externalId": "g-1"})
	if err := a.Delete("res-missing"); !errors.Is(err, impl.ErrResourceNotFound) {
		t.Fatalf("unknown delete error = %v, want ErrResourceNotFound", err)
	}
	if err := a.Delete(alice.ID); err != nil {
		t.Fatalf("Delete failed: %v", err)
	}
	if _, ok := a.Get(alice.ID); ok {
		t.Fatal("deleted resource is still readable")
	}
	stats := a.Stats()
	if stats.Resources != 0 || stats.Deleted != 1 || stats.ReservedValues != 1 {
		t.Fatalf("stats after delete = %+v, want one retained global reservation", stats)
	}
	mustCreate(t, a, map[string]string{"userName": "alice", "externalId": "g-2"})
	if _, err := a.Create(map[string]string{"userName": "carol", "externalId": "g-1"}); !errors.Is(err, impl.ErrUniquenessConflict) {
		t.Fatalf("retained global value error = %v, want ErrUniquenessConflict", err)
	}
}

func TestConcurrentCreateYieldsSingleWinner(t *testing.T) {
	a := newSchema()
	defineAttr(t, a, impl.AttributeSpec{Path: "userName", Mutability: impl.MutabilityReadWrite, Uniqueness: impl.UniquenessServer, Returned: impl.ReturnedDefault})

	const workers = 32
	var wg sync.WaitGroup
	errs := make(chan error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, err := a.Create(map[string]string{"userName": "shared"})
			errs <- err
		}()
	}
	wg.Wait()
	close(errs)
	created := 0
	conflicted := 0
	for err := range errs {
		switch {
		case err == nil:
			created++
		case errors.Is(err, impl.ErrUniquenessConflict):
			conflicted++
		default:
			t.Fatalf("unexpected create error: %v", err)
		}
	}
	if created != 1 || conflicted != workers-1 {
		t.Fatalf("created/conflicted = %d/%d, want 1/%d", created, conflicted, workers-1)
	}
	if stats := a.Stats(); stats.Resources != 1 || stats.ReservedValues != 1 {
		t.Fatalf("stats = %+v, want one resource and one reservation", stats)
	}
}

func TestSnapshotRestorePreservesResourcesAndReservations(t *testing.T) {
	a := newSchema()
	defineAttr(t, a, impl.AttributeSpec{Path: "userName", Mutability: impl.MutabilityReadWrite, Uniqueness: impl.UniquenessServer, Returned: impl.ReturnedDefault})
	defineAttr(t, a, impl.AttributeSpec{Path: "externalId", Mutability: impl.MutabilityReadWrite, Uniqueness: impl.UniquenessGlobal, Returned: impl.ReturnedDefault})
	defineAttr(t, a, impl.AttributeSpec{Path: "displayName", Mutability: impl.MutabilityReadWrite, Uniqueness: impl.UniquenessNone, Returned: impl.ReturnedDefault})
	alice := mustCreate(t, a, map[string]string{"userName": "alice", "externalId": "g-1", "displayName": "Alice"})
	a.SetNow(scimNow.Add(time.Hour))
	patched, err := a.Patch(alice.ID, []impl.PatchOp{{Path: "displayName", Value: "A."}})
	if err != nil {
		t.Fatalf("Patch failed: %v", err)
	}
	data, err := a.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newSchema()
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if restored.Stats() != a.Stats() {
		t.Fatalf("restored stats = %+v, want %+v", restored.Stats(), a.Stats())
	}
	stored, ok := restored.Get(alice.ID)
	if !ok || stored.Version != patched.Version || stored.Attrs["displayName"] != "A." {
		t.Fatalf("restored resource = %+v/%v, want version %d", stored, ok, patched.Version)
	}
	bob := mustCreate(t, restored, map[string]string{"userName": "bob", "externalId": "g-2"})
	if bob.ID == alice.ID {
		t.Fatalf("restored arbiter reused the id %q", alice.ID)
	}
	if _, err := restored.Create(map[string]string{"userName": "carol", "externalId": "g-1"}); !errors.Is(err, impl.ErrUniquenessConflict) {
		t.Fatalf("restored global reservation error = %v, want ErrUniquenessConflict", err)
	}
}

func TestRestoreRejectsMalformedAndKeepsState(t *testing.T) {
	a := newSchema()
	defineAttr(t, a, impl.AttributeSpec{Path: "userName", Mutability: impl.MutabilityReadWrite, Uniqueness: impl.UniquenessServer, Returned: impl.ReturnedDefault})
	alice := mustCreate(t, a, map[string]string{"userName": "alice"})
	before := a.Stats()
	if err := a.Restore([]byte("not-a-snapshot")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("malformed restore error = %v, want ErrBadSnapshot", err)
	}
	if err := a.Restore(nil); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("nil restore error = %v, want ErrBadSnapshot", err)
	}
	if after := a.Stats(); after != before {
		t.Fatalf("stats after bad restore = %+v, want %+v", after, before)
	}
	stored, ok := a.Get(alice.ID)
	if !ok || stored.Attrs["userName"] != "alice" {
		t.Fatalf("resource after bad restore = %+v/%v, want the alice resource", stored, ok)
	}
}
