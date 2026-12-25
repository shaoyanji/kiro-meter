package main

import (
	"context"
	"fmt"
	"html/template"
	"io"
	"sort"
	"strings"
	"time"
)

// ReportOptions are the inputs to BuildReport.
type ReportOptions struct {
	Limit   int
	Since   string
	Until   string
	MaxJobs int
	Now     time.Time
}

// Report is the full output of `kiro-meter report`.
type Report struct {
	GeneratedAt string  `json:"generated_at"`
	Reachable   bool    `json:"reachable"`
	HealthOK    bool    `json:"health_ok"`
	Version     string  `json:"gateway_version,omitempty"`
	Error       string  `json:"error,omitempty"`
	Since       string  `json:"since,omitempty"`
	Until       string  `json:"until"`
	Metrics     Metrics `json:"metrics"`
	Budget      Budget  `json:"budget"`
	Bagua       Bagua   `json:"bagua"`
	Tag         string  `json:"tag"`
}

// BuildReport queries the gateway and assembles the report. Gateway failures
// do not return an error: they produce a kan report with Error set.
func BuildReport(ctx context.Context, c *Client, o ReportOptions) (Report, error) {
	r := Report{GeneratedAt: o.Now.UTC().Format(time.RFC3339), Since: o.Since, Until: o.Until}
	var jobs []Job
	h, err := c.Healthz(ctx)
	if err == nil {
		r.Reachable = true
		r.Version = h.Version
		r.HealthOK = h.Status == "ok"
		if !r.HealthOK {
			r.Error = fmt.Sprintf("healthz status %q", h.Status)
		} else if jobs, err = c.ListJobs(ctx, o.Limit, ""); err != nil {
			r.HealthOK = false // list failed (for example auth): treat as kan
		}
	}
	if err != nil {
		r.Error = err.Error()
	}
	jobs = FilterWindow(jobs, o.Since, o.Until)
	r.Metrics = Aggregate(jobs)
	b, berr := ComputeBudget(r.Metrics, o.Now, o.Since, o.Until, o.MaxJobs)
	if berr != nil {
		return r, berr
	}
	r.Budget = b
	name := SelectBagua(r.Reachable, r.HealthOK, b.CapExceeded, r.Metrics.FailureRate)
	r.Bagua = NewBagua(name)
	t, _ := LookupTrigram(name)
	r.Tag = t.Tag()
	return r, nil
}

func fmtMS(ms int64) string {
	return (time.Duration(ms) * time.Millisecond).Round(time.Millisecond).String()
}

// WriteText renders the report for a terminal.
func WriteText(w io.Writer, r Report) {
	m := r.Metrics
	fmt.Fprintf(w, "kiro-meter report %s\n", r.GeneratedAt)
	if r.Error != "" {
		fmt.Fprintf(w, "gateway error: %s\n", r.Error)
	}
	fmt.Fprintf(w, "jobs: total=%d done=%d failed=%d running=%d queued=%d canceled=%d other=%d\n",
		m.Total, m.Done, m.Failed, m.Running, m.Queued, m.Canceled, m.Other)
	fmt.Fprintf(w, "failure_rate: %.1f%%\n", m.FailureRate*100)
	fmt.Fprintf(w, "duration: total=%s median=%s\n", fmtMS(m.TotalDurationMS), fmtMS(m.MedianDuration))
	fmt.Fprintf(w, "output: bytes=%d truncated=%d\n", m.OutputBytes, m.OutputTruncated)
	fmt.Fprintf(w, "sessions: %d\n", m.Sessions)
	repos := make([]string, 0, len(m.Repos))
	for k := range m.Repos {
		repos = append(repos, k)
	}
	sort.Strings(repos)
	fmt.Fprintln(w, "repos:")
	for _, k := range repos {
		fmt.Fprintf(w, "  %s: %d\n", k, m.Repos[k])
	}
	fmt.Fprintln(w, "per day (UTC, created_at):")
	for _, d := range m.PerDay {
		fmt.Fprintf(w, "  %s total=%d done=%d failed=%d\n", d.Date, d.Total, d.Done, d.Failed)
	}
	b := r.Budget
	cap := "unset"
	if b.CapSet {
		cap = fmt.Sprintf("%d", b.MaxJobsDay)
	}
	fmt.Fprintf(w, "budget: until=%s days_left=%d jobs/day=%.2f target=%s exceeded=%v\n",
		b.Until, b.DaysLeft, b.JobsPerDay, cap, b.CapExceeded)
	fmt.Fprintln(w, r.Tag)
}

var htmlTmpl = template.Must(template.New("r").Parse(`<!doctype html>
<html lang="en"><head><meta charset="utf-8"><title>kiro-meter report</title>
<style>body{font:15px/1.5 ui-monospace,monospace;background:#0d1117;color:#e6edf3;max-width:900px;margin:2rem auto;padding:0 1rem}
table{border-collapse:collapse}th,td{border:1px solid #30363d;padding:.3rem .6rem;text-align:left}</style></head><body>
<h1>kiro-meter report</h1>
<p>{{.GeneratedAt}}</p>
{{if .Error}}<p>gateway error: {{.Error}}</p>{{end}}
<p>{{.Tag}}</p>
<table>
<tr><th>total</th><td>{{.Metrics.Total}}</td></tr>
<tr><th>done</th><td>{{.Metrics.Done}}</td></tr>
<tr><th>failed</th><td>{{.Metrics.Failed}}</td></tr>
<tr><th>running</th><td>{{.Metrics.Running}}</td></tr>
<tr><th>queued</th><td>{{.Metrics.Queued}}</td></tr>
<tr><th>canceled</th><td>{{.Metrics.Canceled}}</td></tr>
<tr><th>failure rate</th><td>{{printf "%.1f" .FailurePct}}%</td></tr>
<tr><th>total duration (ms)</th><td>{{.Metrics.TotalDurationMS}}</td></tr>
<tr><th>median duration (ms)</th><td>{{.Metrics.MedianDuration}}</td></tr>
<tr><th>output bytes</th><td>{{.Metrics.OutputBytes}}</td></tr>
<tr><th>output truncated</th><td>{{.Metrics.OutputTruncated}}</td></tr>
<tr><th>sessions</th><td>{{.Metrics.Sessions}}</td></tr>
<tr><th>budget</th><td>until {{.Budget.Until}}, {{.Budget.DaysLeft}} days left, {{printf "%.2f" .Budget.JobsPerDay}} jobs/day{{if .Budget.CapSet}} (cap {{.Budget.MaxJobsDay}}){{end}}</td></tr>
</table>
<h2>Repos</h2><table>{{range .Repos}}<tr><td>{{.Name}}</td><td>{{.Count}}</td></tr>{{end}}</table>
<h2>Per day</h2><table><tr><th>date</th><th>total</th><th>done</th><th>failed</th></tr>
{{range .Metrics.PerDay}}<tr><td>{{.Date}}</td><td>{{.Total}}</td><td>{{.Done}}</td><td>{{.Failed}}</td></tr>{{end}}</table>
</body></html>
`))

// WriteHTML renders a self-contained HTML report (no scripts, no external assets).
func WriteHTML(w io.Writer, r Report) error {
	type repo struct {
		Name  string
		Count int
	}
	var repos []repo
	for k, v := range r.Metrics.Repos {
		repos = append(repos, repo{k, v})
	}
	sort.Slice(repos, func(i, j int) bool { return repos[i].Name < repos[j].Name })
	return htmlTmpl.Execute(w, struct {
		Report
		Repos      []repo
		FailurePct float64
	}{r, repos, r.Metrics.FailureRate * 100})
}

// Explain describes metrics and the Bagua selection.
func Explain(w io.Writer) {
	fmt.Fprint(w, `kiro-meter reads a kiro-mcp gateway (read-only) and reports build metrics.

Metrics
  counts            total/done/failed/running/queued/canceled from kiro_list
  duration          total and median of duration_ms (jobs without it are skipped)
  output            sum of output_bytes, count of output_truncated jobs
  sessions, repos   distinct session_id, jobs per repo
  failure_rate      failed / total
  per day           created_at bucketed by UTC date
  budget            days left until --until; jobs/day = total / days observed
                    (earliest job or --since, through today); --max-jobs is the
                    jobs/day cap, 0 means unset

Bagua posture (first match wins)
  gen   budget cap exceeded
  kan   gateway unreachable, auth failed, or healthz status not ok
  xun   healthz ok and failure_rate >= 0.2
  li    healthz ok and failure_rate < 0.2

Token: read from the env var named by --token-env (default KIRO_MCP_TOKEN) or
from --token-file. It is never accepted as a flag value.

`)
	for _, t := range trigrams {
		fmt.Fprintf(w, "  %s %-5s %s %d %-18s %s\n", t.Glyph, t.Name, t.Bits, t.Code, t.Meaning, t.Act)
	}
	fmt.Fprintln(w, "\n"+strings.TrimSpace("Tag format: [bagua:<trigram>:<bits>:<code>:<meaning>:<act>]"))
}
