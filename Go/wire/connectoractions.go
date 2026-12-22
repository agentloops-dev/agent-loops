package wire

import "strconv"

// GitHubConnectorTarget uses the installation and repository IDs from GitHub.
// The repository name can change without changing either ID.
func GitHubConnectorTarget(installation, repository int64) ConnectorActionTarget {
	return ConnectorActionTarget{
		Provider: "github", Account: strconv.FormatInt(installation, 10),
		Container: strconv.FormatInt(repository, 10),
	}
}
