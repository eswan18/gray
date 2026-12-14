package imagebucket

import (
	"context"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type transport func(*http.Request) (*http.Response, error)

func (f transport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func reply(code int, text string) *http.Response {
	return &http.Response{StatusCode: code, Body: io.NopCloser(strings.NewReader(text))}
}

func TestGCSRequests(t *testing.T) {
	id := uuid.New()
	data := []byte("picture")
	var methods []string
	g := &GCS{bucket: "gray-test", client: &http.Client{Transport: transport(func(r *http.Request) (*http.Response, error) {
		assert.Equal(t, "https", r.URL.Scheme)
		assert.Equal(t, "storage.googleapis.com", r.URL.Host)
		methods = append(methods, r.Method)
		switch r.Method {
		case "POST":
			assert.Equal(t, "/upload/storage/v1/b/gray-test/o", r.URL.Path)
			assert.Equal(t, "image/png", r.Header.Get("Content-Type"))
			assert.Equal(t, id.String(), r.URL.Query().Get("name"))
			assert.Equal(t, "0", r.URL.Query().Get("ifGenerationMatch"))
			assert.Equal(t, "media", r.URL.Query().Get("uploadType"))
			b, err := io.ReadAll(r.Body)
			require.NoError(t, err)
			assert.Equal(t, data, b)
			return reply(200, "{}"), nil
		case "GET":
			assert.Equal(t, "/storage/v1/b/gray-test/o/"+id.String(), r.URL.Path)
			assert.Equal(t, "media", r.URL.Query().Get("alt"))
			return reply(200, string(data)), nil
		default:
			assert.Equal(t, "/storage/v1/b/gray-test/o/"+id.String(), r.URL.Path)
			assert.Empty(t, r.URL.RawQuery)
			return reply(404, ""), nil
		}
	})}}
	ctx := context.Background()
	require.NoError(t, g.Put(ctx, id, "image/png", data))
	got, err := g.Get(ctx, id, len(data))
	require.NoError(t, err)
	assert.Equal(t, data, got)
	require.NoError(t, g.Delete(ctx, id))
	assert.Equal(t, []string{"POST", "GET", "DELETE"}, methods)
}

func TestStorageFailures(t *testing.T) {
	ctx := context.Background()
	id := uuid.New()
	for _, tc := range []struct {
		status int
		body   string
	}{
		{200, "x"}, {200, "xxx"}, {404, "private"}, {403, "private"}, {503, "private"}, {412, "private"}, {0, "private"},
	} {
		g := &GCS{bucket: "gray-test", client: &http.Client{Transport: transport(func(r *http.Request) (*http.Response, error) {
			if tc.status == 0 {
				return nil, errors.New(tc.body)
			}
			return reply(tc.status, tc.body), nil
		})}}
		got, err := g.Get(ctx, id, 2)
		require.Error(t, err)
		assert.Empty(t, got)
		assert.NotContains(t, err.Error(), "private")
		assert.NotContains(t, err.Error(), id.String())
		if tc.status == 200 {
			continue
		}
		err = g.Put(ctx, id, "image/png", []byte("image"))
		require.Error(t, err)
		assert.Equal(t, tc.status == 412, errors.Is(err, ErrExists))
		if tc.status != 404 {
			require.Error(t, g.Delete(ctx, id))
		}
	}
}
