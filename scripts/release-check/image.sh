#!/usr/bin/env bash
# Checks one platform of the container image: size, base, user, labels, shipped
# licenses, and that the server starts from the container and passes its own
# HEALTHCHECK on a read-only root file system with every capability dropped.
#
#   scripts/release-check/image.sh IMAGE [PLATFORM] [MAX_MB]
#
# PLATFORM defaults to the image's own. A foreign platform needs QEMU user-mode
# emulation (docker/setup-qemu-action in CI). MAX_MB defaults to 60 and is the
# uncompressed size the image must stay under.
set -euo pipefail
IMAGE=${1:?image}
PLATFORM=${2:-}
MAX_MB=${3:-60}
P=()
[ -n "$PLATFORM" ] && P=(--platform "$PLATFORM")
NAME=imgcheck$$
WORK_OS=$(mktemp)
cleanup() { docker rm -f "$NAME" >/dev/null 2>&1 || true; rm -f "$WORK_OS"; }
trap cleanup EXIT
fail() { echo "FAIL: $*" >&2; exit 1; }
ok() { echo "ok: $*"; }

ARCH=$(docker image inspect -f '{{.Os}}/{{.Architecture}}' "$IMAGE")
[ -z "$PLATFORM" ] || [ "$ARCH" = "$PLATFORM" ] || fail "image is $ARCH, wanted $PLATFORM"
BYTES=$(docker image inspect -f '{{.Size}}' "$IMAGE")
MB=$((BYTES / 1000000))
[ "$MB" -lt "$MAX_MB" ] || fail "$ARCH image is $MB MB, limit $MAX_MB MB"
ok "$ARCH image is $MB MB uncompressed (limit $MAX_MB MB)"

USER_ID=$(docker image inspect -f '{{.Config.User}}' "$IMAGE")
[ "$USER_ID" = 10001:10001 ] || fail "image runs as '$USER_ID', not 10001:10001"
ok "runs as the unprivileged user $USER_ID"
LIC=$(docker image inspect -f '{{index .Config.Labels "org.opencontainers.image.licenses"}}' "$IMAGE")
[ "$LIC" = AGPL-3.0-or-later ] || fail "license label is '$LIC'"
ok "license label $LIC"
docker run --rm "${P[@]}" --entrypoint sh "$IMAGE" -c 'test -s /usr/share/licenses/recapito/LICENSE && test -s /usr/share/licenses/recapito/THIRD-PARTY-NOTICES && . /etc/os-release && echo "$PRETTY_NAME"' >"$WORK_OS" 2>/dev/null || fail "licenses are not in the image"
ok "LICENSE and THIRD-PARTY-NOTICES ship in the image ($(cat "$WORK_OS"))"
VERSION=$(docker run --rm "${P[@]}" "$IMAGE" version)
ok "runs from the container: version $VERSION"

docker run -d --name "$NAME" "${P[@]}" --read-only --cap-drop ALL --security-opt no-new-privileges:true "$IMAGE" >/dev/null
for _ in $(seq 90); do
  [ "$(docker inspect -f '{{.State.Health.Status}}' "$NAME")" = healthy ] && break
  [ "$(docker inspect -f '{{.State.Running}}' "$NAME")" = true ] || { docker logs "$NAME" >&2; fail "container stopped"; }
  sleep 2
done
[ "$(docker inspect -f '{{.State.Health.Status}}' "$NAME")" = healthy ] || { docker logs "$NAME" >&2; fail "never healthy"; }
ok "$ARCH container reports healthy on a read-only root with all capabilities dropped"
echo "IMAGE CHECK PASSED $ARCH"
