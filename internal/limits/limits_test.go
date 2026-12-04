package limits

import "testing"

func TestDefaultsAndHelpers(t *testing.T) {
	d := Default()
	if err := d.Validate(); err != nil {
		t.Fatalf("Default() should be valid: %v", err)
	}
	if d.ChatInputFileMaxBytes != 128*MiB ||
		d.ChatMessageMaxTotalBytes != 512*MiB ||
		d.ChatInputFileMaxCount != 20 ||
		d.ChatInputImageMaxBytes != 16*MiB ||
		d.ChatInputImageMaxCount != 10 ||
		d.WorkspaceFileMaxBytes != 2*GiB ||
		d.BotAttachmentMaxBytes != 256*MiB ||
		d.BotTurnAttachmentTotalBytes != 512*MiB ||
		d.BotAttachmentMaxCount != 10 ||
		d.BrowserDownloadAttachmentMaxBytes != 256*MiB ||
		d.WorkspaceTextEditorMaxBytes != 4*MiB ||
		d.BotTextAttachmentMaxBytes != 1*MiB ||
		d.HostReadMaxBytes != 128*KiB ||
		d.HostWriteMaxBytes != 4*MiB ||
		d.HostEditMaxBytes != 32*MiB ||
		d.WorkspacePatchMaxBytes != 1*MiB ||
		d.SkillMaxBytes != 1*MiB ||
		d.AttachmentTextPreviewBytes != 32*KiB ||
		d.AttachmentTextPreviewTotalBytes != 128*KiB ||
		d.ModelImageBase64MaxBytes != 24*MiB ||
		d.ImageResampleMaxDimension != 4096 ||
		d.StandardJSONMaxBytes != 128*KiB ||
		d.ChatJSONMaxBytes != 4*MiB {
		t.Fatalf("unexpected Default() limits: %+v", d)
	}
	if got := FormatBytes(d.WorkspaceFileMaxBytes); got != "2 GiB" {
		t.Fatalf("FormatBytes(2 GiB) = %q", got)
	}
	if got := FormatBytes(d.AttachmentTextPreviewBytes); got != "32 KiB" {
		t.Fatalf("FormatBytes(32 KiB) = %q", got)
	}
	if d.GatedToolArgMaxBytes("host_write") <= d.HostWriteMaxBytes {
		t.Fatalf("host_write tool arg budget too small: %d", d.GatedToolArgMaxBytes("host_write"))
	}
	if d.GatedToolArgMaxBytes("host_edit") <= d.HostEditMaxBytes {
		t.Fatalf("host_edit tool arg budget too small: %d", d.GatedToolArgMaxBytes("host_edit"))
	}
	if d.GatedToolArgMaxBytes("attach_text_file") <= d.BotTextAttachmentMaxBytes {
		t.Fatalf("attach_text_file tool arg budget too small: %d", d.GatedToolArgMaxBytes("attach_text_file"))
	}
}

func TestResolveOverridesAndResourceAware(t *testing.T) {
	fileMax := int64(64 * MiB)
	msgTotal := int64(256 * MiB)
	aware := true
	resolved, err := Resolve(&Overrides{
		ResourceAware:            &aware,
		ChatInputFileMaxBytes:    &fileMax,
		ChatMessageMaxTotalBytes: &msgTotal,
	}, uint64(1*GiB))
	if err != nil {
		t.Fatalf("Resolve failed: %v", err)
	}
	if resolved.ChatInputFileMaxBytes != fileMax || resolved.ChatMessageMaxTotalBytes != msgTotal {
		t.Fatalf("overrides did not apply: %+v", resolved)
	}
	if resolved.HostEditMaxBytes >= Default().HostEditMaxBytes {
		t.Fatalf("expected constrained host memory scaling for 1 GiB host, got %d", resolved.HostEditMaxBytes)
	}

	bad := int64(0)
	if _, err := Resolve(&Overrides{ChatInputFileMaxBytes: &bad}, uint64(2*GiB)); err == nil {
		t.Fatal("expected error for zero limit override")
	}
	tooSmallTotal := int64(8 * MiB)
	if _, err := Resolve(&Overrides{ChatMessageMaxTotalBytes: &tooSmallTotal}, uint64(2*GiB)); err == nil {
		t.Fatal("expected error when chat_message_max_total_bytes < chat_input_file_max_bytes")
	}
}
