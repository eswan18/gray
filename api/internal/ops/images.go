package ops

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"image"
	_ "image/jpeg"
	_ "image/png"
	"regexp"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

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

func (o *Ops) UploadImage(ctx context.Context, userID uuid.UUID, encoded string) (uuid.UUID, error) {
	mediaType, data, err := decodeImage(ctx, encoded)
	if err != nil {
		return uuid.Nil, err
	}
	var id uuid.UUID
	err = o.pool.WithUser(ctx, userID, func(tx pgx.Tx) error {
		var err error
		id, err = store.CreateImage(ctx, tx, mediaType, data)
		return err
	})
	if errors.Is(err, store.ErrImageQuota) {
		return uuid.Nil, Validation("Your 32 MiB of image storage is full. Remove an image and try again.", nil)
	}
	if err != nil {
		return uuid.Nil, o.fail(ctx, "upload image", err)
	}
	return id, nil
}

func (o *Ops) GetImage(ctx context.Context, userID, id uuid.UUID) (string, []byte, error) {
	var mediaType string
	var data []byte
	err := o.pool.WithUser(ctx, userID, func(tx pgx.Tx) error {
		var err error
		mediaType, data, err = store.GetImage(ctx, tx, id)
		return err
	})
	if err != nil {
		return "", nil, o.fail(ctx, "get image", err)
	}
	return mediaType, data, nil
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
