package api_test

import (
	"context"
	"encoding/base64"
	"errors"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/eswan18/gray/api/internal/api"
	"github.com/eswan18/gray/api/internal/auth"
	"github.com/eswan18/gray/api/internal/imagebucket"
	"github.com/eswan18/gray/api/internal/ops"
	"github.com/eswan18/gray/api/internal/webwire"
	"github.com/eswan18/gray/api/wire"
)

type testImages struct {
	objects           map[uuid.UUID][]byte
	putErr, deleteErr error
	reads, deletes    int
}

func (s *testImages) Put(_ context.Context, id uuid.UUID, _ string, data []byte) error {
	if !errors.Is(s.putErr, imagebucket.ErrExists) {
		// A reply may be lost even after the object was created.
		s.objects[id] = data
	}
	return s.putErr
}

func (s *testImages) Get(_ context.Context, id uuid.UUID, size int) ([]byte, error) {
	s.reads++
	if b, ok := s.objects[id]; ok && len(b) == size {
		return b, nil
	}
	return nil, errors.New("missing object")
}

func (s *testImages) Delete(_ context.Context, id uuid.UUID) error {
	s.deletes++
	if s.deleteErr == nil {
		delete(s.objects, id)
	}
	return s.deleteErr
}

func bucketEnv(t *testing.T) (*env, *testImages) {
	t.Helper()
	e := newEnvNoServer(t)
	b := &testImages{objects: map[uuid.UUID][]byte{}}
	e.h = api.Handler(ops.NewWithImages(e.pool, b), auth.New(e.cfg, e.pool, nil), e.cfg)
	return e, b
}

func TestImageObjectLifecycle(t *testing.T) {
	t.Parallel()
	e, b := bucketEnv(t)
	a := e.user()
	i := a.upload(t)
	ctx := context.Background()
	var size int
	var empty bool
	require.NoError(t, e.tdb.Owner.QueryRow(ctx, `SELECT object_size,data IS NULL FROM gray.images WHERE id=$1`, i.ID).Scan(&size, &empty))
	assert.True(t, empty)
	assert.Equal(t, len(sampleImage(t)), size)
	require.Equal(t, sampleImage(t), b.objects[i.ID])
	e.user().missingImage(t, i)
	assert.Zero(t, b.reads)
	task := a.newTask(t, map[string]any{"title": "Test", "description": imageText(i)})
	target := path("tasks", task.ID.String())
	a.do("PATCH", target, map[string]string{"description": imageText(webwire.ImageRef{ID: uuid.New()})}).requireError(t, 400, "VALIDATION_ERROR")
	assert.Zero(t, b.deletes)
	a.checkImage(t, i)
	b.deleteErr = errors.New("bucket unavailable")
	exactly[wire.Task](t, a.do("PATCH", target, map[string]string{"description": "no image"}))
	assert.Contains(t, b.objects, i.ID)
	a.missingImage(t, i)
	assert.Equal(t, 1, b.reads, "authorization precedes storage access")
	b.deleteErr = nil
	e.user().upload(t)
	assert.Contains(t, b.objects, i.ID, "another account cannot drain the queue")
	a.upload(t)
	assert.NotContains(t, b.objects, i.ID)
	var purged bool
	require.NoError(t, e.tdb.Owner.QueryRow(ctx, `SELECT purged_at IS NOT NULL FROM gray.images WHERE id=$1`, i.ID).Scan(&purged))
	assert.True(t, purged)
}

func TestImageFailedUpload(t *testing.T) {
	t.Parallel()
	e, b := bucketEnv(t)
	a := e.user()
	for _, err := range []error{imagebucket.ErrExists, errors.New("upload interrupted")} {
		b.putErr = err
		a.do("POST", imagesPath, webwire.ImageUpload{Data: base64.StdEncoding.EncodeToString(sampleImage(t))}).requireError(t, 500, "UNKNOWN_ERROR")
		var drafts int
		require.NoError(t, e.tdb.Owner.QueryRow(context.Background(), `SELECT count(*) FROM gray.images WHERE deleted_at IS NULL`).Scan(&drafts))
		assert.Zero(t, drafts)
		require.Empty(t, b.objects)
	}
	assert.Equal(t, 1, b.deletes, "never delete an object on create-only precondition failure")
}

func TestImageObjectQuota(t *testing.T) {
	t.Parallel()
	e, b := bucketEnv(t)
	a := e.user()
	_, err := e.tdb.Owner.Exec(context.Background(), `INSERT INTO gray.images(created_by,media_type,object_size)
		SELECT $1,'image/jpeg',524288 FROM generate_series(1,512)`, a.me(t).ID)
	require.NoError(t, err)
	a.do("POST", imagesPath, webwire.ImageUpload{Data: base64.StdEncoding.EncodeToString(sampleImage(t))}).requireError(t, 400, "VALIDATION_ERROR")
	assert.Empty(t, b.objects)
}

// An environment that enables its bucket can still read earlier images.
// A preview cloned from that database cannot fetch the bucket's objects.
func TestImageStorageTransition(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	a := e.user()
	legacy := a.upload(t)
	local := e.h
	b := &testImages{objects: map[uuid.UUID][]byte{}}
	e.h = api.Handler(ops.NewWithImages(e.pool, b), auth.New(e.cfg, e.pool, nil), e.cfg)
	a.checkImage(t, legacy)
	assert.Zero(t, b.reads)
	object := a.upload(t)
	a.checkImage(t, object)
	assert.Equal(t, 1, b.reads)
	e.h = local
	a.missingImage(t, object)
	a.checkImage(t, legacy)
	assert.Equal(t, 1, b.reads)
}
