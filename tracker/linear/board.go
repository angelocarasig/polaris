package linear

import (
	"context"
	"fmt"
	"net/url"
	"sync"
)

// webBaseURL is Linear's web app, which board links point into.
const webBaseURL = "https://linear.app"

const organizationQuery = `query PolarisOrganization {
  organization { urlKey }
}`

const projectURLQuery = `query PolarisProjectURL($filter: ProjectFilter) {
  projects(first: 1, filter: $filter) { nodes { url } }
}`

type organizationData struct {
	Organization struct {
		URLKey string `json:"urlKey"`
	} `json:"organization"`
}

type projectURLData struct {
	Projects struct {
		Nodes []struct {
			URL string `json:"url"`
		} `json:"nodes"`
	} `json:"projects"`
}

// boardCache holds the board's web address once PrepareBoardURL read it.
type boardCache struct {
	mu  sync.Mutex
	url string
}

// PrepareBoardURL reads the web address of the team's or project's issues
// in Linear, one request, and keeps it for BoardURL. polaris start calls it
// once; after it succeeds it sends nothing.
func (t *Tracker) PrepareBoardURL(ctx context.Context) error {
	t.board.mu.Lock()
	defer t.board.mu.Unlock()
	if t.board.url != "" {
		return nil
	}
	boardURL, err := t.readBoardURL(ctx)
	if err != nil {
		return err
	}
	t.board.url = boardURL
	return nil
}

// BoardURL returns the board address PrepareBoardURL read, or "" when it
// hasn't read one.
func (t *Tracker) BoardURL() string {
	t.board.mu.Lock()
	defer t.board.mu.Unlock()
	return t.board.url
}

func (t *Tracker) readBoardURL(ctx context.Context) (string, error) {
	switch {
	case t.opts.Team != "":
		var data organizationData
		if err := t.client.do(ctx, organizationQuery, nil, &data); err != nil {
			return "", fmt.Errorf("read linear workspace: %w", err)
		}
		if data.Organization.URLKey == "" {
			return "", fmt.Errorf("linear workspace has no URL key")
		}
		return teamBoardURL(data.Organization.URLKey, t.opts.Team), nil
	case t.opts.Project != "":
		var data projectURLData
		variables := map[string]any{"filter": map[string]any{"slugId": map[string]any{"eq": t.opts.Project}}}
		if err := t.client.do(ctx, projectURLQuery, variables, &data); err != nil {
			return "", fmt.Errorf("read linear project %s: %w", t.opts.Project, err)
		}
		if len(data.Projects.Nodes) == 0 || data.Projects.Nodes[0].URL == "" {
			return "", fmt.Errorf("linear project %s not found", t.opts.Project)
		}
		return data.Projects.Nodes[0].URL, nil
	default:
		return "", fmt.Errorf("linear tracker has no team or project")
	}
}

// teamBoardURL is the web address of a team's page in the workspace whose
// URL key is urlKey.
func teamBoardURL(urlKey, teamKey string) string {
	return webBaseURL + "/" + url.PathEscape(urlKey) + "/team/" + url.PathEscape(teamKey)
}
