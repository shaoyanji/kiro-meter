package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"os"
	"sort"
	"strings"
	"time"
)

var version = "0.1.0"

func main() {
	os.Exit(run(os.Args[1:], os.Stdout, os.Stderr, os.Getenv, osReadFile, time.Now))
}

type common struct {
	url, tokenEnv, tokenFile string
}

func (c *common) bind(fs *flag.FlagSet) {
	fs.StringVar(&c.url, "url", "", "gateway base URL (required)")
	fs.StringVar(&c.tokenEnv, "token-env", "KIRO_MCP_TOKEN", "name of env var holding the token")
	fs.StringVar(&c.tokenFile, "token-file", "", "file containing the token")
}

func (c *common) client(getenv func(string) string, readFile func(string) ([]byte, error)) (*Client, error) {
	if c.url == "" {
		return nil, fmt.Errorf("--url is required")
	}
	tok, err := ResolveToken(c.tokenEnv, c.tokenFile, getenv, readFile)
	if err != nil {
		return nil, err
	}
	return NewClient(c.url, tok), nil
}

func usage(w io.Writer) {
	fmt.Fprintln(w, `usage: kiro-meter <command> [flags]

commands:
  report    aggregate metrics, budget and Bagua posture
  jobs      list jobs (optionally --status done|failed|running)
  result    fetch a job result (--job-id)
  explain   describe metrics and Bagua selection
  version`)
}

// run returns the process exit code: 0 ok, 1 gateway problem, 2 usage error.
func run(args []string, stdout, stderr io.Writer, getenv func(string) string,
	readFile func(string) ([]byte, error), now func() time.Time) int {
	if len(args) == 0 {
		usage(stderr)
		return 2
	}
	switch args[0] {
	case "explain":
		Explain(stdout)
		return 0
	case "version":
		fmt.Fprintln(stdout, "kiro-meter "+version)
		return 0
	case "report":
		return runReport(args[1:], stdout, stderr, getenv, readFile, now)
	case "jobs":
		return runJobs(args[1:], stdout, stderr, getenv, readFile)
	case "result":
		return runResult(args[1:], stdout, stderr, getenv, readFile)
	case "-h", "--help", "help":
		usage(stdout)
		return 0
	}
	fmt.Fprintf(stderr, "unknown command %q\n", args[0])
	usage(stderr)
	return 2
}

func runReport(args []string, stdout, stderr io.Writer, getenv func(string) string,
	readFile func(string) ([]byte, error), now func() time.Time) int {
	fs := flag.NewFlagSet("report", flag.ContinueOnError)
	fs.SetOutput(stderr)
	var c common
	c.bind(fs)
	limit := fs.Int("limit", 100, "max jobs to fetch")
	asJSON := fs.Bool("json", false, "emit JSON")
	htmlPath := fs.String("html", "", "also write an HTML report to PATH")
	since := fs.String("since", "", "only jobs created on/after YYYY-MM-DD (UTC)")
	until := fs.String("until", "2027-01-31", "budget target date and upper bound YYYY-MM-DD")
	maxJobs := fs.Int("max-jobs", 0, "jobs/day cap (0 = unset)")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	for _, d := range []struct{ n, v string }{{"since", *since}, {"until", *until}} {
		if d.v != "" {
			if _, err := ParseDate(d.v); err != nil {
				fmt.Fprintf(stderr, "invalid --%s %q: want YYYY-MM-DD\n", d.n, d.v)
				return 2
			}
		}
	}
	if *limit < 1 || *maxJobs < 0 {
		fmt.Fprintln(stderr, "--limit must be >= 1 and --max-jobs >= 0")
		return 2
	}
	cl, err := c.client(getenv, readFile)
	if err != nil {
		fmt.Fprintln(stderr, "error:", err)
		return 2
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	rep, err := BuildReport(ctx, cl, ReportOptions{Limit: *limit, Since: *since, Until: *until, MaxJobs: *maxJobs, Now: now()})
	if err != nil {
		fmt.Fprintln(stderr, "error:", err)
		return 2
	}
	if *asJSON {
		enc := json.NewEncoder(stdout)
		enc.SetIndent("", "  ")
		_ = enc.Encode(rep)
	} else {
		WriteText(stdout, rep)
	}
	if *htmlPath != "" {
		f, err := os.Create(*htmlPath)
		if err != nil {
			fmt.Fprintln(stderr, "error:", err)
			return 2
		}
		err = WriteHTML(f, rep)
		if cerr := f.Close(); err == nil {
			err = cerr
		}
		if err != nil {
			fmt.Fprintln(stderr, "error:", err)
			return 2
		}
	}
	if rep.Error != "" {
		return 1
	}
	return 0
}

func runJobs(args []string, stdout, stderr io.Writer, getenv func(string) string, readFile func(string) ([]byte, error)) int {
	fs := flag.NewFlagSet("jobs", flag.ContinueOnError)
	fs.SetOutput(stderr)
	var c common
	c.bind(fs)
	limit := fs.Int("limit", 100, "max jobs to fetch")
	status := fs.String("status", "", "filter: done|failed|running")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	switch *status {
	case "", "done", "failed", "running":
	default:
		fmt.Fprintf(stderr, "invalid --status %q\n", *status)
		return 2
	}
	cl, err := c.client(getenv, readFile)
	if err != nil {
		fmt.Fprintln(stderr, "error:", err)
		return 2
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	jobs, err := cl.ListJobs(ctx, *limit, *status)
	if err != nil {
		fmt.Fprintln(stderr, "error:", err)
		return 1
	}
	sort.SliceStable(jobs, func(i, j int) bool { return jobs[i].CreatedAt < jobs[j].CreatedAt })
	for _, j := range jobs {
		if *status != "" && !strings.EqualFold(j.Status, *status) {
			continue
		}
		dur := "-"
		if j.DurationMS != nil {
			dur = fmtMS(*j.DurationMS)
		}
		fmt.Fprintf(stdout, "%s\t%s\t%s\t%s\t%s\t%d\n", j.JobID, j.Status, j.CreatedAt, dur, j.Repo, j.OutputBytes)
	}
	return 0
}

func runResult(args []string, stdout, stderr io.Writer, getenv func(string) string, readFile func(string) ([]byte, error)) int {
	fs := flag.NewFlagSet("result", flag.ContinueOnError)
	fs.SetOutput(stderr)
	var c common
	c.bind(fs)
	id := fs.String("job-id", "", "job id (required)")
	wait := fs.Int("wait-seconds", 0, "long-poll seconds")
	maxBytes := fs.Int("max-bytes", 65536, "max output bytes")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if *id == "" {
		fmt.Fprintln(stderr, "--job-id is required")
		return 2
	}
	cl, err := c.client(getenv, readFile)
	if err != nil {
		fmt.Fprintln(stderr, "error:", err)
		return 2
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Duration(*wait+60)*time.Second)
	defer cancel()
	p, err := cl.Result(ctx, *id, *wait, *maxBytes)
	if err != nil {
		fmt.Fprintln(stderr, "error:", err)
		return 1
	}
	fmt.Fprintln(stdout, string(p))
	return 0
}
