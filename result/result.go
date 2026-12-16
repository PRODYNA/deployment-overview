package result

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/google/go-github/v92/github"
	"github.com/prodyna/deployment-overview/config"
	"log/slog"
	"net/http"
	"slices"
	"strings"
	"text/template"
	"time"
)

// pageSize is the maximum GitHub allows. All lists are read page by page.
const pageSize = 100

type Release struct {
	Tag       string           `json:"Tag"`
	SHA       string           `json:"SHA"`
	Title     string           `json:"Title"`
	Timestamp github.Timestamp `json:"Timestamp"`
	Link      string           `json:"Link"`
}

type Organization struct {
	Title                   string                   `json:"Title"`
	Repositories            []Repository             `json:"Repositories"`
	EnvironmentDescriptions []EnvironmentDescription `json:"EnvironmentDescription"`
	LastUpdated             string                   `json:"LastUpdated"`
}

type Repository struct {
	Name          string        `json:"Name"`
	Error         string        `json:"Error"`
	Environments  []Environment `json:"Environments"`
	LatestRelease Release       `json:"LatestRelease"`
	Releases      []Release     `json:"Releases"`
	PullRequests  PullRequests  `json:"PullRequests"`
	Link          string        `json:"Link"`
	Commits       Commits       `json:"Commits"`
	DefaultBranch string        `json:"DefaultBranch"`
	Tags          []Tag         `json:"Tags"`
	Workflows     Workflows     `json:"Workflows"`

	rateLimit error
}

type Tag struct {
	Name string `json:"Name"`
	SHA  string `json:"SHA"`
}

type Commits struct {
	Link    string   `json:"Link"`
	Count   int      `json:"Count"`
	Commits []Commit `json:"Commits"`
}

type Author struct {
	Name string `json:"name"`
	Link string `json:"link"`
}

type Commit struct {
	Text      string           `json:"Text"`
	SHA       string           `json:"SHA"`
	Author    Author           `json:"Author"`
	Timestamp github.Timestamp `json:"Timestamp"`
	Link      string           `json:"Link"`
}

type Workflows struct {
	Link      string     `json:"Link"`
	Count     int        `json:"Count"`
	Workflows []Worfklow `json:"Workflows"`
}

type Worfklow struct {
	Name      string           `json:"Name"`
	Timestamp github.Timestamp `json:"Timestamp"`
	Link      string           `json:"Link"`
}

type Environment struct {
	Name      string `json:"Name"`
	Link      string `json:"Link"`
	Version   string `json:"Version"`
	IsRelease bool   `json:"IsRelease"`
	IsCurrent bool   `json:"IsCurrent"`
	// Unknown is set if the deployments could not be read.
	Unknown bool `json:"Unknown"`
}

type EnvironmentDescription struct {
	Name string `json:"Name"`
	Link string `json:"Link"`
}

type PullRequests struct {
	Link         string        `json:"Link"`
	Count        int           `json:"Count"`
	PullRequests []PullRequest `json:"PullRequests"`
}

type PullRequest struct {
	Title string `json:"Title"`
	Link  string `json:"Link"`
}

// IterateRepositories collects the data of all configured repositories. A repository that
// cannot be read completely stays in the overview and carries the error. An exhausted rate
// limit affects everything that follows, so it aborts instead of producing an empty overview.
func (organization *Organization) IterateRepositories(ctx context.Context, gh *github.Client, config config.Config) error {
	for _, name := range config.RepositoriesAsList() {
		slog.InfoContext(ctx, "Processing repository", "organization", config.Organization, "repository", name)
		repository := loadRepository(ctx, gh, config, name)
		if repository.rateLimit != nil {
			return repository.rateLimit
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		organization.Repositories = append(organization.Repositories, repository)
	}
	organization.LastUpdated = time.Now().Format(time.RFC3339)
	return nil
}

func loadRepository(ctx context.Context, gh *github.Client, config config.Config, name string) Repository {
	server := strings.TrimRight(config.GithubServerURL, "/")
	repository := Repository{
		Name: name,
		Link: fmt.Sprintf("%s/%s/%s", server, config.Organization, name),
	}

	repo, _, err := gh.Repositories.Get(ctx, config.Organization, name)
	if err != nil {
		repository.addError(ctx, "Unable to get repository", err)
		for _, env := range config.EnvironmentsAsList() {
			repository.Environments = append(repository.Environments, Environment{Name: env, Unknown: true})
		}
		return repository
	}
	repository.DefaultBranch = repo.GetDefaultBranch()

	if err := repository.loadReleases(ctx, gh, config); err != nil {
		repository.addError(ctx, "Unable to get releases", err)
	}
	if err := repository.loadWorkflows(ctx, gh, config, server); err != nil {
		repository.addError(ctx, "Unable to list waiting workflows", err)
	}
	if err := repository.loadPullRequests(ctx, gh, config, server); err != nil {
		repository.addError(ctx, "Unable to list open pull requests", err)
	}
	if err := repository.loadCommits(ctx, gh, config, server); err != nil {
		repository.addError(ctx, "Unable to list commits", err)
	}
	for _, env := range config.EnvironmentsAsList() {
		slog.InfoContext(ctx, "Processing environment", "repository", name, "environment", env)
		environment, err := repository.loadEnvironment(ctx, gh, config.Organization, env)
		if err != nil {
			repository.addError(ctx, "Unable to get deployments of "+env, err)
			environment = Environment{Name: env, Unknown: true}
		}
		// Every environment is added, so that the columns of the overview always match.
		repository.Environments = append(repository.Environments, environment)
	}
	return repository
}

func (repository *Repository) addError(ctx context.Context, message string, err error) {
	slog.ErrorContext(ctx, message, "repository", repository.Name, "error", err)
	var primary *github.RateLimitError
	var secondary *github.AbuseRateLimitError
	if errors.As(err, &primary) || errors.As(err, &secondary) {
		repository.rateLimit = err
	}
	if repository.Error != "" {
		repository.Error += "; "
	}
	repository.Error += message + ": " + strings.ReplaceAll(err.Error(), "\n", " ")
}

func isNotFound(err error) bool {
	var response *github.ErrorResponse
	return errors.As(err, &response) && response.Response != nil && response.Response.StatusCode == http.StatusNotFound
}

func (repository *Repository) loadReleases(ctx context.Context, gh *github.Client, config config.Config) error {
	release, _, err := gh.Repositories.GetLatestRelease(ctx, config.Organization, repository.Name)
	if isNotFound(err) {
		return nil // the repository has no release yet
	}
	if err != nil {
		return err
	}
	repository.LatestRelease = Release{
		Tag:       release.GetTagName(),
		Title:     release.GetName(),
		Link:      release.GetHTMLURL(),
		Timestamp: release.GetPublishedAt(),
	}

	opts := &github.ListOptions{PerPage: pageSize}
	for {
		releases, resp, err := gh.Repositories.ListReleases(ctx, config.Organization, repository.Name, opts)
		if err != nil {
			return err
		}
		for _, release := range releases {
			if release.GetDraft() {
				continue
			}
			if len(repository.Releases) >= config.MaxReleases {
				return nil
			}
			repository.Releases = append(repository.Releases, Release{
				Tag:       release.GetTagName(),
				Title:     release.GetName(),
				Link:      release.GetHTMLURL(),
				Timestamp: release.GetPublishedAt(),
			})
		}
		if resp.NextPage == 0 {
			return nil
		}
		opts.Page = resp.NextPage
	}
}

func (repository *Repository) loadWorkflows(ctx context.Context, gh *github.Client, config config.Config, server string) error {
	repository.Workflows.Link = fmt.Sprintf("%s/%s/%s/actions?query=is%%3Awaiting", server, config.Organization, repository.Name)
	opts := &github.ListWorkflowRunsOptions{Status: "waiting", ListOptions: github.ListOptions{PerPage: pageSize}}
	for {
		runs, resp, err := gh.Actions.ListRepositoryWorkflowRuns(ctx, config.Organization, repository.Name, opts)
		if err != nil {
			return err
		}
		for _, run := range runs.WorkflowRuns {
			repository.Workflows.Count++
			if len(repository.Workflows.Workflows) < config.MaxItems {
				repository.Workflows.Workflows = append(repository.Workflows.Workflows, Worfklow{
					Name:      run.GetDisplayTitle(),
					Timestamp: run.GetCreatedAt(),
					Link:      run.GetHTMLURL(),
				})
			}
		}
		if resp.NextPage == 0 {
			return nil
		}
		opts.Page = resp.NextPage
	}
}

func (repository *Repository) loadPullRequests(ctx context.Context, gh *github.Client, config config.Config, server string) error {
	repository.PullRequests.Link = fmt.Sprintf("%s/%s/%s/pulls", server, config.Organization, repository.Name)
	opts := &github.PullRequestListOptions{State: "open", ListOptions: github.ListOptions{PerPage: pageSize}}
	for {
		pulls, resp, err := gh.PullRequests.List(ctx, config.Organization, repository.Name, opts)
		if err != nil {
			return err
		}
		for _, pull := range pulls {
			repository.PullRequests.Count++
			if len(repository.PullRequests.PullRequests) < config.MaxItems {
				repository.PullRequests.PullRequests = append(repository.PullRequests.PullRequests, PullRequest{
					Title: pull.GetTitle(),
					Link:  pull.GetHTMLURL(),
				})
			}
		}
		if resp.NextPage == 0 {
			return nil
		}
		opts.Page = resp.NextPage
	}
}

// loadCommits loads the commits on the default branch that are not part of the latest release.
func (repository *Repository) loadCommits(ctx context.Context, gh *github.Client, config config.Config, server string) error {
	var commits []*github.RepositoryCommit
	if tag := repository.LatestRelease.Tag; tag != "" {
		repository.Commits.Link = fmt.Sprintf("%s/%s/%s/compare/%s...%s", server, config.Organization, repository.Name, tag, repository.DefaultBranch)
		opts := &github.ListOptions{PerPage: pageSize}
		for {
			comparison, resp, err := gh.Repositories.CompareCommits(ctx, config.Organization, repository.Name, tag, repository.DefaultBranch, opts)
			if err != nil {
				return err
			}
			commits = append(commits, comparison.Commits...)
			if resp.NextPage == 0 {
				break
			}
			opts.Page = resp.NextPage
		}
		slices.Reverse(commits) // newest first
	} else {
		repository.Commits.Link = fmt.Sprintf("%s/%s/%s/commits/%s", server, config.Organization, repository.Name, repository.DefaultBranch)
		opts := &github.CommitsListOptions{SHA: repository.DefaultBranch, ListOptions: github.ListOptions{PerPage: pageSize}}
		for {
			page, resp, err := gh.Repositories.ListCommits(ctx, config.Organization, repository.Name, opts)
			if err != nil {
				return err
			}
			commits = append(commits, page...)
			if resp.NextPage == 0 {
				break
			}
			opts.Page = resp.NextPage
		}
	}

	repository.Commits.Count = len(commits)
	for _, commit := range commits[:min(len(commits), config.MaxItems)] {
		author := Author{Name: commit.GetCommit().GetAuthor().GetName()}
		if login := commit.GetAuthor().GetLogin(); login != "" {
			author = Author{Name: login, Link: server + "/" + login}
		}
		repository.Commits.Commits = append(repository.Commits.Commits, Commit{
			Text:      strings.Split(commit.GetCommit().GetMessage(), "\n")[0],
			SHA:       commit.GetSHA(),
			Author:    author,
			Timestamp: commit.GetCommit().GetAuthor().GetDate(),
			Link:      fmt.Sprintf("%s/%s/%s/commit/%s", server, config.Organization, repository.Name, commit.GetSHA()),
		})
	}
	return nil
}

// loadEnvironment pages through the deployments of one environment, newest first, until
// it finds the last successful one. The Version stays empty if there is none.
func (repository *Repository) loadEnvironment(ctx context.Context, gh *github.Client, organization string, name string) (Environment, error) {
	environment := Environment{Name: name}
	opts := &github.DeploymentsListOptions{Environment: name, ListOptions: github.ListOptions{PerPage: pageSize}}
	for {
		deployments, resp, err := gh.Repositories.ListDeployments(ctx, organization, repository.Name, opts)
		if err != nil {
			return environment, err
		}
		for _, deployment := range deployments {
			successful, err := wasSuccessful(ctx, gh, organization, repository.Name, deployment.GetID())
			if err != nil {
				return environment, err
			}
			slog.DebugContext(ctx, "Deployment", "repository", repository.Name, "environment", name, "deployment", deployment.GetID(), "ref", deployment.GetRef(), "successful", successful)
			if !successful {
				continue
			}
			environment.IsRelease, err = repository.isTag(ctx, gh, organization, deployment.GetRef())
			if err != nil {
				return environment, err
			}
			if environment.IsRelease {
				environment.Version = deployment.GetRef()
			} else {
				sha := deployment.GetSHA()
				environment.Version = sha[:min(len(sha), 7)]
			}
			environment.IsCurrent = environment.IsRelease && environment.Version == repository.LatestRelease.Tag
			return environment, nil
		}
		if resp.NextPage == 0 {
			return environment, nil
		}
		opts.Page = resp.NextPage
	}
}

// wasSuccessful also accepts deployments that have been replaced since: these are
// "inactive" now, but still have the "success" status in their history.
func wasSuccessful(ctx context.Context, gh *github.Client, organization string, repository string, id int64) (bool, error) {
	opts := &github.ListOptions{PerPage: pageSize}
	for {
		statuses, resp, err := gh.Repositories.ListDeploymentStatuses(ctx, organization, repository, id, opts)
		if err != nil {
			return false, err
		}
		for _, status := range statuses {
			if status.GetState() == "success" {
				return true, nil
			}
		}
		if resp.NextPage == 0 {
			return false, nil
		}
		opts.Page = resp.NextPage
	}
}

// isTag tells releases apart from deployments of a branch or a commit.
func (repository *Repository) isTag(ctx context.Context, gh *github.Client, organization string, ref string) (bool, error) {
	if ref == "" || ref == repository.DefaultBranch {
		return false, nil
	}
	if ref == repository.LatestRelease.Tag {
		return true, nil
	}
	_, _, err := gh.Git.GetRef(ctx, organization, repository.Name, "tags/"+ref)
	if isNotFound(err) {
		return false, nil
	}
	return err == nil, err
}

func (organization *Organization) RenderJson(ctx context.Context) (result []byte, err error) {
	output, err := json.MarshalIndent(organization, "", "  ")
	if err != nil {
		slog.ErrorContext(ctx, "Unable to render organization", "error", err)
		return nil, err
	}
	return output, nil
}

func (organization *Organization) RenderMarkdown(ctx context.Context, templateContent string) (string, error) {
	// render the organization to markdown
	tmpl, err := template.New("organization").Parse(templateContent)
	if err != nil {
		slog.ErrorContext(ctx, "Unable to parse template", "error", err)
		return "", err
	}
	// execute template to a string
	var buffer bytes.Buffer
	err = tmpl.Execute(&buffer, organization)
	if err != nil {
		slog.ErrorContext(ctx, "Unable to render organization", "error", err)
		return "", err
	}
	return buffer.String(), nil
}

func (organization *Organization) CreateEnvironmentDescriptions(ctx context.Context, c *config.Config) error {
	envLink := c.EnvironmentLinksAsList()
	for _, env := range c.EnvironmentsAsList() {
		environment := EnvironmentDescription{
			Name: env,
		}
		if len(envLink) > 0 {
			environment.Link = envLink[0]
			envLink = envLink[1:]
		} else {
			slog.WarnContext(ctx, "No link for environment", "environment", env)
		}
		organization.EnvironmentDescriptions = append(organization.EnvironmentDescriptions, environment)
	}
	return nil
}

func (repository *Repository) HasTag(tagName string) bool {
	for _, tag := range repository.Tags {
		if tag.Name == tagName {
			return true
		}
	}
	return false
}

// Hidden is the number of commits that are counted but not listed.
func (c Commits) Hidden() int { return c.Count - len(c.Commits) }

// Hidden is the number of pull requests that are counted but not listed.
func (p PullRequests) Hidden() int { return p.Count - len(p.PullRequests) }

// Hidden is the number of workflows that are counted but not listed.
func (w Workflows) Hidden() int { return w.Count - len(w.Workflows) }
