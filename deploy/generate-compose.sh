#!/usr/bin/env bash
# Writes a ready-to-use Compose folder for Recapito behind Caddy: compose.yaml,
# rendered from the compose.yaml beside this script with the chosen domain,
# HTTPS port, data folder and image written in, a copy of the Caddyfile, and
# the data folder, which UID and GID 10001 (the image's user) can write.
#
# usage: deploy/generate-compose.sh --domain HOST [options]   (--help lists them)
# Written for Bash 3.2 too, so it also runs with the Bash that macOS ships.
set -euo pipefail

HERE=$(cd "$(dirname "$0")" && pwd -P)
APP_ID=10001

usage() {
  cat <<'EOF'
Usage: generate-compose.sh --domain HOST [options]

Writes compose.yaml and Caddyfile for Recapito behind Caddy into a folder,
with your values filled in, and prepares the data folder.

  --domain HOST   Public host name that points at this machine (required).
  --port PORT     HTTPS port that people and senders use (default 443).
                  Port 80 is published too, for the certificate and the
                  redirect to HTTPS.
  --data DIR      Folder for the database (default: OUT/data). It is created
                  if missing and given to UID and GID 10001; it must be empty
                  unless that user can already write to it.
  --out DIR       Folder to write into (default: ./recapito).
  --version TAG   Image tag (default: latest, which follows the main branch).
  --image NAME    Image name without the tag
                  (default: ghcr.io/razdnut/recapito-app).
  --force         Replace compose.yaml and Caddyfile if OUT already has them.
                  The data folder is never emptied.
  -h, --help      Show this help.
EOF
}

die() { echo "generate-compose.sh: $*" >&2; exit 1; }

DOMAIN='' PORT=443 DATA='' OUT=recapito VERSION=latest IMAGE=ghcr.io/razdnut/recapito-app FORCE=''
while [ $# -gt 0 ]; do
  case $1 in
    -h | --help) usage; exit 0 ;;
    --force) FORCE=1; shift; continue ;;
    --domain=* | --port=* | --data=* | --out=* | --version=* | --image=*)
      opt=${1%%=*} val=${1#*=}; shift ;;
    --domain | --port | --data | --out | --version | --image)
      [ $# -ge 2 ] || die "$1 needs a value"
      opt=$1 val=$2; shift 2 ;;
    *) usage >&2; exit 2 ;;
  esac
  case $opt in
    --domain) DOMAIN=$val ;;
    --port) PORT=$val ;;
    --data) DATA=$val ;;
    --out) OUT=$val ;;
    --version) VERSION=$val ;;
    --image) IMAGE=$val ;;
  esac
done

# --- check the values --------------------------------------------------------
[ -n "$DOMAIN" ] || { usage >&2; exit 2; }
DOMAIN=$(printf '%s' "$DOMAIN" | tr '[:upper:]' '[:lower:]')
case $DOMAIN in
  *://* | */*) die "--domain takes the host name only, such as push.example.com" ;;
esac
label='[a-z0-9]([a-z0-9-]*[a-z0-9])?'
[[ $DOMAIN =~ ^($label\.)*$label$ ]] && [ ${#DOMAIN} -le 253 ] ||
  die "--domain '$DOMAIN' is not a host name"

[[ $PORT =~ ^[0-9]{1,5}$ ]] && [ "$PORT" -ge 1 ] && [ "$PORT" -le 65535 ] ||
  die "--port must be a number from 1 to 65535"
PORT=$((10#$PORT))
[ "$PORT" != 80 ] || die "--port cannot be 80: Caddy uses port 80 for the certificate and the redirect"

[[ $VERSION =~ ^[A-Za-z0-9_][A-Za-z0-9_.-]{0,127}$ ]] || die "--version '$VERSION' is not an image tag"
[[ $IMAGE =~ ^[a-z0-9]+([._:/-]+[a-z0-9]+)*$ ]] || die "--image '$IMAGE' is not an image name (leave out the tag)"

# Paths go into compose.yaml as written, so they keep to characters that need
# no quoting there and cannot be read as part of the volume syntax.
expand_path() { # path -> absolute path, with a leading ~/ expanded
  local p=$1
  case $p in "~") p=$HOME ;; "~/"*) p=$HOME/${p#"~/"} ;; esac
  case $p in /*) ;; *) p=$PWD/$p ;; esac
  [[ $p =~ ^/[A-Za-z0-9._/+@-]*$ ]] ||
    die "'$1' has a space or a character this script does not support; choose a folder such as /srv/recapito"
  printf '%s' "$p"
}
OUT=$(expand_path "$OUT")
[ -n "$DATA" ] && DATA=$(expand_path "$DATA")

# --- the output folder ---------------------------------------------------------
mkdir -p "$OUT" || die "cannot create $OUT"
OUT=$(cd "$OUT" && pwd -P)
[ "$OUT" != "$HERE" ] || die "--out must be another folder than the one holding the example files"
if [ -z "$FORCE" ]; then
  for f in compose.yaml Caddyfile; do
    [ ! -e "$OUT/$f" ] || die "$OUT/$f already exists; add --force to replace it (the data folder is kept)"
  done
fi
[ -n "$DATA" ] || DATA=$OUT/data

# --- the data folder -----------------------------------------------------------
REF=$IMAGE:$VERSION

have_image() {
  docker image inspect "$REF" >/dev/null 2>&1 || docker pull -q "$REF" >/dev/null 2>&1
}

# Docker Desktop keeps ownership of shared folders inside its VM, so the only
# reliable answer to "can the image's user write here" comes from a container.
app_can_write() {
  command -v docker >/dev/null 2>&1 && have_image &&
    docker run --rm --network none --user "$APP_ID:$APP_ID" --cap-drop ALL \
      --security-opt no-new-privileges:true -v "$DATA:/data" --entrypoint sh "$REF" \
      -c 'touch /data/.recapito-write-test && rm /data/.recapito-write-test' >/dev/null 2>&1
}

hand_over_hint="give it to UID $APP_ID yourself, for example with
  sudo install -d -o $APP_ID -g $APP_ID -m 0700 $DATA
and run this script again"

if ! mkdir -p "$DATA" 2>/dev/null; then
  die "cannot create $DATA; $hand_over_hint"
fi
[ "$DATA" != / ] || die "--data cannot be /"
# Resolved through its parent: a folder already given to UID 10001 with mode
# 0700 cannot be entered by anyone else.
DATA=$(cd "$(dirname "$DATA")" && pwd -P)/$(basename "$DATA")
owner=$(ls -nd "$DATA" | awk '{print $3 ":" $4}')
if [ "$owner" = "$APP_ID:$APP_ID" ]; then
  data_note="already belongs to UID and GID $APP_ID"
elif app_can_write; then
  data_note="UID $APP_ID can already write to it"
else
  [ -r "$DATA" ] && [ -z "$(ls -A "$DATA")" ] ||
    die "$DATA already has files that UID $APP_ID cannot write; choose an empty folder, or $hand_over_hint"
  if [ "$(id -u)" = 0 ]; then
    chmod 0700 "$DATA" && chown "$APP_ID:$APP_ID" "$DATA"
  else
    # Anyone who may run containers may do this; it avoids asking for sudo.
    command -v docker >/dev/null 2>&1 || die "docker is not installed; $hand_over_hint"
    have_image || die "cannot pull $REF; see 'Image access and local build' in docs/install.md"
    docker run --rm --network none --user 0:0 --cap-drop ALL --cap-add CHOWN --cap-add FOWNER \
      --security-opt no-new-privileges:true -v "$DATA:/data" --entrypoint sh "$REF" \
      -c "chmod 0700 /data && chown $APP_ID:$APP_ID /data" >/dev/null ||
      die "could not change the owner of $DATA through Docker; $hand_over_hint"
    app_can_write || die "UID $APP_ID still cannot write to $DATA; $hand_over_hint"
  fi
  data_note="created for UID and GID $APP_ID, mode 0700"
fi

# --- compose.yaml and Caddyfile ------------------------------------------------
if [ "$PORT" = 443 ]; then PUBLIC_URL=https://$DOMAIN; else PUBLIC_URL=https://$DOMAIN:$PORT; fi

# Each fill replaces ${NAME}, ${NAME:-default} or ${NAME:?message} with a value.
# The values were checked above, so none holds a character sed treats specially.
fills=()
fill() { fills+=(-e "s|[\$][{]$1(:[-?][^}]*)?[}]|$2|g"); }
# The public URL's default holds the domain variable, so the domain goes first.
fill RECAPITO_DOMAIN "$DOMAIN"
fill RECAPITO_PUBLIC_URL "$PUBLIC_URL"
fill RECAPITO_HTTPS_PORT "$PORT"
fill RECAPITO_DATA "$DATA"
fill RECAPITO_IMAGE "$IMAGE"
fill RECAPITO_VERSION "$VERSION"

tmp=$OUT/.compose.yaml.partial
trap 'rm -f "$tmp" "$OUT/.Caddyfile.partial"' EXIT
{
  cat <<EOF
# Recapito behind Caddy for $DOMAIN, written by generate-compose.sh from
# Recapito's deploy/compose.yaml. Run the script again with --force to change
# a value; the data folder is kept. See docs/install.md in the repository.
EOF
  # Skip the example's own header, and drop the named volume a folder replaces.
  awk 'NR == 1, /^[^#]/ { if (/^#/) next } { print }' "$HERE/compose.yaml" |
    sed -E "${fills[@]}" |
    sed '/^  recapito-data:$/d'
} > "$tmp"
if grep -n '[$][{]' "$tmp" >&2; then
  die "deploy/compose.yaml uses a variable this script does not fill in (line above)"
fi
cp "$HERE/Caddyfile" "$OUT/.Caddyfile.partial"
mv "$tmp" "$OUT/compose.yaml"
mv "$OUT/.Caddyfile.partial" "$OUT/Caddyfile"

cat <<EOF
Wrote $OUT/compose.yaml and $OUT/Caddyfile.
Data folder: $DATA ($data_note).
Recapito will answer at $PUBLIC_URL/ once $DOMAIN points at this machine
and ports 80 and $PORT reach it.

Next, set the admin password and start it:
  cd $OUT
  docker compose pull
  read -rsp 'Admin password (12+ characters): ' PW; echo
  printf '%s\\n' "\$PW" | docker compose run --rm -T --no-deps recapito set-admin-password admin
  unset PW
  docker compose up -d
EOF
