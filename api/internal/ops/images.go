package ops

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"image"
	_ "image/jpeg"
	_ "image/png"
	"regexp"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/eswan18/gray/api/internal/imagebucket"
	"github.com/eswan18/gray/api/internal/store"
)

// The JSON body including base64 must fit in 1 MiB. Limit decoded
// dimensions before allocating pixels. At most two decoders run at once,
// before opening a database transaction.
const maxImageBytes = 720 << 10

var decoding = make(chan struct{}, 2)

func decodeImage(ctx context.Context, encoded string) (string, []byte, error) {
	invalidImage := Validation("Choose a valid PNG or JPEG image up to 720 KiB and 8 megapixels.", nil)
	if len(encoded) > base64.StdEncoding.EncodedLen(maxImageBytes) {
		return "", nil, invalidImage
	}
	data, err := base64.StdEncoding.DecodeString(encoded)
	if err != nil || len(data) > maxImageBytes {
		return "", nil, invalidImage
	}
	select {
	case decoding <- struct{}{}:
		defer func() { <-decoding }()
	case <-ctx.Done():
		return "", nil, Timeout()
	}
	cfg, kind, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil || (kind != "png" && kind != "jpeg") || cfg.Width < 1 || cfg.Height < 1 ||
		cfg.Width > 8192 || cfg.Height > 8192 || cfg.Width*cfg.Height > 8_000_000 {
		return "", nil, invalidImage
	}
	if _, _, err := image.Decode(bytes.NewReader(data)); err != nil {
		return "", nil, invalidImage
	}
	return "image/" + kind, data, nil
}

// ImageBucket is the private object store used in staging and production.
// Storage errors must never contain request content or credentials.
type ImageBucket interface {
	Put(context.Context, uuid.UUID, string, []byte) error
	Get(context.Context, uuid.UUID, int) ([]byte, error)
	Delete(context.Context, uuid.UUID) error
}

func (o *Ops) UploadImage(ctx context.Context, userID uuid.UUID, encoded string) (uuid.UUID, error) {
	mediaType, data, err := decodeImage(ctx, encoded)
	if err != nil {
		return uuid.Nil, err
	}
	// Reserve the quota and a database-generated name first. The draft
	// ID is private and isn't sent to the browser until the upload works.
	inline, quota := data, 32
	var objectSize *int
	if o.images != nil {
		size := len(data)
		inline, objectSize, quota = nil, &size, 256
	}
	var id uuid.UUID
	err = o.pool.WithUser(ctx, userID, func(tx pgx.Tx) error {
		var err error
		id, err = store.CreateImage(ctx, tx, mediaType, inline, objectSize, quota<<20)
		return err
	})
	if errors.Is(err, store.ErrImageQuota) {
		return uuid.Nil, Validation(fmt.Sprintf("Your %d MiB of image storage is full. Remove an image and try again.", quota), nil)
	}
	if err != nil {
		return uuid.Nil, o.fail(ctx, "upload image", err)
	}
	if o.images != nil {
		if err := o.images.Put(ctx, id, mediaType, data); err != nil {
			o.logger().ErrorContext(ctx, "image upload failed", "error", err)
			// Even if the browser has gone away, release this reservation.
			cleanup, cancel := context.WithTimeout(context.WithoutCancel(ctx), 2*time.Second)
			defer cancel()
			if e := o.pool.WithUser(cleanup, userID, func(tx pgx.Tx) error {
				return store.AbortImage(cleanup, tx, id, errors.Is(err, imagebucket.ErrExists))
			}); e != nil {
				o.fail(cleanup, "retire failed upload", e)
			}
			o.cleanImages(cleanup, userID)
			return uuid.Nil, Unknown()
		}
		o.cleanImages(ctx, userID)
	}
	return id, nil
}

func (o *Ops) GetImage(ctx context.Context, userID, id uuid.UUID) (string, []byte, error) {
	var i store.Image
	err := o.pool.WithUser(ctx, userID, func(tx pgx.Tx) error {
		var err error
		i, err = store.GetImage(ctx, tx, id)
		return err
	})
	if err != nil {
		return "", nil, o.fail(ctx, "get image", err)
	}
	if i.ObjectSize == 0 {
		return i.MediaType, i.Inline, nil
	}
	if o.images == nil {
		// A preview may have inherited object references from staging.
		return "", nil, NotFound()
	}
	data, err := o.images.Get(ctx, id, i.ObjectSize)
	if err != nil {
		o.logger().ErrorContext(ctx, "image read failed", "error", err)
		return "", nil, Unknown()
	}
	return i.MediaType, data, nil
}

// cleanImages runs only after commit. Removed images are already inaccessible.
// Bound the work on a request and retry unfinished deletes on the caller's
// next upload, edit or deletion. No idle polling to wake a sleeping database,
// and no connection held across a network request. DELETE is idempotent.
func (o *Ops) cleanImages(ctx context.Context, userID uuid.UUID) {
	if o.images == nil {
		return
	}
	ctx, stop := context.WithTimeout(ctx, 2*time.Second)
	defer stop()
	var ids []uuid.UUID
	err := o.pool.WithUser(ctx, userID, func(tx pgx.Tx) error {
		var err error
		ids, err = store.PendingImages(ctx, tx)
		return err
	})
	if err != nil {
		o.fail(ctx, "find retired images", err)
		return
	}
	if len(ids) == 0 {
		return
	}
	limited, cancel := context.WithTimeout(ctx, 1500*time.Millisecond)
	defer cancel()
	var done []uuid.UUID
	for _, id := range ids {
		if limited.Err() != nil {
			break
		}
		if err := o.images.Delete(limited, id); err != nil {
			o.logger().WarnContext(ctx, "image cleanup deferred", "error", err)
			continue
		}
		done = append(done, id)
	}
	if len(done) == 0 {
		return
	}
	if err := o.pool.WithUser(ctx, userID, func(tx pgx.Tx) error {
		return store.MarkPurged(ctx, tx, done)
	}); err != nil {
		o.fail(ctx, "record image cleanup", err)
	}
}

// Only the app's exact Markdown image syntax attaches bytes. The text
// stays ordinary text to API clients, filters and lists.
var imageReference = regexp.MustCompile(`(?m)^!\[[^\[\]\r\n]*\]\(/api/internal/images/([0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12})\)$`)

func setImages(ctx context.Context, tx pgx.Tx, taskID uuid.UUID, commentID *uuid.UUID, body *string, editing bool) error {
	field := "description"
	if commentID != nil {
		field = "body"
	}
	var ids []uuid.UUID
	if body != nil {
		for _, match := range imageReference.FindAllStringSubmatch(*body, -1) {
			id, err := uuid.Parse(match[1])
			if err != nil {
				return Validation("Invalid image reference", nil)
			}
			ids = append(ids, id)
		}
	}
	if len(ids) > 8 {
		return Validation(invalid, fieldErrors{field: {"Attach up to 8 images at a time."}})
	}
	err := store.SetImages(ctx, tx, taskID, commentID, uniqueIDs(ids), editing)
	if errors.Is(err, store.ErrNotFound) {
		return Validation(invalid, fieldErrors{field: {"An image is unavailable. Remove it or attach it again."}})
	}
	return err
}
