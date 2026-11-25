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
			if p.Image == nil || p.Image.Base64Data == nil || p.Image.URL != nil || p.Image.FileID != nil {
				return nil, errors.New("仅支持本地图像输入")
			}
			switch p.Image.MIMEType {
			case "image/jpeg", "image/png", "image/webp":
			default:
				return nil, errors.New("仅支持 JPEG、PNG 或 WebP 图像输入")
			}
			data := *p.Image.Base64Data
			if len(data) == 0 || len(data) > 6<<20 {
				return nil, errors.New("图像数据大小无效")
			}
			if _, err := base64.StdEncoding.DecodeString(data); err != nil {
				return nil, errors.New("图像数据格式无效")
			}
			url := "data:" + p.Image.MIMEType + ";base64," + data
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

// multimodalTextBudget subtracts raw base64 image data bytes from serialized JSON
// size and charges a bounded visual token proxy per image so local image inputs
// do not spuriously trip text context window guards.
func multimodalTextBudget(payloadLen int, msgs []*schema.Message) int {
	var rawImageBytes, imageCount int
	for _, m := range msgs {
		if m == nil {
			continue
		}
		for _, p := range m.UserInputMultiContent {
			if p.Type == schema.ChatMessagePartTypeImageURL && p.Image != nil && p.Image.Base64Data != nil {
				rawImageBytes += len(*p.Image.Base64Data)
				imageCount++
			}
		}
	}
	adjusted := payloadLen - rawImageBytes + imageCount*1024
	if adjusted < 0 {
		return 0
	}
	return adjusted
}
