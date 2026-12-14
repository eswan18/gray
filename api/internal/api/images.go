package api

import (
	"log/slog"
	"net/http"
	"strconv"

	"github.com/google/uuid"

	"github.com/eswan18/gray/api/internal/webwire"
)

func (s *server) uploadImage() http.Handler {
	return s.user(func(w http.ResponseWriter, r *http.Request, user uuid.UUID) error {
		var in webwire.ImageUpload
		if err := noQueryAndBody(r, &in); err != nil {
			return err
		}
		id, err := s.ops.UploadImage(r.Context(), user, in.Data)
		if err != nil {
			return err
		}
		return ok(w, r, webwire.ImageRef{ID: id})
	})
}

func (s *server) getImage() http.Handler {
	return s.user(func(w http.ResponseWriter, r *http.Request, user uuid.UUID) error {
		id, err := idAndNoQuery(r)
		if err != nil {
			return err
		}
		mediaType, data, err := s.ops.GetImage(r.Context(), user, id)
		if err != nil {
			return err
		}
		w.Header().Set("Content-Type", mediaType)
		w.Header().Set("Content-Length", strconv.Itoa(len(data)))
		if r.Method != http.MethodHead {
			if _, err := w.Write(data); err != nil {
				// The status has already gone out. A second response would corrupt the image.
				slog.DebugContext(r.Context(), "api: sending an image was interrupted")
			}
		}
		return nil
	})
}
