package httpapi

import (
	"context"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"testing"
	"testing/fstest"

	"github.com/igorzygin/go-chamber/internal/adapters/fsys"
	"github.com/igorzygin/go-chamber/internal/app/nativecore"
	"github.com/igorzygin/go-chamber/internal/domain"
)

func TestNativePermissionHTTPKeepsRuleChangesInTheSelectedProject(t *testing.T) {
	handler, _ := nativePermissionTestServer(t)
	const path = "/api/native/permissions"
	const broad = `{"scope":"project","tool":"bash","resource":"*","effect":"allow"}`
	const exact = `{"scope":"project","tool":"bash","resource":"git status","effect":"allow","literal":true}`
	requestJSONForTest(t, handler, http.MethodPost, path+"?session=project", broad, http.StatusBadRequest, nil)
	requestJSONForTest(t, handler, http.MethodPost, path, exact, http.StatusBadRequest, nil)
	var list nativecore.NativePermissionRuleList
	requestJSONForTest(t, handler, http.MethodPost, path+"?session=project", exact, http.StatusOK, &list)
	if len(list.Rules) != 1 || list.Rules[0].Scope != "project" || !list.Rules[0].Literal {
		t.Fatalf("unexpected project rule list %+v", list)
	}
	rule := fmt.Sprintf("%s/project/%d", path, list.Rules[0].ID)
	requestJSONForTest(t, handler, http.MethodPut, rule+"?session=other",
		`{"scope":"personal","tool":"bash","resource":"git status","effect":"deny"}`, http.StatusNotFound, nil)
	requestJSONForTest(t, handler, http.MethodDelete, rule+"?session=other", "", http.StatusNotFound, nil)
	requestJSONForTest(t, handler, http.MethodDelete, path+"/project/zero?session=project", "", http.StatusBadRequest, nil)
	requestJSONForTest(t, handler, http.MethodGet, path+"?session=project", "", http.StatusOK, &list)
	if len(list.Rules) != 1 || list.Rules[0].Effect != domain.NativePermissionAllow {
		t.Fatalf("another project modified the rule: %+v", list)
	}
	requestJSONForTest(t, handler, http.MethodDelete, rule+"?session=project", "", http.StatusOK, &list)
	if len(list.Rules) != 0 {
		t.Fatalf("deleted rule remains: %+v", list)
	}
}

func TestNativePermissionHTTPRequiresApprovalOfTheCurrentRepositoryFile(t *testing.T) {
	handler, root := nativePermissionTestServer(t)
	const path = "/api/native/permissions/project-file?session=project"
	requestJSONForTest(t, handler, http.MethodGet, path, "", http.StatusNotFound, nil)
	requestJSONForTest(t, handler, http.MethodGet, "/api/native/permissions/project-file", "", http.StatusBadRequest, nil)
	dir := filepath.Join(root, ".agents")
	if err := os.Mkdir(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	writeRules := func(resource string) {
		t.Helper()
		input := fmt.Sprintf(`{"rules":[{"tool":"write","resource":%q,"effect":"deny"}]}`, resource)
		if err := os.WriteFile(filepath.Join(dir, "native-permissions.json"), []byte(input), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	writeRules("original.txt")
	var preview nativecore.NativePermissionFile
	requestJSONForTest(t, handler, http.MethodGet, path, "", http.StatusOK, &preview)
	writeRules("updated.txt")
	requestJSONForTest(t, handler, http.MethodPut, path, fmt.Sprintf(`{"version":%q}`, preview.Version), http.StatusConflict, nil)
	var list nativecore.NativePermissionRuleList
	requestJSONForTest(t, handler, http.MethodGet, "/api/native/permissions?session=project", "", http.StatusOK, &list)
	if list.AppliedFile != nil {
		t.Fatalf("stale approval applied repository rules: %+v", list.AppliedFile)
	}
	requestJSONForTest(t, handler, http.MethodGet, path, "", http.StatusOK, &preview)
	requestJSONForTest(t, handler, http.MethodPut, path, fmt.Sprintf(`{"version":%q}`, preview.Version), http.StatusOK, &list)
	if list.AppliedFile == nil || list.AppliedFile.Version != preview.Version ||
		len(list.AppliedFile.Rules) != 1 || list.AppliedFile.Rules[0].Resource != "updated.txt" {
		t.Fatalf("approved rules were not applied: %+v", list.AppliedFile)
	}
	var cleared nativecore.NativePermissionRuleList
	requestJSONForTest(t, handler, http.MethodDelete, path, "", http.StatusOK, &cleared)
	if cleared.AppliedFile != nil {
		t.Fatalf("repository rules remain after removal: %+v", cleared.AppliedFile)
	}
}

func nativePermissionTestServer(t *testing.T) (http.Handler, string) {
	t.Helper()
	store := projectTestStore(t)
	root := t.TempDir()
	for id, folder := range map[domain.SessionID]string{"project": root, "other": t.TempDir()} {
		session, err := domain.NewSession(id, domain.AgentNative, folder)
		if err != nil {
			t.Fatal(err)
		}
		if err := store.Sessions().Save(t.Context(), session.Snapshot()); err != nil {
			t.Fatal(err)
		}
	}
	rootFor := func(_ context.Context, dir string) (string, error) { return dir, nil }
	service := nativecore.NewNativePermissionRules(store.NativePermissionRules(), store.Sessions(), rootFor, filepath.EvalSymlinks).
		WithProjectFile(fsys.ReadNativePermissionFile, rootFor)
	return NewServer(Config{Token: testToken, Static: fstest.MapFS{}, NativePermissionRules: service}), root
}
