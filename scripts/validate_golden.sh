#!/usr/bin/env bash
# OSIRIS JSON validate_golden.sh - Validates all golden files with the
# osirisjson command of the OSIRIS JSON SDK (go.osirisjson.org/sdk).
#
# Golden files are named golden_<purpose>.json
# (e.g. purpose/golden_audit.json); the earlier name golden.json
# is still discovered.
#
# Usage:
#   ./scripts/validate_golden.sh [--profile strict|default|basic] [pattern]
#
# Examples:
#   ./scripts/validate_golden.sh                              # validate all golden files at strict
#   ./scripts/validate_golden.sh --profile default            # validate at default profile
#   ./scripts/validate_golden.sh testdata/osiris/network/cisco/nxos
#                                                             # validate only NX-OS golden files
#
# Requirements:
#   Go, and access to the Go module proxy or a filled module cache. Each
#   run installs the pinned osirisjson into a temporary directory and
#   removes it on exit. An osirisjson found on PATH is never used,
#   because its version is unknown. Set OSIRISJSON_VERSION (e.g. v0.3.0)
#   to validate with another OSIRIS JSON SDK release.
#
# Warnings and info findings are printed and do not fail the run.
#
# Exit codes:
#   0 - all golden files pass validation
#   1 - at least one golden file has validation errors
#   2 - operational error (no golden files found, osirisjson not
#       installed, a file that could not be validated, etc.)

set -euo pipefail

OSIRISJSON_VERSION="${OSIRISJSON_VERSION:-v0.3.0}"
PACKAGE="go.osirisjson.org/sdk/cmd/osirisjson@${OSIRISJSON_VERSION}"
PROFILE="strict"
PATTERN=""

die() {
  echo "error: $*" >&2
  exit 2
}

# Parse the arguments
while [[ $# -gt 0 ]]; do
  case "$1" in
    --profile)
      [[ $# -ge 2 ]] || die "--profile needs a value: strict, default or basic"
      PROFILE="$2"
      shift 2
      ;;
    --help|-h)
      # Print the header comment, without the interpreter line.
      awk 'NR > 1 { if (!/^#/) exit; sub(/^# ?/, ""); print }' "$0"
      exit 0
      ;;
    *)
      PATTERN="$1"
      shift
      ;;
  esac
done

# Find golden files
SEARCH_DIR="${PATTERN:-.}"
FOUND=$(find "$SEARCH_DIR" -type f \( -name 'golden_*.json' -o -name 'golden.json' \) | sort) ||
  die "could not search ${SEARCH_DIR}"
[[ -n "$FOUND" ]] ||
  die "no golden files (golden_<purpose>.json, golden.json) found in ${SEARCH_DIR}"

GOLDEN_FILES=()
while IFS= read -r f; do
  GOLDEN_FILES+=("$f")
done <<<"$FOUND"

# Install the pinned osirisjson
command -v go >/dev/null 2>&1 ||
  die "go not found. Install Go to use this script."
BIN_DIR=$(mktemp -d) || die "could not create a temporary directory"
trap 'rm -rf "${BIN_DIR:?}"' EXIT
GOBIN="$BIN_DIR" go install "$PACKAGE" || die "could not install ${PACKAGE}"

echo "Using ${PACKAGE}"
echo "Validating ${#GOLDEN_FILES[@]} golden file(s) at profile=${PROFILE}..."
echo ""

# osirisjson exits with the highest status of any file: 0 conforms,
# 1 has errors, 2 not validated. Any other status is a crash.
STATUS=0
"$BIN_DIR/osirisjson" validate --profile "$PROFILE" -- "${GOLDEN_FILES[@]}" || STATUS=$?

echo ""
case "$STATUS" in
  0)
    echo "All OSIRIS JSON golden files passed validation."
    ;;
  1)
    echo "Some OSIRIS JSON  golden files failed validation." >&2
    exit 1
    ;;
  *)
    die "osirisjson could not validate every OSIRIS JSON  golden file (exit status ${STATUS})"
    ;;
esac
