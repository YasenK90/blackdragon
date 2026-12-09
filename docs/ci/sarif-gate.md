# SARIF CI gate

BlackDragon emits SARIF 2.1.0 (`GET /api/report/generate?task=<id>&format=sarif`). The
document is built through the same verification exit gate as DOCX/Markdown, so it never
contains a confirmed-but-unproven finding. This contract lets a pipeline fail on proven,
high-severity findings — the shannon "no exploit, no report" discipline as a CI step.

## Pieces

1. **Generate** — request `format=sarif` for a finished task. If the exit gate blocks
   (a confirmed finding lacks reproduction/impact evidence, or a verdict is provisional),
   the request fails with the gate reason; no partial SARIF is written.
2. **Upload** — hand the `.sarif` file to GitHub code-scanning (`github/codeql-action/upload-sarif`)
   or any SARIF consumer. Levels: critical/high → `error`, medium → `warning`, low/info → `note`.
3. **Gate** — fail the job when the SARIF has any `error`-level result (proven high/critical).

## Example workflow

```yaml
name: security-report
on: [workflow_dispatch]
jobs:
  report:
    runs-on: ubuntu-latest
    steps:
      - uses: actions/checkout@v4
      - name: Generate SARIF for the engagement
        run: |
          curl -fsS -X POST "$BLACKDRAGON_URL/api/report/generate?task=$TASK_ID&format=sarif" \
            -H "Authorization: Bearer $BLACKDRAGON_TOKEN"
          # poll /api/report/status?task=$TASK_ID, then download the .sarif artifact
      - name: Fail on proven high/critical findings
        run: |
          # A non-empty error-level result set fails the build.
          jq -e '[.runs[].results[] | select(.level=="error")] | length == 0' report.sarif
      - name: Upload to code scanning
        if: always()
        uses: github/codeql-action/upload-sarif@v3
        with:
          sarif_file: report.sarif
```

The gate condition is deliberately narrow: it fails on **proven** `error`-level findings,
not on every finding — a Medium/Low informational finding does not break the build.
