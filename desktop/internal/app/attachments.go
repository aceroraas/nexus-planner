package app

import (
	"encoding/base64"
	"fmt"
	"mime"
	"os"
	"path/filepath"
	"strings"

	"nexus/desktop/internal/nexusapi"
)

const maxAttachmentBytes = 8 << 20

func readImageAttachment(path string) (nexusapi.Attachment, error) {
	info, err := os.Stat(path)
	if err != nil {
		return nexusapi.Attachment{}, err
	}
	if info.Size() > maxAttachmentBytes {
		return nexusapi.Attachment{}, fmt.Errorf("cada imagen puede pesar hasta %d MB", maxAttachmentBytes>>20)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return nexusapi.Attachment{}, err
	}
	mimeType := mime.TypeByExtension(strings.ToLower(filepath.Ext(path)))
	if !strings.HasPrefix(mimeType, "image/") {
		return nexusapi.Attachment{}, fmt.Errorf("%s no es una imagen", filepath.Base(path))
	}
	return nexusapi.Attachment{
		Name: filepath.Base(path),
		MIME: mimeType,
		Size: int64(len(data)),
		Data: "data:" + mimeType + ";base64," + base64.StdEncoding.EncodeToString(data),
	}, nil
}

func promptFiles(atts []nexusapi.Attachment) []nexusapi.PromptFile {
	out := make([]nexusapi.PromptFile, 0, len(atts))
	for _, a := range atts {
		if a.Data != "" {
			out = append(out, nexusapi.PromptFile{URI: a.Data, Name: a.Name})
		}
	}
	return out
}

func attachmentNames(atts []nexusapi.Attachment) string {
	names := make([]string, 0, len(atts))
	for _, a := range atts {
		names = append(names, a.Name)
	}
	return strings.Join(names, ", ")
}
