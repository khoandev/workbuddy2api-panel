package panel

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/misakano7545/workbuddy2api-panel/internal/auth"
	"github.com/misakano7545/workbuddy2api-panel/internal/pool"
)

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
