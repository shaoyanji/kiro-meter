# kiro-mcp gateway endpoints

- `GET /healthz` (Bearer / `X-Kiro-Token` / `?token=`) ->
  `{service:"kiro-mcp",status:"ok",version,kiro_cli_found,api_key_present,jobs:{done,total},...}`
- `POST /` JSON-RPC 2.0: `tools/list` -> 6 tools (`kiro_run`, `kiro_resume`,
  `kiro_status`, `kiro_result`, `kiro_cancel`, `kiro_list`).
- `tools/call kiro_list {limit,status}` -> `{count,jobs[]}` where each job has
  `job_id,status,engine,repo,session_id,created_at,finished_at,duration_ms,
  exit_code,output_bytes,output_truncated,prompt_preview`.
- `tools/call kiro_result {job_id,wait_seconds,max_bytes}` long-polls.

kiro-meter only reads. It never submits or cancels jobs.

Responses to `tools/call` are read from `result.structuredContent`, else from
`result.content[].text` parsed as JSON, else from `result` itself. Requests send
`Authorization: Bearer <token>`. A 401/403 is reported as an auth failure.
