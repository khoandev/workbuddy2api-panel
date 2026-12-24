package panel

import (
	"os"
	"strings"
	"testing"
)

// The check-in page must distinguish all four states and show the global
// realm plus upstream check-in history.
func TestAppJSCheckinStatusCard(t *testing.T) {
	runLiveNode(t, "checkin-status", `
  ctx.api = path => { calls.push(path); return Promise.resolve({age_sec: 5, accounts: [
    {uid: 'cn-1', nickname: 'CN 号', realm: 'cn', active: true, today_checked_in: true,
     streak_days: 3, week_checkin_days: 2, daily_credit: 100, today_credit: 100,
     total_credits: 200, checkin_dates: ['2026-12-23', '2026-12-24']},
    {uid: 'global-1', nickname: 'Global 号', realm: 'global', active: true, today_checked_in: false,
     daily_credit: 50, total_credits: 50, checkin_dates: []},
    {uid: 'closed-1', nickname: 'Closed', realm: 'cn', active: false, today_checked_in: false},
    {uid: 'bad-1', nickname: 'Bad', realm: 'cn', error: 'token expired', total_credits: 400,
     checkin_dates: ['2026-12-20', '2026-12-19']},
  ]}); };
  vm.runInContext("view = 'checkin'", ctx);
  vm.runInContext('loadCheckinStatus(true)', ctx); await flush();

  assert(calls.includes('tasks/checkin?fresh=1'), 'manual refresh must request fresh=1: ' + calls);
  const html = nodes.get('checkinStatusList').innerHTML;
  assert(html.includes('今日已签到'), html);
  assert(html.includes('今日未签到'), html);
  assert(html.includes('活动未开启'), html);
  assert(html.includes('查询失败'), html);
  assert(html.includes('国际版'), html);
  assert(html.indexOf('2026-12-24') < html.indexOf('2026-12-23'), 'dates must sort newest first: ' + html);
  assert(html.includes('连续 3 天'), html);
  assert(html.includes('累计积分 200'), html);
  assert(html.includes('累计积分 400'), 'error row should still show persisted snapshot: ' + html);
  assert(!html.includes('累计签到'), 'must not invent cumulative check-in count: ' + html);
  const summary = nodes.get('checkinStatusSummary').textContent;
  assert(summary.includes('4 个账号'), summary);
  assert(summary.includes('累计积分 650'), summary);
  assert(summary.includes('1 已签到') && summary.includes('1 未签到') && summary.includes('1 未开启') && summary.includes('1 查询失败'), summary);
  assert.strictEqual(nodes.get('checkinStatusEmpty').style.display, 'none');
`)
}

// Check-in all must only call accounts that are active and not yet checked in
// today (skipping checked/closed/error rows), then refresh the status data.
func TestAppJSCheckinAllTargetsUncheckedOnly(t *testing.T) {
	runLiveNode(t, "checkin-all", `
  vm.runInContext(slice('function checkinResultNote(', 'function taskOutcomeStatus('), ctx);
  const toasts = [];
  ctx.toast = (m, k) => toasts.push({m, k});
  const checkinCalls = [];
  ctx.api = path => {
    calls.push(path);
    if (path.startsWith('tasks/checkin')) return Promise.resolve({age_sec: 1, accounts: [
      {uid: 'un1', nickname: 'Un1', realm: 'cn', active: true, today_checked_in: false},
      {uid: 'un2', nickname: 'Un2', realm: 'global', active: true, today_checked_in: false},
      {uid: 'done', nickname: 'Done', realm: 'cn', active: true, today_checked_in: true},
      {uid: 'closed', nickname: 'Closed', realm: 'cn', active: false, today_checked_in: false},
      {uid: 'err', nickname: 'Err', realm: 'cn', error: 'token expired'},
    ]});
    checkinCalls.push(path);
    if (path.includes('/un2/')) return Promise.resolve({checkin_state: 'already', checkin_done: true, credits: 10});
    return Promise.resolve({checkin_state: 'checked', checkin_done: true, checkin_credit: 100, credits: 110});
  };
  vm.runInContext("view = 'checkin'", ctx);
  await vm.runInContext('loadCheckinStatus(true)', ctx); await flush();
  checkinCalls.length = 0;
  await vm.runInContext('runCheckinStatusAll()', ctx); await flush();
  assert.deepStrictEqual(checkinCalls, ['accounts/un1/checkin', 'accounts/un2/checkin'], 'only unchecked active accounts: ' + checkinCalls);
  assert(toasts[0].m.includes('新签到 1 个') && toasts[0].m.includes('今日已签 1 个'), toasts[0].m);
  assert(calls.includes('tasks/checkin?fresh=1'), 'must refresh status after batch: ' + calls);
`)
}

// Entering the standalone check-in page starts its own refresh. Navigating to
// taskscenter must not request check-in status.
func TestAppJSCheckinViewStartsOwnRefresh(t *testing.T) {
	runLiveNode(t, "checkin-view", `
  ctx.api = path => { calls.push(path); return Promise.resolve({accounts: []}); };
  vm.runInContext("go('checkin')", ctx); await flush();
  assert(calls.includes('tasks/checkin?fresh=1'), 'entering checkin page must load fresh status: ' + calls);
  assert.strictEqual(timers.size, 1, 'checkin page should own one refresh timer');

  calls.length = 0;
  vm.runInContext("go('taskscenter')", ctx); await flush();
  assert(!calls.some(p => p.startsWith('tasks/checkin')), 'taskscenter must not load checkin status: ' + calls);
`)
}

func TestCheckinViewIsStandalone(t *testing.T) {
	htmlRaw, err := os.ReadFile("index.html")
	if err != nil {
		t.Fatal(err)
	}
	html := string(htmlRaw)
	for _, want := range []string{
		`data-view="checkin"`,
		`id="view-checkin"`,
		`id="checkinStatusList"`,
		`id="btnCheckinStatusAll"`,
		`id="btnCheckinStatusReload"`,
	} {
		if !strings.Contains(html, want) {
			t.Fatalf("index.html missing %s", want)
		}
	}
	start := strings.Index(html, `id="view-taskscenter"`)
	end := strings.Index(html, `id="view-checkin"`)
	if start < 0 || end <= start {
		t.Fatal("cannot locate taskscenter/checkin view boundaries")
	}
	tasksCenter := html[start:end]
	for _, unwanted := range []string{"checkinStatusList", "btnCheckinStatusReload", "checkinStatusSummary"} {
		if strings.Contains(tasksCenter, unwanted) {
			t.Fatalf("taskscenter must not contain %s", unwanted)
		}
	}

	appRaw, err := os.ReadFile("app.js")
	if err != nil {
		t.Fatal(err)
	}
	app := string(appRaw)
	for _, want := range []string{
		"checkin: '每日签到'",
		"if (v === 'checkin') startCheckinStatus();",
		"function startCheckinStatus()",
		"view === 'checkin'",
	} {
		if !strings.Contains(app, want) {
			t.Fatalf("app.js missing %s", want)
		}
	}
}
