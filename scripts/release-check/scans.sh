#!/usr/bin/env bash
# Dependency scan, shipped-component license review and image scan (plan
# section 7, item 6 and section 9).
#
#   scripts/release-check/scans.sh [IMAGE]
#
# 1. govulncheck on the Go server (reachable vulnerabilities only).
# 2. npm audit on the web app, production and full tree.
# 3. Every Android release-runtime coordinate looked up in OSV (api.osv.dev
#    receives only package names and versions).
# 4. Every component that ships (Go modules in the binary, npm packages in the
#    web bundle, Android runtime libraries) has an entry in THIRD-PARTY-NOTICES.
# 5. With IMAGE, the image's operating system packages are scanned with Trivy.
#
# Needs Go, Node and npm, Java 21 with the Android SDK, python3, curl and,
# for step 5, Docker. It needs network access to the Go, npm and OSV services.
set -euo pipefail
. "$(dirname "$0")/lib.sh"
IMAGE=${1:-}

echo "== 1. govulncheck (Go server)"
if (cd "$ROOT/server" && go run golang.org/x/vuln/cmd/govulncheck@v1.11.0 ./... >"$WORK/govuln.txt" 2>&1); then
  pass "govulncheck: $(tail -1 "$WORK/govuln.txt")"
else
  nope "govulncheck reported vulnerabilities"; cat "$WORK/govuln.txt" >&2
fi

echo "== 2. npm audit (web app)"
for scope in "--omit=dev" ""; do
  if out=$(cd "$ROOT/web" && npm audit $scope --audit-level=low 2>&1); then
    pass "npm audit ${scope:-all dependencies}: $(tail -1 <<<"$out")"
  else
    nope "npm audit ${scope:-all dependencies} found advisories"; echo "$out" >&2
  fi
done

echo "== 3. Android runtime libraries against OSV"
(cd "$ROOT/android" && ./gradlew -q --console=plain :app:dependencies --configuration releaseRuntimeClasspath >"$WORK/deps.txt" 2>"$WORK/deps.err") || { cat "$WORK/deps.err" >&2; nope "could not list Android dependencies"; }
python3 -I - "$WORK/deps.txt" <<'EOF' || nope "OSV reports advisories for Android libraries"
import json, re, sys, urllib.request
coords = set()
for line in open(sys.argv[1]):
    m = re.search(r'([\w.\-]+):([\w.\-]+):(?:[\w.\-]+ -> )?([\w.\-]+)', line)
    if m and not line.lstrip().startswith(('project', 'No dependencies')):
        coords.add(m.groups())
coords = sorted(coords)
queries = [{"package": {"name": f"{g}:{a}", "ecosystem": "Maven"}, "version": v} for g, a, v in coords]
hits = []
for i in range(0, len(queries), 500):
    req = urllib.request.Request("https://api.osv.dev/v1/querybatch", json.dumps({"queries": queries[i:i+500]}).encode(), {"Content-Type": "application/json"})
    res = json.load(urllib.request.urlopen(req, timeout=60))["results"]
    for q, r in zip(queries[i:i+500], res):
        if r.get("vulns"):
            hits.append((q["package"]["name"], q["version"], [v["id"] for v in r["vulns"]]))
print(f"{len(coords)} Android runtime libraries checked, {len(hits)} with advisories")
for h in hits:
    print("  advisory:", *h)
sys.exit(1 if hits else 0)
EOF
[ -s "$WORK/deps.txt" ] || nope "Android dependency listing is empty"

echo "== 4. shipped components against THIRD-PARTY-NOTICES"
build_server
NOTICES="$ROOT/THIRD-PARTY-NOTICES"
while read -r mod ver; do
  if grep -q "^Go module $mod $ver" "$NOTICES"; then pass "Go $mod $ver has a notice"; else nope "Go $mod $ver ships in the binary and has no notice at that version"; fi
done < <(go version -m "$WORK/recapito" | awk '$1=="dep" {print $2, $3}')
# Production npm packages come from the lockfile, so no install is needed.
jq -r '.packages | to_entries[] | select(.key != "" and (.value.dev // false | not)) | "\(.key | sub(".*node_modules/"; "")) \(.value.version)"' "$ROOT/web/package-lock.json" | sort -u >"$WORK/npm-prod.txt"
[ -s "$WORK/npm-prod.txt" ] || nope "no production npm packages found in the lockfile"
while read -r pkg ver; do
  if grep -qE "(^|[ ,])$pkg $ver([ ,]|$)" <(sed -n '/^npm packages in the admin web app/,/^--- /p' "$NOTICES"); then pass "npm $pkg $ver has a notice"; else nope "npm $pkg $ver is a production dependency with no notice at that version"; fi
done <"$WORK/npm-prod.txt"
# THIRD-PARTY-NOTICES names the Android libraries by family, so each family in the
# resolved release classpath must be named there.
for entry in "androidx.:AndroidX" "org.jetbrains.kotlin:Kotlin" "org.jetbrains.kotlinx:kotlinx.coroutines" "com.journeyapps:ZXing" "com.google.zxing:ZXing" "com.google.guava:listenablefuture"; do
  group=${entry%%:*}; name=${entry#*:}
  if grep -q "^[^a-z]*$group" "$WORK/deps.txt" 2>/dev/null || grep -q "[ +\\]$group" "$WORK/deps.txt"; then
    if grep -q "$name" "$NOTICES"; then pass "Android $group* is on the classpath and the notices name $name"; else nope "Android $group* ships and the notices do not name $name"; fi
  fi
done
# Any group on the classpath that is not one of those families is unreviewed.
UNKNOWN=$(grep -oE '[a-z][a-z0-9.\-]*:[A-Za-z0-9.\-]+:[0-9]' "$WORK/deps.txt" | awk -F: '{print $1}' | sort -u | grep -vE '^(com\.google\.guava$|androidx\.|org\.jetbrains\.kotlin|org\.jetbrains\.kotlinx|org\.jetbrains$|com\.journeyapps|com\.google\.zxing)' || true)
if [ -z "$UNKNOWN" ]; then pass "every Android library group is one the notices cover"; else nope "Android library groups with no review: $(tr '\n' ' ' <<<"$UNKNOWN")"; fi

echo "== 5. container image (Trivy)"
if [ -n "$IMAGE" ]; then
  docker run --rm -v /var/run/docker.sock:/var/run/docker.sock aquasec/trivy:0.58.1 image --quiet --severity HIGH,CRITICAL --exit-code 1 "$IMAGE" >"$WORK/trivy.txt" 2>&1 \
    && pass "Trivy: no HIGH or CRITICAL findings in $IMAGE" || { nope "Trivy findings in $IMAGE"; cat "$WORK/trivy.txt" >&2; }
else
  echo "skipped: no image given"
fi
finish
