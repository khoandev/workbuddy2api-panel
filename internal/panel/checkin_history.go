// checkin_history.go persists check-in dates and the last successful activity
// snapshot per account. Writes go through internal/storage, so deployments with
// WB2A_POSTGRES_URI store the JSON object in PostgreSQL just like state.json.
package panel

import (
	"encoding/json"
	"errors"
	"io/fs"
	"log"
	"sort"
	"strings"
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

// Apply merges each account's fetched dates into the stored history and fills
// TotalCheckins / persisted CheckinDates on every row, including error rows
// (so a failed refresh still shows the known history and cumulative count).
func (s *checkinHistoryStore) Apply(rows []checkinStatusAccount, now time.Time) {
	if s == nil {
		for i := range rows {
			rows[i].TotalCheckins = len(rows[i].CheckinDates)
		}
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
				row.CheckinDates = append([]string(nil), entry.Dates...)
				row.TotalCheckins = len(entry.Dates)
			} else {
				row.TotalCheckins = len(row.CheckinDates)
			}
			continue
		}

		if entry == nil {
			entry = &checkinHistoryEntry{}
			s.accounts[row.UID] = entry
		}
		merged := mergeCheckinDates(entry.Dates, row.CheckinDates)
		datesChanged := !equalStrings(entry.Dates, merged)
		entry.Dates = merged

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

		row.CheckinDates = append([]string(nil), entry.Dates...)
		row.TotalCheckins = len(entry.Dates)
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

// mergeCheckinDates unions old and new dates, dedupes, and sorts newest first.
func mergeCheckinDates(oldDates, newDates []string) []string {
	seen := make(map[string]struct{}, len(oldDates)+len(newDates))
	out := make([]string, 0, len(oldDates)+len(newDates))
	for _, list := range [][]string{oldDates, newDates} {
		for _, raw := range list {
			d := strings.TrimSpace(raw)
			if d == "" {
				continue
			}
			if _, ok := seen[d]; ok {
				continue
			}
			seen[d] = struct{}{}
			out = append(out, d)
		}
	}
	sort.Sort(sort.Reverse(sort.StringSlice(out)))
	return out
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
