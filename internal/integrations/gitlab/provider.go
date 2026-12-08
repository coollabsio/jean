package gitlab

import "github.com/coollabsio/jean/internal/projects"

// gitlabHost is the GITLAB_HOST every glab call gets: the host half of
// resolve_git_provider.
func gitlabHost(projectPath string) string {
	_, host := projects.ResolveGitProvider(projectPath)
	return host
}

// isGitLabProject is resolve_git_provider(path).0 == GitLab.
func isGitLabProject(projectPath string) bool {
	provider, _ := projects.ResolveGitProvider(projectPath)
	return provider == projects.ProviderGitLab
}
