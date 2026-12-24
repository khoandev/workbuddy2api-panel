package panel

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

// TestAppJSAccountSortAndPriorityCell 账号表真实 renderAccounts 的四类排序与优先级下拉：
// 默认按调用优先级（大→小），名称/积分/创建时间各按约定方向，且渲染出的 select 选中当前优先级。
func TestAppJSAccountSortAndPriorityCell(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node not installed; account sort test skipped")
	}
	script := `const fs = require('fs'), vm = require('vm'), assert = require('assert');
const src = fs.readFileSync(process.argv[2], 'utf8');
const s = src.indexOf('function renderAccounts(list) {');
const e = src.indexOf('// renderModelLocks');
assert.ok(s >= 0 && e > s, 'renderAccounts block not found');
const tb = { innerHTML: '' };
const sortEl = { value: 'priority' };
const ctx = {
  String, Number, Math, Date, Object, Array, Set, JSON, RegExp, console,
  document: { activeElement: null },
  lastAccountsList: [], accRealmFilter: 'all', accGroupFilter: '', lastVisibleAccounts: [],
  $: id => id === 'accBody' ? tb : (id === 'accSort' ? sortEl : null),
  setHTML: (el, html) => { el.innerHTML = html; },
  esc: x => String(x == null ? '' : x),
  remarkName: (uid, html) => html,
  rateLimitRowsHtml: () => '',
  disabledKind: () => null, disabledAge: () => '',
  ago: () => '刚刚', dur: () => '1m',
  formatTokenCount: () => '0', formatLatency: () => '-', formatRate: () => '-',
  accountProxyHTML: () => '',
  accSel: new Set(), syncAccSelBar: () => {},
  syncGroupFilter: () => {}, syncStateFilter: () => {},
  ACC_STATES: [], accStateFilter: '',
  inFlightCell: () => '<td></td>',
};
vm.createContext(ctx);
vm.runInContext(src.slice(s, e) + '\nthis.render = renderAccounts;', ctx);
const acct = (uid, extra) => Object.assign({
  uid, nickname: uid, credits: 100, credits_total: 200,
  success_count: 1, err_total: 0, in_flight: 0,
}, extra || {});
const rows = [
  acct('u2', { nickname: 'Zebra', credits: 50, created_at: 200, call_priority: 0 }),
  acct('u1', { nickname: 'Alpha', credits: 10, created_at: 100, call_priority: 5 }),
  acct('u3', { nickname: 'Middle', credits: 500, created_at: 300, call_priority: -1 }),
];
const order = () => ctx.lastVisibleAccounts.map(x => x.uid).join(',');

ctx.render(rows);
assert.strictEqual(order(), 'u1,u2,u3', '默认应按优先级高→低排序');
assert.ok(tb.innerHTML.includes('<option value="5" selected>5 最高</option>'), '当前优先级应在下拉选中: ' + tb.innerHTML);

sortEl.value = 'name';
ctx.render(rows);
assert.strictEqual(order(), 'u1,u3,u2', '名称排序应按 A→Z');

sortEl.value = 'credits';
ctx.render(rows);
assert.strictEqual(order(), 'u3,u2,u1', '积分排序应按高→低');

sortEl.value = 'created';
ctx.render(rows);
assert.strictEqual(order(), 'u3,u2,u1', '创建时间排序应按新→旧');
process.stdout.write('OK');`

	f := filepath.Join(t.TempDir(), "account-sort.cjs")
	if err := os.WriteFile(f, []byte(script), 0600); err != nil {
		t.Fatal(err)
	}
	if out, err := exec.Command(node, f, "app.js").CombinedOutput(); err != nil {
		t.Fatalf("account sort node test failed: %v\n%s", err, out)
	}
}
