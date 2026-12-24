package panel

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/misakano7545/workbuddy2api-panel/internal/pool"
	"github.com/misakano7545/workbuddy2api-panel/internal/upstream"
)

// checkinStatusFake serves checkin-activity-status per X-User-Id.
type checkinStatusFake struct {
	calls   atomic.Int32
	failUID string
	cnDates []string
}

func (f *checkinStatusFake) handler(w http.ResponseWriter, r *http.Request) {
	if !strings.HasSuffix(r.URL.Path, "/checkin-activity-status") {
		http.NotFound(w, r)
		return
	}
	f.calls.Add(1)
	uid := r.Header.Get("X-User-Id")
	if f.failUID != "" && uid == f.failUID {
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = w.Write([]byte(`{"code":401,"msg":"token expired"}`))
		return
	}
	if uid == "global-1" {
		_, _ = w.Write([]byte(`{"code":0,"msg":"OK","data":{"active":true,"today_checked_in":false,` +
			`"streak_days":0,"daily_credit":50,"today_credit":0,"checkin_dates":[],` +
			`"week_checkin_days":0,"total_credits":0,"end_time":"2026-12-31 23:59:59"}}`))
		return
	}
	dates := []string{"2026-12-24", "2026-12-23"}
	if f.cnDates != nil {
		dates = f.cnDates
	}
	rawDates, _ := json.Marshal(dates)
	_, _ = fmt.Fprintf(w, `{"code":0,"msg":"OK","data":{"active":true,"today_checked_in":true,`+
		`"streak_days":3,"daily_credit":100,"today_credit":100,"checkin_dates":%s,`+
		`"week_checkin_days":2,"total_credits":300,"end_time":"2026-12-31 23:59:59"}}`, rawDates)
}

func newCheckinStatusPanel(t *testing.T, f *checkinStatusFake) *Panel {
	return newCheckinStatusPanelAt(t, f, "")
}

func newCheckinStatusPanelAt(t *testing.T, f *checkinStatusFake, historyFile string) *Panel {
	t.Helper()
	useRealmForTest(t)
	srv := httptest.NewServer(http.HandlerFunc(f.handler))
	t.Cleanup(srv.Close)

	up := upstream.New()
	up.HTTP = srv.Client()
	up.ChatBaseCN, up.BillingBaseCN = srv.URL, srv.URL
	up.ChatBaseGlobal, up.BillingBaseGlobal = srv.URL, srv.URL

	p := pool.New("")
	p.Add(testRealmAuth(t, "cn-1", "cn"))
	p.Add(testRealmAuth(t, "global-1", "global"))
	return New(Config{Pool: p, Upstream: up, CheckinHistoryFile: historyFile})
}

func getCheckinStatusJSON(t *testing.T, p *Panel, url string) map[string]any {
	t.Helper()
	rec := httptest.NewRecorder()
	p.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, url, nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("%s status=%d body=%s", url, rec.Code, rec.Body.String())
	}
	var out map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	return out
}

func checkinRowOf(out map[string]any, uid string) map[string]any {
	accts, _ := out["accounts"].([]any)
	for _, a := range accts {
		if m := a.(map[string]any); m["uid"] == uid {
			return m
		}
	}
	return nil
}

func TestTasksCheckinStatusIncludesGlobalAndHistory(t *testing.T) {
	var f checkinStatusFake
	p := newCheckinStatusPanel(t, &f)

	out := getCheckinStatusJSON(t, p, "/panel/api/tasks/checkin")
	accts, _ := out["accounts"].([]any)
	if len(accts) != 2 {
		t.Fatalf("accounts=%d want 2 (CN + global)", len(accts))
	}
	cn := checkinRowOf(out, "cn-1")
	if cn == nil || cn["realm"] != "cn" || cn["today_checked_in"] != true ||
		cn["streak_days"].(float64) != 3 || cn["daily_credit"].(float64) != 100 ||
		cn["week_checkin_days"].(float64) != 2 || cn["total_credits"].(float64) != 300 {
		t.Fatalf("cn row mismatch: %+v", cn)
	}
	dates, _ := cn["checkin_dates"].([]any)
	if len(dates) != 2 || dates[0] != "2026-12-24" || dates[1] != "2026-12-23" {
		t.Fatalf("checkin_dates mismatch: %+v", cn["checkin_dates"])
	}
	if cn["total_checkins"].(float64) != 2 {
		t.Fatalf("cn total_checkins=%v want 2", cn["total_checkins"])
	}
	global := checkinRowOf(out, "global-1")
	if global == nil || global["realm"] != "global" || global["active"] != true ||
		global["today_checked_in"] != false || global["daily_credit"].(float64) != 50 {
		t.Fatalf("global row mismatch: %+v", global)
	}
	if global["total_checkins"].(float64) != 0 {
		t.Fatalf("global total_checkins=%v want 0", global["total_checkins"])
	}
	if f.calls.Load() != 2 {
		t.Fatalf("upstream calls=%d want 2", f.calls.Load())
	}
}

func TestTasksCheckinStatusCacheAndFreshFloor(t *testing.T) {
	var f checkinStatusFake
	p := newCheckinStatusPanel(t, &f)

	getCheckinStatusJSON(t, p, "/panel/api/tasks/checkin")
	if f.calls.Load() != 2 {
		t.Fatalf("first round calls=%d want 2", f.calls.Load())
	}
	out := getCheckinStatusJSON(t, p, "/panel/api/tasks/checkin")
	if out["cached"] != true || f.calls.Load() != 2 {
		t.Fatalf("TTL should reuse cache: cached=%v calls=%d", out["cached"], f.calls.Load())
	}
	// fresh=1 inside the floor must still return the cache.
	out = getCheckinStatusJSON(t, p, "/panel/api/tasks/checkin?fresh=1")
	if out["cached"] != true || f.calls.Load() != 2 {
		t.Fatalf("fresh inside floor should reuse cache: cached=%v calls=%d", out["cached"], f.calls.Load())
	}
	// 签到写入后缓存作废：即使还在 fresh floor 内也要重新查询上游。
	p.invalidateCheckinStatus()
	out = getCheckinStatusJSON(t, p, "/panel/api/tasks/checkin?fresh=1")
	if out["cached"] != false || f.calls.Load() != 4 {
		t.Fatalf("invalidate should force a fresh round: cached=%v calls=%d", out["cached"], f.calls.Load())
	}

	old := checkinStatusFreshFloor
	checkinStatusFreshFloor = 0
	t.Cleanup(func() { checkinStatusFreshFloor = old })
	out = getCheckinStatusJSON(t, p, "/panel/api/tasks/checkin?fresh=1")
	if out["cached"] != false || f.calls.Load() != 6 {
		t.Fatalf("fresh past floor should query upstream: cached=%v calls=%d", out["cached"], f.calls.Load())
	}
}

func TestTasksCheckinStatusIsolatesAccountFailureAndSkipsUnsupported(t *testing.T) {
	var f checkinStatusFake
	p := newCheckinStatusPanel(t, &f)
	f.failUID = "cn-1"
	// Unsupported account types must not be queried or returned.
	ent := testRealmAuth(t, "ent-1", "cn")
	ent.EnterpriseID = "ent"
	p.cfg.Pool.Add(ent)
	apiKey := testRealmAuth(t, "key-1", "cn")
	apiKey.AccessToken = "ck_test_key"
	p.cfg.Pool.Add(apiKey)
	p.cfg.Pool.NoteCheckinDone("cn-1")

	out := getCheckinStatusJSON(t, p, "/panel/api/tasks/checkin")
	accts, _ := out["accounts"].([]any)
	if len(accts) != 2 {
		t.Fatalf("accounts=%d want 2 (unsupported skipped)", len(accts))
	}
	if checkinRowOf(out, "ent-1") != nil || checkinRowOf(out, "key-1") != nil {
		t.Fatalf("unsupported accounts should be omitted: %+v", accts)
	}
	bad := checkinRowOf(out, "cn-1")
	if bad == nil || bad["error"] == nil || bad["error"] == "" {
		t.Fatalf("failed account should carry error: %+v", bad)
	}
	if bad["checkin_done"] != true {
		t.Fatalf("local checkin_done should survive upstream failure: %+v", bad)
	}
	good := checkinRowOf(out, "global-1")
	if good == nil || good["error"] != nil || good["today_checked_in"] != false {
		t.Fatalf("healthy global account should stay intact: %+v", good)
	}
	if f.calls.Load() != 2 {
		t.Fatalf("unsupported accounts must not hit upstream: calls=%d", f.calls.Load())
	}
}

func TestTasksCheckinStatusPersistsAndMergesHistory(t *testing.T) {
	path := filepath.Join(t.TempDir(), "checkin-history.json")

	var f1 checkinStatusFake
	p1 := newCheckinStatusPanelAt(t, &f1, path)
	out := getCheckinStatusJSON(t, p1, "/panel/api/tasks/checkin")
	cn := checkinRowOf(out, "cn-1")
	if cn == nil || cn["total_checkins"].(float64) != 2 {
		t.Fatalf("first round history=%+v want total_checkins=2", cn)
	}

	// New process (same file) sees only one new upstream date; merged history
	// must retain the old dates and include the new one.
	f2 := checkinStatusFake{cnDates: []string{"2026-12-25"}}
	p2 := newCheckinStatusPanelAt(t, &f2, path)
	out = getCheckinStatusJSON(t, p2, "/panel/api/tasks/checkin")
	cn = checkinRowOf(out, "cn-1")
	if cn == nil || cn["total_checkins"].(float64) != 3 {
		t.Fatalf("merged history=%+v want total_checkins=3", cn)
	}
	dates, _ := cn["checkin_dates"].([]any)
	if len(dates) != 3 || dates[0] != "2026-12-25" || dates[1] != "2026-12-24" || dates[2] != "2026-12-23" {
		t.Fatalf("merged dates mismatch: %+v", dates)
	}

	// Upstream failure still returns persisted history/count alongside error.
	f3 := checkinStatusFake{failUID: "cn-1"}
	p3 := newCheckinStatusPanelAt(t, &f3, path)
	out = getCheckinStatusJSON(t, p3, "/panel/api/tasks/checkin")
	cn = checkinRowOf(out, "cn-1")
	if cn == nil || cn["error"] == nil || cn["error"] == "" {
		t.Fatalf("failed refresh should report error: %+v", cn)
	}
	if cn["total_checkins"].(float64) != 3 {
		t.Fatalf("failed refresh lost total_checkins: %+v", cn)
	}
	dates, _ = cn["checkin_dates"].([]any)
	if len(dates) != 3 || dates[0] != "2026-12-25" {
		t.Fatalf("failed refresh lost persisted dates: %+v", cn)
	}
}
