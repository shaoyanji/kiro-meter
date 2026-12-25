package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func i64(v int64) *int64 { return &v }

var fixedNow = time.Date(2027, 1, 1, 12, 0, 0, 0, time.UTC)

func sampleJobs() []Job {
	return []Job{
		{JobID: "a", Status: "done", Repo: "x/y", SessionID: "s1", CreatedAt: "2026-12-30T23:59:00Z", DurationMS: i64(1000), OutputBytes: 10},
		{JobID: "b", Status: "done", Repo: "x/y", SessionID: "s1", CreatedAt: "2026-12-31T00:01:00+00:00", DurationMS: i64(3000), OutputBytes: 20, OutputTruncated: true},
		{JobID: "c", Status: "failed", Repo: "x/z", SessionID: "s2", CreatedAt: "2026-12-31T05:00:00Z", DurationMS: i64(2000), OutputBytes: 5},
		{JobID: "d", Status: "running", Repo: "x/z", CreatedAt: "2026-12-31T06:00:00Z"},
	}
}

func TestVersion(t *testing.T) {
	if version == "" {
		t.Fatal("empty version")
	}
}

func TestMedian(t *testing.T) {
	cases := []struct {
		in   []int64
		want int64
	}{{nil, 0}, {[]int64{5}, 5}, {[]int64{3, 1, 2}, 2}, {[]int64{4, 1, 3, 2}, 2}, {[]int64{10, 20}, 15}}
	for _, c := range cases {
		if got := Median(c.in); got != c.want {
			t.Errorf("Median(%v)=%d want %d", c.in, got, c.want)
		}
	}
}

func TestMedianDoesNotMutate(t *testing.T) {
	in := []int64{3, 1, 2}
	Median(in)
	if in[0] != 3 {
		t.Fatal("input mutated")
	}
}

func TestFailureRate(t *testing.T) {
	if FailureRate(0, 0) != 0 || FailureRate(1, 4) != 0.25 {
		t.Fatal("bad failure rate")
	}
}

func TestDaysLeft(t *testing.T) {
	u, _ := ParseDate("2027-01-31")
	if got := DaysLeft(fixedNow, u); got != 30 {
		t.Errorf("got %d", got)
	}
	if got := DaysLeft(u.Add(48*time.Hour), u); got != 0 {
		t.Errorf("past: %d", got)
	}
	if got := DaysLeft(time.Date(2027, 1, 30, 23, 59, 0, 0, time.UTC), u); got != 1 {
		t.Errorf("late evening: %d", got)
	}
}

func TestAggregate(t *testing.T) {
	m := Aggregate(sampleJobs())
	if m.Total != 4 || m.Done != 2 || m.Failed != 1 || m.Running != 1 {
		t.Fatalf("counts %+v", m)
	}
	if m.TotalDurationMS != 6000 || m.MedianDuration != 2000 {
		t.Errorf("duration %d %d", m.TotalDurationMS, m.MedianDuration)
	}
	if m.OutputBytes != 35 || m.OutputTruncated != 1 || m.Sessions != 2 {
		t.Errorf("output/sessions %+v", m)
	}
	if m.Repos["x/y"] != 2 || m.Repos["x/z"] != 2 {
		t.Errorf("repos %v", m.Repos)
	}
	if m.FailureRate != 0.25 {
		t.Errorf("rate %v", m.FailureRate)
	}
	if len(m.PerDay) != 2 || m.PerDay[0].Date != "2026-12-30" || m.PerDay[1].Total != 3 || m.PerDay[1].Failed != 1 {
		t.Errorf("per day %+v", m.PerDay)
	}
}

func TestAggregateStatuses(t *testing.T) {
	m := Aggregate([]Job{{Status: "queued"}, {Status: "Canceled"}, {Status: "cancelled"}, {Status: "weird"}})
	if m.Queued != 1 || m.Canceled != 2 || m.Other != 1 || m.PerDay[0].Date != "unknown" {
		t.Fatalf("%+v", m)
	}
}

func TestFilterWindow(t *testing.T) {
	got := FilterWindow(sampleJobs(), "2026-12-31", "2026-12-31")
	if len(got) != 3 {
		t.Fatalf("got %d", len(got))
	}
	if len(FilterWindow(sampleJobs(), "", "")) != 4 {
		t.Fatal("open window")
	}
	if len(FilterWindow(sampleJobs(), "", "2026-12-30")) != 1 {
		t.Fatal("until")
	}
}

func TestComputeBudget(t *testing.T) {
	m := Aggregate(sampleJobs()) // earliest 2026-12-30, now 2027-01-01 => 3 days
	b, err := ComputeBudget(m, fixedNow, "", "2027-01-31", 1)
	if err != nil {
		t.Fatal(err)
	}
	if b.ObservedDays != 3 || b.DaysLeft != 30 || b.JobsPerDay != 4.0/3 || !b.CapExceeded {
		t.Errorf("%+v", b)
	}
	b, _ = ComputeBudget(m, fixedNow, "", "2027-01-31", 0)
	if b.CapSet || b.CapExceeded {
		t.Errorf("unset cap: %+v", b)
	}
	b, _ = ComputeBudget(m, fixedNow, "", "2027-01-31", 2)
	if b.CapExceeded {
		t.Errorf("under cap: %+v", b)
	}
	b, _ = ComputeBudget(m, fixedNow, "2026-12-25", "2027-01-31", 0)
	if b.ObservedDays != 8 {
		t.Errorf("since: %+v", b)
	}
	if _, err := ComputeBudget(m, fixedNow, "", "bad", 0); err == nil {
		t.Error("want error")
	}
	b, _ = ComputeBudget(Metrics{}, fixedNow, "", "2027-01-31", 1)
	if b.ObservedDays != 1 || b.JobsPerDay != 0 {
		t.Errorf("empty: %+v", b)
	}
}

func TestSelectBagua(t *testing.T) {
	cases := []struct {
		reach, ok, over bool
		rate            float64
		want            string
	}{
		{true, true, false, 0, "li"},
		{true, true, false, 0.19, "li"},
		{true, true, false, 0.2, "xun"},
		{false, false, false, 0, "kan"},
		{true, false, false, 0, "kan"},
		{true, true, true, 0.5, "gen"},
		{false, false, true, 0, "gen"},
	}
	for _, c := range cases {
		if got := SelectBagua(c.reach, c.ok, c.over, c.rate); got != c.want {
			t.Errorf("%+v got %s", c, got)
		}
	}
}

func TestBaguaFormats(t *testing.T) {
	li, _ := LookupTrigram("li")
	if li.Tag() != "[bagua:li:101:5:evidenced-policy:ground]" {
		t.Fatal(li.Tag())
	}
	kan, _ := LookupTrigram("kan")
	if kan.Tag() != "[bagua:kan:010:2:ontology-only:uncertainty]" {
		t.Fatal(kan.Tag())
	}
	if OracleByte(5, 0, false, false) != 5 || OracleByte(5, 2, true, true) != 5+16+64+128 {
		t.Fatal("oracle byte")
	}
	b := NewBagua("li")
	if b.Byte != 197 || !b.Holds || b.V != 1 {
		t.Fatalf("%+v", b)
	}
	if NewBagua("kan").Byte != 2 || NewBagua("nope").Trigram != "kun" {
		t.Fatal("kan/fallback")
	}
	for _, tr := range trigrams {
		want := 0
		for _, ch := range tr.Bits {
			want = want*2 + int(ch-'0')
		}
		if want != tr.Code {
			t.Errorf("%s bits/code mismatch", tr.Name)
		}
	}
}

func TestResolveToken(t *testing.T) {
	env := func(k string) string {
		if k == "T" {
			return " abc \n"
		}
		return ""
	}
	rf := func(string) ([]byte, error) { return []byte("filetok\n"), nil }
	if tok, err := ResolveToken("T", "", env, rf); err != nil || tok != "abc" {
		t.Fatal(tok, err)
	}
	if tok, err := ResolveToken("T", "f", env, rf); err != nil || tok != "filetok" {
		t.Fatal(tok, err)
	}
	if _, err := ResolveToken("MISSING", "", env, rf); !errors.Is(err, ErrNoToken) {
		t.Fatal(err)
	}
	if _, err := ResolveToken("", "", env, rf); !errors.Is(err, ErrNoToken) {
		t.Fatal(err)
	}
	empty := func(string) ([]byte, error) { return []byte("  "), nil }
	if _, err := ResolveToken("", "f", env, empty); !errors.Is(err, ErrNoToken) {
		t.Fatal(err)
	}
}

func TestExtractToolPayload(t *testing.T) {
	cases := map[string]string{
		`{"result":{"structuredContent":{"count":1}}}`:                    `{"count":1}`,
		`{"result":{"content":[{"type":"text","text":"{\"count\":2}"}]}}`: `{"count":2}`,
		`{"result":{"count":3}}`:                                          `{"count":3}`,
	}
	for in, want := range cases {
		got, err := ExtractToolPayload([]byte(in))
		if err != nil || string(got) != want {
			t.Errorf("%s => %s, %v", in, got, err)
		}
	}
	for _, bad := range []string{`{"error":{"code":-1,"message":"boom"}}`, `{}`, `nope`,
		`{"result":{"isError":true,"content":[{"type":"text","text":"bad"}]}}`} {
		if _, err := ExtractToolPayload([]byte(bad)); err == nil {
			t.Errorf("want error for %s", bad)
		}
	}
}

// mockGateway serves /healthz and JSON-RPC kiro_list/kiro_result.
func mockGateway(t *testing.T, token, health string, jobs []Job) *httptest.Server {
	t.Helper()
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer "+token {
			http.Error(w, "no", http.StatusUnauthorized)
			return
		}
		switch {
		case r.Method == "GET" && r.URL.Path == "/healthz":
			_, _ = w.Write([]byte(`{"service":"kiro-mcp","status":"` + health + `","version":"9"}`))
		case r.Method == "POST" && r.URL.Path == "/":
			var req struct {
				Params struct {
					Name      string         `json:"name"`
					Arguments map[string]any `json:"arguments"`
				} `json:"params"`
			}
			_ = json.NewDecoder(r.Body).Decode(&req)
			var payload any
			switch req.Params.Name {
			case "kiro_list":
				sel := jobs
				if s, _ := req.Params.Arguments["status"].(string); s != "" {
					sel = nil
					for _, j := range jobs {
						if j.Status == s {
							sel = append(sel, j)
						}
					}
				}
				payload = map[string]any{"count": len(sel), "jobs": sel}
			case "kiro_result":
				payload = map[string]any{"job_id": req.Params.Arguments["job_id"], "output": "hello"}
			}
			b, _ := json.Marshal(payload)
			out, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": 1, "result": map[string]any{
				"content": []map[string]string{{"type": "text", "text": string(b)}}}})
			_, _ = w.Write(out)
		default:
			http.NotFound(w, r)
		}
	}))
}

func TestBuildReportHealthy(t *testing.T) {
	srv := mockGateway(t, "tok", "ok", sampleJobs()[:2])
	defer srv.Close()
	r, err := BuildReport(context.Background(), NewClient(srv.URL, "tok"),
		ReportOptions{Limit: 10, Until: "2027-01-31", Now: fixedNow})
	if err != nil {
		t.Fatal(err)
	}
	if r.Bagua.Trigram != "li" || r.Metrics.Total != 2 || r.Error != "" || r.Version != "9" {
		t.Fatalf("%+v", r)
	}
	if r.Tag != "[bagua:li:101:5:evidenced-policy:ground]" {
		t.Fatal(r.Tag)
	}
}

func TestBuildReportFailuresXun(t *testing.T) {
	srv := mockGateway(t, "tok", "ok", sampleJobs())
	defer srv.Close()
	r, _ := BuildReport(context.Background(), NewClient(srv.URL, "tok"),
		ReportOptions{Limit: 10, Until: "2027-01-31", Now: fixedNow})
	if r.Bagua.Trigram != "xun" {
		t.Fatalf("%s", r.Bagua.Trigram)
	}
}

func TestBuildReportBudgetGen(t *testing.T) {
	srv := mockGateway(t, "tok", "ok", sampleJobs()[:2])
	defer srv.Close()
	r, _ := BuildReport(context.Background(), NewClient(srv.URL, "tok"),
		ReportOptions{Limit: 10, Until: "2027-01-31", MaxJobs: 1, Now: time.Date(2026, 12, 30, 23, 0, 0, 0, time.UTC)})
	if r.Bagua.Trigram != "gen" || !r.Budget.CapExceeded {
		t.Fatalf("%+v", r.Budget)
	}
}

func TestBuildReportAuthFailKan(t *testing.T) {
	srv := mockGateway(t, "tok", "ok", nil)
	defer srv.Close()
	r, err := BuildReport(context.Background(), NewClient(srv.URL, "wrong"),
		ReportOptions{Limit: 10, Until: "2027-01-31", Now: fixedNow})
	if err != nil || r.Bagua.Trigram != "kan" || r.Error == "" || r.Reachable {
		t.Fatalf("%+v %v", r, err)
	}
}

func TestBuildReportUnreachableKan(t *testing.T) {
	srv := mockGateway(t, "tok", "ok", nil)
	url := srv.URL
	srv.Close()
	r, _ := BuildReport(context.Background(), NewClient(url, "tok"),
		ReportOptions{Limit: 10, Until: "2027-01-31", Now: fixedNow})
	if r.Bagua.Trigram != "kan" {
		t.Fatal(r.Bagua.Trigram)
	}
}

func TestBuildReportUnhealthyKan(t *testing.T) {
	srv := mockGateway(t, "tok", "degraded", sampleJobs())
	defer srv.Close()
	r, _ := BuildReport(context.Background(), NewClient(srv.URL, "tok"),
		ReportOptions{Limit: 10, Until: "2027-01-31", Now: fixedNow})
	if r.Bagua.Trigram != "kan" || r.Metrics.Total != 0 {
		t.Fatalf("%+v", r)
	}
}

func runCLI(args []string, env map[string]string) (int, string, string) {
	var out, errb bytes.Buffer
	code := run(args, &out, &errb, func(k string) string { return env[k] }, os.ReadFile, func() time.Time { return fixedNow })
	return code, out.String(), errb.String()
}

func TestCLIMissingToken(t *testing.T) {
	code, _, stderr := runCLI([]string{"report", "--url", "http://127.0.0.1:1"}, nil)
	if code != 2 || !strings.Contains(stderr, "no token") {
		t.Fatal(code, stderr)
	}
	code, _, _ = runCLI([]string{"jobs", "--url", "http://127.0.0.1:1", "--token-env", "NOPE"}, nil)
	if code != 2 {
		t.Fatal(code)
	}
}

func TestCLIUsageErrors(t *testing.T) {
	env := map[string]string{"KIRO_MCP_TOKEN": "tok"}
	for _, args := range [][]string{
		nil, {"bogus"}, {"report"}, {"report", "--url", "http://x", "--since", "nope"},
		{"report", "--url", "http://x", "--limit", "0"}, {"jobs", "--url", "http://x", "--status", "zzz"},
		{"result", "--url", "http://x"},
	} {
		if code, _, _ := runCLI(args, env); code != 2 {
			t.Errorf("%v => %d", args, code)
		}
	}
}

func TestCLIReportJSONAndHTML(t *testing.T) {
	srv := mockGateway(t, "tok", "ok", sampleJobs()[:2])
	defer srv.Close()
	htmlPath := filepath.Join(t.TempDir(), "r.html")
	code, out, stderr := runCLI([]string{"report", "--url", srv.URL, "--json", "--html", htmlPath}, map[string]string{"KIRO_MCP_TOKEN": "tok"})
	if code != 0 {
		t.Fatal(code, stderr)
	}
	var rep Report
	if err := json.Unmarshal([]byte(out), &rep); err != nil || rep.Metrics.Total != 2 || rep.Bagua.Trigram != "li" {
		t.Fatal(err, out)
	}
	b, err := os.ReadFile(htmlPath)
	if err != nil || !strings.Contains(string(b), "[bagua:li:101:5:evidenced-policy:ground]") || strings.Contains(string(b), "<script") {
		t.Fatal(err, string(b))
	}
}

func TestCLIReportTextAuthFailure(t *testing.T) {
	srv := mockGateway(t, "tok", "ok", nil)
	defer srv.Close()
	code, out, _ := runCLI([]string{"report", "--url", srv.URL}, map[string]string{"KIRO_MCP_TOKEN": "bad"})
	if code != 1 || !strings.Contains(out, "[bagua:kan:010:2:ontology-only:uncertainty]") {
		t.Fatal(code, out)
	}
}

func TestCLIJobsAndResult(t *testing.T) {
	srv := mockGateway(t, "tok", "ok", sampleJobs())
	defer srv.Close()
	env := map[string]string{"KIRO_MCP_TOKEN": "tok"}
	code, out, _ := runCLI([]string{"jobs", "--url", srv.URL, "--status", "failed"}, env)
	if code != 0 || strings.Count(out, "\n") != 1 || !strings.HasPrefix(out, "c\tfailed") {
		t.Fatal(code, out)
	}
	code, out, _ = runCLI([]string{"result", "--url", srv.URL, "--job-id", "a"}, env)
	if code != 0 || !strings.Contains(out, "hello") {
		t.Fatal(code, out)
	}
}

func TestCLIExplainVersion(t *testing.T) {
	code, out, _ := runCLI([]string{"explain"}, nil)
	if code != 0 || !strings.Contains(out, "gen") || !strings.Contains(out, "☲") {
		t.Fatal(out)
	}
	if code, out, _ := runCLI([]string{"version"}, nil); code != 0 || !strings.Contains(out, version) {
		t.Fatal(out)
	}
}

func TestWriteHTMLEscapes(t *testing.T) {
	r := Report{Error: "<script>x</script>", Metrics: Metrics{Repos: map[string]int{"<b>": 1}}}
	var b bytes.Buffer
	if err := WriteHTML(&b, r); err != nil || strings.Contains(b.String(), "<script>") || strings.Contains(b.String(), "<b>") {
		t.Fatal(err, b.String())
	}
}
