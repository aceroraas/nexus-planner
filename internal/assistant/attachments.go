package assistant

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"os"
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

// promptFilesFromMessage rebuilds and validates prompt attachments from the
// stored files. It must run BEFORE any destructive resend/undo operation so a
// missing or corrupt attachment aborts without touching the chat.
func (s *Service) promptFilesFromMessage(_ context.Context, msg planner.AssistantMessage) ([]opencode.PromptFile, error) {
	files := make([]opencode.PromptFile, 0, len(msg.Attachments))
	for _, att := range msg.Attachments {
		if strings.TrimSpace(att.ID) == "" {
			return nil, fmt.Errorf("adjunto corrupto: %q sin identificador", att.Name)
		}
		data, err := os.ReadFile(s.store.AttachmentPath(att.ID))
		if err != nil {
			return nil, fmt.Errorf("no se pudo recuperar la imagen %q: %w", att.Name, err)
		}
		mime := strings.TrimSpace(att.MIME)
		if mime == "" {
			return nil, fmt.Errorf("adjunto corrupto: %q sin tipo MIME", att.Name)
		}
		if err := planner.ValidateImageAttachment(att.Name, mime, data); err != nil {
			return nil, fmt.Errorf("adjunto corrupto %q: %w", att.Name, err)
		}
		if att.Size > 0 && att.Size != int64(len(data)) {
			return nil, fmt.Errorf("adjunto corrupto %q: tamaño declarado %d, real %d", att.Name, att.Size, len(data))
		}
		uri := "data:" + mime + ";base64," + base64.StdEncoding.EncodeToString(data)
		files = append(files, opencode.PromptFile{URI: uri, Name: att.Name})
	}
	return files, nil
}

// deleteAttachmentFiles removes the physical files of discarded attachments
// after the DB transaction and opencode revert have both succeeded.
func (s *Service) deleteAttachmentFiles(ids []string) {
	for _, id := range ids {
		if strings.TrimSpace(id) == "" {
			continue
		}
		_ = os.Remove(s.store.AttachmentPath(id))
	}
}
