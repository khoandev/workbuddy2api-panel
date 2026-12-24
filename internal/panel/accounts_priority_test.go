package panel

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/misakano7545/workbuddy2api-panel/internal/auth"
	"github.com/misakano7545/workbuddy2api-panel/internal/pool"
)

// TestAccountPriorityManyEndpoint 批量优先级接口：一次请求设置多个账号，未知 uid 跳过，
// 缺字段/空列表/越界/坏 JSON 回 400。
func TestAccountPriorityManyEndpoint(t *testing.T) {
	pl := pool.New("")
	pl.Add(&auth.Auth{UID: "u1"})
	pl.Add(&auth.Auth{UID: "u2"})
	p := New(Config{Version: "test", APIKey: "k", Pool: pl})

	call := func(path, body string) *httptest.ResponseRecorder {
		req := httptest.NewRequest("POST", path, strings.NewReader(body))
		req.Header.Set("Authorization", "Bearer k")
		rec := httptest.NewRecorder()
		p.ServeHTTP(rec, req)
		return rec
	}

	rec := call("/panel/api/accounts/priority", `{"uids":["u1","u2","nope"],"priority":4}`)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"updated":2`) {
		t.Fatalf("批量设置应 200 且 updated=2, got %d (%s)", rec.Code, rec.Body.String())
	}
	for _, uid := range []string{"u1", "u2"} {
		if st, _ := pl.Status(uid); st.CallPriority != 4 {
			t.Fatalf("%s 优先级应为 4, 实际 %d", uid, st.CallPriority)
		}
	}
	for _, body := range []string{
		`{"uids":[],"priority":4}`,
		`{"uids":["u1"]}`,
		`{"uids":["u1"],"priority":6}`,
		`{"uids":["u1"],"priority":-2}`,
		`not-json`,
	} {
		if rec := call("/panel/api/accounts/priority", body); rec.Code != http.StatusBadRequest {
			t.Fatalf("非法批量请求 %s 应 400, got %d (%s)", body, rec.Code, rec.Body.String())
		}
	}
}

// TestAccountPriorityEndpoint 优先级接口挂上了路由：合法值落池并回显，越界/缺字段/坏 JSON 400，
// 未知账号 404。
func TestAccountPriorityEndpoint(t *testing.T) {
	pl := pool.New("")
	pl.Add(&auth.Auth{UID: "u1"})
	p := New(Config{Version: "test", APIKey: "k", Pool: pl})

	call := func(path, body string) *httptest.ResponseRecorder {
		req := httptest.NewRequest("POST", path, strings.NewReader(body))
		req.Header.Set("Authorization", "Bearer k")
		rec := httptest.NewRecorder()
		p.ServeHTTP(rec, req)
		return rec
	}

	rec := call("/panel/api/accounts/u1/priority", `{"priority":5}`)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"priority":5`) {
		t.Fatalf("设置优先级应 200 并回显 5, got %d (%s)", rec.Code, rec.Body.String())
	}
	if st, _ := pl.Status("u1"); st.CallPriority != 5 {
		t.Fatalf("池里没落优先级: %d", st.CallPriority)
	}
	if rec := call("/panel/api/accounts/u1/priority", `{"priority":-1}`); rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"priority":-1`) {
		t.Fatalf("设置 -1 应 200, got %d (%s)", rec.Code, rec.Body.String())
	}
	for _, body := range []string{`{"priority":6}`, `{"priority":-2}`, `{}`, `not-json`} {
		if rec := call("/panel/api/accounts/u1/priority", body); rec.Code != http.StatusBadRequest {
			t.Fatalf("非法请求 %s 应 400, got %d (%s)", body, rec.Code, rec.Body.String())
		}
	}
	if rec := call("/panel/api/accounts/nope/priority", `{"priority":0}`); rec.Code != http.StatusNotFound {
		t.Fatalf("未知账号应 404, got %d (%s)", rec.Code, rec.Body.String())
	}
}
