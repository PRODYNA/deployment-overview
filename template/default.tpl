# {{.Title}}

Component Status overview. Last update {{.LastUpdated}}

| Repository | Commits | PRs | Latest Release | {{ range .EnvironmentDescriptions }} [{{.Name}}]({{.Link}}) | {{end}}
| --- | --- | --- | -- | {{ range .EnvironmentDescriptions }} --- | {{end}}
{{range .Repositories}}| [{{.Name}}]({{.Link}}){{if .Error}} :warning:{{end}} | {{if .Commits.Count}}:red_square: [{{.Commits.Count}}]({{.Commits.Link}}){{else}}:green_square: {{.Commits.Count}}{{end}} | {{if .PullRequests.Count}}:yellow_square: [{{.PullRequests.Count}}]({{.PullRequests.Link}}){{else}}:green_square: {{.PullRequests.Count}}{{end}} | {{.LatestRelease.Tag}} | {{range .Environments}} {{if .Unknown}}:warning: unknown{{else if not .Version}}–{{else}}{{if .IsCurrent}}:green_square:{{else}}:red_square:{{end}} {{.Version}}{{end}} | {{end}}
{{end}}

{{range .Repositories}}
## [{{.Name}}]({{.Link}}) {{.LatestRelease.Tag}}

{{if .Error}}
> [!WARNING]
> {{.Error}}
{{end}}

{{if .Commits.Count}}
### [Commits on {{.DefaultBranch}} {{if .LatestRelease.Tag}}since {{.LatestRelease.Tag}}{{else}}without a release{{end}}]({{.Commits.Link}}) ({{.Commits.Count}})
{{range .Commits.Commits}}
- [{{.Text}}]({{.Link}}) by {{if .Author.Link}}[{{.Author.Name}}]({{.Author.Link}}){{else}}{{.Author.Name}}{{end}} on {{.Timestamp}}
{{end}}
{{if .Commits.Hidden}}
- … and [{{.Commits.Hidden}} more]({{.Commits.Link}})
{{end}}
{{end}}

{{if .PullRequests.Count}}
### [Open Pull Requests]({{.PullRequests.Link}}) ({{.PullRequests.Count}})
{{range .PullRequests.PullRequests}}
- [{{.Title}}]({{.Link}})
{{end}}
{{if .PullRequests.Hidden}}
- … and [{{.PullRequests.Hidden}} more]({{.PullRequests.Link}})
{{end}}
{{end}}

### Environments

| Environment | {{range .Environments}} {{.Name}} | {{end}}
| --- | {{range .Environments}} --- | {{end}}
| Version | {{range .Environments}} {{if .Unknown}}:warning: unknown{{else if not .Version}}–{{else}}{{.Version}}{{end}} | {{end}}
| Release | {{range .Environments}} {{if not .Version}}–{{else if .IsRelease}}:green_square:{{else}}:red_square:{{end}} | {{end}}
| Current | {{range .Environments}} {{if not .Version}}–{{else if .IsCurrent}}:green_square:{{else}}:red_square:{{end}} | {{end}}

{{if .Releases}}
### Last releases
{{range .Releases }}
- [{{.Title}}]({{.Link}}) on {{.Timestamp}}
{{end}}
{{end}}

{{if .Workflows.Count}}
### [Workflows requiring approval]({{.Workflows.Link}}) ({{.Workflows.Count}})
{{range .Workflows.Workflows}}
- [{{.Name}}]({{.Link}}) created on {{.Timestamp}}
{{end}}
{{if .Workflows.Hidden}}
- … and [{{.Workflows.Hidden}} more]({{.Workflows.Link}})
{{end}}
{{end}}
{{end}}

---

Created with :heart: by the GitHub Action [deployment-overview](https://github.com/prodyna/deployment-overview) by [@dkrizic](https://github.com/dkrizic)

