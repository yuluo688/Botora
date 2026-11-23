package provider

import (
	"encoding/base64"
	"errors"
	"strings"

	"github.com/cloudwego/eino/schema"
)

// inputContent translates user-provided image parts to the provider's wire format.
// Image data is sent only in requests explicitly containing a multimodal message.
func inputContent(m *schema.Message, responses bool) (any, error) {
	if len(m.UserInputMultiContent) == 0 {
		return m.Content, nil
	}
	if m.Role != schema.User {
		return nil, errors.New("只有用户消息支持图像输入")
	}
	parts := make([]any, 0, len(m.UserInputMultiContent))
	for _, p := range m.UserInputMultiContent {
		switch p.Type {
		case schema.ChatMessagePartTypeText:
			typ := "text"
			if responses {
				typ = "input_text"
			}
			parts = append(parts, map[string]any{"type": typ, "text": p.Text})
		case schema.ChatMessagePartTypeImageURL:
			if p.Image == nil || p.Image.Base64Data == nil || p.Image.URL != nil || p.Image.FileID != nil || p.Image.MIMEType != "image/jpeg" {
				return nil, errors.New("仅支持本地 JPEG 图像输入")
			}
			data := *p.Image.Base64Data
			if len(data) == 0 || len(data) > 600<<10 {
				return nil, errors.New("图像数据大小无效")
			}
			if _, err := base64.StdEncoding.DecodeString(data); err != nil {
				return nil, errors.New("图像数据格式无效")
			}
			url := "data:image/jpeg;base64," + data
			if responses {
				parts = append(parts, map[string]any{"type": "input_image", "image_url": url})
			} else {
				parts = append(parts, map[string]any{"type": "image_url", "image_url": map[string]string{"url": url}})
			}
		default:
			return nil, errors.New("不支持的多模态输入")
		}
	}
	if len(parts) == 0 || strings.TrimSpace(m.Content) != "" {
		return nil, errors.New("图像消息格式无效")
	}
	return parts, nil
}
