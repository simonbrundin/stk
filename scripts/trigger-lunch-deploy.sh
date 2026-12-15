#!/usr/bin/env bash
#
# Triggar GitHub Actions-workflowet "Deploy lunch page to GitHub Pages"
# (pages.yaml) via workflow_dispatch.
#
# Cronjobbet på pxe-serven är avstängt (2026-12-15) eftersom lunchsidan
# också serveras live på https://stk.simonbrundin.com/lunch. Workflowets
# egen schedule är också borttagen - skriptet kan köras manuellt vid behov.
#
# Tidigare cronrad på pxe:
#   0 4 * * 1 /home/simon/bin/trigger-lunch-deploy.sh >> /home/simon/log/lunch-deploy.log 2>&1
#
# Token: finstark PAT med "Actions: read and write" för repot,
# lagrad i ~/.config/stk/github-token (0600).

set -euo pipefail

REPO="${GITHUB_REPO:-simonbrundin/stk}"
WORKFLOW="${GITHUB_WORKFLOW:-pages.yaml}"
REF="${GITHUB_REF:-main}"
TOKEN_FILE="${GITHUB_TOKEN_FILE:-$HOME/.config/stk/github-token}"

log() {
  printf '%s %s\n' "$(date --iso-8601=seconds)" "$*"
}

if [ ! -r "$TOKEN_FILE" ]; then
  log "FEL: hittar inte tokenfilen $TOKEN_FILE"
  exit 1
fi

TOKEN="$(tr -d '\n' <"$TOKEN_FILE")"
BODY="$(mktemp)"
trap 'rm -f "$BODY"' EXIT

HTTP_CODE="$(curl -sS -o "$BODY" -w '%{http_code}' \
  -X POST \
  -H "Authorization: Bearer $TOKEN" \
  -H "Accept: application/vnd.github+json" \
  -H "X-GitHub-Api-Version: 2022-11-28" \
  "https://api.github.com/repos/$REPO/actions/workflows/$WORKFLOW/dispatches" \
  -d "{\"ref\":\"$REF\"}")"

if [ "$HTTP_CODE" = "204" ]; then
  log "OK: triggade $WORKFLOW på $REPO@$REF (HTTP $HTTP_CODE)"
else
  log "FEL: HTTP $HTTP_CODE - $(tr -d '\n' <"$BODY")"
  exit 1
fi
