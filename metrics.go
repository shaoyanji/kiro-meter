package main

import (
	"math"
	"sort"
	"strings"
	"time"
)

const dateLayout = "2006-01-02"

// Job mirrors one element of kiro_list jobs[].
type Job struct {
	JobID           string `json:"job_id"`
	Status          string `json:"status"`
	Engine          string `json:"engine"`
	Repo            string `json:"repo"`
	SessionID       string `json:"session_id"`
	CreatedAt       string `json:"created_at"`
	FinishedAt      string `json:"finished_at"`
	DurationMS      *int64 `json:"duration_ms"`
	ExitCode        *int   `json:"exit_code"`
	OutputBytes     int64  `json:"output_bytes"`
	OutputTruncated bool   `json:"output_truncated"`
	PromptPreview   string `json:"prompt_preview"`
}

// DayStat is the per-day (UTC, by created_at) breakdown.
type DayStat struct {
	Date   string `json:"date"`
	Total  int    `json:"total"`
	Done   int    `json:"done"`
	Failed int    `json:"failed"`
}

// Budget describes the window to the target date.
type Budget struct {
	Until        string  `json:"until"`
	DaysLeft     int     `json:"days_left"`
	JobsPerDay   float64 `json:"jobs_per_day"`
	MaxJobsDay   int     `json:"max_jobs_per_day"`
	CapSet       bool    `json:"cap_set"`
	CapExceeded  bool    `json:"cap_exceeded"`
	ObservedDays int     `json:"observed_days"`
}

// Metrics is the aggregate of a job list.
type Metrics struct {
	Total           int            `json:"total"`
	Done            int            `json:"done"`
	Failed          int            `json:"failed"`
	Running         int            `json:"running"`
	Queued          int            `json:"queued"`
	Canceled        int            `json:"canceled"`
	Other           int            `json:"other"`
	TotalDurationMS int64          `json:"total_duration_ms"`
	MedianDuration  int64          `json:"median_duration_ms"`
	OutputBytes     int64          `json:"output_bytes"`
	OutputTruncated int            `json:"output_truncated"`
	Sessions        int            `json:"sessions"`
	Repos           map[string]int `json:"repos"`
	FailureRate     float64        `json:"failure_rate"`
	PerDay          []DayStat      `json:"per_day"`
}

// Median returns the median of vs (mean of the two middle values, integer
// division, when the count is even). It returns 0 for an empty slice.
func Median(vs []int64) int64 {
	if len(vs) == 0 {
		return 0
	}
	s := append([]int64(nil), vs...)
	sort.Slice(s, func(i, j int) bool { return s[i] < s[j] })
	n := len(s)
	if n%2 == 1 {
		return s[n/2]
	}
	return (s[n/2-1] + s[n/2]) / 2
}

// FailureRate is failed/total, 0 when total is 0.
func FailureRate(failed, total int) float64 {
	if total == 0 {
		return 0
	}
	return float64(failed) / float64(total)
}

// ParseDate parses YYYY-MM-DD as a UTC date.
func ParseDate(s string) (time.Time, error) {
	return time.ParseInLocation(dateLayout, s, time.UTC)
}

func truncDay(t time.Time) time.Time {
	t = t.UTC()
	return time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, time.UTC)
}

// DaysLeft is the number of whole UTC calendar days from now to until
// (0 when until is today or past).
func DaysLeft(now, until time.Time) int {
	d := int(math.Round(truncDay(until).Sub(truncDay(now)).Hours() / 24))
	if d < 0 {
		return 0
	}
	return d
}

// JobDay returns the UTC date of created_at, or "unknown".
func JobDay(createdAt string) string {
	t, err := time.Parse(time.RFC3339Nano, createdAt)
	if err != nil {
		return "unknown"
	}
	return t.UTC().Format(dateLayout)
}

// FilterWindow keeps jobs whose created_at UTC date lies in [since, until].
// Empty bounds are open. Jobs with unparseable created_at are kept only when
// both bounds are empty.
func FilterWindow(jobs []Job, since, until string) []Job {
	if since == "" && until == "" {
		return jobs
	}
	var out []Job
	for _, j := range jobs {
		d := JobDay(j.CreatedAt)
		if d == "unknown" {
			continue
		}
		if since != "" && d < since {
			continue
		}
		if until != "" && d > until {
			continue
		}
		out = append(out, j)
	}
	return out
}

// Aggregate computes metrics over jobs.
func Aggregate(jobs []Job) Metrics {
	m := Metrics{Repos: map[string]int{}}
	sessions := map[string]bool{}
	var durs []int64
	days := map[string]*DayStat{}
	for _, j := range jobs {
		m.Total++
		st := strings.ToLower(j.Status)
		d := JobDay(j.CreatedAt)
		ds := days[d]
		if ds == nil {
			ds = &DayStat{Date: d}
			days[d] = ds
		}
		ds.Total++
		switch st {
		case "done":
			m.Done++
			ds.Done++
		case "failed":
			m.Failed++
			ds.Failed++
		case "running":
			m.Running++
		case "queued":
			m.Queued++
		case "canceled", "cancelled":
			m.Canceled++
		default:
			m.Other++
		}
		if j.DurationMS != nil {
			durs = append(durs, *j.DurationMS)
			m.TotalDurationMS += *j.DurationMS
		}
		m.OutputBytes += j.OutputBytes
		if j.OutputTruncated {
			m.OutputTruncated++
		}
		if j.SessionID != "" {
			sessions[j.SessionID] = true
		}
		if j.Repo != "" {
			m.Repos[j.Repo]++
		}
	}
	m.Sessions = len(sessions)
	m.MedianDuration = Median(durs)
	m.FailureRate = FailureRate(m.Failed, m.Total)
	for _, ds := range days {
		m.PerDay = append(m.PerDay, *ds)
	}
	sort.Slice(m.PerDay, func(i, j int) bool { return m.PerDay[i].Date < m.PerDay[j].Date })
	return m
}

// ComputeBudget derives the budget block. Observed days run from the earliest
// job date (or since, when given) through today, inclusive, minimum 1.
func ComputeBudget(m Metrics, now time.Time, since, until string, maxJobs int) (Budget, error) {
	u, err := ParseDate(until)
	if err != nil {
		return Budget{}, err
	}
	start := ""
	if since != "" {
		start = since
	} else {
		for _, d := range m.PerDay {
			if d.Date != "unknown" {
				start = d.Date
				break
			}
		}
	}
	obs := 1
	if start != "" {
		s, err := ParseDate(start)
		if err != nil {
			return Budget{}, err
		}
		obs = int(math.Round(truncDay(now).Sub(s).Hours()/24)) + 1
		if obs < 1 {
			obs = 1
		}
	}
	b := Budget{Until: until, DaysLeft: DaysLeft(now, u), MaxJobsDay: maxJobs, CapSet: maxJobs > 0, ObservedDays: obs}
	b.JobsPerDay = float64(m.Total) / float64(obs)
	b.CapExceeded = b.CapSet && b.JobsPerDay > float64(maxJobs)
	return b, nil
}
