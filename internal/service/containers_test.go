package service

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/self/dockgate/internal/docker"
	"github.com/self/dockgate/internal/grant"
	"github.com/self/dockgate/internal/model"
	"github.com/self/dockgate/internal/store"
)

func TestContainerLifecycleRedactsEveryAgentResponse(t *testing.T) {
	for _, action := range []model.Action{model.ContainerRemove, model.ContainerStart} {
		for _, inspectFails := range []bool{false, true} {
			for _, admin := range []bool{false, true} {
				t.Run(fmt.Sprintf("%s/inspectFails=%v/admin=%v", action, inspectFails, admin), func(t *testing.T) {
					calls := 0
					server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
						if !strings.HasSuffix(r.URL.Path, "/containers/example/json") {
							http.NotFound(w, r)
							return
						}
						calls++
						w.Header().Set("Content-Type", "application/json")
						if inspectFails && calls > 1 {
							w.WriteHeader(404)
							io.WriteString(w, `{"message":"container disappeared"}`)
							return
						}
						io.WriteString(w, `{"Id":"example","Name":"/example","Config":{"Image":"example:latest","Env":["PASSWORD=secret"],"Labels":{"private":"secret"}},"Mounts":[{"Type":"bind","Source":"/private/data","Destination":"/data","RW":true}]}`)
					}))
					defer server.Close()
					t.Setenv("DOCKER_HOST", server.URL)
					t.Setenv("DOCKER_API_VERSION", "1.54")
					d, err := docker.New()
					if err != nil {
						t.Fatal(err)
					}
					defer d.Close()
					st, err := store.Open(filepath.Join(t.TempDir(), "test.db"))
					if err != nil {
						t.Fatal(err)
					}
					defer st.Close()
					ctx := context.Background()
					a := &model.Agent{ID: "ag_test", Name: "test", Status: model.AgentActive, CreatedAt: time.Now()}
					if err := st.CreateAgent(ctx, a, "hash"); err != nil {
						t.Fatal(err)
					}
					g := &model.Grant{ID: "gr_test", AgentID: a.ID, ResourceType: model.ResourceContainer, ResourceKey: grant.ContainerKey("example"), Actions: []model.Action{action}, Mode: model.ModePersistent, Status: model.GrantActive, CreatedAt: time.Now(), UpdatedAt: time.Now()}
					if err := st.CreateGrant(ctx, g); err != nil {
						t.Fatal(err)
					}
					s := New(Config{}, st, d, nil, slog.New(slog.NewTextHandler(io.Discard, nil)))
					out, err := s.containerLifecycle(ctx, Principal{Admin: admin, Agent: a}, "example", action, nil, func(*docker.ContainerDetail) error { return nil })
					if err != nil {
						t.Fatal(err)
					}
					if len(out.Mounts) != 1 {
						t.Fatalf("mounts = %+v", out.Mounts)
					}
					if admin {
						if out.Mounts[0].Source == "" || len(out.EnvKeys) == 0 || out.Labels["private"] == "" {
							t.Fatalf("admin details were redacted: %+v", out)
						}
					} else if out.Mounts[0].Source != "" || len(out.EnvKeys) > 0 || out.Labels["private"] != "" {
						t.Fatalf("agent response leaked private details: %+v", out)
					}
				})
			}
		}
	}
}
