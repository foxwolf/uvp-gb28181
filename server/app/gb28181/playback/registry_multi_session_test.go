package playback

import (
	"context"
	"errors"
	"testing"
	"time"
)

// 调大 max_sessions_per_channel 后，同一 (owner, channel) 允许并存多路；
// 超过配置上限仍然 ErrPlaybackBusy；额度随会话终止回补。
//
// 这条守住的是「解除平台排他」的边界：**不是**取消限制，而是把上限变成
// 可配置。默认 1 时行为必须与历史完全一致（由既有
// TestRegistryCreateIsIdempotentAndScopesActiveSession 守）。
func TestRegistryAllowsConfiguredSessionsPerChannel(t *testing.T) {
	now := time.Unix(1700000000, 0)
	r := NewRegistry(RegistryConfig{Now: func() time.Time { return now }, MaxSessionsPerChannel: 2})
	ctx := context.Background()

	first, err := r.Create(ctx, playbackRequest(now, "u1", "c1", "seg1"))
	if err != nil {
		t.Fatalf("第一路应成功: %v", err)
	}
	second, err := r.Create(ctx, playbackRequest(now.Add(time.Hour), "u1", "c1", "seg2"))
	if err != nil {
		t.Fatalf("上限 2 时第二路应成功: %v", err)
	}
	if second.Existing || second.Session.ID == first.Session.ID {
		t.Fatalf("第二路必须是独立会话: first=%s second=%+v", first.Session.ID, second)
	}
	if got := r.ActiveCount(); got != 2 {
		t.Fatalf("ActiveCount 必须按会话计数, got %d", got)
	}

	// 同段重复请求（参数一致、幂等键不同）复用已有会话，不额外占额度。
	replay := playbackRequest(now, "u1", "c1", "seg1")
	replay.IdempotencyKey = "idem-replay"
	reused, err := r.Create(ctx, replay)
	if err != nil || !reused.Existing || reused.Session.ID != first.Session.ID {
		t.Fatalf("同段应复用第一路: reused=%+v err=%v", reused, err)
	}
	if got := r.ActiveCount(); got != 2 {
		t.Fatalf("复用不得增加会话数, got %d", got)
	}

	// 第三路超上限。
	if _, err := r.Create(ctx, playbackRequest(now.Add(2*time.Hour), "u1", "c1", "seg3")); !errors.Is(err, ErrPlaybackBusy) {
		t.Fatalf("超过上限必须是 ErrPlaybackBusy, got %v", err)
	}

	// 停掉一路后额度回补，第三路可以建起来。
	if err := r.Stop(ctx, first.Session.ID, "user stop"); err != nil {
		t.Fatalf("停止第一路失败: %v", err)
	}
	if got := r.ActiveCount(); got != 1 {
		t.Fatalf("终止后额度必须释放, got %d", got)
	}
	third, err := r.Create(ctx, playbackRequest(now.Add(2*time.Hour), "u1", "c1", "seg3"))
	if err != nil || third.Existing {
		t.Fatalf("额度回补后第三路应成功: third=%+v err=%v", third, err)
	}

	// 全部拆掉后占位集合必须清干净（残留会让通道永久 429）。
	for _, id := range []string{second.Session.ID, third.Session.ID} {
		if err := r.Stop(ctx, id, "user stop"); err != nil {
			t.Fatalf("停止会话 %s 失败: %v", id, err)
		}
	}
	if got := r.ActiveCount(); got != 0 {
		t.Fatalf("全部终止后 ActiveCount 必须为 0, got %d", got)
	}
}

// 上限只作用于「同一用户 + 同一通道」：换个通道或换个用户都不受它约束。
func TestRegistryPerChannelLimitIsScopedToOwnerAndChannel(t *testing.T) {
	now := time.Unix(1700000000, 0)
	r := NewRegistry(RegistryConfig{Now: func() time.Time { return now }, MaxSessionsPerChannel: 2})
	ctx := context.Background()

	for _, request := range []CreateRequest{
		playbackRequest(now, "u1", "c1", "a"),
		playbackRequest(now.Add(time.Hour), "u1", "c1", "b"),
		playbackRequest(now, "u1", "c2", "c"), // 换通道
		playbackRequest(now, "u2", "c1", "d"), // 换用户
	} {
		if _, err := r.Create(ctx, request); err != nil {
			t.Fatalf("不同 scope 不应互相占用额度: %+v err=%v", request, err)
		}
	}
	if got := r.ActiveCount(); got != 4 {
		t.Fatalf("四路分属不同 scope, ActiveCount 应为 4, got %d", got)
	}
	if _, err := r.Create(ctx, playbackRequest(now.Add(2*time.Hour), "u1", "c1", "e")); !errors.Is(err, ErrPlaybackBusy) {
		t.Fatalf("u1/c1 已达上限 2, 第三路必须 busy, got %v", err)
	}
}
