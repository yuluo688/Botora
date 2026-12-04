package provider

import (
	"encoding/base64"
	"errors"
	"strings"

	"botora/internal/limits"
	"github.com/cloudwego/eino/schema"
)

func effectiveMaxImageBase64Bytes(configured int64) int64 {
	if configured > 0 {
		return configured
	}
	return limits.Default().ModelImageBase64MaxBytes
}

func validateImagePart(p schema.MessageInputPart, maxBase64Bytes int64) (string, error) {
	if p.Image == nil || p.Image.Base64Data == nil || p.Image.URL != nil || p.Image.FileID != nil {
		return "", errors.New("仅支持本地图像输入")
	}
	switch p.Image.MIMEType {
	case "image/jpeg", "image/png", "image/webp":
	default:
		return "", errors.New("仅支持 JPEG、PNG 或 WebP 图像输入")
	}
	data := *p.Image.Base64Data
	maxBytes := effectiveMaxImageBase64Bytes(maxBase64Bytes)
	if len(data) == 0 || int64(len(data)) > maxBytes {
		return "", errors.New("图像数据大小无效")
	}
	if _, err := base64.StdEncoding.DecodeString(data); err != nil {
		return "", errors.New("图像数据格式无效")
	}
	return data, nil
}

// validateMessagesImages enforces image format and base64 payload ceilings across all protocols.
func validateMessagesImages(msgs []*schema.Message, maxBase64Bytes int64) error {
	for _, m := range msgs {
		if m == nil || len(m.UserInputMultiContent) == 0 {
			continue
		}
		if m.Role != schema.User {
			return errors.New("只有用户消息支持图像输入")
		}
		if strings.TrimSpace(m.Content) != "" {
			return errors.New("图像消息格式无效")
		}
		for _, p := range m.UserInputMultiContent {
			switch p.Type {
			case schema.ChatMessagePartTypeText:
			case schema.ChatMessagePartTypeImageURL:
				if _, err := validateImagePart(p, maxBase64Bytes); err != nil {
					return err
				}
			default:
				return errors.New("不支持的多模态输入")
			}
		}
	}
	return nil
}

// inputContent translates user-provided image parts to the provider's wire format.
// Image data is sent only in requests explicitly containing a multimodal message.
func inputContent(m *schema.Message, responses bool, maxBase64Bytes ...int64) (any, error) {
	if len(m.UserInputMultiContent) == 0 {
		return m.Content, nil
	}
	if m.Role != schema.User {
		return nil, errors.New("只有用户消息支持图像输入")
	}
	var limitBytes int64
	if len(maxBase64Bytes) > 0 {
		limitBytes = maxBase64Bytes[0]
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
			data, err := validateImagePart(p, limitBytes)
			if err != nil {
				return nil, err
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
