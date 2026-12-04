// Package limits centralizes capacity limits across backend subsystems and frontend API exposure.
package limits

import (
	"errors"
	"fmt"
	"strconv"
	"strings"
)

const (
	KiB int64 = 1024
	MiB int64 = 1024 * KiB
	GiB int64 = 1024 * MiB
)

// Limits defines the runtime capacity limits enforced across Botora.
// All fields are synchronized to the Web client through /api/session.
type Limits struct {
	// 文件与附件 (Files & Attachments)
	ChatInputFileMaxBytes             int64 `json:"chat_input_file_max_bytes"`
	ChatMessageMaxTotalBytes          int64 `json:"chat_message_max_total_bytes"`
	ChatInputFileMaxCount             int   `json:"chat_input_file_max_count"`
	ChatInputImageMaxBytes            int64 `json:"chat_input_image_max_bytes"`
	ChatInputImageMaxCount            int   `json:"chat_input_image_max_count"`
	WorkspaceFileMaxBytes             int64 `json:"workspace_file_max_bytes"`
	BotAttachmentMaxBytes             int64 `json:"bot_attachment_max_bytes"`
	BotTurnAttachmentTotalBytes       int64 `json:"bot_turn_attachment_total_bytes"`
	BotAttachmentMaxCount             int   `json:"bot_attachment_max_count"`
	BrowserDownloadAttachmentMaxBytes int64 `json:"browser_download_attachment_max_bytes"`
	BrowserRecordingMaxBytes          int64 `json:"browser_recording_max_bytes"`
	ScreenshotMaxBytes                int64 `json:"screenshot_max_bytes"`

	// 文件读写与编辑 (File Read/Write & Editing)
	WorkspaceTextEditorMaxBytes int64 `json:"workspace_text_editor_max_bytes"`
	WorkspaceToolReadMaxBytes   int64 `json:"workspace_tool_read_max_bytes"`
	BotTextAttachmentMaxBytes   int64 `json:"bot_text_attachment_max_bytes"`
	HostReadMaxBytes            int64 `json:"host_read_max_bytes"`
	HostWriteMaxBytes           int64 `json:"host_write_max_bytes"`
	HostEditMaxBytes            int64 `json:"host_edit_max_bytes"`
	HostGrepMaxFileBytes        int64 `json:"host_grep_max_file_bytes"`
	WorkspacePatchMaxBytes      int64 `json:"workspace_patch_max_bytes"`
	SkillMaxBytes               int64 `json:"skill_max_bytes"`

	// AI 与接口 (AI & API)
	AttachmentTextPreviewBytes      int64 `json:"attachment_text_preview_bytes"`
	AttachmentTextPreviewTotalBytes int64 `json:"attachment_text_preview_total_bytes"`
	ModelImageBase64MaxBytes        int64 `json:"model_image_base64_max_bytes"`
	ImageResampleMaxDimension       int   `json:"image_resample_max_dimension"`
	StandardJSONMaxBytes            int64 `json:"standard_json_max_bytes"`
	ChatJSONMaxBytes                int64 `json:"chat_json_max_bytes"`
}

// Overrides carries optional configuration overrides parsed from botora.json.
type Overrides struct {
	ResourceAware *bool `json:"resource_aware,omitempty"`

	ChatInputFileMaxBytes             *int64 `json:"chat_input_file_max_bytes,omitempty"`
	ChatMessageMaxTotalBytes          *int64 `json:"chat_message_max_total_bytes,omitempty"`
	ChatInputFileMaxCount             *int   `json:"chat_input_file_max_count,omitempty"`
	ChatInputImageMaxBytes            *int64 `json:"chat_input_image_max_bytes,omitempty"`
	ChatInputImageMaxCount            *int   `json:"chat_input_image_max_count,omitempty"`
	WorkspaceFileMaxBytes             *int64 `json:"workspace_file_max_bytes,omitempty"`
	BotAttachmentMaxBytes             *int64 `json:"bot_attachment_max_bytes,omitempty"`
	BotTurnAttachmentTotalBytes       *int64 `json:"bot_turn_attachment_total_bytes,omitempty"`
	BotAttachmentMaxCount             *int   `json:"bot_attachment_max_count,omitempty"`
	BrowserDownloadAttachmentMaxBytes *int64 `json:"browser_download_attachment_max_bytes,omitempty"`
	BrowserRecordingMaxBytes          *int64 `json:"browser_recording_max_bytes,omitempty"`
	ScreenshotMaxBytes                *int64 `json:"screenshot_max_bytes,omitempty"`

	WorkspaceTextEditorMaxBytes *int64 `json:"workspace_text_editor_max_bytes,omitempty"`
	WorkspaceToolReadMaxBytes   *int64 `json:"workspace_tool_read_max_bytes,omitempty"`
	BotTextAttachmentMaxBytes   *int64 `json:"bot_text_attachment_max_bytes,omitempty"`
	HostReadMaxBytes            *int64 `json:"host_read_max_bytes,omitempty"`
	HostWriteMaxBytes           *int64 `json:"host_write_max_bytes,omitempty"`
	HostEditMaxBytes            *int64 `json:"host_edit_max_bytes,omitempty"`
	HostGrepMaxFileBytes        *int64 `json:"host_grep_max_file_bytes,omitempty"`
	WorkspacePatchMaxBytes      *int64 `json:"workspace_patch_max_bytes,omitempty"`
	SkillMaxBytes               *int64 `json:"skill_max_bytes,omitempty"`

	AttachmentTextPreviewBytes      *int64 `json:"attachment_text_preview_bytes,omitempty"`
	AttachmentTextPreviewTotalBytes *int64 `json:"attachment_text_preview_total_bytes,omitempty"`
	ModelImageBase64MaxBytes        *int64 `json:"model_image_base64_max_bytes,omitempty"`
	ImageResampleMaxDimension       *int   `json:"image_resample_max_dimension,omitempty"`
	StandardJSONMaxBytes            *int64 `json:"standard_json_max_bytes,omitempty"`
	ChatJSONMaxBytes                *int64 `json:"chat_json_max_bytes,omitempty"`
}

// Default returns the standard business capacity limits.
// File transfers stream on disk so these defaults remain safe on 2-core 2 GiB hosts.
func Default() Limits {
	return Limits{
		ChatInputFileMaxBytes:             128 * MiB,
		ChatMessageMaxTotalBytes:          512 * MiB,
		ChatInputFileMaxCount:             20,
		ChatInputImageMaxBytes:            16 * MiB,
		ChatInputImageMaxCount:            10,
		WorkspaceFileMaxBytes:             2 * GiB,
		BotAttachmentMaxBytes:             256 * MiB,
		BotTurnAttachmentTotalBytes:       512 * MiB,
		BotAttachmentMaxCount:             10,
		BrowserDownloadAttachmentMaxBytes: 256 * MiB,
		BrowserRecordingMaxBytes:          256 * MiB,
		ScreenshotMaxBytes:                16 * MiB,

		WorkspaceTextEditorMaxBytes: 4 * MiB,
		WorkspaceToolReadMaxBytes:   128 * KiB,
		BotTextAttachmentMaxBytes:   1 * MiB,
		HostReadMaxBytes:            128 * KiB,
		HostWriteMaxBytes:           4 * MiB,
		HostEditMaxBytes:            32 * MiB,
		HostGrepMaxFileBytes:        4 * MiB,
		WorkspacePatchMaxBytes:      1 * MiB,
		SkillMaxBytes:               1 * MiB,

		AttachmentTextPreviewBytes:      32 * KiB,
		AttachmentTextPreviewTotalBytes: 128 * KiB,
		ModelImageBase64MaxBytes:        24 * MiB,
		ImageResampleMaxDimension:       4096,
		StandardJSONMaxBytes:            128 * KiB,
		ChatJSONMaxBytes:                4 * MiB,
	}
}

// ForHostMemory derives defaults adjusted for very constrained (< 2 GiB) or abundant (>= 8 GiB) host RAM.
// At typical 2-4 GiB (including 2c2G) targets, Default() is returned verbatim because large transfers stream via disk.
func ForHostMemory(totalBytes uint64) Limits {
	l := Default()
	if totalBytes == 0 {
		return l
	}
	if totalBytes < uint64(2*GiB) {
		l.HostEditMaxBytes = 8 * MiB
		l.HostWriteMaxBytes = 2 * MiB
		l.WorkspaceTextEditorMaxBytes = 2 * MiB
		l.ChatJSONMaxBytes = 2 * MiB
		l.ModelImageBase64MaxBytes = 12 * MiB
		l.ChatInputImageMaxBytes = 8 * MiB
		l.ChatInputFileMaxBytes = 64 * MiB
		l.ChatMessageMaxTotalBytes = 256 * MiB
		l.BotAttachmentMaxBytes = 128 * MiB
		l.BotTurnAttachmentTotalBytes = 256 * MiB
		l.BrowserDownloadAttachmentMaxBytes = 128 * MiB
		l.BrowserRecordingMaxBytes = 128 * MiB
		l.WorkspaceFileMaxBytes = 1 * GiB
		return l.Normalize()
	}
	if totalBytes >= uint64(8*GiB) {
		l.HostEditMaxBytes = 64 * MiB
		l.WorkspaceTextEditorMaxBytes = 8 * MiB
		l.ChatMessageMaxTotalBytes = 1 * GiB
		l.BotTurnAttachmentTotalBytes = 1 * GiB
		l.WorkspaceFileMaxBytes = 4 * GiB
		return l.Normalize()
	}
	return l
}

// Resolve starts from Default() (or ForHostMemory when ResourceAware is true) and applies overrides.
func Resolve(ov *Overrides, hostMemoryBytes uint64) (Limits, error) {
	l := Default()
	if ov != nil && ov.ResourceAware != nil && *ov.ResourceAware {
		l = ForHostMemory(hostMemoryBytes)
	}
	if ov == nil {
		return l, nil
	}
	applyInt64(&l.ChatInputFileMaxBytes, ov.ChatInputFileMaxBytes)
	applyInt64(&l.ChatMessageMaxTotalBytes, ov.ChatMessageMaxTotalBytes)
	applyInt(&l.ChatInputFileMaxCount, ov.ChatInputFileMaxCount)
	applyInt64(&l.ChatInputImageMaxBytes, ov.ChatInputImageMaxBytes)
	applyInt(&l.ChatInputImageMaxCount, ov.ChatInputImageMaxCount)
	applyInt64(&l.WorkspaceFileMaxBytes, ov.WorkspaceFileMaxBytes)
	applyInt64(&l.BotAttachmentMaxBytes, ov.BotAttachmentMaxBytes)
	applyInt64(&l.BotTurnAttachmentTotalBytes, ov.BotTurnAttachmentTotalBytes)
	applyInt(&l.BotAttachmentMaxCount, ov.BotAttachmentMaxCount)
	applyInt64(&l.BrowserDownloadAttachmentMaxBytes, ov.BrowserDownloadAttachmentMaxBytes)
	applyInt64(&l.BrowserRecordingMaxBytes, ov.BrowserRecordingMaxBytes)
	applyInt64(&l.ScreenshotMaxBytes, ov.ScreenshotMaxBytes)

	applyInt64(&l.WorkspaceTextEditorMaxBytes, ov.WorkspaceTextEditorMaxBytes)
	applyInt64(&l.WorkspaceToolReadMaxBytes, ov.WorkspaceToolReadMaxBytes)
	applyInt64(&l.BotTextAttachmentMaxBytes, ov.BotTextAttachmentMaxBytes)
	applyInt64(&l.HostReadMaxBytes, ov.HostReadMaxBytes)
	applyInt64(&l.HostWriteMaxBytes, ov.HostWriteMaxBytes)
	applyInt64(&l.HostEditMaxBytes, ov.HostEditMaxBytes)
	applyInt64(&l.HostGrepMaxFileBytes, ov.HostGrepMaxFileBytes)
	applyInt64(&l.WorkspacePatchMaxBytes, ov.WorkspacePatchMaxBytes)
	applyInt64(&l.SkillMaxBytes, ov.SkillMaxBytes)

	applyInt64(&l.AttachmentTextPreviewBytes, ov.AttachmentTextPreviewBytes)
	applyInt64(&l.AttachmentTextPreviewTotalBytes, ov.AttachmentTextPreviewTotalBytes)
	applyInt64(&l.ModelImageBase64MaxBytes, ov.ModelImageBase64MaxBytes)
	applyInt(&l.ImageResampleMaxDimension, ov.ImageResampleMaxDimension)
	applyInt64(&l.StandardJSONMaxBytes, ov.StandardJSONMaxBytes)
	applyInt64(&l.ChatJSONMaxBytes, ov.ChatJSONMaxBytes)

	if err := l.Validate(); err != nil {
		return Limits{}, err
	}
	return l.Normalize(), nil
}

func applyInt64(dst, src *int64) {
	if src != nil {
		*dst = *src
	}
}

func applyInt(dst, src *int) {
	if src != nil {
		*dst = *src
	}
}

// Validate checks that every configured limit is strictly positive and self-consistent.
func (l Limits) Validate() error {
	for _, item := range []struct {
		name string
		val  int64
	}{
		{"chat_input_file_max_bytes", l.ChatInputFileMaxBytes},
		{"chat_message_max_total_bytes", l.ChatMessageMaxTotalBytes},
		{"chat_input_file_max_count", int64(l.ChatInputFileMaxCount)},
		{"chat_input_image_max_bytes", l.ChatInputImageMaxBytes},
		{"chat_input_image_max_count", int64(l.ChatInputImageMaxCount)},
		{"workspace_file_max_bytes", l.WorkspaceFileMaxBytes},
		{"bot_attachment_max_bytes", l.BotAttachmentMaxBytes},
		{"bot_turn_attachment_total_bytes", l.BotTurnAttachmentTotalBytes},
		{"bot_attachment_max_count", int64(l.BotAttachmentMaxCount)},
		{"browser_download_attachment_max_bytes", l.BrowserDownloadAttachmentMaxBytes},
		{"browser_recording_max_bytes", l.BrowserRecordingMaxBytes},
		{"screenshot_max_bytes", l.ScreenshotMaxBytes},
		{"workspace_text_editor_max_bytes", l.WorkspaceTextEditorMaxBytes},
		{"workspace_tool_read_max_bytes", l.WorkspaceToolReadMaxBytes},
		{"bot_text_attachment_max_bytes", l.BotTextAttachmentMaxBytes},
		{"host_read_max_bytes", l.HostReadMaxBytes},
		{"host_write_max_bytes", l.HostWriteMaxBytes},
		{"host_edit_max_bytes", l.HostEditMaxBytes},
		{"host_grep_max_file_bytes", l.HostGrepMaxFileBytes},
		{"workspace_patch_max_bytes", l.WorkspacePatchMaxBytes},
		{"skill_max_bytes", l.SkillMaxBytes},
		{"attachment_text_preview_bytes", l.AttachmentTextPreviewBytes},
		{"attachment_text_preview_total_bytes", l.AttachmentTextPreviewTotalBytes},
		{"model_image_base64_max_bytes", l.ModelImageBase64MaxBytes},
		{"image_resample_max_dimension", int64(l.ImageResampleMaxDimension)},
		{"standard_json_max_bytes", l.StandardJSONMaxBytes},
		{"chat_json_max_bytes", l.ChatJSONMaxBytes},
	} {
		if item.val <= 0 {
			return fmt.Errorf("容量限制 %s 必须大于 0", item.name)
		}
	}
	if l.ChatMessageMaxTotalBytes < l.ChatInputFileMaxBytes || l.ChatMessageMaxTotalBytes < l.ChatInputImageMaxBytes {
		return errors.New("chat_message_max_total_bytes 不能小于单张图片或单个文件上限")
	}
	if l.BotTurnAttachmentTotalBytes < l.BotAttachmentMaxBytes {
		return errors.New("bot_turn_attachment_total_bytes 不能小于单个输出附件上限")
	}
	if l.AttachmentTextPreviewTotalBytes < l.AttachmentTextPreviewBytes {
		return errors.New("attachment_text_preview_total_bytes 不能小于单附件预览上限")
	}
	return nil
}

// Normalize fills missing zero-value fields from Default() and harmonizes coupled caps.
func (l Limits) Normalize() Limits {
	d := Default()
	fill64 := func(v, def int64) int64 {
		if v <= 0 {
			return def
		}
		return v
	}
	fillInt := func(v, def int) int {
		if v <= 0 {
			return def
		}
		return v
	}
	l.ChatInputFileMaxBytes = fill64(l.ChatInputFileMaxBytes, d.ChatInputFileMaxBytes)
	l.ChatMessageMaxTotalBytes = fill64(l.ChatMessageMaxTotalBytes, d.ChatMessageMaxTotalBytes)
	l.ChatInputFileMaxCount = fillInt(l.ChatInputFileMaxCount, d.ChatInputFileMaxCount)
	l.ChatInputImageMaxBytes = fill64(l.ChatInputImageMaxBytes, d.ChatInputImageMaxBytes)
	l.ChatInputImageMaxCount = fillInt(l.ChatInputImageMaxCount, d.ChatInputImageMaxCount)
	l.WorkspaceFileMaxBytes = fill64(l.WorkspaceFileMaxBytes, d.WorkspaceFileMaxBytes)
	l.BotAttachmentMaxBytes = fill64(l.BotAttachmentMaxBytes, d.BotAttachmentMaxBytes)
	l.BotTurnAttachmentTotalBytes = fill64(l.BotTurnAttachmentTotalBytes, d.BotTurnAttachmentTotalBytes)
	l.BotAttachmentMaxCount = fillInt(l.BotAttachmentMaxCount, d.BotAttachmentMaxCount)
	l.BrowserDownloadAttachmentMaxBytes = fill64(l.BrowserDownloadAttachmentMaxBytes, d.BrowserDownloadAttachmentMaxBytes)
	l.BrowserRecordingMaxBytes = fill64(l.BrowserRecordingMaxBytes, d.BrowserRecordingMaxBytes)
	l.ScreenshotMaxBytes = fill64(l.ScreenshotMaxBytes, d.ScreenshotMaxBytes)

	l.WorkspaceTextEditorMaxBytes = fill64(l.WorkspaceTextEditorMaxBytes, d.WorkspaceTextEditorMaxBytes)
	l.WorkspaceToolReadMaxBytes = fill64(l.WorkspaceToolReadMaxBytes, d.WorkspaceToolReadMaxBytes)
	l.BotTextAttachmentMaxBytes = fill64(l.BotTextAttachmentMaxBytes, d.BotTextAttachmentMaxBytes)
	l.HostReadMaxBytes = fill64(l.HostReadMaxBytes, d.HostReadMaxBytes)
	l.HostWriteMaxBytes = fill64(l.HostWriteMaxBytes, d.HostWriteMaxBytes)
	l.HostEditMaxBytes = fill64(l.HostEditMaxBytes, d.HostEditMaxBytes)
	l.HostGrepMaxFileBytes = fill64(l.HostGrepMaxFileBytes, d.HostGrepMaxFileBytes)
	l.WorkspacePatchMaxBytes = fill64(l.WorkspacePatchMaxBytes, d.WorkspacePatchMaxBytes)
	l.SkillMaxBytes = fill64(l.SkillMaxBytes, d.SkillMaxBytes)

	l.AttachmentTextPreviewBytes = fill64(l.AttachmentTextPreviewBytes, d.AttachmentTextPreviewBytes)
	l.AttachmentTextPreviewTotalBytes = fill64(l.AttachmentTextPreviewTotalBytes, d.AttachmentTextPreviewTotalBytes)
	l.ModelImageBase64MaxBytes = fill64(l.ModelImageBase64MaxBytes, d.ModelImageBase64MaxBytes)
	l.ImageResampleMaxDimension = fillInt(l.ImageResampleMaxDimension, d.ImageResampleMaxDimension)
	l.StandardJSONMaxBytes = fill64(l.StandardJSONMaxBytes, d.StandardJSONMaxBytes)
	l.ChatJSONMaxBytes = fill64(l.ChatJSONMaxBytes, d.ChatJSONMaxBytes)

	if l.ChatMessageMaxTotalBytes < l.ChatInputFileMaxBytes {
		l.ChatMessageMaxTotalBytes = l.ChatInputFileMaxBytes
	}
	if l.ChatMessageMaxTotalBytes < l.ChatInputImageMaxBytes {
		l.ChatMessageMaxTotalBytes = l.ChatInputImageMaxBytes
	}
	if l.BotTurnAttachmentTotalBytes < l.BotAttachmentMaxBytes {
		l.BotTurnAttachmentTotalBytes = l.BotAttachmentMaxBytes
	}
	if l.AttachmentTextPreviewTotalBytes < l.AttachmentTextPreviewBytes {
		l.AttachmentTextPreviewTotalBytes = l.AttachmentTextPreviewBytes
	}
	return l
}

// WorkspaceEditorJSONMaxBytes returns the HTTP JSON body ceiling for saving workspace text copies.
func (l Limits) WorkspaceEditorJSONMaxBytes() int64 {
	return max(l.StandardJSONMaxBytes, l.WorkspaceTextEditorMaxBytes*2+256*KiB)
}

// SkillJSONMaxBytes returns the HTTP JSON body ceiling for skill create/update/draft requests.
func (l Limits) SkillJSONMaxBytes() int64 {
	return max(l.StandardJSONMaxBytes, l.SkillMaxBytes*2+512*KiB)
}

// GatedToolArgMaxBytes returns the maximum raw JSON argument size allowed for a gated assistant tool.
func (l Limits) GatedToolArgMaxBytes(toolName string) int64 {
	switch toolName {
	case "host_edit":
		return max(512*KiB, l.HostEditMaxBytes*2+256*KiB)
	case "host_write":
		return max(512*KiB, l.HostWriteMaxBytes*2+256*KiB)
	case "attach_text_file":
		return max(512*KiB, l.BotTextAttachmentMaxBytes*2+128*KiB)
	case "workspace_write_file", "workspace_patch", "workspace_apply_patch", "patch_workspace_file":
		return max(512*KiB, l.WorkspacePatchMaxBytes*2+128*KiB)
	default:
		return max(512*KiB, l.StandardJSONMaxBytes*4)
	}
}

// FormatBytes renders n in concise IEC units (B, KiB, MiB, GiB) consistent across UI and errors.
func FormatBytes(n int64) string {
	if n <= 0 {
		return "0 B"
	}
	type unit struct {
		size int64
		name string
	}
	for _, u := range []unit{{GiB, "GiB"}, {MiB, "MiB"}, {KiB, "KiB"}} {
		if n >= u.size {
			if n%u.size == 0 {
				return fmt.Sprintf("%d %s", n/u.size, u.name)
			}
			val := strconv.FormatFloat(float64(n)/float64(u.size), 'f', 1, 64)
			val = strings.TrimSuffix(val, ".0")
			return val + " " + u.name
		}
	}
	return fmt.Sprintf("%d B", n)
}
