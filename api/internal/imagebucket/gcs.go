// Package imagebucket stores immutable task images in a private GCS bucket.
// The API supplies generated IDs, never object names or URLs from a caller.
package imagebucket

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"time"

	"github.com/google/uuid"
	"golang.org/x/oauth2"
	"golang.org/x/oauth2/google"
)

const endpoint = "https://storage.googleapis.com"

// GCS uses the JSON API for a single media upload or download. Images
// already fit in one bounded request. Only the workload needs credentials.
type GCS struct {
	bucket string
	client *http.Client
}

// ErrExists signals a failed create-only precondition. Never clean up
// the existing object as if this request had created it.
var ErrExists = errors.New("image object already exists")

// New uses application default credentials (Workload Identity on GKE).
// ctx must be the server lifetime, since it also governs token refresh.
func New(ctx context.Context, bucket string) (*GCS, error) {
	tokens, err := google.DefaultTokenSource(ctx, "https://www.googleapis.com/auth/devstorage.read_write")
	if err != nil {
		return nil, errors.New("image bucket credentials unavailable")
	}
	client := oauth2.NewClient(ctx, tokens)
	client.Timeout = 6 * time.Second
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	return &GCS{bucket: bucket, client: client}, nil
}

// No storage response body, authorization header or request URL reaches
// a log or the caller. Failure reports only the operation and status.
func (g *GCS) do(ctx context.Context, method, path, mediaType string, data []byte) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, method, endpoint+path, bytes.NewReader(data))
	if err != nil {
		return nil, errors.New("invalid storage request")
	}
	if mediaType != "" {
		req.Header.Set("Content-Type", mediaType)
	}
	resp, err := g.client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("GCS %s request failed", method)
	}
	if resp.StatusCode >= 200 && resp.StatusCode < 300 || method == http.MethodDelete && resp.StatusCode == http.StatusNotFound {
		return resp, nil
	}
	resp.Body.Close()
	if method == http.MethodPost && resp.StatusCode == http.StatusPreconditionFailed {
		return nil, ErrExists
	}
	return nil, fmt.Errorf("GCS %s status %d", method, resp.StatusCode)
}

func (g *GCS) Put(ctx context.Context, id uuid.UUID, mediaType string, data []byte) error {
	// A precondition prevents replacing any existing image.
	path := "/upload/storage/v1/b/" + g.bucket + "/o?uploadType=media&ifGenerationMatch=0&name=" + id.String()
	resp, err := g.do(ctx, http.MethodPost, path, mediaType, data)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 8192))
	return nil
}

func (g *GCS) object(id uuid.UUID) string {
	return "/storage/v1/b/" + g.bucket + "/o/" + id.String()
}

func (g *GCS) Get(ctx context.Context, id uuid.UUID, size int) ([]byte, error) {
	resp, err := g.do(ctx, http.MethodGet, g.object(id)+"?alt=media", "", nil)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, int64(size)+1))
	if err != nil || len(data) != size {
		return nil, errors.New("GCS returned an incomplete or oversized image")
	}
	return data, nil
}

func (g *GCS) Delete(ctx context.Context, id uuid.UUID) error {
	resp, err := g.do(ctx, http.MethodDelete, g.object(id), "", nil)
	if err != nil {
		return err
	}
	resp.Body.Close()
	return nil
}
