package store

import (
	"bytes"
	"context"
	"image"
	"image/jpeg"
	"testing"
)

func TestWorkspaceAndHostScreenshotPersistAcrossRestart(t *testing.T) {
	dir := t.TempDir()
	s, err := openWithTestBot(dir)
	if err != nil {
		t.Fatal(err)
	}
	legacy := shotJPEG(t, 520, 760)
	legacyKey, err := s.writeMediaBytes(legacy, s.limits.ScreenshotMaxBytes)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.Exec(`INSERT INTO tasks(id,bot_id,client_request_id,goal,state,version,run_id,message,created_at,updated_at) VALUES('shot','b1','shot','legacy','succeeded',1,'','','','');
 INSERT INTO public_screenshots(task_id,source_url,size_bytes,storage_key,width,height) VALUES('shot','https://example.org/',?,?,520,760)`, len(legacy), legacyKey); err != nil {
		t.Fatal(err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	s, err = Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	info, err := s.ScreenshotInfo("shot")
	if err != nil || info == nil || info.Width != 520 || info.Height != 760 || info.URL != "https://example.org/" {
		t.Fatal("screenshot metadata was not preserved", info, err)
	}
	if actual, err := s.ScreenshotJPEG("b1", "shot"); err != nil || !bytes.Equal(legacy, actual) {
		t.Fatal("reopening changed screenshot bytes", err)
	}
	tx, err := s.db.BeginTx(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	if _, err := tx.Exec(`DELETE FROM public_screenshots WHERE task_id='shot'`); err != nil {
		t.Fatal(err)
	}
	shot := PublicScreenshot{ScreenshotInfo: ScreenshotInfo{URL: info.URL}, JPEG: legacy}
	if _, err := s.savePublicScreenshot(tx, "shot", shot); err != ErrConflict {
		t.Fatal("capture without Workspace or Host source must be rejected", err)
	}
	shot = PublicScreenshot{ScreenshotInfo: ScreenshotInfo{URL: "host://screen", Host: true}, JPEG: shotJPEG(t, 1440, 810)}
	if _, err := s.savePublicScreenshot(tx, "shot", shot); err != nil {
		t.Fatal(err)
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	if now, err := s.ScreenshotInfo("shot"); err != nil || now == nil || now.Width != 1440 || now.Height != 810 || !now.Host {
		t.Fatal("new viewport was not read from the JPEG", now, err)
	}
}

func TestWorkspaceScreenshotPersistsAsDistinctAttachment(t *testing.T) {
	s, err := openWithTestBot(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	task, err := s.SubmitChat("b1", "workspace-shot", "截图", "")
	if err != nil {
		t.Fatal(err)
	}
	running, err := s.Claim(t.Context(), "b1")
	if err != nil {
		t.Fatal(err)
	}
	shot := PublicScreenshot{ScreenshotInfo: ScreenshotInfo{URL: "https://example.org/login", Workspace: true}, JPEG: shotJPEG(t, 1440, 2200)}
	if _, err := s.FinishAssistant(task.ID, running.Version, "截图已附上", "", &shot); err != nil {
		t.Fatal(err)
	}
	info, err := s.ScreenshotInfo(task.ID)
	if err != nil || info == nil || !info.Workspace || info.Height != 2200 {
		t.Fatalf("workspace screenshot info: %+v %v", info, err)
	}
	thread, err := s.Conversation("b1", 0)
	if err != nil || len(thread.Turns) != 1 || thread.Turns[0].Screenshot == nil || !thread.Turns[0].Screenshot.Workspace || thread.Turns[0].Browse != "" {
		t.Fatalf("workspace screenshot confused with public receipt: %+v %v", thread, err)
	}
	if _, err := s.ScreenshotJPEG("b2", task.ID); err == nil {
		t.Fatal("cross-bot screenshot access allowed")
	}
}

func shotJPEG(t *testing.T, width, height int) []byte {
	t.Helper()
	var b bytes.Buffer
	if err := jpeg.Encode(&b, image.NewGray(image.Rect(0, 0, width, height)), nil); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}
