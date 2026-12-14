package assistant

import (
	"context"
	"encoding/base64"
	"errors"
	"strings"

	"nexus/internal/opencode"
	"nexus/internal/planner"
)

// savePromptAttachments stores the images a client attached to a user
// message. Prompt file URIs from secrets (file://) are not persisted.
func (s *Service) savePromptAttachments(ctx context.Context, messageID string, files []opencode.PromptFile) ([]planner.Attachment, error) {
	out := make([]planner.Attachment, 0, len(files))
	if len(files) > 6 {
		return out, errors.New("hasta 6 imágenes por mensaje")
	}
	for _, f := range files {
		if !strings.HasPrefix(f.URI, "data:") {
			continue
		}
		mime, data, err := decodeDataURL(f.URI)
		if err != nil {
			return out, err
		}
		if err := planner.ValidateImageAttachment(f.Name, mime, data); err != nil {
			return out, err
		}
		meta, err := s.store.SaveAttachment(ctx, f.Name, mime, data)
		if err != nil {
			return out, err
		}
		out = append(out, meta)
	}
	if len(out) > 0 {
		if err := s.store.LinkMessageAttachments(ctx, messageID, out); err != nil {
			return out, err
		}
	}
	return out, nil
}

func decodeDataURL(uri string) (string, []byte, error) {
	if !strings.HasPrefix(uri, "data:") {
		return "", nil, errors.New("adjunto inválido")
	}
	rest := strings.TrimPrefix(uri, "data:")
	parts := strings.SplitN(rest, ",", 2)
	if len(parts) != 2 || !strings.HasSuffix(parts[0], ";base64") {
		return "", nil, errors.New("adjunto inválido")
	}
	mime := strings.TrimSuffix(parts[0], ";base64")
	data, err := base64.StdEncoding.DecodeString(parts[1])
	if err != nil {
		return "", nil, errors.New("base64 inválido en el adjunto")
	}
	return mime, data, nil
}
