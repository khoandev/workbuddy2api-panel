package pool

import (
	"path/filepath"
	"testing"
	"time"

	"github.com/misakano7545/workbuddy2api-panel/internal/auth"
)

// TestCallPriorityHardLayer：面板可编辑优先级（-1..5，大 = 先调用）是硬分层；
// 最高层不可用后自动让位给下一层，全部不可用时回落到负优先级层。
func TestCallPriorityHardLayer(t *testing.T) {
	withNoPickGap(t)
	p := mkPool(3, 100000, 10, 10)
	p.SetCallPriority("u1", 5)
	p.SetCallPriority("u2", 3)
	// u0 默认 0。
	if got := pickAll(p, 100); got["u1"] != 100 {
		t.Fatalf("最高优先级 u1 应独占流量，实际 %v", got)
	}
	p.Cooldown("u1", CoolSoft, time.Hour, "test")
	if got := pickAll(p, 100); got["u2"] != 100 {
		t.Fatalf("u1 不可用后应交棒给 u2（3 > 0），实际 %v", got)
	}
	p.Cooldown("u2", CoolSoft, time.Hour, "test")
	if got := pickAll(p, 50); got["u0"] != 50 {
		t.Fatalf("高层都不可用时应回落到默认层 u0，实际 %v", got)
	}

	// 负优先级（-1）低于默认 0。
	p2 := mkPool(2, 100, 100)
	p2.SetCallPriority("u0", -1)
	if got := pickAll(p2, 100); got["u1"] != 100 {
		t.Fatalf("默认 0 应压过 -1，实际 %v", got)
	}
	p2.Cooldown("u1", CoolSoft, time.Hour, "test")
	if got := pickAll(p2, 50); got["u0"] != 50 {
		t.Fatalf("默认层不可用后仍应回落到 -1 层，实际 %v", got)
	}
}

// TestCallPriorityStickyAvailableSets：会话粘性可用集合（AvailableUIDs 系与
// WeightedAvailableUIDsForModelRealm）也必须按最高优先级层收窄，否则已绑定会话
// 会一直走低优先级号，高优先级号空闲也不接单。高层不可用后自动让位下一层。
func TestCallPriorityStickyAvailableSets(t *testing.T) {
	p := mkPool(3, 100000, 10, 10)
	p.SetCallPriority("u1", 5)
	p.SetCallPriority("u2", 3)
	assertUIDs := func(name string, got []string, want string) {
		t.Helper()
		if len(got) != 1 || got[0] != want {
			t.Fatalf("%s 应收窄到最高优先级账号 %s，实际 %v", name, want, got)
		}
	}
	assertUIDs("AvailableUIDs", p.AvailableUIDs(), "u1")
	assertUIDs("AvailableUIDsForModel", p.AvailableUIDsForModel("glm-5.2"), "u1")
	assertUIDs("AvailableUIDsForModelRealm", p.AvailableUIDsForModelRealm("glm-5.2", ""), "u1")
	assertUIDs("WeightedAvailableUIDsForModelRealm", p.WeightedAvailableUIDsForModelRealm("glm-5.2", ""), "u1")
	p.Cooldown("u1", CoolSoft, time.Hour, "test")
	assertUIDs("AvailableUIDs after high cooldown", p.AvailableUIDs(), "u2")
	p.Cooldown("u2", CoolSoft, time.Hour, "test")
	assertUIDs("AvailableUIDsForModelRealm fallback", p.AvailableUIDsForModelRealm("glm-5.2", ""), "u0")
}

// TestCallPriorityBeatsExpiringFirst：到期积分硬路由不得抢走高优先级层的流量；
// 高优先级层不可用后才轮到到期账号。
func TestCallPriorityBeatsExpiringFirst(t *testing.T) {
	withNoPickGap(t)
	_, at, _, tomorrowAt := todayBucketsOrSkip(t)
	p := New("")
	for _, uid := range []string{"low", "high"} {
		p.Add(&auth.Auth{UID: uid})
	}
	p.SetCreditsSnapshot("low", todaySnapshot(100, 50, at, 50, tomorrowAt))
	p.SetCreditsSnapshot("high", todaySnapshot(1000, 0, time.Time{}, 1000, tomorrowAt))
	p.SetCallPriority("low", -1)
	p.SetCallPriority("high", 5)
	p.SetExpiringTodayFirst(true)
	for i := range 5 {
		if got := p.Pick(); got == nil || got.UID != "high" {
			t.Fatalf("第 %d 次应走最高优先级 high（即使 low 今日到期），得到 %v", i+1, got)
		}
	}
	p.Cooldown("high", CoolSoft, time.Hour, "test")
	if got := p.Pick(); got == nil || got.UID != "low" {
		t.Fatalf("high 不可用后应交给今日到期的 low，得到 %v", got)
	}
}

// TestSetCallPriorityMany：面板多选批量设置一次锁内完成，未知 uid 跳过并返回命中数，
// 批量结果也落 state.json。
func TestSetCallPriorityMany(t *testing.T) {
	fp := filepath.Join(t.TempDir(), "state.json")
	p := New(fp)
	p.Add(&auth.Auth{UID: "u1"})
	p.Add(&auth.Auth{UID: "u2"})
	if n := p.SetCallPriorityMany([]string{"u1", "u2", "nope"}, 4); n != 2 {
		t.Fatalf("批量设置应命中 2 个账号，实际 %d", n)
	}
	for _, uid := range []string{"u1", "u2"} {
		if st, _ := p.Status(uid); st.CallPriority != 4 {
			t.Fatalf("%s 优先级应为 4，实际 %d", uid, st.CallPriority)
		}
	}
	p.Flush()
	p2 := New(fp)
	p2.Add(&auth.Auth{UID: "u1"})
	p2.Add(&auth.Auth{UID: "u2"})
	if st, _ := p2.Status("u2"); st.CallPriority != 4 {
		t.Fatalf("批量设置重启后应保持 4，实际 %d", st.CallPriority)
	}
}

// TestSetCallPriorityPersistsAndClamps：优先级与 created_at 落 state.json 跨重启保留；
// 越界值在池层夹到 -1..5，未知 uid 返回 false。
func TestSetCallPriorityPersistsAndClamps(t *testing.T) {
	fp := filepath.Join(t.TempDir(), "state.json")
	p := New(fp)
	p.Add(&auth.Auth{UID: "u1"})
	p.Add(&auth.Auth{UID: "u2"})
	p.SetCredits("u1", 10, 0)
	p.SetCredits("u2", 100000, 0)
	if p.SetCallPriority("nope", 1) {
		t.Fatal("未知 uid 的 SetCallPriority 应返回 false")
	}
	if !p.SetCallPriority("u1", 99) {
		t.Fatal("SetCallPriority 已存在账号应返回 true")
	}
	st1, _ := p.Status("u1")
	if st1.CallPriority != MaxCallPriority {
		t.Fatalf("越界优先级应夹到 %d，实际 %d", MaxCallPriority, st1.CallPriority)
	}
	if st1.CreatedAt <= 0 {
		t.Fatalf("新入池账号 created_at 应已设置，实际 %d", st1.CreatedAt)
	}
	wantCreated := st1.CreatedAt
	p.Flush()

	p2 := New(fp)
	p2.Add(&auth.Auth{UID: "u1"})
	p2.Add(&auth.Auth{UID: "u2"})
	p2.SetCredits("u1", 10, 0)
	p2.SetCredits("u2", 100000, 0)
	st2, _ := p2.Status("u1")
	if st2.CallPriority != MaxCallPriority {
		t.Fatalf("重启后优先级应保持 %d，实际 %d", MaxCallPriority, st2.CallPriority)
	}
	if st2.CreatedAt != wantCreated {
		t.Fatalf("重启后 created_at 应保持 %d，实际 %d", wantCreated, st2.CreatedAt)
	}
	withNoPickGap(t)
	if got := pickAll(p2, 50); got["u1"] != 50 {
		t.Fatalf("重启后优先级应继续影响选号，实际 %v", got)
	}

	if !p2.SetCallPriority("u1", -99) {
		t.Fatal("SetCallPriority 已存在账号应返回 true")
	}
	st3, _ := p2.Status("u1")
	if st3.CallPriority != MinCallPriority {
		t.Fatalf("越界优先级应夹到 %d，实际 %d", MinCallPriority, st3.CallPriority)
	}
}
