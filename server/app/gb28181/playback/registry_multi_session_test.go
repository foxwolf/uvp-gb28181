package playback

import (
	"context"
	"testing"
	"time"
)

// 同一 (owner, channel) 不再互斥：任意多路不同时间段的会话可以并存。
//
// 平台不再替设备做决定（设备拒绝会落到 invite / media_wait 阶段），这里守的是
// 「平台侧确实不再拦第二路」，以及唯一保留的复用分支仍然有效。
func TestRegistryAllowsConcurrentSessionsOnSameChannel(t *testing.T) {
	now := time.Unix(1700000000, 0)
	r := NewRegistry(RegistryConfig{Now: func() time.Time { return now }})
	ctx := context.Background()

	segments := []time.Time{now, now.Add(time.Hour), now.Add(2 * time.Hour), now.Add(3 * time.Hour)}
	ids := make(map[string]struct{}, len(segments))
	for index, start := range segments {
		created, err := r.Create(ctx, playbackRequest(start, "u1", "c1", "seg"+string(rune('0'+index))))
		if err != nil {
			t.Fatalf("第 %d 路应成功（同通道不再互斥）: %v", index+1, err)
		}
		if created.Existing {
			t.Fatalf("第 %d 路必须是新会话, got %+v", index+1, created)
		}
		ids[created.Session.ID] = struct{}{}
	}
	if len(ids) != len(segments) {
		t.Fatalf("四路会话 ID 必须互不相同, got %d 个", len(ids))
	}
	if got := r.ActiveCount(); got != len(segments) {
		t.Fatalf("ActiveCount 必须按会话计数, got %d", got)
	}

	// 同一段（参数完全一致）仍然复用已有会话：再开一路纯属浪费设备能力。
	replay := playbackRequest(now, "u1", "c1", "seg0")
	replay.IdempotencyKey = "idem-replay"
	reused, err := r.Create(ctx, replay)
	if err != nil || !reused.Existing {
		t.Fatalf("同段应复用已有会话: reused=%+v err=%v", reused, err)
	}
	if got := r.ActiveCount(); got != len(segments) {
		t.Fatalf("复用不得增加会话数, got %d", got)
	}
}

// 会话终止后必须从占位集合里摘干净：残留会让同一段重放走错分支。
func TestRegistryReleasesScopeOnStop(t *testing.T) {
	now := time.Unix(1700000000, 0)
	r := NewRegistry(RegistryConfig{Now: func() time.Time { return now }})
	ctx := context.Background()

	first, err := r.Create(ctx, playbackRequest(now, "u1", "c1", "seg1"))
	if err != nil {
		t.Fatal(err)
	}
	second, err := r.Create(ctx, playbackRequest(now.Add(time.Hour), "u1", "c1", "seg2"))
	if err != nil {
		t.Fatal(err)
	}
	if err := r.Stop(ctx, first.Session.ID, "user stop"); err != nil {
		t.Fatalf("停止第一路失败: %v", err)
	}
	if got := r.ActiveCount(); got != 1 {
		t.Fatalf("停止一路后 ActiveCount 应为 1, got %d", got)
	}
	// 停掉的那段可以重新开，且是新会话（旧记录已进终态）。
	again, err := r.Create(ctx, playbackRequest(now, "u1", "c1", "seg1"))
	if err != nil || again.Existing || again.Session.ID == first.Session.ID {
		t.Fatalf("终止后同段应能重新建立: again=%+v err=%v", again, err)
	}
	if err := r.Stop(ctx, second.Session.ID, "user stop"); err != nil {
		t.Fatal(err)
	}
	if err := r.Stop(ctx, again.Session.ID, "user stop"); err != nil {
		t.Fatal(err)
	}
	if got := r.ActiveCount(); got != 0 {
		t.Fatalf("全部终止后 ActiveCount 必须为 0, got %d", got)
	}
}

// 复用只在同一 (owner, channel) 内成立：换用户/换通道即使段相同也不许串会话。
func TestRegistryReuseIsScopedToOwnerAndChannel(t *testing.T) {
	now := time.Unix(1700000000, 0)
	r := NewRegistry(RegistryConfig{Now: func() time.Time { return now }})
	ctx := context.Background()

	base, err := r.Create(ctx, playbackRequest(now, "u1", "c1", "seg"))
	if err != nil {
		t.Fatal(err)
	}
	for _, request := range []CreateRequest{
		playbackRequest(now, "u2", "c1", "seg"), // 换用户
		playbackRequest(now, "u1", "c2", "seg"), // 换通道
	} {
		created, err := r.Create(ctx, request)
		if err != nil {
			t.Fatalf("不同 scope 应独立建会话: %+v err=%v", request, err)
		}
		if created.Existing || created.Session.ID == base.Session.ID {
			t.Fatalf("不同 scope 不得复用他人会话: %+v", created)
		}
	}
}
