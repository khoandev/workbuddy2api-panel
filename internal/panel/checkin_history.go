// checkin_history.go persists check-in dates and the last successful activity
// snapshot per account. Writes go through internal/storage, so deployments with
// WB2A_POSTGRES_URI store the JSON object in PostgreSQL just like state.json.
package panel

import (
	"encoding/json"
	"errors"
	"io/fs"
	"log"
	"sync"
	"time"

	"github.com/misakano7545/workbuddy2api-panel/internal/cst"
	"github.com/misakano7545/workbuddy2api-panel/internal/storage"
)

const checkinHistoryVersion = 1

type checkinHistoryEntry struct {
	Dates []string `json:"dates"`

	LastActive          bool   `json:"last_active"`
	LastTodayCheckedIn  bool   `json:"last_today_checked_in"`
	LastStreakDays      int64  `json:"last_streak_days,omitempty"`
	LastDailyCredit     int64  `json:"last_daily_credit,omitempty"`
	LastTodayCredit     int64  `json:"last_today_credit,omitempty"`
	LastWeekCheckinDays int64  `json:"last_week_checkin_days,omitempty"`
	LastTotalCredits    int64  `json:"last_total_credits,omitempty"`
	LastEndTime         string `json:"last_end_time,omitempty"`
	LastStatusDate      string `json:"last_status_date,omitempty"`
	UpdatedAt           string `json:"updated_at,omitempty"`
}

type checkinHistoryFile struct {
	Version  int                             `json:"version"`
	Saved    string                          `json:"saved,omitempty"`
	Accounts map[string]*checkinHistoryEntry `json:"accounts"`
}

// checkinHistoryStore is the in-memory merged history with optional file
// persistence. Empty path = memory only (tests).
type checkinHistoryStore struct {
	mu       sync.Mutex
	path     string
	accounts map[string]*checkinHistoryEntry
}

func newCheckinHistoryStore(path string) *checkinHistoryStore {
	s := &checkinHistoryStore{path: path, accounts: map[string]*checkinHistoryEntry{}}
	s.load()
	return s
}

func (s *checkinHistoryStore) load() {
	if s.path == "" {
		return
	}
	raw, err := storage.ReadSafe(s.path, nil)
	if err != nil {
		if !errors.Is(err, fs.ErrNotExist) {
			log.Printf("[panel] read checkin history %s failed, starting empty: %v", storage.DisplayPath(s.path), err)
		}
		return
	}
	var f checkinHistoryFile
	if err := json.Unmarshal(raw, &f); err != nil {
		log.Printf("[panel] parse checkin history %s failed, starting empty: %v", storage.DisplayPath(s.path), err)
		return
	}
	if f.Accounts != nil {
		s.accounts = f.Accounts
	}
}

// Apply records the last successful upstream snapshot per account and restores
// that snapshot on error rows (so a failed refresh still shows the last known
// real values). Successful rows keep exactly what upstream returned: no local
// union of dates. Upstream checkin_dates is scoped to the current activity
// period and exposes no all-time check-in count, so merging old dates would
// display history/counts the official app never shows.
func (s *checkinHistoryStore) Apply(rows []checkinStatusAccount, now time.Time) {
	if s == nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()

	dirty := false
	statusDate := cst.Day(now)
	updatedAt := now.Format(time.RFC3339)
	for i := range rows {
		row := &rows[i]
		entry := s.accounts[row.UID]

		if row.Err != "" {
			if entry != nil {
				row.Active = entry.LastActive
				row.TodayCheckedIn = entry.LastTodayCheckedIn
				row.StreakDays = entry.LastStreakDays
				row.DailyCredit = entry.LastDailyCredit
				row.TodayCredit = entry.LastTodayCredit
				row.WeekCheckinDays = entry.LastWeekCheckinDays
				row.TotalCredits = entry.LastTotalCredits
				row.EndTime = entry.LastEndTime
				row.CheckinDates = append([]string(nil), entry.Dates...)
			}
			continue
		}

		if entry == nil {
			entry = &checkinHistoryEntry{}
			s.accounts[row.UID] = entry
		}
		dates := append([]string(nil), row.CheckinDates...)
		datesChanged := !equalStrings(entry.Dates, dates)
		entry.Dates = dates

		statusChanged := entry.LastActive != row.Active ||
			entry.LastTodayCheckedIn != row.TodayCheckedIn ||
			entry.LastStreakDays != row.StreakDays ||
			entry.LastDailyCredit != row.DailyCredit ||
			entry.LastTodayCredit != row.TodayCredit ||
			entry.LastWeekCheckinDays != row.WeekCheckinDays ||
			entry.LastTotalCredits != row.TotalCredits ||
			entry.LastEndTime != row.EndTime ||
			entry.LastStatusDate != statusDate
		if statusChanged {
			entry.LastActive = row.Active
			entry.LastTodayCheckedIn = row.TodayCheckedIn
			entry.LastStreakDays = row.StreakDays
			entry.LastDailyCredit = row.DailyCredit
			entry.LastTodayCredit = row.TodayCredit
			entry.LastWeekCheckinDays = row.WeekCheckinDays
			entry.LastTotalCredits = row.TotalCredits
			entry.LastEndTime = row.EndTime
			entry.LastStatusDate = statusDate
		}
		if statusChanged || datesChanged {
			entry.UpdatedAt = updatedAt
			dirty = true
		}

		row.CheckinDates = append([]string(nil), dates...)
	}
	if dirty {
		s.saveLocked(now)
	}
}

func (s *checkinHistoryStore) saveLocked(now time.Time) {
	if s.path == "" {
		return
	}
	raw, err := json.Marshal(checkinHistoryFile{
		Version:  checkinHistoryVersion,
		Saved:    now.Format(time.RFC3339),
		Accounts: s.accounts,
	})
	if err != nil {
		log.Printf("[panel] marshal checkin history failed: %v", err)
		return
	}
	if err := storage.WriteKeep(s.path, raw, 0o600); err != nil {
		log.Printf("[panel] write checkin history %s failed: %v", storage.DisplayPath(s.path), err)
	}
}

func equalStrings(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}
