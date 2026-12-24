// checkin_status.go provides the read-only daily check-in status view for the
// task center: one row per enabled personal account (CN and global), with the
// upstream activity status and the list of checked-in dates.
//
// Why upstream is the source of truth: pool.CheckinDone only records check-ins
// issued by this gateway. A user who checked in from the official client or the
// mobile app has nothing in the local state; today_checked_in and checkin_dates
// from the upstream activity endpoint cover both paths.
//
// Caching follows tasklive.go: the round runs in the background, the request
// waits at most checkinStatusWait, and fresh=1 has a floor so repeated clicks
// cannot turn the dashboard into an upstream load test.
package panel

import (
	"net/http"
	"sync"
	"time"

	"github.com/misakano7545/workbuddy2api-panel/internal/auth"
	"github.com/misakano7545/workbuddy2api-panel/internal/upstream"
)

const checkinStatusTTL = 60 * time.Second

// checkinStatusFreshFloor is the fresh=1 minimum age; a variable so tests can
// compress it.
var checkinStatusFreshFloor = 15 * time.Second

// checkinStatusWait bounds how long a request waits for a running round.
var checkinStatusWait = 25 * time.Second

// checkinStatusAccount is one account row returned by tasks/checkin.
type checkinStatusAccount struct {
	UID             string   `json:"uid"`
	Nickname        string   `json:"nickname"`
	Realm           string   `json:"realm"`
	CheckinDone     bool     `json:"checkin_done"`
	Active          bool     `json:"active"`
	TodayCheckedIn  bool     `json:"today_checked_in"`
	StreakDays      int64    `json:"streak_days"`
	DailyCredit     int64    `json:"daily_credit"`
	TodayCredit     int64    `json:"today_credit"`
	WeekCheckinDays int64    `json:"week_checkin_days"`
	TotalCredits    int64    `json:"total_credits"`
	CheckinDates    []string `json:"checkin_dates,omitempty"`
	TotalCheckins   int      `json:"total_checkins"`
	EndTime         string   `json:"end_time,omitempty"`
	Err             string   `json:"error,omitempty"`
}

// checkinStatusCache is the task center check-in snapshot (owned by Panel).
// The zero value is usable.
type checkinStatusCache struct {
	mu      sync.Mutex
	at      time.Time
	rows    []checkinStatusAccount
	running chan struct{}
	dirty   bool
}

// checkinStatusSnapshot returns the cached snapshot and starts a background
// round when stale. If no snapshot exists yet, or fresh is requested, the
// caller waits up to checkinStatusWait for the running round.
func (p *Panel) checkinStatusSnapshot(fresh bool) (rows []checkinStatusAccount, at time.Time, waited, refreshing bool) {
	c := &p.checkinStatus
	c.mu.Lock()
	age := time.Since(c.at)
	stale := c.at.IsZero() || age >= checkinStatusTTL || (fresh && age >= checkinStatusFreshFloor)
	if stale && c.running == nil {
		done := make(chan struct{})
		c.running = done
		go func() {
			rows := p.collectCheckinStatus()
			c.mu.Lock()
			at := time.Now()
			if c.dirty {
				// 本轮查询期间发生了签到写入：这轮结果可能早于签到，年龄归零让下一次读取重新拉取。
				at = time.Time{}
				c.dirty = false
			}
			c.rows, c.at, c.running = rows, at, nil
			c.mu.Unlock()
			close(done)
		}()
	}
	done := c.running
	wait := done != nil && (c.at.IsZero() || fresh)
	c.mu.Unlock()

	if wait {
		waited = true
		select {
		case <-done:
		case <-time.After(checkinStatusWait):
		}
	}
	c.mu.Lock()
	rows, at, refreshing = c.rows, c.at, c.running != nil
	c.mu.Unlock()
	return rows, at, waited, refreshing
}

// invalidateCheckinStatus marks the cached snapshot stale. Call after a
// check-in changes an account's state so the next read re-queries upstream
// instead of serving pre-check-in data (even inside the fresh floor).
func (p *Panel) invalidateCheckinStatus() {
	c := &p.checkinStatus
	c.mu.Lock()
	c.at = time.Time{}
	if c.running != nil {
		c.dirty = true
	}
	c.mu.Unlock()
}

// tasksCheckinStatus handles GET /panel/api/tasks/checkin?fresh=1.
func (p *Panel) tasksCheckinStatus(w http.ResponseWriter, r *http.Request) {
	rows, at, waited, refreshing := p.checkinStatusSnapshot(r.URL.Query().Get("fresh") == "1")
	age := 0
	if !at.IsZero() {
		age = int(time.Since(at).Seconds())
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok": true, "cached": !waited || refreshing, "age_sec": age, "refreshing": refreshing,
		"ttl_sec": int(checkinStatusTTL.Seconds()), "accounts": rows,
	})
}

// collectCheckinStatus queries all enabled personal accounts concurrently.
// Enterprise and API-key accounts have no check-in activity and are skipped;
// global accounts are included.
func (p *Panel) collectCheckinStatus() []checkinStatusAccount {
	stats := p.cfg.Pool.List()
	out := make([]checkinStatusAccount, len(stats))
	sem := make(chan struct{}, taskLiveConcurrency)
	var wg sync.WaitGroup

	for i, st := range stats {
		if st.Disabled {
			continue
		}
		a := p.cfg.Pool.AuthByUID(st.UID)
		if a == nil || !a.SupportsPersonalEndpoints() {
			continue
		}
		done := st.CheckinDone
		wg.Add(1)
		go func(i int, a *auth.Auth, done bool) {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()
			row := checkinStatusOf(p.cfg.Upstream, a)
			row.CheckinDone = done
			out[i] = row
		}(i, a, done)
	}
	wg.Wait()

	rows := make([]checkinStatusAccount, 0, len(out))
	for _, row := range out {
		if row.UID != "" {
			rows = append(rows, row)
		}
	}
	p.checkinHist.Apply(rows, time.Now())
	return rows
}

// checkinStatusOf queries one account; upstream failure is isolated to the row.
func checkinStatusOf(c *upstream.Client, a *auth.Auth) checkinStatusAccount {
	row := checkinStatusAccount{UID: a.UID, Nickname: a.Nickname, Realm: a.Realm()}
	st, err := c.GetCheckinActivityStatus(a)
	if err != nil {
		row.Err = err.Error()
		return row
	}
	row.Active = st.Active
	row.TodayCheckedIn = st.TodayCheckedIn
	row.StreakDays = st.StreakDays
	row.DailyCredit = st.DailyCredit
	row.TodayCredit = st.TodayCredit
	row.WeekCheckinDays = st.WeekCheckinDays
	row.TotalCredits = st.TotalCredits
	row.CheckinDates = st.CheckinDates
	row.EndTime = st.EndTime
	return row
}
