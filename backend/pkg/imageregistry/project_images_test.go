package imageregistry

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"

	harborapi "github.com/mittwald/goharbor-client/v5/apiv2"
	harborerrors "github.com/mittwald/goharbor-client/v5/apiv2/pkg/errors"
)

//nolint:gocyclo // This fixture covers repository pagination and all artifact types in one inventory.
func TestListProjectImagesUsesHarborPaginationAndImageVersions(t *testing.T) {
	t.Parallel()
	registry := newHarborTestRegistry(t, http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch req.URL.Path {
		case "/api/v2.0/projects/user-alice":
			fmt.Fprint(w, `{"project_id":1,"name":"user-alice"}`)
		case "/api/v2.0/projects/user-alice/repositories":
			w.Header().Set("X-Total-Count", "2")
			if req.URL.Query().Get("page") == "1" {
				fmt.Fprint(w, `[{"name":"user-alice/team/model"}]`)
			} else {
				fmt.Fprint(w, `[{"name":"user-alice/standalone"}]`)
			}
		case "/api/v2.0/projects/user-alice/repositories/team%2Fmodel/artifacts":
			w.Header().Set("X-Total-Count", "7")
			if req.URL.Query().Get("page") == "1" {
				fmt.Fprint(w, `[{"type":"IMAGE","digest":"sha256:index","tags":[{"name":"v1"},{"name":"stable"}],`+
					`"references":[{"child_digest":"sha256:arm","platform":{"os":"linux","architecture":"arm64"}},`+
					`{"child_digest":"sha256:amd","platform":{"os":"linux","architecture":"amd64","variant":"v3"}},`+
					`{"child_digest":"sha256:arm-alt","platform":{"os":"linux","architecture":"arm64"}},`+
					`{"child_digest":"sha256:attestation","platform":{"os":"unknown","architecture":"unknown"}}],`+
					`"push_time":"2026-12-08T04:00:00Z"}]`)
			} else {
				fmt.Fprint(w, `[{"type":"IMAGE","digest":"sha256:arm"},{"type":"IMAGE","digest":"sha256:amd"},`+
					`{"type":"IMAGE","digest":"sha256:arm-alt"},{"type":"IMAGE","digest":"sha256:attestation"},`+
					`{"type":"CHART","digest":"sha256:chart"},`+
					`{"type":"IMAGE","digest":"sha256:untagged"}]`)
			}
		case "/api/v2.0/projects/user-alice/repositories/standalone/artifacts":
			w.Header().Set("X-Total-Count", "1")
			fmt.Fprint(w, `[{"type":"IMAGE","digest":"sha256:solo","tags":[{"name":"v1"}],`+
				`"extra_attrs":{"os":"linux","architecture":"amd64"}}]`)
		default:
			t.Errorf("unexpected Harbor request %s %s", req.Method, req.URL)
			w.WriteHeader(http.StatusNotFound)
		}
	}))

	project, err := registry.ListProjectImages(t.Context(), "alice")
	if err != nil || project.Project != "user-alice" || len(project.Images) != 3 {
		t.Fatalf("inventory = %+v, error = %v", project, err)
	}
	if first := project.Images[0]; first.Repository != "team/model" || first.Digest != "sha256:index" ||
		!reflect.DeepEqual(first.Tags, []string{"stable", "v1"}) ||
		!reflect.DeepEqual(first.Architectures, []string{"linux/amd64/v3", "linux/arm64"}) {
		t.Fatalf("multi-platform version = %+v", first)
	}
	if single := project.Images[1]; single.Digest != "sha256:solo" || !reflect.DeepEqual(single.Architectures, []string{"linux/amd64"}) {
		t.Fatalf("single-platform version = %+v", single)
	}
	if unresolved := project.Images[2]; unresolved.Digest != "sha256:untagged" || len(unresolved.Architectures) != 0 {
		t.Fatalf("version with no architecture = %+v", unresolved)
	}
}

func TestListProjectImagesDistinguishesMissingProjectFromHarborFailure(t *testing.T) {
	t.Parallel()
	for _, status := range []int{http.StatusNotFound, http.StatusServiceUnavailable} {
		registry := newHarborTestRegistry(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(status)
			fmt.Fprint(w, `{"errors":[]}`)
		}))
		result, err := registry.ListProjectImages(t.Context(), "alice")
		if (err == nil) != (status == http.StatusNotFound) || result.Images == nil || len(result.Images) != 0 {
			t.Fatalf("Harbor status %d, result = %+v, error = %v", status, result, err)
		}
	}
}

func TestProjectImageExistsDistinguishesMissingImageFromHarborFailure(t *testing.T) {
	t.Parallel()
	for _, status := range []int{http.StatusOK, http.StatusNotFound, http.StatusServiceUnavailable} {
		registry := newHarborTestRegistry(t, http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			if req.URL.Path != "/api/v2.0/projects/user-alice/repositories/team%2Fmodel/artifacts/current" {
				t.Errorf("unexpected artifact lookup: %s", req.URL)
			}
			w.WriteHeader(status)
			switch status {
			case http.StatusOK:
				fmt.Fprint(w, `{"type":"IMAGE"}`)
			case http.StatusNotFound:
				fmt.Fprint(w, `{"errors":[{"code":"NOT_FOUND","message":"artifact not found"}]}`)
			default:
				fmt.Fprint(w, `{"errors":[{"code":"UNAVAILABLE","message":"retry later"}]}`)
			}
		}))
		exists, err := registry.ProjectImageExists(t.Context(), "alice", "team/model", "current")
		if exists != (status == http.StatusOK) || (err != nil) != (status == http.StatusServiceUnavailable) {
			t.Fatalf("Harbor status %d: exists = %t, error = %v", status, exists, err)
		}
	}
}

func TestDeleteProjectImageTargetsTheSelectedDigestAndTag(t *testing.T) {
	t.Parallel()
	digest := "sha256:" + strings.Repeat("a", 64)
	path := "/api/v2.0/projects/user-alice/repositories/team%2Fmodel/artifacts/" + digest
	requests := make(chan string, 3)
	registry := newHarborTestRegistry(t, http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		requests <- req.Method + " " + req.URL.Path
		w.Header().Set("Content-Type", "application/json")
		if strings.HasSuffix(req.URL.Path, "/moved") {
			w.WriteHeader(http.StatusNotFound)
			fmt.Fprint(w, `{"errors":[{"code":"NOT_FOUND","message":"tag is attached to a different artifact"}]}`)
		}
	}))

	for _, item := range []struct {
		tag  string
		path string
		fail bool
	}{
		{"", path, false},
		{"stable", path + "/tags/stable", false},
		{"moved", path + "/tags/moved", true},
	} {
		err := registry.DeleteProjectImage(context.Background(), "alice", "team/model", digest, item.tag)
		if (err != nil) != item.fail || <-requests != "DELETE "+item.path {
			t.Fatalf("delete tag %q, error = %v", item.tag, err)
		}
	}
}

func TestCreateProjectImageTagUsesTheSelectedVersion(t *testing.T) {
	t.Parallel()
	digest := "sha256:" + strings.Repeat("a", 64)
	path := "/api/v2.0/projects/user-alice/repositories/team%2Fmodel/artifacts/" + digest + "/tags"
	registry := newHarborTestRegistry(t, http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		var tag struct{ Name string }
		if err := json.NewDecoder(req.Body).Decode(&tag); err != nil || req.Method != http.MethodPost || req.URL.Path != path {
			t.Errorf("unexpected tag request: %s %s (%v)", req.Method, req.URL.Path, err)
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		if tag.Name == "stable" {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusConflict)
			fmt.Fprint(w, `{"errors":[{"code":"CONFLICT","message":"tag already exists"}]}`)
			return
		}
		w.WriteHeader(http.StatusCreated)
	}))
	if err := registry.CreateProjectImageTag(t.Context(), "alice", "team/model", digest, "v2"); err != nil {
		t.Fatal(err)
	}
	var conflict *harborerrors.ErrConflict
	if err := registry.CreateProjectImageTag(t.Context(), "alice", "team/model", digest, "stable"); !errors.As(err, &conflict) {
		t.Fatalf("expected a tag conflict, got %v", err)
	}
}

func newHarborTestRegistry(t *testing.T, handler http.Handler) *ImageRegistry {
	t.Helper()
	server := httptest.NewServer(handler)
	t.Cleanup(server.Close)
	client, err := harborapi.NewRESTClientForHost(server.URL+"/api/", "test", "test", nil)
	if err != nil {
		t.Fatal(err)
	}
	return &ImageRegistry{harborClient: &HarborClient{
		RESTClient: *client,
		AuthInfo:   AuthInfo{RegistryServer: strings.TrimPrefix(server.URL, "http://")},
	}}
}
