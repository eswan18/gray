package api_test

import (
	"bytes"
	"context"
	"encoding/base64"
	"image"
	"image/jpeg"
	"image/png"
	"net/http"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/eswan18/gray/api/internal/webwire"
	"github.com/eswan18/gray/api/wire"
)

const imagesPath = "/api/internal/images"

func sampleImage(t *testing.T) []byte {
	t.Helper()
	var b bytes.Buffer
	require.NoError(t, png.Encode(&b, image.NewRGBA(image.Rect(0, 0, 7, 5))))
	return b.Bytes()
}

func (c *client) upload(t *testing.T) webwire.ImageRef {
	t.Helper()
	return exactly[webwire.ImageRef](t, c.do(http.MethodPost, imagesPath, webwire.ImageUpload{Data: base64.StdEncoding.EncodeToString(sampleImage(t))}))
}

func imageURL(i webwire.ImageRef) string  { return imagesPath + "/" + i.ID.String() }
func imageText(i webwire.ImageRef) string { return "![Screenshot](" + imageURL(i) + ")" }
func (c *client) checkImage(t *testing.T, i webwire.ImageRef) {
	t.Helper()
	r := c.do(http.MethodGet, imageURL(i), nil)
	require.Equal(t, http.StatusOK, r.Code, "%s", r.Body)
	assert.Equal(t, "image/png", r.Header.Get("Content-Type"))
	assert.Equal(t, sampleImage(t), r.Body)
}

func (c *client) missingImage(t *testing.T, i webwire.ImageRef) {
	t.Helper()
	c.do(http.MethodGet, imageURL(i), nil).requireError(t, http.StatusNotFound, "NOT_FOUND")
}

func TestImageAccessFollowsTask(t *testing.T) {
	t.Parallel()
	e, bucket := bucketEnv(t)
	a, b := e.sessionClient(), e.user()
	shared := a.newProject(t, "shared")
	_, err := e.tdb.Owner.Exec(context.Background(), `INSERT INTO gray.project_members(project_id,user_id,role) VALUES ($1,$2,'member')`, shared.ID, b.me(t).ID)
	require.NoError(t, err)
	i := a.upload(t)
	b.missingImage(t, i)
	b.do("POST", path("tasks"), map[string]string{"title": "unrelated", "description": imageText(i)}).requireError(t, 400, "VALIDATION_ERROR")
	task := a.newTask(t, map[string]any{"title": "with images", "description": imageText(i), "project_id": shared.ID})
	taskPath := path("tasks", task.ID.String())
	b.checkImage(t, i)
	// Even a reader can't move a picture to a different parent.
	b.do("POST", taskPath+"/comments", wire.CommentCreate{Body: imageText(i)}).requireError(t, 400, "VALIDATION_ERROR")
	j := b.upload(t)
	b.newComment(t, task, imageText(j))
	a.checkImage(t, j)
	// The original uploader loses access too.
	exactly[wire.MoveResult](t, a.do("POST", taskPath+"/move", map[string]any{"project_id": a.me(t).PersonalProjectID}))
	b.missingImage(t, i)
	b.missingImage(t, j)
	a.checkImage(t, i)
	a.checkImage(t, j)
	noContent(t, a.do("DELETE", taskPath, nil))
	a.missingImage(t, i)
	a.missingImage(t, j)
	k := a.upload(t)
	a.newTask(t, map[string]any{"title": "another task", "project_id": shared.ID, "description": imageText(k)})
	b.checkImage(t, k)
	noContent(t, a.do("DELETE", path("projects", shared.ID.String()), nil))
	b.missingImage(t, k)
	assert.Empty(t, bucket.objects)
}

func TestImageEditsAreAtomic(t *testing.T) {
	t.Parallel()
	e, bucket := bucketEnv(t)
	a := e.user()
	task := a.newTask(t, map[string]any{"title": "Task"})
	target := path("tasks", task.ID.String())
	i := a.upload(t)
	patch := func(text string) *response { return a.do("PATCH", target, map[string]any{"description": text}) }
	for range 2 {
		exactly[wire.Task](t, patch(imageText(i)))
	}
	j := a.upload(t)
	patch(imageText(j)+"\n"+imageText(webwire.ImageRef{ID: uuid.New()})).requireError(t, 400, "VALIDATION_ERROR")
	assert.Equal(t, imageText(i), *a.task(t, task).Description)
	a.checkImage(t, i)
	c := a.newComment(t, task, imageText(j))
	comment := path("comments", c.ID.String())
	exactly[wire.Comment](t, a.do("PATCH", comment, wire.CommentCreate{Body: "No image"}))
	a.missingImage(t, j)
	a.checkImage(t, i)
	exactly[wire.Task](t, patch("No image"))
	a.missingImage(t, i)
	j = a.upload(t)
	c = a.newComment(t, task, imageText(j))
	noContent(t, a.do("DELETE", path("comments", c.ID.String()), nil))
	a.missingImage(t, j)
	var remaining int
	require.NoError(t, e.tdb.Owner.QueryRow(context.Background(), `SELECT count(*) FROM gray.images WHERE data IS NOT NULL`).Scan(&remaining))
	assert.Zero(t, remaining)
	assert.Empty(t, bucket.objects)
}

func TestImageValidationAndDraftExpiry(t *testing.T) {
	t.Parallel()
	e, bucket := bucketEnv(t)
	a := e.user()
	var photo bytes.Buffer
	require.NoError(t, jpeg.Encode(&photo, image.NewRGBA(image.Rect(0, 0, 24, 12)), nil))
	photoRef := exactly[webwire.ImageRef](t, a.do("POST", imagesPath, webwire.ImageUpload{Data: base64.StdEncoding.EncodeToString(photo.Bytes())}))
	r := a.do("GET", imageURL(photoRef), nil)
	require.Equal(t, "image/jpeg", r.Header.Get("Content-Type"))
	require.Equal(t, photo.Bytes(), r.Body)
	var wide bytes.Buffer
	require.NoError(t, png.Encode(&wide, image.NewRGBA(image.Rect(0, 0, 8193, 1))))
	pngData := sampleImage(t)
	for _, data := range []string{
		"", "?invalid", base64.StdEncoding.EncodeToString([]byte("<svg/>")),
		base64.StdEncoding.EncodeToString(pngData[:len(pngData)-10]),
		base64.StdEncoding.EncodeToString(wide.Bytes()), strings.Repeat("A", 990000),
	} {
		a.do("POST", imagesPath, webwire.ImageUpload{Data: data}).requireError(t, 400, "VALIDATION_ERROR")
	}
	i := a.upload(t)
	_, err := e.tdb.Owner.Exec(context.Background(), `UPDATE gray.images SET created_at=now()-interval '25 hours' WHERE id=$1`, i.ID)
	require.NoError(t, err)
	a.missingImage(t, i)
	a.do("POST", path("tasks"), map[string]string{"title": "Task", "description": imageText(i)}).requireError(t, 400, "VALIDATION_ERROR")
	a.upload(t)
	var retired bool
	require.NoError(t, e.tdb.Owner.QueryRow(context.Background(), `SELECT deleted_at IS NOT NULL AND data IS NULL FROM gray.images WHERE id=$1`, i.ID).Scan(&retired))
	assert.True(t, retired)
	assert.NotContains(t, bucket.objects, i.ID)
}

func TestImageLimits(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	a := e.user()
	i, j := a.upload(t), a.upload(t)
	task := a.newTask(t, map[string]any{"title": "Task", "description": imageText(i) + "\n" + imageText(j)})
	target := path("tasks", task.ID.String())
	a.do("PATCH", target, map[string]string{"description": strings.Repeat(imageText(i)+"\n", 9)}).requireError(t, 400, "VALIDATION_ERROR")
	exactly[wire.Task](t, a.do("PATCH", target, map[string]string{"description": imageText(j)}))
	a.missingImage(t, i)
	a.checkImage(t, j)

	// Fill this uploader's quota with compressible test bytes.
	_, err := e.tdb.Owner.Exec(context.Background(), `INSERT INTO gray.images(created_by, media_type, data)
SELECT $1, 'image/png', repeat('x', 524288)::bytea FROM generate_series(1, 64)`, a.me(t).ID)
	require.NoError(t, err)
	a.do("POST", imagesPath, webwire.ImageUpload{Data: base64.StdEncoding.EncodeToString(sampleImage(t))}).requireError(t, 400, "VALIDATION_ERROR")
	e.user().upload(t)
}
