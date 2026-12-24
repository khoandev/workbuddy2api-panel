package panel

import "testing"

// The task center check-in card must distinguish all four states and show the
// global realm plus upstream check-in history.
func TestAppJSCheckinStatusCard(t *testing.T) {
	runLiveNode(t, "checkin-status", `
  ctx.api = path => { calls.push(path); return Promise.resolve({age_sec: 5, accounts: [
    {uid: 'cn-1', nickname: 'CN 号', realm: 'cn', active: true, today_checked_in: true,
     streak_days: 3, week_checkin_days: 2, daily_credit: 100, today_credit: 100,
     checkin_dates: ['2026-12-23', '2026-12-24']},
    {uid: 'global-1', nickname: 'Global 号', realm: 'global', active: true, today_checked_in: false,
     daily_credit: 50, checkin_dates: []},
    {uid: 'closed-1', nickname: 'Closed', realm: 'cn', active: false, today_checked_in: false},
    {uid: 'bad-1', nickname: 'Bad', realm: 'cn', error: 'token expired'},
  ]}); };
  vm.runInContext("view = 'taskscenter'", ctx);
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
  const summary = nodes.get('checkinStatusSummary').textContent;
  assert(summary.includes('4 个账号'), summary);
  assert(summary.includes('1 已签到') && summary.includes('1 未签到') && summary.includes('1 未开启') && summary.includes('1 查询失败'), summary);
  assert.strictEqual(nodes.get('checkinStatusEmpty').style.display, 'none');
`)
}
