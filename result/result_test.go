package result

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strconv"
	"strings"
	"testing"

	"github.com/google/go-github/v92/github"
	"github.com/prodyna/deployment-overview/config"
)

type deployment struct {
	id         int64
	ref, state string
}

// fakeGitHub serves one repository "app" with release 1.1.0 and real pagination.
func fakeGitHub(t *testing.T, environments map[string][]deployment, broken string) *github.Client {
	t.Helper()
	states := map[int64]string{}
	for _, list := range environments {
		for _, d := range list {
			states[d.id] = d.state
		}
	}
	var server *httptest.Server
	page := func(w http.ResponseWriter, r *http.Request, items []any, wrap func([]any) any) {
		number, _ := strconv.Atoi(r.URL.Query().Get("page"))
		number = max(number, 1)
		size, _ := strconv.Atoi(r.URL.Query().Get("per_page"))
		if size == 0 {
			size = 30
		}
		from, to := min((number-1)*size, len(items)), min(number*size, len(items))
		if to < len(items) {
			query := r.URL.Query()
			query.Set("page", strconv.Itoa(number+1))
			w.Header().Set("Link", fmt.Sprintf(`<%s%s?%s>; rel="next"`, server.URL, r.URL.Path, query.Encode()))
		}
		_ = json.NewEncoder(w).Encode(wrap(items[from:to]))
	}
	plain := func(items []any) any { return items }
	type object = map[string]any

	mux := http.NewServeMux()
	const base = "/api/v3/repos/org/app"
	mux.HandleFunc("GET "+base, func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(object{"default_branch": "main"})
	})
	mux.HandleFunc("GET "+base+"/releases/latest", func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(object{"tag_name": "1.1.0"})
	})
	mux.HandleFunc("GET "+base+"/releases", func(w http.ResponseWriter, r *http.Request) {
		page(w, r, []any{object{"tag_name": "1.2.0", "draft": true}, object{"tag_name": "1.1.0"}, object{"tag_name": "1.0.0"}}, plain)
	})
	mux.HandleFunc("GET "+base+"/git/ref/tags/{tag}", func(w http.ResponseWriter, r *http.Request) {
		if r.PathValue("tag") != "1.0.0" {
			http.NotFound(w, r)
			return
		}
		_ = json.NewEncoder(w).Encode(object{"ref": "refs/tags/1.0.0"})
	})
	mux.HandleFunc("GET "+base+"/actions/runs", func(w http.ResponseWriter, r *http.Request) {
		page(w, r, nil, func(items []any) any { return object{"workflow_runs": items} })
	})
	mux.HandleFunc("GET "+base+"/pulls", func(w http.ResponseWriter, r *http.Request) {
		var items []any
		for i := range 130 {
			items = append(items, object{"title": fmt.Sprintf("PR %d", i)})
		}
		page(w, r, items, plain)
	})
	mux.HandleFunc("GET "+base+"/compare/{range}", func(w http.ResponseWriter, r *http.Request) {
		if r.PathValue("range") != "1.1.0...main" {
			t.Errorf("unexpected comparison %q", r.PathValue("range"))
		}
		var items []any
		for i := range 120 {
			items = append(items, object{"sha": fmt.Sprint(i), "commit": object{"message": fmt.Sprintf("commit %d\n\nbody", i), "author": object{"name": "Jane"}}})
		}
		page(w, r, items, func(items []any) any { return object{"commits": items} })
	})
	mux.HandleFunc("GET "+base+"/deployments", func(w http.ResponseWriter, r *http.Request) {
		environment := r.URL.Query().Get("environment")
		if environment == "" {
			t.Error("deployments must be queried per environment")
		}
		if environment == broken {
			http.Error(w, "{}", http.StatusInternalServerError)
			return
		}
		var items []any
		for _, d := range environments[environment] {
			items = append(items, object{"id": d.id, "ref": d.ref, "sha": "abcdef1234567", "environment": environment})
		}
		page(w, r, items, plain)
	})
	mux.HandleFunc("GET "+base+"/deployments/{id}/statuses", func(w http.ResponseWriter, r *http.Request) {
		id, _ := strconv.ParseInt(r.PathValue("id"), 10, 64)
		var items []any
		for _, state := range strings.Split(states[id], ",") {
			items = append(items, object{"state": state})
		}
		page(w, r, items, plain)
	})
	server = httptest.NewServer(mux)
	t.Cleanup(server.Close)
	gh, err := github.NewClient(github.WithEnterpriseURLs(server.URL, server.URL))
	if err != nil {
		t.Fatal(err)
	}
	return gh
}

func testConfig() config.Config {
	return config.Config{Organization: "org", Repositories: "app", Environments: "dev,staging,prod", GithubServerURL: "https://github.example.com", MaxItems: 50, MaxReleases: 3}
}

func load(t *testing.T, gh *github.Client, c config.Config) (*Organization, Repository) {
	t.Helper()
	organization := &Organization{}
	if err := organization.CreateEnvironmentDescriptions(context.Background(), &c); err != nil {
		t.Fatal(err)
	}
	if err := organization.IterateRepositories(context.Background(), gh, c); err != nil {
		t.Fatal(err)
	}
	return organization, organization.Repositories[0]
}

func TestFindsLastSuccessfulDeploymentOnLaterPages(t *testing.T) {
	var prod []deployment
	for i := range 250 {
		prod = append(prod, deployment{int64(1000 + i), "1.1.0", "waiting"})
	}
	prod = append(prod, deployment{2000, "1.0.0", "inactive,success,in_progress"})
	gh := fakeGitHub(t, map[string][]deployment{
		"dev":     {{1, "main", "success"}},
		"staging": {{2, "1.1.0", "failure"}, {3, "1.1.0", "success,in_progress"}},
		"prod":    prod,
	}, "")
	_, repository := load(t, gh, testConfig())
	want := []Environment{
		{Name: "dev", Version: "abcdef1"},
		{Name: "staging", Version: "1.1.0", IsRelease: true, IsCurrent: true},
		{Name: "prod", Version: "1.0.0", IsRelease: true},
	}
	if fmt.Sprint(repository.Environments) != fmt.Sprint(want) {
		t.Errorf("got %+v, want %+v", repository.Environments, want)
	}
	if repository.Error != "" {
		t.Errorf("unexpected error %q", repository.Error)
	}
}

func TestBranchDeploymentIsNotARelease(t *testing.T) {
	gh := fakeGitHub(t, map[string][]deployment{"dev": {{1, "feature", "success"}}}, "")
	_, repository := load(t, gh, testConfig())
	if got := repository.Environments[0]; got.IsRelease || got.Version != "abcdef1" {
		t.Errorf("got %+v", got)
	}
}

func TestCountsAreCompleteAndListsAreLimited(t *testing.T) {
	gh := fakeGitHub(t, nil, "")
	_, repository := load(t, gh, testConfig())
	if c := repository.Commits; c.Count != 120 || len(c.Commits) != 50 || c.Hidden() != 70 || c.Commits[0].Text != "commit 119" {
		t.Errorf("unexpected commits: count %d, listed %d", c.Count, len(c.Commits))
	}
	if p := repository.PullRequests; p.Count != 130 || len(p.PullRequests) != 50 {
		t.Errorf("unexpected pull requests: count %d, listed %d", p.Count, len(p.PullRequests))
	}
	if len(repository.Releases) != 2 {
		t.Errorf("drafts must be skipped, got %+v", repository.Releases)
	}
}

func TestColumnsStayAligned(t *testing.T) {
	template, err := os.ReadFile("../template/default.tpl")
	if err != nil {
		t.Fatal(err)
	}
	c := testConfig()
	c.Repositories = "app, missing"
	// dev has no deployment, staging cannot be read, only prod has a version.
	gh := fakeGitHub(t, map[string][]deployment{"prod": {{1, "1.1.0", "success"}}}, "staging")
	organization, repository := load(t, gh, c)
	if len(organization.Repositories) != 2 || organization.Repositories[1].Error == "" {
		t.Error("unreadable repositories must stay visible")
	}
	if !repository.Environments[1].Unknown || repository.Error == "" {
		t.Errorf("failed lookup must be reported: %+v", repository)
	}
	markdown, err := organization.RenderMarkdown(context.Background(), string(template))
	if err != nil {
		t.Fatal(err)
	}
	var rows []string
	for _, line := range strings.Split(markdown, "\n") {
		if strings.HasPrefix(line, "| [") {
			rows = append(rows, line)
		}
	}
	if len(rows) != 2 {
		t.Fatalf("got %d rows", len(rows))
	}
	for _, row := range rows {
		if got := strings.Count(row, "|"); got != 8 {
			t.Errorf("row has %d separators, want 8: %s", got, row)
		}
	}
	if !strings.Contains(rows[0], "|  – |  :warning: unknown |  :green_square: 1.1.0 |") {
		t.Errorf("unexpected row: %s", rows[0])
	}
}

func TestExhaustedRateLimitAborts(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-RateLimit-Limit", "5000")
		w.Header().Set("X-RateLimit-Remaining", "0")
		w.Header().Set("X-RateLimit-Reset", "4102444800")
		w.WriteHeader(http.StatusForbidden)
		_, _ = w.Write([]byte(`{"message":"API rate limit exceeded"}`))
	}))
	defer server.Close()
	gh, err := github.NewClient(github.WithEnterpriseURLs(server.URL, server.URL))
	if err != nil {
		t.Fatal(err)
	}
	if err := (&Organization{}).IterateRepositories(context.Background(), gh, testConfig()); err == nil {
		t.Error("expected an error")
	}
}
