package planner

import (
	"bytes"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
)

const (
	// MaxAttachmentBytes is the size limit for one image attachment.
	MaxAttachmentBytes = 8 << 20
	maxAttachmentsTask = 6
)

// Attachment is the metadata of a file attached to a task or an assistant
// message. Data is only used on input (a data: URL); it is never stored in
// the database or returned by the API.
type Attachment struct {
	ID        string    `json:"id"`
	Name      string    `json:"name"`
	MIME      string    `json:"mime"`
	Size      int64     `json:"size"`
	Data      string    `json:"data,omitempty"`
	CreatedAt time.Time `json:"created_at"`
}

// SaveAttachment writes an image under <data>/attachments and records its
// metadata. The caller validates size and MIME.
func (s *Store) SaveAttachment(ctx context.Context, name, mime string, data []byte) (Attachment, error) {
	if len(data) == 0 {
		return Attachment{}, errors.New("adjunto vacío")
	}
	if len(data) > MaxAttachmentBytes {
		return Attachment{}, fmt.Errorf("el adjunto supera %d MB", MaxAttachmentBytes>>20)
	}
	name = strings.TrimSpace(name)
	if name == "" {
		name = "imagen"
	}
	if err := os.MkdirAll(s.attachDir, 0o700); err != nil {
		return Attachment{}, err
	}
	id := newID()
	path := filepath.Join(s.attachDir, id)
	if err := os.WriteFile(path, data, 0o600); err != nil {
		return Attachment{}, err
	}
	now := time.Now().UTC()
	a := Attachment{ID: id, Name: name, MIME: mime, Size: int64(len(data)), CreatedAt: now}
	_, err := s.db.ExecContext(ctx, `INSERT INTO attachments(id,name,mime,size,created_at) VALUES(?,?,?,?,?)`,
		a.ID, a.Name, a.MIME, a.Size, stamp(now))
	if err != nil {
		_ = os.Remove(path)
		return Attachment{}, err
	}
	return a, nil
}

// Attachment returns one attachment's metadata and its file path.
func (s *Store) Attachment(ctx context.Context, id string) (Attachment, string, error) {
	var a Attachment
	var created string
	err := s.db.QueryRowContext(ctx, `SELECT id,name,mime,size,created_at FROM attachments WHERE id=?`, id).
		Scan(&a.ID, &a.Name, &a.MIME, &a.Size, &created)
	if errors.Is(err, sql.ErrNoRows) {
		return a, "", ErrNotFound
	}
	if err != nil {
		return a, "", err
	}
	a.CreatedAt = parseStamp(created)
	return a, filepath.Join(s.attachDir, a.ID), nil
}

// ReplaceTaskAttachments links the attachments a task keeps and removes the
// old links and files it no longer uses. Attachment IDs must exist.
func (s *Store) ReplaceTaskAttachments(ctx context.Context, taskID string, ids []string) error {
	old, err := s.TaskAttachmentIDs(ctx, taskID)
	if err != nil {
		return err
	}
	keep := map[string]bool{}
	for _, id := range ids {
		keep[id] = true
	}
	var remove []string
	for _, id := range old {
		if !keep[id] {
			remove = append(remove, id)
		}
	}
	if _, err := s.db.ExecContext(ctx, `DELETE FROM task_attachments WHERE task_id=?`, taskID); err != nil {
		return err
	}
	for i, id := range ids {
		if _, err := s.db.ExecContext(ctx, `INSERT INTO task_attachments(task_id,attachment_id,position) VALUES(?,?,?)`, taskID, id, i); err != nil {
			return err
		}
	}
	return s.DeleteAttachments(ctx, remove)
}

// TaskAttachmentIDs returns the attachments linked to a task.
func (s *Store) TaskAttachmentIDs(ctx context.Context, taskID string) ([]string, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT attachment_id FROM task_attachments WHERE task_id=? ORDER BY position`, taskID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var ids []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}

// TaskAttachments returns the attachment metadata of tasks, keyed by task ID.
func (s *Store) TaskAttachments(ctx context.Context, taskIDs []string) (map[string][]Attachment, error) {
	out := map[string][]Attachment{}
	if len(taskIDs) == 0 {
		return out, nil
	}
	placeholders := strings.TrimSuffix(strings.Repeat("?,", len(taskIDs)), ",")
	args := make([]any, len(taskIDs))
	for i, id := range taskIDs {
		args[i] = id
	}
	rows, err := s.db.QueryContext(ctx, `SELECT ta.task_id,a.id,a.name,a.mime,a.size,a.created_at
		FROM task_attachments ta JOIN attachments a ON a.id=ta.attachment_id
		WHERE ta.task_id IN (`+placeholders+`) ORDER BY ta.position`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var taskID string
		var a Attachment
		var created string
		if err := rows.Scan(&taskID, &a.ID, &a.Name, &a.MIME, &a.Size, &created); err != nil {
			return nil, err
		}
		a.CreatedAt = parseStamp(created)
		out[taskID] = append(out[taskID], a)
	}
	return out, rows.Err()
}

// LinkMessageAttachments links images to one assistant/run message.
func (s *Store) LinkMessageAttachments(ctx context.Context, messageID string, attachments []Attachment) error {
	for i, a := range attachments {
		if _, err := s.db.ExecContext(ctx, `INSERT OR IGNORE INTO assistant_attachments(message_id,attachment_id,position) VALUES(?,?,?)`, messageID, a.ID, i); err != nil {
			return err
		}
	}
	return nil
}

// MessageAttachments returns attachment metadata keyed by message ID.
func (s *Store) MessageAttachments(ctx context.Context, messageIDs []string) (map[string][]Attachment, error) {
	out := map[string][]Attachment{}
	if len(messageIDs) == 0 {
		return out, nil
	}
	placeholders := strings.TrimSuffix(strings.Repeat("?,", len(messageIDs)), ",")
	args := make([]any, len(messageIDs))
	for i, id := range messageIDs {
		args[i] = id
	}
	rows, err := s.db.QueryContext(ctx, `SELECT ma.message_id,a.id,a.name,a.mime,a.size,a.created_at
		FROM assistant_attachments ma JOIN attachments a ON a.id=ma.attachment_id
		WHERE ma.message_id IN (`+placeholders+`) ORDER BY ma.position`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var messageID string
		var a Attachment
		var created string
		if err := rows.Scan(&messageID, &a.ID, &a.Name, &a.MIME, &a.Size, &created); err != nil {
			return nil, err
		}
		a.CreatedAt = parseStamp(created)
		out[messageID] = append(out[messageID], a)
	}
	return out, rows.Err()
}

// DeleteAttachments removes metadata and files for the given IDs.
func (s *Store) DeleteAttachments(ctx context.Context, ids []string) error {
	for _, id := range ids {
		_ = os.Remove(filepath.Join(s.attachDir, id))
		if _, err := s.db.ExecContext(ctx, `DELETE FROM attachments WHERE id=?`, id); err != nil {
			return err
		}
	}
	return nil
}

// DeleteTaskAttachments removes links and files for a task.
func (s *Store) DeleteTaskAttachments(ctx context.Context, taskID string) error {
	ids, err := s.TaskAttachmentIDs(ctx, taskID)
	if err != nil {
		return err
	}
	if _, err := s.db.ExecContext(ctx, `DELETE FROM task_attachments WHERE task_id=?`, taskID); err != nil {
		return err
	}
	return s.DeleteAttachments(ctx, ids)
}

// DeleteMessageAttachments removes links and files for messages.
func (s *Store) DeleteMessageAttachments(ctx context.Context, messageIDs []string) error {
	if len(messageIDs) == 0 {
		return nil
	}
	placeholders := strings.TrimSuffix(strings.Repeat("?,", len(messageIDs)), ",")
	args := make([]any, len(messageIDs))
	for i, id := range messageIDs {
		args[i] = id
	}
	rows, err := s.db.QueryContext(ctx, `SELECT DISTINCT attachment_id FROM assistant_attachments WHERE message_id IN (`+placeholders+`)`, args...)
	if err != nil {
		return err
	}
	defer rows.Close()
	var ids []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return err
		}
		ids = append(ids, id)
	}
	if _, err := s.db.ExecContext(ctx, `DELETE FROM assistant_attachments WHERE message_id IN (`+placeholders+`)`, args...); err != nil {
		return err
	}
	return s.DeleteAttachments(ctx, ids)
}

// validateImageAttachment validates the input a client sent, including the
// declared MIME and the file signature (magic bytes). A corrupt or disguised
// file must be rejected before it can be attached or used in a destructive
// resend/undo operation.
func ValidateImageAttachment(name, mime string, data []byte) error {
	if len(data) > MaxAttachmentBytes {
		return fmt.Errorf("cada imagen puede pesar hasta %d MB", MaxAttachmentBytes>>20)
	}
	if len(data) == 0 {
		return errors.New("la imagen está vacía")
	}
	declared := strings.ToLower(strings.TrimSpace(mime))
	if semi := strings.IndexByte(declared, ';'); semi >= 0 {
		declared = strings.TrimSpace(declared[:semi])
	}
	if declared == "image/jpg" {
		declared = "image/jpeg"
	}
	if !strings.HasPrefix(declared, "image/") {
		return fmt.Errorf("solo se aceptan imágenes (image/*)")
	}
	if strings.TrimSpace(name) == "" {
		return errors.New("la imagen necesita un nombre")
	}
	detected := detectImageMIME(data)
	if detected == "" {
		return fmt.Errorf("el contenido de %q no es una imagen válida", name)
	}
	if detected != declared {
		return fmt.Errorf("el contenido de %q no coincide con el tipo declarado (%s)", name, declared)
	}
	return nil
}

func detectImageMIME(data []byte) string {
	switch {
	case bytes.HasPrefix(data, []byte("\x89PNG\r\n\x1a\n")):
		return "image/png"
	case len(data) >= 3 && data[0] == 0xFF && data[1] == 0xD8 && data[2] == 0xFF:
		return "image/jpeg"
	case bytes.HasPrefix(data, []byte("GIF87a")) || bytes.HasPrefix(data, []byte("GIF89a")):
		return "image/gif"
	case len(data) >= 12 && bytes.HasPrefix(data, []byte("RIFF")) && bytes.Equal(data[8:12], []byte("WEBP")):
		return "image/webp"
	case bytes.HasPrefix(data, []byte("BM")):
		return "image/bmp"
	case bytes.HasPrefix(data, []byte("II*\x00")) || bytes.HasPrefix(data, []byte("MM\x00*")):
		return "image/tiff"
	case bytes.HasPrefix(data, []byte("\x00\x00\x01\x00")):
		return "image/x-icon"
	case len(data) >= 12 && bytes.Equal(data[4:8], []byte("ftyp")):
		brand := string(data[8:12])
		if brand == "avif" || brand == "avis" {
			return "image/avif"
		}
		if brand == "heic" || brand == "heix" || brand == "mif1" || brand == "msf1" {
			return "image/heic"
		}
	case bytes.Contains(bytes.ToLower(data[:min(len(data), 4096)]), []byte("<svg")):
		return "image/svg+xml"
	}
	return ""
}

// MaxTaskAttachments is the number of images a task may carry.
func MaxTaskAttachments() int { return maxAttachmentsTask }

func (s *Store) attachTasks(ctx context.Context, tasks []Task) error {
	ids := make([]string, 0, len(tasks))
	for _, t := range tasks {
		ids = append(ids, t.ID)
	}
	byTask, err := s.TaskAttachments(ctx, ids)
	if err != nil {
		return err
	}
	for i := range tasks {
		tasks[i].Attachments = byTask[tasks[i].ID]
	}
	return nil
}

func (s *Store) attachMessages(ctx context.Context, messages []AssistantMessage) error {
	ids := make([]string, 0, len(messages))
	for _, m := range messages {
		ids = append(ids, m.ID)
	}
	byMessage, err := s.MessageAttachments(ctx, ids)
	if err != nil {
		return err
	}
	for i := range messages {
		messages[i].Attachments = byMessage[messages[i].ID]
	}
	return nil
}

// AttachmentPath is the file path of an attachment ID.
func (s *Store) AttachmentPath(id string) string { return filepath.Join(s.attachDir, id) }
