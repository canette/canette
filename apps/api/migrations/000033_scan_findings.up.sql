-- Structured vulnerability findings per deployment, so a failed scan says
-- which packages to update instead of only how many findings it had.
--
-- The builder writes one JSON document per scanned deployment (Trivy, or ECR
-- basic/enhanced scanning, mapped onto the same shape): the findings deduped
-- and sorted by severity, capped at 500, with the total and whether the
-- provider reports fixed versions. The counts stay in deployments.scan_summary,
-- which also gains fixable counts. Kept next to scan_sboms, out of the
-- deployments row, since a document can be large.
CREATE TABLE scan_findings (
  deployment_id TEXT PRIMARY KEY REFERENCES deployments(id) ON DELETE CASCADE,
  content       TEXT NOT NULL,
  created_at    TIMESTAMPTZ NOT NULL DEFAULT CURRENT_TIMESTAMP
);
