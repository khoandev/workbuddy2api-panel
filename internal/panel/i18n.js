'use strict';
/* Runtime English UI support for the embedded panel.
 *
 * The panel source stays Chinese-first: app.js/index.html keep their original
 * strings so every existing slice test and server-side assertion stays valid.
 * This script is loaded before app.js and translates rendered text nodes and
 * translatable attributes while English mode is active. The original Chinese is
 * remembered per node, so switching back to Chinese restores the exact text.
 *
 * Language choice is stored in localStorage['wb2api.lang'] ('zh' default, 'en').
 * Dynamic re-renders are picked up by a MutationObserver; native confirm/alert
 * dialogs are wrapped so their text is translated before the browser shows it.
 */
(function () {
  if (typeof document === 'undefined' || typeof window === 'undefined') return;

  var LS_LANG = 'wb2api.lang';
  var CJK = /[\u3400-\u9fff]/;
  var ATTRS = ['title', 'aria-label', 'placeholder', 'alt'];

  // Keys are normalized Chinese strings (single spaces, no outer whitespace).
  // Longer phrases win over shorter terms during fallback substitution.
  var DICT = {
    // ── navigation / shell ─────────────────────────────────────────────
    '概览与资源': 'Overview & resources',
    '模型与路由': 'Models & routing',
    '监控与配置': 'Monitoring & configuration',
    '账号池': 'Accounts',
    '账号': 'Account',
    '账号池状态': 'Account pool status',
    '用量': 'Usage',
    '积分构成': 'Credit breakdown',
    '余额趋势': 'Balance trend',
    '任务中心': 'Task center',
    '每日签到': 'Daily check-in',
    '模型与档位': 'Models & tiers',
    '模型规则': 'Model rules',
    '模型限流映射': 'Model rate-limit mapping',
    '额度扫描': 'Quota scan',
    '代理池': 'Proxy pool',
    '运行日志': 'Logs',
    '客户端接入': 'Client setup',
    '配置': 'Config',
    '连接中': 'Connecting',
    '服务正常': 'Service healthy',
    '无可用账号': 'No usable accounts',
    '待添加账号': 'Waiting for an account',
    '有更新': 'Update available',
    '发现 v': 'Found v',
    '，点击查看更新操作': ', click to view update actions',
    '收起侧栏': 'Collapse sidebar',
    '展开侧栏': 'Expand sidebar',
    '导航': 'Navigation',
    '打开导航': 'Open navigation',
    '切换主题': 'Switch theme',
    '当前：': 'Current: ',
    '跟随系统': 'System',
    '（当前：': ' (current: ',
    '）': ')',
    '，点击切换': ', click to switch',
    '浅色': 'Light',
    '深色': 'Dark',
    '切换语言': 'Switch language',
    'GitHub 仓库': 'GitHub repository',
    '刷新': 'Refresh',
    '登出': 'Sign out',
    '登出（清空本机密钥）': 'Sign out (clears local API key)',
    '登出将清空本机保存的 API 密钥，需要重新输入才能进入面板。确认登出？': 'Signing out clears the locally saved API key. You will need to enter it again to access the panel. Sign out?',
    '添加账号': 'Add account',
    '工作台': 'Console',
    '控制台': 'Console',
    'WorkBuddy2API · 控制台': 'WorkBuddy2API · Console',
    'API 密钥': 'API key',
    '密钥无效或未填写': 'Invalid or missing API key',
    '运行 ': 'Uptime ',
    ' 天 ': 'd ',
    ' 时 ': 'h ',
    ' 分 ': 'm ',

    // ── common actions ─────────────────────────────────────────────────
    '保存': 'Save',
    '保存设置': 'Save settings',
    '保存配置': 'Save config',
    '保存中…': 'Saving…',
    '保存失败': 'Save failed',
    '保存失败：': 'Save failed: ',
    '保存成功': 'Saved',
    '已保存': 'Saved',
    '取消': 'Cancel',
    '确认': 'Confirm',
    '确定': 'OK',
    '关闭': 'Close',
    '删除': 'Delete',
    '删除覆盖': 'Delete override',
    '移除': 'Remove',
    '编辑': 'Edit',
    '应用': 'Apply',
    '测': 'Test',
    '测试': 'Test',
    '预览': 'Preview',
    '重置': 'Reset',
    '复制': 'Copy',
    '复制模型 ID': 'Copy model ID',
    '下载 CSV': 'Download CSV',
    '上一页': 'Previous',
    '下一页': 'Next',
    '展开': 'Expand',
    '收起': 'Collapse',
    '全选': 'Select all',
    '全选当前视图': 'Select current view',
    '全选/反选只作用于筛出的': 'Select all/invert applies to filtered rows only',
    '先勾选账号': 'Select accounts first',
    '清空归档': 'Clear archive',
    '取消确认': 'Cancel confirmation',
    '保号任务覆盖已禁用账号': 'Keep-alive tasks include disabled accounts',
    '确认选号': 'Confirm selection',
    '确认恢复': 'Confirm restore',
    '恢复选号': 'Resume selection',
    '暂停选号': 'Pause selection',
    '解冻': 'Unfreeze',
    '禁用': 'Disable',
    '启用': 'Enable',
    '重试': 'Retry',
    '刷新中': 'Refreshing',
    '加载中': 'Loading',
    '处理中': 'Processing',
    '提交': 'Submit',
    '上一步': 'Back',
    '完成': 'Done',
    '完成 ': 'Done: ',
    '保存即热生效': 'Takes effect immediately on save',
    '改动即时生效': 'Changes take effect immediately',
    '，保存即热生效': ', takes effect immediately on save',

    // ── form labels ────────────────────────────────────────────────────
    '备注': 'Note',
    '备注（留空即清除）': 'Note (leave blank to clear)',
    '分组': 'Group',
    '分组（留空即未分组）': 'Group (leave blank for ungrouped)',
    '全部': 'All',
    '全部 (': 'All (',
    '全部状态': 'All statuses',
    '全部分组': 'All groups',
    '全部地区': 'All regions',
    '全部域': 'All realms',
    '全部模型': 'All models',
    '全部档位': 'All tiers',
    '全部价格': 'All prices',
    '全部能力': 'All capabilities',
    '全部问题域': 'All problem realms',
    '全部成功': 'All succeeded',
    '全部接受': 'Accept all',
    '全部确认': 'Confirm all',
    '全部检测': 'Test all',
    '全部签到': 'Check in all',
    '全部保活': 'Keep alive all',
    '全池锁定': 'Lock whole pool',
    '全池解锁': 'Unlock whole pool',
    '全部号满': 'All accounts full',
    '全部结束': 'All finished',
    '筛选': 'Filter',
    '搜索': 'Search',
    '排序': 'Sort',
    '名称': 'Name',
    '昵称': 'Nickname',
    '密码': 'Password',
    '地址': 'Address',
    '端口': 'Port',
    '用户名': 'Username',
    '地区': 'Region',
    '状态': 'Status',
    '操作': 'Actions',
    '类型': 'Type',
    '备注：': 'Note: ',
    '备注： ': 'Note: ',
    '模型': 'Model',
    '模型 ID': 'Model ID',
    '模型名称': 'Model name',
    '模型倍率': 'Model rate',
    '倍率': 'Rate',
    '倍率上限': 'Rate cap',
    '保底倍率上限': 'Floor rate cap',
    '积分': 'Credits',
    '余额': 'Balance',
    '余额未知': 'Balance unknown',
    '额度': 'Quota',
    '额度满': 'Quota full',
    '上限': 'Limit',
    '上限：': 'Limit: ',
    '下限': 'Minimum',
    '请求数': 'Requests',
    '成功率': 'Success rate',
    'HTTP 成功率': 'HTTP success rate',
    'HTTP 错误': 'HTTP error',
    '错误': 'Error',
    '错误：': 'Error: ',
    '失败': 'Failed',
    '失败：': 'Failed: ',
    '成功': 'Success',
    '成功：': 'Success: ',
    '正常': 'OK',
    '未知': 'Unknown',
    '未知模型': 'Unknown model',
    '可用': 'Available',
    '不可用': 'Unavailable',
    '不可用：': 'Unavailable: ',
    '不可路由': 'Not routable',
    '受限': 'Restricted',
    '仅看受限': 'Restricted only',
    '仅看手动': 'Manual only',
    '仅观察': 'Observe only',
    '仅域': 'Realm only',
    '仅模型': 'Model only',
    '仅挂载': 'Mounted only',
    '会降级': 'May downgrade',
    '降级中': 'Downgrading',
    '已禁用': 'Disabled',
    '已暂停': 'Paused',
    '已过期': 'Expired',
    '已满': 'Full',
    '已用完': 'Used up',
    '已隐藏': 'Hidden',
    '已签': 'Checked in',
    '已签到': 'Checked in',
    '未签到': 'Not checked in',
    '未开启': 'Off',
    '未命中': 'Miss',
    '命中': 'Hit',
    '空': 'Empty',
    '不限': 'Unlimited',
    '不限量': 'Unlimited',
    '不限制': 'No limit',
    '免费': 'Free',
    '免费版': 'Free plan',
    '体验版': 'Trial',
    '企业版': 'Enterprise',
    '国内版': 'CN',
    '国际版': 'Global',
    '全球': 'Global',
    '中文': 'Chinese',
    '英文': 'English',
    '从未脱敏': 'Never redact',
    '从不脱敏': 'Never redact',
    '强制刷新': 'Force refresh',
    '自动': 'Auto',
    '手动': 'Manual',
    '自定义': 'Custom',
    '自定义…': 'Custom…',
    '跟随全局': 'Follow global',
    '全部历史': 'All history',
    '今天': 'Today',
    '今日': 'Today',
    '昨日': 'Yesterday',
    '最近': 'Recent',
    '近 24 小时': 'Last 24 hours',
    '近 3 天': 'Last 3 days',
    '近 7 天': 'Last 7 days',
    '近 30 天': 'Last 30 days',
    '1 分钟': '1 minute',
    '2 分钟': '2 minutes',
    '5 分钟': '5 minutes',
    '6 小时': '6 hours',
    '7 天': '7 days',
    '24 小时': '24 hours',
    '分钟': 'min',
    '分钟前': 'minutes ago',
    '分钟前更新': 'minutes ago',
    '秒前': 'seconds ago',
    '秒': 's',
    '小时前': 'hours ago',
    '小时': 'hours',
    '天前': 'days ago',
    '天': 'days',
    '天后到期': 'expires in days',
    '今天到期': 'Expires today',
    '过期': 'Expired',
    '到期': 'Expiring',
    '下次到期': 'Next expiry',
    '下次重试': 'Next retry',
    '上次尝试': 'Last attempt',
    '上次成功': 'Last success',
    '上次手动扫描：': 'Last manual scan: ',
    '下一次': 'Next',
    '万': '10k',
    '亿': '100M',
    '万亿': 'T',
    '亿亿': '100Q',
    '条': 'items',
    '个': '',
    '个账号': 'accounts',
    '个模型': 'models',
    '个任务': 'tasks',
    '个批次': 'batches',
    '个文件': 'files',
    '个地区': 'regions',
    '个代理': 'proxies',
    '个包': 'packages',
    '个分桶': 'buckets',
    '个样本点': 'sample points',
    '个点': 'points',
    '个可用': 'available',
    '个可用号': 'usable accounts',
    '个可用账号': 'usable accounts',
    '个已暂停': 'paused',
    '个已禁用': 'disabled',
    '个失败': 'failed',
    '个成功': 'succeeded',
    '个跳过': 'skipped',
    '个被上游拒绝': 'rejected by upstream',
    '个有实测上限': 'with measured limit',
    '个不在当前视图': 'outside current view',
    '个账号在途占满': 'accounts busy in flight',
    '个账号未抽中': 'accounts not selected',
    '个账号参与选号': 'accounts participating in selection',
    '个账号未获取余额': 'accounts without balance',
    '个已是目标状态或已禁用，会跳过。': ' are already in the target state or disabled and will be skipped.',
    '条事件': 'events',
    '条样本': 'samples',
    '条账号状态': 'account statuses',
    '次': 'times',
    '批': 'batches',
    '行': 'rows',
    '列': 'column',
    '域': 'realm',
    '域内': 'in realm',
    '整域': 'whole realm',
    '仅今日': 'Today only',
    '仅今日（1 天，默认）': 'Today only (1 day, default)',
    '今日 + 明日（2 天）': 'Today + tomorrow (2 days)',
    '今日起 3 天': 'Next 3 days',
    '今日起 4 天': 'Next 4 days',
    '今日起 5 天': 'Next 5 days',
    '今日起 6 天': 'Next 6 days',
    '今日起 7 天': 'Next 7 days',
    '7 日到期': 'Expires in 7 days',
    '7 天内到期': 'Expires within 7 days',
    '7 天内合计': '7-day total',
    '7日内到期': 'Expires within 7 days',
    '30 天内到期': 'Expires within 30 days',
    '今天已完成签到': 'Checked in today',
    '今天还没有签到': 'Not checked in today',
    '今日已签到': 'Checked in today',
    '今日未签到': 'Not checked in today',
    '今日额度已满': 'Daily quota full',
    '今日已用': 'Used today',
    '今日救援': 'Today rescue',
    '今日 +': 'Today +',

    // ── status / account pool ─────────────────────────────────────────
    '账号池是空的': 'The account pool is empty',
    '点击右上角「添加账号」，用浏览器登录一个 WorkBuddy 账号': 'Click "Add account" in the top right to sign in with a WorkBuddy account',
    '当前筛选下没有该鉴权状态的账号': 'No accounts with this auth status match the filter',
    '换个状态或点「全部状态」看看': 'Try another status or select "All statuses"',
    '当前筛选下没有匹配项': 'No matches for the current filter',
    '暂无数据': 'No data yet',
    '暂无': 'None yet',
    '上游未返回模型': 'Upstream did not return models',
    '上游无此模型': 'Upstream does not have this model',
    '上游繁忙': 'Upstream busy',
    '上游错误': 'Upstream error',
    '上游封禁': 'Upstream banned',
    '上游重置：': 'Upstream reset: ',
    '上游重置：时间未知': 'Upstream reset: time unknown',
    '上游默认': 'Upstream default',
    '上游默认顺序': 'Upstream default order',
    '上游与高级': 'Upstream & advanced',
    '上游模型限流时：': 'When the upstream model is rate-limited: ',
    '上游称 ': 'Upstream says ',
    '恢复': 'Recovery',
    '恢复 · 网关 ': 'Recovery · gateway ',
    ' 后重试': ' later',
    ' 起重试': ' attempts',
    '（剩余 ': ' (remaining ',
    '预计 ': 'Estimated ',
    ' 解封': ' unblocked',
    ' 恢复': ' recovery',
    '预计解封时间未知': 'Estimated unblock time unknown',
    '等待重新探测': 'Waiting for re-probe',
    '模型当前不可用': 'Model is currently unavailable',
    '最早重试：': 'Earliest retry: ',
    '上游称 ': 'Upstream says ',
    '刚 ': 'just ',
    '刚刚': 'just now',
    '今天 ': 'today ',
    '未知错误': 'Unknown error',
    '上游返回空响应': 'Upstream returned an empty response',
    '请求失败': 'Request failed',
    '网络错误': 'Network error',
    '超时': 'Timeout',
    '连接失败': 'Connection failed',
    '解析失败': 'Parse failed',
    '预览失败：': 'Preview failed: ',
    '二维码生成失败：': 'QR code generation failed: ',
    '二维码': 'QR code',
    '已复制': 'Copied',
    '复制失败': 'Copy failed',
    '没有可复制的数据': 'Nothing to copy',
    '没有数据': 'No data',
    '操作成功': 'Operation succeeded',
    '操作失败': 'Operation failed',
    '已完成': 'Completed',
    '已停止': 'Stopped',
    '已结束': 'Finished',
    '进行中': 'In progress',
    '等待中': 'Pending',
    '排队中': 'Queued',
    '跳过': 'Skipped',
    '跳过：': 'Skipped: ',
    '中断': 'Interrupted',
    '取消成功': 'Cancelled',
    '取消失败': 'Cancel failed',
    '刷新成功': 'Refreshed',
    '刷新失败': 'Refresh failed',
    '请求已发送': 'Request sent',

    // ── tasks / check-in / quota ──────────────────────────────────────
    '任务': 'Tasks',
    '任务中心': 'Task center',
    '实时任务': 'Live tasks',
    '成长任务': 'Growth tasks',
    '任务队列已结束：': 'Task queue finished: ',
    '任务都领完了': 'All tasks claimed',
    '领取': 'Claim',
    '领取中…': 'Claiming…',
    '一键完成': 'Complete all',
    '今日已完成签到': 'Checked in today',
    '全部签到': 'Check in all',
    '一键签到': 'Check in all',
    '签到成功': 'Check-in succeeded',
    '签到失败': 'Check-in failed',
    '今日已完成签到': 'Checked in today',
    '保号': 'Keep alive',
    '保活': 'Keep alive',
    'Token 保活': 'Token keep-alive',
    'Token 时序': 'Token timeline',
    '一轮': 'round',
    '轮': 'round',
    '第': 'Round ',
    '主动额度扫描': 'Active quota scan',
    '配额线': 'Quota lines',
    '配额': 'Quota',
    '单号配额': 'Per-account quota',
    '单账号配额': 'Per-account quota',
    '本模型号池总配额': 'Model pool total quota',
    '号池总配额': 'Pool total quota',
    '统计周期（秒）': 'Window (seconds)',
    '单账号配额（token）': 'Per-account quota (tokens)',
    '单账号配额（积分）': 'Per-account quota (credits)',
    '本模型号池总配额（积分）': 'Model pool total quota (credits)',
    '单号独立配额': 'Per-account overrides',
    '自定义备用模型顺序': 'Custom fallback model order',
    '自定义备用模型顺序（可选，填了优先）': 'Custom fallback model order (optional; takes priority)',
    '单号遇到上游 6004 后怎么切': 'Switch order after upstream 6004',
    '单号遇到上游 6004 后的切换顺序': 'Switch order after upstream 6004',
    '先换号（保持模型）': 'Switch account first (keep model)',
    '先换号（默认）': 'Switch account first (default)',
    '先换号': 'Switch account first',
    '先换模型（保持账号）': 'Switch model first (keep account)',
    '先换模型': 'Switch model first',
    '优先免费模型': 'Prefer free models',
    '免费优先': 'Free first',
    '自动挑选（免费优先 + 一个付费兜底）': 'Auto pick (free first + one paid fallback)',
    '自动换备用模型': 'Auto switch to fallback model',
    '不使用备用模型': 'Do not use fallback model',
    '不使用（429）': 'Do not use (429)',
    '仅上游 6004 生效；本地配额到顶直接跳过该号。': 'Only applies to upstream 6004; local quota exhaustion skips the account.',
    '只在「自动换备用模型」时生效；自定义备用模型顺序优先。': 'Only applies with "Auto switch to fallback model"; custom fallback order takes priority.',
    '86400 = 24 小时；额度按这个周期滚动计算。': '86400 = 24 hours; quota rolls over on this window.',
    '0 = 不限。': '0 = unlimited.',
    '0 = 不限': '0 = unlimited',
    '0 = 不限制': '0 = no limit',
    '0 = 不裁剪（默认）': '0 = no cropping (default)',
    '0 = 关闭；固定地区绑定不受此项影响': '0 = off; fixed region bindings are unaffected',
    '0 = 按上游推算：国内 200M / 国际 100M。比例填 1-100 = 按上游额度动态跟随（仅单账号配额为 0 时生效）；比例为 0 = 不跟随。': '0 = derive from upstream: CN 200M / Global 100M. Ratio 1-100 follows upstream quota dynamically (only when per-account quota is 0); 0 = do not follow.',
    '0 = 缺省 5 秒；负数 = 关闭自动刷新（仅手动更新）。页面切到后台时自动暂停。': '0 = default 5s; negative = disable auto refresh (manual only). Pauses while the page is in the background.',
    '0 = 关闭。余额刷新间隔按 ±该比例随机偏移：5 分钟 + 200 即实际 3–7 分钟。': '0 = off. Balance refresh interval is randomly offset by this percentage: 5 min + 200 = 3–7 min.',
    '0 = 关闭（同一秒打全池）。>0 时签到 / 旅行 / 活跃上报 / 保活把账号错开在窗口内各自的时刻。手动触发不受影响。窗口应小于相邻时点间隔。': '0 = off (runs the whole pool in the same second). When >0, check-ins, travel, activity reports, and keep-alives are staggered across the window. Manual runs are unaffected. Keep the window shorter than the interval between adjacent time slots.',
    '0 = 只做随机。两个账号撞在同一时段时把后者推开；账号数 × 该值接近窗口时末尾会挤在一起。': '0 = random only. Collisions push the later account forward; if accounts × value approaches the window, the tail crowds.',
    '0 = 不限（补到卡用光）。>0 时每轮连登管家最多用这么多张，剩下的漏签下一轮继续——补签会改账号历史，保守部署可设 1。': '0 = no limit (use make-up cards until they run out). When >0, the streak check-in manager uses at most this many cards per round; remaining missed check-ins carry over to the next round — make-up check-ins change account history, so set this to 1 for a conservative setup.',
    '1-4；调高更快，上游风控暴露面更大': '1-4; higher is faster but exposes more to upstream risk control',
    '留空 / 0 = 按上游推算': 'blank / 0 = derive from upstream',
    '留空 = 不限制': 'blank = no limit',
    '留空 = 沿用现值': 'blank = keep current value',
    '留空 = 每个账号各自按单账号配额计算；需要单独改某个号时每行写 uid=token，如u10249757=190000000': 'blank = each account uses its own quota; to override, write uid=token per line, e.g. u10249757=190000000',
    '每行 uid=token；默认留空，表示每个号都各自按上面的单号配额计算，不是所有号共用一份。': 'One uid=token per line. Blank means every account gets the per-account quota above; they do not share one quota.',
    '86400': '86400',
    '比例': 'Ratio',
    '按上游额度跟随的百分比': 'Percentage following upstream quota',
    '填成固定值': 'Convert to fixed value',
    '按当前填的比例算成一个固定 token 数，之后不再跟随': 'Convert current ratio into a fixed token count; stops following afterwards',
    '备注': 'Note',
    '只给自己看，不影响计算。': 'Only visible to you; does not affect calculations.',
    '选填，例如：给主力模型留余量': 'Optional, e.g. reserve headroom for primary models',
    '例如：deepseek-v4-flash, hy4flash-free': 'e.g. deepseek-v4-flash, hy4flash-free',
    '逗号或换行分隔；留空就按上面的「备用模型来源」自动匹配。': 'Separate with commas or newlines; blank uses the fallback source above.',
    '例如 deepseek-v4.1-flash': 'e.g. deepseek-v4.1-flash',
    '点「预览」看这套设置会算成什么配额、走哪条链。': 'Click "Preview" to see the resulting quota and chain.',
    '删除覆盖': 'Delete override',

    // ── config / bindings / logs ──────────────────────────────────────
    '启用 ': 'Enable ',
    '禁用 ': 'Disable ',
    '已启用': 'Enabled',
    '未启用': 'Disabled',
    '未配置': 'Not configured',
    '已配置': 'Configured',
    '重启生效': 'Restart required',
    '重启后生效': 'Takes effect after restart',
    '保存即热生效': 'Takes effect immediately on save',
    '自动签发': 'Auto issue',
    '手动配置': 'Manual configuration',
    '凭证目录': 'Credential directory',
    '状态文件': 'State file',
    '镜像前缀': 'Mirror prefix',
    '代理地址': 'Proxy address',
    '代理地址 / 订阅内容': 'Proxy address / subscription',
    '代理已保存': 'Proxy saved',
    '代理已删除': 'Proxy deleted',
    '代理池为空': 'Proxy pool is empty',
    '本地内存': 'Local memory',
    'Redis 镜像': 'Redis mirror',
    'Upstash Redis 镜像': 'Upstash Redis mirror',
    '上游繁忙度': 'Upstream busyness',
    '上游目录牌价': 'Upstream catalog price',
    '牌价': 'List price',
    '实扣': 'Charged',
    '实测': 'Measured',
    '推算': 'Estimated',
    '均值': 'Average',
    '峰值': 'Peak',
    '合计': 'Total',
    '总数': 'Total',
    '当前': 'Current',
    '当前视图': 'Current view',
    '数据自': 'Data since',
    '生成于': 'Generated at',
    '探测于': 'Probed at',
    '截至': 'As of',
    '扫描': 'Scanned',
    '文件': 'File',
    '更新中': 'Updating',
    '本地': 'Local',
    '系统': 'System',
    '自动分配': 'Auto-assigned',
    '默认展示最早到期': 'Show soonest expiry first',
    '窗口被日志保留期截断': 'Window truncated by log retention',
    '确认状态异常：': 'Confirm status anomaly: ',
    '无上一窗口对比': 'No previous window to compare',
    '含不限量': 'Includes unlimited',
    '明细见「积分构成」': 'Details in "Credit breakdown"',
    '具体见': 'See ',
    '查看': 'View',
    '查看任务': 'View tasks',
    '打开任务': 'Open task',
    '展开明细': 'Expand details',
    '收起明细': 'Collapse details',
    '仅观察': 'Observe only',
    '会降级': 'May downgrade',
    '未命中 ': 'Miss ',
    '延迟': 'Latency',
    '总额': 'Total',
    '输入': 'Input',
    '输出': 'Output',
    '上下文长度': 'Context length',
    '上下文长度 大 → 小': 'Context length: large → small',
    '支持视觉': 'Supports vision',
    '不支持思考': 'No thinking support',
    '思考': 'Thinking',
    '不显示': 'Hidden',
    '可见': 'Visible',
    '隐藏': 'Hide',
    '显示': 'Show',
    '全部显示': 'Show all',
    'prompt 输入': 'prompt input',
    'completion 输出': 'completion output',
    'prompt（输入）': 'prompt (input)',
    'completion（输出）': 'completion (output)',
    'token/积分': 'token/credits',
    '倍率': 'Rate',
    '倍率上限': 'Rate cap',
    '保底倍率上限': 'Minimum rate cap',
    '价格': 'Price',
    '输出价格': 'Output price',
    '输入价格': 'Input price',
    '固定价': 'Fixed price',
    '按量计费': 'Pay as you go',
    '次数': 'Count',
    '数量': 'Count',
    '耗时': 'Duration',
    '平均耗时': 'Avg duration',
    '首次': 'First',
    '首发': 'First',
    '最新': 'Latest',
    '版本': 'Version',
    '更新': 'Update',
    '发现新版本': 'New version found',
    '当前版本': 'Current version',
    '最新版本': 'Latest version',
    '发布说明': 'Release notes',
    '已是最新版本': 'Already up to date',
    '检查更新': 'Check for updates',
    '立即更新': 'Update now',
    '镜像': 'Mirror',
    '直连（已关闭环境变量代理）': 'Direct (env proxy disabled)',
    '直连（跟随环境变量）': 'Direct (follow env proxy)',
    '代理': 'Proxy',
    '镜像 + 代理': 'Mirror + proxy',
    '失败原因': 'Failure reason',
    '下载': 'Download',
    '归档': 'Archive',
    'JSONL 归档': 'JSONL archive',
    '日志落盘': 'Log store',
    '内存环': 'Memory ring',
    '时间范围': 'Time range',
    '起始时间': 'Start time',
    '结束时间': 'End time',
    '请求记录': 'Request logs',
    '错误事件': 'Error events',
    '事件': 'Events',
    '级别': 'Level',
    '来源': 'Source',
    '时间': 'Time',
    '消息': 'Message',
    '详情': 'Details',
    '清空': 'Clear',
    '全屏': 'Fullscreen',
    '退出全屏': 'Exit fullscreen',
    '下载日志': 'Download logs',
    '导出': 'Export',
    '导入': 'Import',
    '导入账号': 'Import accounts',
    '上传': 'Upload',
    '选择文件': 'Choose file',
    '打开文件': 'Open file',
    '路径': 'Path',
    '工作目录': 'Working directory',
    '保存路径': 'Save path',
    '复制成功': 'Copied',
    '关闭对话框': 'Close dialog',
    '点击查看': 'Click to view',
    '点击此处': 'Click here',
    '点击重试': 'Click to retry',
    '重新加载': 'Reload',
    '重新探测': 'Re-probe',
    '重新登录': 'Sign in again',
    '开始': 'Start',
    '停止': 'Stop',
    '继续': 'Continue',
    '暂停': 'Pause',
    '恢复': 'Resume',
    '立即执行': 'Run now',
    '定时': 'Scheduled',
    '间隔': 'Interval',
    '时区': 'Timezone',
    '频率': 'Frequency',
    '每天': 'Daily',
    '每周': 'Weekly',
    '每月': 'Monthly',
    '小时级': 'Hourly',
    '操作确认': 'Confirm action',
    '提示': 'Notice',
    '提醒': 'Reminder',
    '警告': 'Warning',
    '严重': 'Critical',
    '危险': 'Danger',
    '重要': 'Important',
    '没有找到': 'Not found',

    // ── realm / auth / login ──────────────────────────────────────────
    '全部域': 'All realms',
    '国内': 'CN',
    '国际': 'Global',
    '自动识别': 'Auto detect',
    '账号域': 'Account realm',
    '登录': 'Sign in',
    '扫码登录': 'QR sign-in',
    '浏览器登录': 'Browser sign-in',
    '设备登录': 'Device sign-in',
    '登录成功': 'Signed in',
    '登录失败': 'Sign-in failed',
    '登录已过期': 'Sign-in expired',
    '二维码已过期': 'QR code expired',
    '刷新二维码': 'Refresh QR code',
    '请用 WorkBuddy 扫码': 'Scan with WorkBuddy',
    '等待扫码': 'Waiting for scan',
    '已扫码，请在手机上确认': 'Scanned; confirm on your phone',
    '添加账号': 'Add account',
    '导入': 'Import',
    '凭据文件': 'Credential file',
    '已导入': 'Imported',
    '导入失败': 'Import failed',
    '导入成功': 'Imported',
    '认证': 'Authentication',
    '鉴权': 'Authentication',
    '鉴权失败': 'Authentication failed',
    '鉴权状态': 'Auth status',
    '令牌': 'Token',
    '访问令牌': 'Access token',
    '刷新令牌': 'Refresh token',
    '有效期': 'Validity',
    '已过期': 'Expired',
    '即将过期': 'Expiring soon',
    '过期时间': 'Expiry time',

    // ── misc statuses / messages ──────────────────────────────────────
    '已停止': 'Stopped',
    '已启动': 'Started',
    '未开始': 'Not started',
    '正在运行': 'Running',
    '运行中': 'Running',
    '已运行': 'Ran',
    '正在加载': 'Loading',
    '正在刷新': 'Refreshing',
    '正在保存': 'Saving',
    '正在更新': 'Updating',
    '正在检测': 'Testing',
    '正在扫描': 'Scanning',
    '正在领取': 'Claiming',
    '已刷新': 'Refreshed',
    '已更新': 'Updated',
    '已删除': 'Deleted',
    '已添加': 'Added',
    '已移除': 'Removed',
    '已重置': 'Reset',
    '已启用': 'Enabled',
    '已禁用': 'Disabled',
    '已锁定': 'Locked',
    '已解锁': 'Unlocked',
    '已暂停': 'Paused',
    '已恢复': 'Resumed',
    '已同步': 'Synced',
    '全部同步': 'Sync all',
    '同步': 'Sync',
    '无需操作': 'No action needed',
    '无需更新': 'No update needed',
    '没有更多数据': 'No more data',
    '免费模型': 'Free models',
    '付费模型': 'Paid models',
    '付费': 'Paid',
    '按次': 'Per call',
    '按 token': 'Per token',
    '按量': 'Usage-based',
    '每日': 'Daily',
    '今日剩余': 'Remaining today',
    '剩余': 'Remaining',
    '剩余天数': 'Days remaining',
    '已用': 'Used',
    '已消耗': 'Consumed',
    '已到账': 'Received',
    '到账': 'Received',
    '消耗': 'Consumed',
    '净变化': 'Net change',
    '变化': 'Change',
    '差值': 'Delta',
    '总量': 'Total',
    '明细': 'Details',
    '汇总': 'Summary',
    '概览': 'Overview',
    '原因': 'Reason',
    '结果': 'Result',
    '样本': 'Sample',
    '样本数': 'Samples',
    '时间轴': 'Timeline',
    '时间点': 'Time point',
    '自动刷新': 'Auto refresh',
    '自动暂停': 'Auto pause',
    '自动保存': 'Auto save',
    '不显示': 'Hidden',
    '默认': 'Default',
    '启用': 'Enable',
    '禁用': 'Disable',
    '开启': 'On',
    '关闭': 'Off',
    '是': 'Yes',
    '否': 'No',
    '无': 'None',
    '有': 'Yes',
    '空': 'Empty',
    '全': 'All',
    '共': 'Total',
    '总计': 'Total',
    '已选择': 'Selected',
    '选择': 'Select',
    '未选择': 'Not selected',
    '暂不选择': 'Do not select',
    '款式': 'Style',
    '模式': 'Mode',
    '条数': 'Items',
    '天数': 'Days',
    '账号数': 'Accounts',
    '模型数': 'Models',
    '用户': 'User',
    '会话': 'Session',
    '请求': 'Request',
    '响应': 'Response',
    '输入 tokens': 'Input tokens',
    '输出 tokens': 'Output tokens',
    '缓存命中': 'Cache hit',
    '缓存未命中': 'Cache miss',
    '命中率': 'Hit rate',
    '缓存': 'Cache',
    '速度': 'Speed',
    '延迟': 'Latency',
    '首字': 'TTFT',
    '状态码': 'Status code',
    '错误码': 'Error code',
    '原因：': 'Reason: ',
    '详情：': 'Details: ',
    '结果：': 'Result: ',
    '时间：': 'Time: ',
    '来源：': 'Source: ',
    '账号：': 'Account: ',
    '模型：': 'Model: ',
    '状态：': 'Status: ',
    '总数：': 'Total: ',
    '成功：': 'Success: ',
    '失败：': 'Failed: ',
    '剩余：': 'Remaining: ',
    '可用：': 'Available: ',
    '已用：': 'Used: ',
    '上限：': 'Limit: ',
    '刷新时间：': 'Refreshed at: ',
    '更新时间：': 'Updated at: ',
    '账号池': 'Account pool',
    '所有': 'All',
    '其它': 'Other',
    '其他': 'Other',
    '隐藏列': 'Hidden columns',
    '显示列': 'Visible columns',
    '展开全部': 'Expand all',
    '收起全部': 'Collapse all',
    '展开更多': 'Show more',
    '收起更多': 'Show less',
    '返回顶部': 'Back to top',
    '精确': 'Exact',
    '模糊': 'Fuzzy',
    '包含': 'Contains',
    '等于': 'Equals',
    '大于': 'Greater than',
    '小于': 'Less than',
    '不小于': 'At least',
    '不大于': 'At most',
    '升序': 'Ascending',
    '降序': 'Descending',
    '默认顺序': 'Default order',
    '按时间': 'By time',
    '按名称': 'By name',
    '按状态': 'By status',
    '按账号': 'By account',
    '按模型': 'By model',
    '按分组': 'By group',
    '按地区': 'By region',
    '按数值': 'By value',
    '按次数': 'By count',
    '按消耗': 'By usage',
    '按余额': 'By balance',
    '按到期': 'By expiry',

    // ── confirmations / dialogs ───────────────────────────────────────
    '确认执行？': 'Run?',
    '确认删除？': 'Delete?',
    '确认继续？': 'Continue?',
    '确认切换？': 'Switch?',
    '确认要删除吗？': 'Delete this?',
    '不可恢复': 'This cannot be undone',
    '此操作不可恢复。': 'This cannot be undone.',
    '已取消': 'Cancelled',
    '操作已取消': 'Operation cancelled',
    '正在执行 ': 'Running ',
    '执行中…': 'Running…',
    '执行成功': 'Done',
    '执行失败': 'Failed',
    '将暂停其余 ': 'Pause the remaining ',
    ' 个账号': ' accounts',
    ' 个账号 ': ' accounts ',
    ' 个账号，其中吃紧 ': ' accounts, including constrained ',
    ' 个账号，展开': ' accounts, expand',
    ' 个账号 · ': ' accounts · ',
    ' 个账号</span>': ' accounts</span>',
    ' 个账号</span> ': ' accounts</span> ',
    ' 个可用账号': ' usable accounts',
    ' 个可用号': ' usable accounts',
    ' 个可用 · ': ' usable · ',
    ' 个已暂停': ' paused',
    ' 个已禁用': ' disabled',
    ' 个已禁用（不计入合计）已单列': ' disabled (excluded from total), listed separately',
    ' 个已禁用账号（不可消耗），展开': ' disabled accounts (cannot spend), expand',
    ' 个已暂停（仍计入合计）': ' paused (still counted in total)',
    ' 个不支持 ': ' unsupported ',
    ' 个模型': ' models',
    ' 个模型 · ': ' models · ',
    ' 个模型受限': ' models restricted',
    ' 个模型不支持 ': ' models do not support ',
    ' 个文件': ' files',
    ' 个文件（': ' files (',
    ' 个包': ' packages',
    ' 个包 · 占最高 ': ' packages · highest ',
    ' 个到期日': ' expiry dates',
    ' 个地区 · ': ' regions · ',
    ' 个代理 · ': ' proxies · ',
    ' 个任务': ' tasks',
    ' 个分桶': ' buckets',
    ' 个批次': ' batches',
    ' 个样本点 · 峰值 ': ' sample points · peak ',
    ' 个点 · 峰值 ': ' points · peak ',
    ' 个有实测上限': ' with measured limit',
    ' 个有效样本才会显示。': ' valid samples required to display.',
    ' 个降到 ': ' down to ',
    ' 个被上游拒绝（可重试）': ' rejected by upstream (retryable)',
    ' 个账号的备注': ' account notes',
    ' 个账号的备注：': ' account notes: ',
    ' 个账号的状态（不含 token）': ' account statuses (without token)',
    ' 个账号参与选号。': ' accounts participate in selection.',
    ' 个账号在途占满': ' accounts busy in flight',
    ' 个账号未抽中': ' accounts not selected',
    ' 个账号未获取余额（未计入）': ' accounts without balance (excluded)',
    ' 个账号执行「': ' accounts to run "',
    ' 个账号，展开</button>': ' accounts, expand</button>',
    ' 个（': ' (',
    ' 个）': ')',
    ' 个，': ', ',
    ' 个：': ': ',
    ' 个 · 无效 ': ' · invalid ',
    ' 个 · 重复 ': ' · duplicate ',
    ' 个、打勾 ': ' fixed, selected ',
    ' 个、移除 ': ' removed ',
    ' 个不在当前视图）': ' outside current view)',
    ' 条': ' items',
    ' 条 · 净 ': ' items · net ',
    ' 条，共 ': ' items, total ',
    ' 条，失败 ': ' items, failed ',
    ' 条）': ' items)',
    ' 条：': ' items: ',
    ' 次': ' times',
    ' 次 / ': ' times / ',
    ' 次任务内短间隔命中未计入"': ' short-interval hits within a task were not counted"',
    ' 天 ）': ' days)',
    ' 天）': ' days)',
    ' 天后到期': ' days until expiry',
    ' 天内无到期积分": "<span class="mr-dash">-</span></td>': ' days with no expiring credits">-</td>',
    ' 张': ' cards',
    ' 张券 · ': ' vouchers · ',
    ' 批': ' batches',
    ' 分钟': ' min',
    ' 分钟 / 每轮 ': ' min / round ',
    ' 分钟前': ' minutes ago',
    ' 秒前': ' seconds ago',
    ' 小时前': ' hours ago',
    ' 天前': ' days ago',
    ' 天': ' days',
    ' 小时': ' hours',
    ' 秒': ' s',
    ' 行': ' rows',
    ' 生效': ' effective',
    ' 后重试': ' then retry',
    ' 重启试': ' retries',
    ' 后重试': ' later',
    ' 时间': ' time',
    ' 时': 'h',
    ' 分': 'm',
    ' 万': '0k',
    ' 亿': 'M',
    ' 一次': ' once',
    ' 一轮': ' round',
    ' 次': ' times',
    ' 个': '',
    ' 条': ' items',
    '已选择 ': 'Selected ',
    ' 个': '',
    '操作': 'Action',
    '选择操作': 'Select action',
    '批量操作': 'Batch action',
    '作用于已选账号': 'Applies to selected accounts',
    '对已选 ': 'For selected ',
    ' 个账号执行「': ' accounts, run "',
    '」？': '"?',
    '」的 ': '" in ',
    '」下没有账号': '" has no accounts',
    '」下没有匹配项': '" has no matches',
    '分组「': 'Group "',
    '」的账号': '" accounts',
    '（其中 ': ' (including ',
    ' 个）': ')',
    '」块里改。': '" block.',
    '」按钮（账号级，无需打开本开关）。': '" button (per account; no need to enable this).',
    '」：新增': '": added',
    '」；保存后只影响「': '"; after saving only affects "',
    '「运行日志」按天落盘（': '"Logs" are stored daily (',
    '。改动即时生效。': '. Takes effect immediately.',
    '。自动签发开关需手工修改': '. Auto-issue switch must be changed manually',
    '。确认？': '. Confirm?',
    '。': '.',
    '，': ', ',
    '；': '; ',
    '：': ': ',
    '！': '!',
    '？': '?',
    '（': ' (',
    '）': ')',
    '「': '"',
    '」': '"',
    '、': ', ',
    '→': '→',
    '·': '·',
    '…': '…'
  };

  // Generated table fills long-tail UI text; curated entries above win.
  if (window.__WB_I18N_EN) {
    var merged = Object.assign({}, window.__WB_I18N_EN);
    Object.assign(merged, DICT);
    DICT = merged;
  }
  // Final wording corrections for high-frequency panel terms.
  Object.assign(DICT, {
    '账号池': 'Accounts',
    '积分': 'Credits',
    '均延迟': 'Avg latency',
    '均速率': 'Avg rate',
    '未设上限': 'No limit',
    '（未设上限）': ' (no limit)',
    '探活': 'Probe',
    '付费变体': 'Paid variant',
    '其余': 'More',
    '未观测': 'Not observed',
    '面额': 'Face value',
    '发放': 'Granted',
    '冷却至': 'Cooldown until',
    '选号': 'selection',
    '派单': 'dispatch',
    '冷却': 'Cooldown',
    '先到「账号池」添加账号': 'Go to "Accounts" to add an account',
    '先到左栏新建一条': 'Create a new rule on the left',
    '轴不从 0 起': 'Axis does not start at 0',
    '天内无到期积分': 'days with no expiring credits',
    '次任务内短间隔命中未计入': 'short-interval hits within a task are not counted',
    '切换模型前留意，免费账号可能调不通或排队靠后': 'Note before switching: free accounts may fail or queue behind paid ones',
    '）：切换模型前留意': '): note before switching',
    '免费额度撞顶后用它按积分继续跑（上游 ModelRateLimitCap 下发，官方客户端并进免费那一行）。不在 /v1/models 里，调用时直接点名这个 id': 'Runs on credits after the free quota is exhausted (issued by upstream ModelRateLimitCap; the official client merges it into the free row). Not listed in /v1/models; call this id explicitly.',
    '的免费额度撞顶后用它按积分继续跑': 'Runs on credits after the free quota is exhausted',
    '（/v2/chat/busy 实时；服务端偶发无数据，同一批重查可能变）': ' (/v2/chat/busy live; the server occasionally has no data, so a repeat check may change)',
    '，账号内串行）。': ', serial within an account).',
    '含真实对话的任务耗时较长，确认继续？': 'Tasks containing real conversations take longer. Continue?',
    ' 后重试': ' then retry',
    '当前：跟随系统，点击切换（跟随系统 → 浅色 → 深色）': 'Current: System, click to switch (System → Light → Dark)',
    '跟随系统，点击切换': 'System, click to switch',
    '跟随系统（当前：': 'System (current: ',
    '余额已更新：': 'Balance updated: ',
    '预计 ': 'Eta ',
    '已选 ': 'Selected ',
    '出口：': 'Exit: ',
    '直连': 'Direct'
  });

  // Keys are normalized (trimmed, single-spaced) before sorting so curated
  // entries always override generated ones regardless of source spacing.
  var normalizedDict = Object.create(null);
  Object.keys(DICT).forEach(function (k) {
    var nk = normalize(k);
    if (nk) normalizedDict[nk] = DICT[k];
  });
  DICT = normalizedDict;

  var POST = [
    [/number selection/g, 'account selection'],
    [/current limiting/g, 'rate limiting'],
    [/desensitization/g, 'redaction'],
    [/desensitizing words/g, 'redaction words'],
    [/notice word/g, 'prompt'],
    [/prompt word/g, 'prompt'],
    [/domestic version/g, 'CN'],
    [/international version/g, 'Global'],
    [/all accounts full/g, 'all accounts full'],
    [/\s+([),.;:!?])/g, '$1'],
    [/\s{2,}/g, ' ']
  ];

  var keys = Object.keys(DICT).sort(function (a, b) { return b.length - a.length; });
  var exact = Object.create(null);
  keys.forEach(function (k) { exact[k] = DICT[k]; });

  // Phrase substitution must not split words on ambiguous single characters
  // (e.g. a person's name containing "张" or a lone "条"). Single-char entries
  // remain available to exact lookup only; a small allowlist covers counters
  // and units that commonly appear between a number and a noun.
  var ONE_CHAR_PHRASES = {
    '万': 1, '亿': 1, '条': 1, '次': 1, '天': 1, '时': 1, '分': 1, '秒': 1,
    '批': 1, '行': 1, '域': 1, '券': 1, '项': 1,
    '：': 1, '，': 1, '。': 1, '、': 1, '；': 1, '！': 1, '？': 1,
    '（': 1, '）': 1, '「': 1, '」': 1, '《': 1, '》': 1, '“': 1, '”': 1,
    '…': 1, '—': 1, '·': 1
  };
  var phraseKeys = keys.filter(function (k) {
    return k.length > 1 || ONE_CHAR_PHRASES[k] === 1;
  });
  function escapeRe(s) { return s.replace(/[.*+?^${}()|[\]\\]/g, '\\$&'); }
  var phraseRe = phraseKeys.length
    ? new RegExp(phraseKeys.map(escapeRe).join('|'), 'g')
    : null;
  var ALNUM = /[A-Za-z0-9]/;

  function normalize(s) {
    return String(s == null ? '' : s).replace(/\s+/g, ' ').trim();
  }

  function translateCore(core) {
    if (!core || !CJK.test(core)) return core;
    if (Object.prototype.hasOwnProperty.call(exact, core)) return exact[core];
    if (!phraseRe) return core;
    phraseRe.lastIndex = 0;
    return core.replace(phraseRe, function (m, offset, whole) {
      var val = DICT[m];
      if (val == null) return m;
      var prev = offset > 0 ? whole.charAt(offset - 1) : '';
      var next = offset + m.length < whole.length ? whole.charAt(offset + m.length) : '';
      var pre = '';
      var suf = '';
      if (/^[A-Za-z0-9]/.test(val) && prev && (ALNUM.test(prev) || CJK.test(prev))) pre = ' ';
      if (/[A-Za-z0-9]$/.test(val) && next && ALNUM.test(next)) suf = ' ';
      return pre + val + suf;
    });
  }

  function tr(s) {
    if (lang !== 'en' || typeof s !== 'string' || !CJK.test(s)) return s;
    var m = s.match(/^(\s*)([\s\S]*?)(\s*)$/);
    if (!m) return s;
    var core = normalize(m[2]);
    if (!core) return s;
    var out = translateCore(core);
    if (out === core) return s;
    for (var i = 0; i < POST.length; i++) out = out.replace(POST[i][0], POST[i][1]);
    return m[1] + out + m[3];
  }

  var lang = 'zh';
  try {
    var saved = localStorage.getItem(LS_LANG);
    if (saved === 'en' || saved === 'zh') lang = saved;
  } catch (e) { /* storage unavailable: default zh */ }

  var origText = new WeakMap();
  var transText = new WeakMap();
  var origAttr = new WeakMap();
  var transAttr = new WeakMap();
  var SKIP_TAGS = { SCRIPT: 1, STYLE: 1, NOSCRIPT: 1 };

  function isIgnored(el) {
    return !!(el && el.nodeType === 1 && (el.id === 'btnLang' || el.hasAttribute('data-i18n-ignore')));
  }

  function translateTextNode(node) {
    if (!node || !node.nodeValue) return;
    if (lang !== 'en') return;
    if (!CJK.test(node.nodeValue)) return;
    var cur = node.nodeValue;
    var prevTrans = transText.get(node);
    if (prevTrans !== undefined && prevTrans === cur) return;
    origText.set(node, cur);
    var out = tr(cur);
    if (out !== cur) {
      transText.set(node, out);
      node.nodeValue = out;
    }
  }

  function translateAttr(el, name) {
    if (lang !== 'en' || isIgnored(el) || !el.hasAttribute(name)) return;
    var cur = el.getAttribute(name);
    if (!cur || !CJK.test(cur)) return;
    var tmap = transAttr.get(el) || {};
    if (tmap[name] === cur) return;
    var omap = origAttr.get(el) || {};
    omap[name] = cur;
    origAttr.set(el, omap);
    var out = tr(cur);
    if (out !== cur) {
      tmap[name] = out;
      transAttr.set(el, tmap);
      el.setAttribute(name, out);
    }
  }

  function walk(root, fn) {
    if (!root) return;
    var stack = [root];
    while (stack.length) {
      var n = stack.pop();
      if (n.nodeType === 1) {
        if (SKIP_TAGS[n.tagName] || isIgnored(n)) continue;
        fn(n);
        if (n.childNodes && n.childNodes.length) {
          for (var i = n.childNodes.length - 1; i >= 0; i--) stack.push(n.childNodes[i]);
        }
      } else if (n.nodeType === 3) {
        fn(n);
      }
    }
  }

  function translateNode(n) {
    if (n.nodeType === 3) translateTextNode(n);
    else if (n.nodeType === 1) {
      for (var i = 0; i < ATTRS.length; i++) translateAttr(n, ATTRS[i]);
    }
  }

  function translateTree(root) {
    if (lang !== 'en') return;
    walk(root, translateNode);
  }

  function restoreTree(root) {
    walk(root, function (n) {
      if (n.nodeType === 3) {
        var t = transText.get(n);
        if (t !== undefined && n.nodeValue === t && origText.has(n)) {
          n.nodeValue = origText.get(n);
        }
      } else if (n.nodeType === 1) {
        var tmap = transAttr.get(n);
        if (!tmap) return;
        var omap = origAttr.get(n) || {};
        for (var i = 0; i < ATTRS.length; i++) {
          var a = ATTRS[i];
          if (tmap[a] !== undefined && n.getAttribute(a) === tmap[a] && omap[a] !== undefined) {
            n.setAttribute(a, omap[a]);
          }
        }
      }
    });
  }

  var observer = null;
  function observe() {
    if (typeof MutationObserver === 'undefined') return;
    observer = new MutationObserver(function (records) {
      if (lang !== 'en') return;
      for (var i = 0; i < records.length; i++) {
        var r = records[i];
        if (r.type === 'characterData') {
          translateTextNode(r.target);
        } else if (r.type === 'attributes') {
          if (r.target && r.target.nodeType === 1) translateAttr(r.target, r.attributeName);
        } else if (r.type === 'childList') {
          for (var j = 0; j < r.addedNodes.length; j++) {
            var n = r.addedNodes[j];
            if (n.nodeType === 3) translateTextNode(n);
            else if (n.nodeType === 1) {
              translateNode(n);
              translateTree(n);
            }
          }
        }
      }
    });
    observer.observe(document.documentElement, {
      subtree: true,
      childList: true,
      characterData: true,
      attributes: true,
      attributeFilter: ATTRS
    });
  }

  function updateToggle() {
    var btn = document.getElementById('btnLang');
    if (!btn) return;
    btn.textContent = lang === 'en' ? 'ZH' : 'EN';
    btn.setAttribute('title', lang === 'en' ? '切换到中文' : 'Switch to English');
    btn.setAttribute('aria-label', lang === 'en' ? '切换到中文' : 'Switch to English');
  }

  function applyLang(next) {
    if (next !== 'en' && next !== 'zh') return;
    var prev = lang;
    lang = next;
    document.documentElement.setAttribute('lang', lang === 'en' ? 'en' : 'zh-CN');
    if (lang === 'en') {
      if (observer) observer.disconnect();
      translateTree(document.documentElement);
      if (observer) observer.observe(document.documentElement, {
        subtree: true, childList: true, characterData: true, attributes: true, attributeFilter: ATTRS
      });
    } else if (prev === 'en') {
      if (observer) observer.disconnect();
      restoreTree(document.documentElement);
      if (observer) observer.observe(document.documentElement, {
        subtree: true, childList: true, characterData: true, attributes: true, attributeFilter: ATTRS
      });
    }
    updateToggle();
  }

  function setLang(next) {
    applyLang(next);
    try { localStorage.setItem(LS_LANG, lang); } catch (e) { /* ignore */ }
  }

  // Native dialogs are not DOM nodes; translate their text before display.
  var nativeConfirm = window.confirm;
  var nativeAlert = window.alert;
  var nativePrompt = window.prompt;
  if (typeof nativeConfirm === 'function') {
    window.confirm = function (msg) { return nativeConfirm.call(window, tr(String(msg))); };
  }
  if (typeof nativeAlert === 'function') {
    window.alert = function (msg) { return nativeAlert.call(window, tr(String(msg))); };
  }
  if (typeof nativePrompt === 'function') {
    window.prompt = function (msg, def) { return nativePrompt.call(window, tr(String(msg)), def); };
  }

  window.wbI18n = {
    get lang() { return lang; },
    setLang: setLang,
    t: function (s) {
      // Allow explicit translation calls regardless of active language.
      if (typeof s !== 'string' || !CJK.test(s)) return s;
      var m = s.match(/^(\s*)([\s\S]*?)(\s*)$/);
      if (!m) return s;
      var out = translateCore(normalize(m[2]));
      for (var i = 0; i < POST.length; i++) out = out.replace(POST[i][0], POST[i][1]);
      return m[1] + out + m[3];
    },
    reloadDom: function () {
      if (lang === 'en') translateTree(document.documentElement);
    }
  };

  document.documentElement.setAttribute('lang', lang === 'en' ? 'en' : 'zh-CN');
  observe();
  updateToggle();
  if (lang === 'en') translateTree(document.documentElement);
  var btnLang = document.getElementById('btnLang');
  if (btnLang) {
    btnLang.addEventListener('click', function () {
      setLang(lang === 'en' ? 'zh' : 'en');
    });
  }
})();
