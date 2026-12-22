#!/usr/bin/env bash
# Runs the image workflow's "Published manifest lists both platforms" step as
# Actions runs it after a push to Razdnut/recapito-app, with a stand-in docker
# that records each image reference it is asked to inspect.
# Intent: the step failed on main with "repository name (Razdnut/recapito-app)
# must be lowercase" after the image was pushed; it must inspect the lowercase
# reference the metadata step pushed, and pass.
#
# usage: scripts/image-workflow-test.sh
# Needs bash, ruby (for its YAML parser) and jq; nothing outside a temporary
# directory is touched.
set -euo pipefail

ROOT=$(cd "$(dirname "$0")/.." && pwd)
WORKFLOW="$ROOT/.github/workflows/image.yml"
# The index GHCR answered for ghcr.io/razdnut/recapito-app:latest, byte for
# byte: two platforms and their two attestation manifests.
INDEX="$ROOT/scripts/testdata/ghcr-image-index.json"
WORK=$(mktemp -d)
trap 'rm -rf "$WORK"' EXIT

# Actions replaces ${{ }} expressions in env and run before the shell starts.
# An expression this test does not know stops it, so a new input to the step
# gets a value here instead of running as literal text.
ruby -ryaml -e '
  workflow, work = ARGV
  step = YAML.load_file(workflow).dig("jobs", "publish", "steps")
    .find { |s| s["name"] == "Published manifest lists both platforms" } or abort "step not found in #{workflow}"
  values = { "github.repository" => "Razdnut/recapito-app", "steps.meta.outputs.version" => "latest" }
  render = ->(text) { text.to_s.gsub(/\$\{\{\s*(.*?)\s*\}\}/) { values.fetch($1) { abort "unknown expression: #{$1}" } } }
  File.write("#{work}/step.sh", render.(step.fetch("run")))
  File.write("#{work}/step.env", (step["env"] || {}).map { |k, v| "#{k}=#{render.(v)}\n" }.join)
' "$WORKFLOW" "$WORK"

mkdir "$WORK/bin"
cat >"$WORK/bin/docker" <<'SH'
#!/usr/bin/env bash
[ "${1:-} ${2:-} ${3:-}" = "buildx imagetools inspect" ] || { echo "stand-in docker: unexpected call: $*" >&2; exit 2; }
printf '%s\n' "$4" >>"$DOCKER_REFS"
if [ "${5:-}" = --raw ]; then cat "$DOCKER_INDEX"; else echo "Name: $4"; fi
SH
chmod +x "$WORK/bin/docker"

status=0
(
  cd "$WORK"
  while IFS= read -r line; do export "$line"; done <step.env
  export GITHUB_REPOSITORY=Razdnut/recapito-app GITHUB_STEP_SUMMARY="$WORK/summary.md"
  export DOCKER_REFS="$WORK/refs" DOCKER_INDEX="$INDEX" PATH="$WORK/bin:$PATH"
  # A run step with no shell set runs under bash -e, as the runner's log shows.
  bash -e step.sh
) >"$WORK/out" 2>&1 || status=$?

failures=0
if [ "$status" -ne 0 ]; then
  echo "FAIL: the step exited with $status:" >&2
  cat "$WORK/out" >&2
  failures=$((failures + 1))
else
  echo "ok: the step passes on Razdnut/recapito-app"
fi

expected="ghcr.io/razdnut/recapito-app:latest"
actual=$(sort -u "$WORK/refs" 2>/dev/null || true)
if [ "$actual" == "$expected" ]; then
  echo "ok: every inspected reference is $expected"
else
  echo "FAIL: inspected references were not only $expected:" >&2
  printf '%s\n' "${actual:-(none)}" >&2
  failures=$((failures + 1))
fi

if [ "$failures" -gt 0 ]; then
  echo "$failures image workflow check(s) failed" >&2
  exit 1
fi
echo "all image workflow checks passed"
