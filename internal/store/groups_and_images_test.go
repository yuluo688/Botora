package store

import (
	"bytes"
	"encoding/binary"
	"errors"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"testing"
)

func encodeSamplePNG(w, h int) []byte {
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	img.Set(0, 0, color.RGBA{R: 120, G: 200, B: 90, A: 255})
	var buf bytes.Buffer
	_ = png.Encode(&buf, img)
	return buf.Bytes()
}

func encodeSampleJPEG(w, h int) []byte {
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	img.Set(0, 0, color.RGBA{R: 50, G: 100, B: 200, A: 255})
	var buf bytes.Buffer
	_ = jpeg.Encode(&buf, img, &jpeg.Options{Quality: 85})
	return buf.Bytes()
}

func encodeSampleWebPVP8L(w, h int) []byte {
	// Minimal RIFF/WEBP VP8L header carrying width & height.
	b := make([]byte, 25)
	copy(b[0:4], "RIFF")
	binary.LittleEndian.PutUint32(b[4:8], 17)
	copy(b[8:12], "WEBP")
	copy(b[12:16], "VP8L")
	binary.LittleEndian.PutUint32(b[16:20], 5)
	b[20] = 0x2f
	bits := uint32((w-1)&0x3fff) | (uint32((h-1)&0x3fff) << 14)
	binary.LittleEndian.PutUint32(b[21:25], bits)
	return b
}

func TestUploadedImagesBindAtomicallyAndValidateFormat(t *testing.T) {
	db, err := openWithTestBot(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	if _, err := db.SaveUploadedImage("owner1", "bad.png", "image/png", []byte("<script>alert(1)</script>")); !errors.Is(err, ErrConflict) {
		t.Fatalf("spoofed PNG accepted: %v", err)
	}

	pngInfo, err := db.SaveUploadedImage("owner1", "shot.png", "image/png", encodeSamplePNG(12, 8))
	if err != nil || pngInfo.Width != 12 || pngInfo.Height != 8 || pngInfo.MIMEType != "image/png" {
		t.Fatalf("unexpected PNG info: %+v %v", pngInfo, err)
	}
	jpgInfo, err := db.SaveUploadedImage("owner1", "photo.jpg", "image/jpeg", encodeSampleJPEG(20, 15))
	if err != nil || jpgInfo.Width != 20 || jpgInfo.Height != 15 || jpgInfo.MIMEType != "image/jpeg" {
		t.Fatalf("unexpected JPEG info: %+v %v", jpgInfo, err)
	}
	webpInfo, err := db.SaveUploadedImage("owner1", "anim.webp", "image/webp", encodeSampleWebPVP8L(32, 24))
	if err != nil || webpInfo.Width != 32 || webpInfo.Height != 24 || webpInfo.MIMEType != "image/webp" {
		t.Fatalf("unexpected WebP info: %+v %v", webpInfo, err)
	}

	// Owner check on unbound staging image.
	if _, err := db.ChatImage(pngInfo.ID, "other-owner"); err == nil {
		t.Fatal("unbound image leaked to another owner")
	}

	// Bind PNG & JPEG to a 1-on-1 message; retry idempotently.
	task, err := db.SubmitMessageWithImages("b1", "owner1", "req-img-1", "", []string{pngInfo.ID, jpgInfo.ID}, true, "")
	if err != nil {
		t.Fatal(err)
	}
	retry, err := db.SubmitMessageWithImages("b1", "owner1", "req-img-1", "", []string{pngInfo.ID, jpgInfo.ID}, true, "")
	if err != nil || retry.ID != task.ID {
		t.Fatalf("idempotent retry failed: %+v %v", retry, err)
	}
	// Already bound image cannot be reused in another message.
	if _, err := db.SubmitMessageWithImages("b1", "owner1", "req-img-2", "reuse", []string{pngInfo.ID}, true, ""); !errors.Is(err, ErrConflict) {
		t.Fatalf("reused bound image: %v", err)
	}

	c, err := db.Conversation("b1", 0)
	if err != nil || len(c.Turns) != 1 || len(c.Turns[0].InputImages) != 2 {
		t.Fatalf("conversation did not include bound images: %+v %v", c, err)
	}
	bots, err := db.Bots()
	if err != nil || bots[0].Preview != "[图片]" {
		t.Fatalf("expected [图片] preview for image-only turn, got %+v %v", bots, err)
	}
}

func TestGroupMentionConsumesLongestNameAndUsesExplicitIDs(t *testing.T) {
	members := []Bot{{ID: "b1", Name: "研究"}, {ID: "b2", Name: "研究助手"}, {ID: "b3", Name: "Reviewer"}}
	got := parseMentionsFromText("@研究助手，随后 @Reviewer。 name@研究", members)
	if len(got) != 2 || got[0] != "b2" || got[1] != "b3" {
		t.Fatalf("wrong mention targets: %v", got)
	}
	got = mergeTargets([]string{"b1"}, "@研究助手", members)
	if len(got) != 1 || got[0] != "b1" {
		t.Fatalf("explicit targets were not authoritative: %v", got)
	}
}

func TestGroupChatRoundRobinMentionsStopAndContinue(t *testing.T) {
	db, err := openWithTestBot(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	b2, err := db.CreateBot("bot-2", "产品经理", "梳理需求")
	if err != nil {
		t.Fatal(err)
	}
	b3, err := db.CreateBot("bot-3", "架构师", "评估技术")
	if err != nil {
		t.Fatal(err)
	}
	g, err := db.CreateGroup("grp-1", "方案讨论群", "架构评审", "discuss", 2, []string{"b1", b2.ID, b3.ID})
	if err != nil || g.ID != "g1" || len(g.Members) != 3 {
		t.Fatalf("unexpected group: %+v %v", g, err)
	}

	// Mention single bot -> pinSingleBot=true; unless that bot @mentions another, run completes after 1 reply.
	run, _, _, err := db.SubmitGroupMessage(g.ID, "owner", "msg-1", "@产品经理 整理核心需求", nil, nil, true)
	if err != nil || run.State != "running" {
		t.Fatalf("submit failed: %+v %v", run, err)
	}
	t1, err := db.Claim(t.Context(), b2.ID)
	if err != nil {
		t.Fatal(err)
	}
	// Ensure private 1-on-1 conversation for b2 stays empty!
	priv, err := db.Conversation(b2.ID, 0)
	if err != nil || len(priv.Turns) != 0 {
		t.Fatalf("group task polluted private conversation: %+v %v", priv, err)
	}
	if _, err := db.FinishAssistant(t1.ID, t1.Version, "需求已整理好，@架构师 请评估", BrowseReceipt{}, "", "", nil); err != nil {
		t.Fatal(err)
	}
	if err := db.AdvanceGroupRun(t1.ID, false); err != nil {
		t.Fatal(err)
	}

	// Now b3 (架构师) should have a queued task triggered by @架构师!
	t2, err := db.Claim(t.Context(), b3.ID)
	if err != nil {
		t.Fatalf("expected b3 to be triggered by @mention: %v", err)
	}
	info, err := db.GroupTaskContext(t2, 32768)
	if err != nil || len(info.History) != 2 || info.History[1].SenderBotID != b2.ID {
		t.Fatalf("group context missing prior messages: %+v %v", info, err)
	}
	if _, err := db.FinishAssistant(t2.ID, t2.Version, "技术方案可行，讨论到此为止。", BrowseReceipt{}, "", "", nil); err != nil {
		t.Fatal(err)
	}
	if err := db.AdvanceGroupRun(t2.ID, true); err != nil {
		t.Fatal(err)
	}

	conv, err := db.GroupConversation(g.ID, 0)
	if err != nil || conv.Group.ActiveRun != nil || len(conv.Messages) != 3 {
		t.Fatalf("expected completed run and 3 messages, got %+v %v", conv, err)
	}
	if conv.Group.LastRun == nil || conv.Group.LastRun.State != "completed" || conv.Group.LastRun.BotReplyCount != 2 {
		t.Fatalf("expected last_run summary with 2 replies, got %+v", conv.Group.LastRun)
	}

	// Continue run -> schedules next bot (b1).
	run2, err := db.ContinueGroupRun(g.ID, true)
	if err != nil || run2.State != "running" {
		t.Fatalf("continue failed: %+v %v", run2, err)
	}
	activeIDs, err := db.StopGroupRun(g.ID)
	if err != nil || len(activeIDs) != 0 {
		t.Fatalf("stop failed: %v %v", activeIDs, err)
	}
	conv2, err := db.GroupConversation(g.ID, 0)
	if err != nil || conv2.Group.ActiveRun != nil {
		t.Fatalf("group run still active after stop: %+v %v", conv2, err)
	}
	if conv2.Group.LastRun == nil || conv2.Group.LastRun.State != "stopped" {
		t.Fatalf("expected last_run state stopped, got %+v", conv2.Group.LastRun)
	}

	// Unlimited rounds (maxRounds=0): continues beyond round 2/3 until stopped or end_group_discussion.
	ug, err := db.CreateGroup("grp-unlim", "不限轮次群", "持续深挖", "discuss", 0, []string{"b1", b2.ID})
	if err != nil || ug.MaxRounds != 0 {
		t.Fatalf("expected unlimited max_rounds=0, got %+v %v", ug, err)
	}
	if _, _, _, err := db.SubmitGroupMessage(ug.ID, "owner", "msg-u1", "开始无限轮次讨论", nil, nil, true); err != nil {
		t.Fatal(err)
	}
	for roundTurn := 0; roundTurn < 5; roundTurn++ {
		target := "b1"
		if roundTurn%2 == 1 {
			target = b2.ID
		}
		tsk, err := db.Claim(t.Context(), target)
		if err != nil {
			t.Fatalf("unlimited turn %d claim %s failed: %v", roundTurn, target, err)
		}
		if _, err := db.FinishAssistant(tsk.ID, tsk.Version, "继续深入一轮", BrowseReceipt{}, "", "", nil); err != nil {
			t.Fatal(err)
		}
		if err := db.AdvanceGroupRun(tsk.ID, roundTurn == 4); err != nil {
			t.Fatal(err)
		}
	}
	uConv, err := db.GroupConversation(ug.ID, 0)
	if err != nil || uConv.Group.ActiveRun != nil || uConv.Group.LastRun == nil || uConv.Group.LastRun.CurrentRound != 3 {
		t.Fatalf("expected unlimited group run to reach round 3 then complete, got %+v %v", uConv.Group, err)
	}
}
