package client

import (
	"context"
	"net/http"
	"net/url"

	"github.com/myco-ai/myco/internal/api"
)

// Tracks lists what agents are pushing forward; state is active (""),
// recent or all.
func (c *Client) Tracks(ctx context.Context, agent, project, state string) ([]*api.Track, error) {
	q := url.Values{}
	for k, v := range map[string]string{"agent": agent, "project": project, "state": state} {
		if v != "" {
			q.Set(k, v)
		}
	}
	var out api.TrackList
	err := c.do(ctx, http.MethodGet, "/v1/tracks", q, nil, &out)
	return out.Tracks, err
}

// Track reads one.
func (c *Client) Track(ctx context.Context, id string) (*api.Track, error) {
	var out api.Track
	return &out, c.do(ctx, http.MethodGet, "/v1/tracks/"+esc(id), nil, nil, &out)
}

// StartTrack begins one (agents).
func (c *Client) StartTrack(ctx context.Context, in api.TrackCreate, dry bool) (*api.Track, error) {
	var out api.Track
	return &out, c.do(ctx, http.MethodPost, "/v1/tracks", dryQuery(dry), in, &out)
}

// ChangeTrack updates one (its agent).
func (c *Client) ChangeTrack(ctx context.Context, id string, in api.TrackUpdate, dry bool) (*api.Track, error) {
	var out api.Track
	return &out, c.do(ctx, http.MethodPatch, "/v1/tracks/"+esc(id), dryQuery(dry), in, &out)
}

// DecideTrack answers the step that waits for the caller (people).
func (c *Client) DecideTrack(ctx context.Context, id string, in api.TrackDecide) (*api.Track, error) {
	var out api.Track
	return &out, c.do(ctx, http.MethodPost, "/v1/tracks/"+esc(id)+"/decide", nil, in, &out)
}

// DropTrack ends one (people).
func (c *Client) DropTrack(ctx context.Context, id string, in api.TrackDrop) (*api.Track, error) {
	var out api.Track
	return &out, c.do(ctx, http.MethodPost, "/v1/tracks/"+esc(id)+"/drop", nil, in, &out)
}
