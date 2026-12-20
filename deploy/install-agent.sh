#!/bin/sh
# Install branchwall-agent for the current user (Linux and macOS). Never needs root.
#
#   sh install-agent.sh [--version vX.Y.Z] [--dir DIR] [--from URL] [--server URL]
#                       [--tool LIST] [--require-signature | --no-require-signature]
#                       [BWJ-CODE]
#   sh install-agent.sh --uninstall [--dir DIR]
#   curl -fsSL https://<branchwall-server>/install.sh | sh -s BWJ-XXXX-XXXX-XXXX
#
#   BWJ-CODE   a one-use join code from the settings page (also --code CODE):
#              after installing, the script runs `branchwall-agent join` with
#              it, so the machine is connected in one step. The code expires
#              after 30 minutes and the agent's token is never shown.
#   --tool     the AI tools to hook, a comma list of claude-code, codex,
#              copilot (e.g. --tool claude-code,copilot), passed to
#              `branchwall-agent join --tool`. Without it join picks: every
#              tool it finds on a first join; on a machine that already
#              reports from some tools (an update), exactly those again.
#   --version  release tag to install (default: the latest release)
#   --dir      where to put the binary (default: ~/.local/bin)
#   --from     download from URL only, never GitHub: fetches URL/<asset>,
#              URL/checksums.txt and URL/checksums.txt.sig. Use it for a
#              mirror, or for a Branchwall server started with --agent-dist
#              (which serves the signature too), e.g.
#              --from https://branchwall.example/api/v1/agent/download/latest
#              (the server redirects latest/<file> to one version for
#              every file; curl -L and wget follow it). Downloads are
#              https only, redirects included, unless URL itself is http://
#              (then it warns; the signature check still applies). If the
#              download from URL fails, the install stops: no fallback.
#   --require-signature
#              refuse to install unless checksums.txt.sig is there and checks
#              out against the release key. The default, for every source.
#   --no-require-signature
#              install with only the sha256 check when the signature cannot
#              be checked (no OpenSSL with Ed25519, or an unsigned mirror).
#              A signature that is present and WRONG always stops the install.
#   --server   the server to join with the code. Not needed when the script
#              came from the server itself (/install.sh): the server writes
#              its address into the SERVED_BY line below, the only line that
#              differs from the repo's copy. When that server also serves
#              agent releases, its copy is the fallback if GitHub fails
#              (see "Where the binary comes from" below).
#   --token    only used to print a ready-to-run join command
#   --uninstall
#              run `branchwall-agent leave` (removes its hooks and saved
#              token), then delete the binary from DIR
#
# It never prompts, so it is safe to run from scripts and AI tools.
#
# BRANCHWALL_PRIVACY_OFF (e.g. remote,os or minimal), when set, is saved by
# join as this machine's choice of fields not to send (branchwall-agent
# privacy changes it later).
#
# The binary comes from the GitHub Releases of branchwall/branchwall (see
# below for the other sources) and is checked against the release's
# checksums.txt (sha256) before it is installed.
# checksums.txt itself is signed by the release workflow (checksums.txt.sig,
# Ed25519); the public key is built into this script (RELEASE_KEY below, the
# same as deploy/release-key.pub). The signed checksums.txt names its release
# ("# version: vX.Y.Z"), which must match --version when given. The check uses `openssl pkeyutl` and needs
# OpenSSL 3 (or 1.1.1); macOS's own LibreSSL cannot do it, so on a Mac the
# script also looks for Homebrew's openssl@3. Without one: `brew install
# openssl@3`, or check by hand (docs/releasing.md) and pass --no-require-signature.
#
# Where the binary comes from:
#   --from URL    from URL only (a mirror or a Branchwall server), no GitHub
#                 access needed. Nothing else is tried if it fails.
#   otherwise     GitHub Releases first, the first of these that applies:
#                   GH_TOKEN or GITHUB_TOKEN  sent as an Authorization header
#                                to the GitHub API (for a private fork, or to
#                                avoid GitHub's rate limit on shared addresses)
#                   gh CLI, if installed and logged in (`gh auth login`)
#                   anonymously (the usual case)
#                 If that fails and the script was served by a Branchwall
#                 server that serves agent releases (/install.sh, SERVED_DIST
#                 below), it says so on stderr and downloads that server's
#                 copy instead: SERVED_BY/api/v1/agent/download/<version>, or
#                 .../latest without --version (so the server's latest, which
#                 may differ from GitHub's). The output names the source and
#                 the release installed.
# Every source gets the same checks: sha256, the signature and the version.
# A download that fails a check stops the install; only a failed download
# from GitHub moves on to the server.
set -eu

REPO="branchwall/branchwall"
GITHUB="https://github.com"
API="https://api.github.com/repos/$REPO"
VERSION=""
DIR="${HOME}/.local/bin"
FROM=""
SERVER="<server-url>"
TOKEN_ARG="<token>"
CODE=""
TOOL=""
# --tool values join accepts (internal/agent ToolByID; a test keeps them in step).
TOOL_IDS="claude-code claude codex copilot copilot-cli github-copilot"
UNINSTALL=""
REQUIRE_SIG=1    # 1 required (the default, for every source), 0 optional
HTTPS_ONLY=1     # downloads and their redirects: https only, unless --from http://
SERVED_BY='' SERVED_DIST=''  # filled in by the server that serves this script
# Ed25519 public key that signs checksums.txt: deploy/release-key.pub.
RELEASE_KEY="Pv4gMkEXK5aKo05q313k5J+sFwHKNKIz7rCg2ndthzk="

say() { printf '%s\n' "$*" >&2; }
die() { say "install-agent: $*"; exit 1; }

while [ $# -gt 0 ]; do
  case "$1" in
    --version) [ $# -ge 2 ] || die "--version needs a value"; VERSION=$2; shift 2 ;;
    --dir)     [ $# -ge 2 ] || die "--dir needs a value"; DIR=$2; shift 2 ;;
    --from)    [ $# -ge 2 ] || die "--from needs a value"; FROM=${2%/}; shift 2 ;;
    --server)  [ $# -ge 2 ] || die "--server needs a value"; SERVER=$2; shift 2 ;;
    --token)   [ $# -ge 2 ] || die "--token needs a value"; TOKEN_ARG=$2; shift 2 ;;
    --code)    [ $# -ge 2 ] || die "--code needs a value"; CODE=$2; shift 2 ;;
    --tool)    [ $# -ge 2 ] || die "--tool needs a value (claude-code, codex, copilot)"; TOOL=$2; shift 2 ;;
    --) shift ;;
    --uninstall) UNINSTALL=1; shift ;;
    --require-signature)    REQUIRE_SIG=1; shift ;;
    --no-require-signature) REQUIRE_SIG=0; shift ;;
    -h|--help)
      if [ -f "$0" ]; then sed -n '2,/^set -eu/p' "$0" | sed '$d' | sed 's/^# \{0,1\}//'
      else say "usage: install-agent.sh [--version vX.Y.Z] [--dir DIR] [--from URL] [--uninstall]"; fi
      exit 0 ;;
    [Bb][Ww][Jj]-*) CODE=$1; shift ;;
    *) die "unknown option: $1 (try --help)" ;;
  esac
done

# Served by a Branchwall server: join that server (--server still wins).
# The download still comes from GitHub first; see "download" below.
if [ -n "$SERVED_BY" ] && [ "$SERVER" = "<server-url>" ]; then
  SERVER=$SERVED_BY
fi
if [ -n "$CODE" ] && [ -z "$UNINSTALL" ]; then
  case "$CODE" in
    *[!A-Za-z0-9-]*) die "that does not look like a join code: $CODE" ;;
  esac
  [ "$SERVER" != "<server-url>" ] || die "a join code needs the server's address: add --server https://<your-server>"
fi

# --tool: every name must be one join knows, checked before downloading.
if [ -n "$TOOL" ]; then
  [ -z "$UNINSTALL" ] || die "--tool does not go with --uninstall (to unhook one tool: branchwall-agent leave --tool <tool>)"
  _any="" _ifs=$IFS
  set -f; IFS=,
  for _t in $TOOL; do
    _t=$(printf '%s' "$_t" | tr -d ' ' | tr 'ABCDEFGHIJKLMNOPQRSTUVWXYZ' 'abcdefghijklmnopqrstuvwxyz')
    [ -n "$_t" ] || continue
    case " $TOOL_IDS " in
      *" $_t "*) _any=1 ;;
      *) IFS=$_ifs; set +f; die "unknown tool: $_t (known: claude-code, codex, copilot)" ;;
    esac
  done
  IFS=$_ifs; set +f
  [ -n "$_any" ] || die "--tool needs a value (claude-code, codex, copilot)"
fi

if [ -n "$UNINSTALL" ]; then
  if [ -x "$DIR/branchwall-agent" ]; then
    "$DIR/branchwall-agent" leave || say "note: leave reported a problem (see above); removing the binary anyway"
    rm -f "$DIR/branchwall-agent" "$DIR/branchwall-agent.previous" "$DIR/branchwall-agent.new"
    say "removed $DIR/branchwall-agent"
  else
    say "no branchwall-agent in $DIR (use --dir if you installed it elsewhere)"
  fi
  exit 0
fi

[ "$(id -u)" != 0 ] || say "note: running as root is not needed; installing for root only."

# ---------------------------------------------------------------- platform
case "$(uname -s)" in
  Linux)  OS=linux ;;
  Darwin) OS=darwin ;;
  *) die "unsupported OS $(uname -s); on Windows use install-agent.ps1" ;;
esac
case "$(uname -m)" in
  x86_64|amd64)  ARCH=amd64 ;;
  aarch64|arm64) ARCH=arm64 ;;
  *) die "unsupported CPU $(uname -m); builds exist for amd64 and arm64" ;;
esac
# Rosetta: prefer the native arm64 build on Apple silicon.
if [ "$OS" = darwin ] && [ "$ARCH" = amd64 ] && [ "$(sysctl -n sysctl.proc_translated 2>/dev/null || echo 0)" = 1 ]; then
  ARCH=arm64
fi
ASSET="branchwall-agent_${OS}_${ARCH}"
say "platform: $OS/$ARCH"

# ---------------------------------------------------------------- tools
if command -v curl >/dev/null 2>&1; then DL=curl
elif command -v wget >/dev/null 2>&1; then DL=wget
else die "need curl or wget"; fi

if command -v sha256sum >/dev/null 2>&1; then SHA="sha256sum"
elif command -v shasum >/dev/null 2>&1; then SHA="shasum -a 256"
else die "need sha256sum or shasum"; fi

case "$FROM" in
  http://*|HTTP://*)
    HTTPS_ONLY=0
    say "warning: --from $FROM is plain http: anyone on the way can see and change the download.
         The release signature is still checked, so a changed binary is refused." ;;
  ""|https://*|HTTPS://*) ;;
  *) die "--from needs an https:// (or http://) URL" ;;
esac
WGET_HTTPS=""
if [ "$DL" = wget ] && [ "$HTTPS_ONLY" = 1 ]; then
  if wget --help 2>&1 | grep -q -- --https-only; then WGET_HTTPS=--https-only
  else say "note: this wget cannot refuse redirects to http; the release signature is still checked"; fi
fi

# fetch URL OUTFILE [ACCEPT_HEADER] [use-auth]
# With use-auth, the GitHub token is read by curl from a file, so it never
# shows up in `ps` on a shared box. curl drops it on the redirect to the
# storage host, which rejects a second auth method. Unless --from named an
# http:// URL, curl and wget refuse plain http, redirects included.
fetch() {
  _url=$1 _out=$2 _accept=${3:-} _auth=${4:-}
  if [ "$DL" = curl ]; then
    set -- -fsSL
    if [ "$HTTPS_ONLY" = 1 ]; then set -- "$@" --proto '=https' --proto-redir '=https'; fi
    if [ -n "$_accept" ]; then set -- "$@" -H "$_accept"; fi
    if [ -n "$_auth" ]; then set -- "$@" -H @"$TMP/auth"; fi
    curl "$@" -o "$_out" "$_url"
  else
    set -- -q
    if [ -n "$WGET_HTTPS" ]; then set -- "$@" "$WGET_HTTPS"; fi
    if [ -n "$_accept" ]; then set -- "$@" --header="$_accept"; fi
    wget "$@" -O "$_out" "$_url"
  fi
}

TMP=$(mktemp -d 2>/dev/null || mktemp -d -t branchwall)
trap 'rm -rf "$TMP"' EXIT INT TERM

# ---------------------------------------------------------------- download
GHTOKEN="${GH_TOKEN:-${GITHUB_TOKEN:-}}"

# Each attempt downloads into a new folder of its own ($D), so nothing a
# failed attempt left behind can end up in the next one.
N=0
new_dir() { N=$((N + 1)); D="$TMP/dl$N"; mkdir "$D"; }

# from_url URL: URL/<asset>, URL/checksums.txt and, when there,
# URL/checksums.txt.sig, into $D.
from_url() {
  fetch "$1/$ASSET" "$D/$ASSET" || { say "could not download $1/$ASSET"; return 1; }
  fetch "$1/checksums.txt" "$D/checksums.txt" || { say "could not download $1/checksums.txt"; return 1; }
  fetch "$1/checksums.txt.sig" "$D/checksums.txt.sig" 2>/dev/null || rm -f "$D/checksums.txt.sig"
}

# Map asset names to their API URLs without jq: in each asset object "url"
# comes before "name".
asset_url() {
  grep -oE '"url": *"[^"]*/releases/assets/[0-9]+"|"name": *"[^"]*"' "$D/release.json" |
    awk -v want="$1" '
      /"url"/  { sub(/^"url": *"/, ""); sub(/"$/, ""); url = $0; next }
      /"name"/ { sub(/^"name": *"/, ""); sub(/"$/, ""); if ($0 == want && url != "") { print url; exit } }'
}

# from_github: the release from GitHub into $D, with GH_TOKEN, the gh CLI
# or anonymously. Says what went wrong and returns 1 when it cannot.
from_github() {
  if [ -n "$GHTOKEN" ]; then
    say "downloading from GitHub with GH_TOKEN"
    if [ "$DL" != curl ]; then
      say "downloading with GH_TOKEN needs curl (wget resends the token on GitHub's redirect)"; return 1
    fi
    (umask 077; printf 'Authorization: Bearer %s\n' "$GHTOKEN" > "$TMP/auth") || return 1
    if [ -n "$VERSION" ]; then REL="$API/releases/tags/$VERSION"; else REL="$API/releases/latest"; fi
    fetch "$REL" "$D/release.json" "Accept: application/vnd.github+json" auth ||
      { say "could not read the release from GitHub (check the token can read $REPO)"; return 1; }
    U_BIN=$(asset_url "$ASSET"); U_SUM=$(asset_url checksums.txt); U_SIG=$(asset_url checksums.txt.sig)
    [ -n "$U_BIN" ] || { say "the GitHub release has no $ASSET"; return 1; }
    [ -n "$U_SUM" ] || { say "the GitHub release has no checksums.txt"; return 1; }
    fetch "$U_BIN" "$D/$ASSET" "Accept: application/octet-stream" auth || { say "download of $ASSET failed"; return 1; }
    fetch "$U_SUM" "$D/checksums.txt" "Accept: application/octet-stream" auth || { say "download of checksums.txt failed"; return 1; }
    if [ -n "$U_SIG" ]; then
      fetch "$U_SIG" "$D/checksums.txt.sig" "Accept: application/octet-stream" auth || { say "download of checksums.txt.sig failed"; return 1; }
    fi

  elif command -v gh >/dev/null 2>&1 && gh auth status >/dev/null 2>&1; then
    say "downloading from GitHub with the gh CLI"
    # shellcheck disable=SC2086
    gh release download ${VERSION:+"$VERSION"} --repo "$REPO" --dir "$D" \
      --pattern "$ASSET" --pattern checksums.txt || { say "gh release download failed"; return 1; }
    # Separately, so a release without a signature still gets the clear message below.
    # shellcheck disable=SC2086
    gh release download ${VERSION:+"$VERSION"} --repo "$REPO" --dir "$D" \
      --pattern checksums.txt.sig >/dev/null 2>&1 || rm -f "$D/checksums.txt.sig"

  else
    say "downloading from GitHub Releases"
    if [ -n "$VERSION" ]; then BASE="$GITHUB/$REPO/releases/download/$VERSION"
    else BASE="$GITHUB/$REPO/releases/latest/download"; fi
    from_url "$BASE"
  fi
}

# Served by a Branchwall server with agent releases (and no --from): that
# server's copy, used only when GitHub fails.
FALLBACK=""
if [ -z "$FROM" ] && [ -n "$SERVED_BY" ] && [ "$SERVED_DIST" = 1 ]; then
  FALLBACK="$SERVED_BY/api/v1/agent/download/${VERSION:-latest}"
fi

new_dir
if [ -n "$FROM" ]; then
  say "downloading from $FROM"
  from_url "$FROM" || die "download from $FROM failed; not installing"
  SRC=$FROM
elif from_github; then
  SRC="GitHub Releases"
elif [ -n "$FALLBACK" ]; then
  say "GitHub could not be reached or had no usable release (see above), so this
installs the copy on the Branchwall server that served this script, $SERVED_BY.
It gets the same checks: sha256, the release signature and the version."
  case "$FALLBACK" in
    http://*|HTTP://*)
      HTTPS_ONLY=0 WGET_HTTPS=""
      say "warning: $SERVED_BY is plain http: anyone on the way can see and change the download.
         The release signature is still checked, so a changed binary is refused." ;;
  esac
  new_dir
  say "downloading from $FALLBACK"
  from_url "$FALLBACK" || die "download from $SERVED_BY failed too; not installing"
  SRC=$SERVED_BY
else
  die "download from GitHub failed. Check the network and the version (--version),
or use --from <url> to download from your Branchwall server. A private fork
needs GH_TOKEN (a token that can read it) or 'gh auth login'."
fi

# ---------------------------------------------------------------- verify
WANT=$(awk -v f="$ASSET" '{ n = $2; sub(/^\*/, "", n); if (n == f) { print $1; exit } }' "$D/checksums.txt")
[ -n "$WANT" ] || die "checksums.txt has no entry for $ASSET"
GOT=$($SHA "$D/$ASSET" | awk '{ print $1 }')
[ "$WANT" = "$GOT" ] || die "checksum mismatch for $ASSET (want $WANT, got $GOT); not installing"
say "checksum ok"

# ---------------------------------------------------------------- signature
# capable OPENSSL: can it check an Ed25519 signature over raw input? Tried on
# RFC 8032's test vector 2 (message 0x72), so a failure on checksums.txt
# below means a bad signature, not a missing feature.
capable() {
  printf -- '-----BEGIN PUBLIC KEY-----\nMCowBQYDK2VwAyEAPUAXw+hDiVqStwqnTRt+vJyYLM8uxJaMwM1V8Sr0Zgw=\n-----END PUBLIC KEY-----\n' > "$TMP/probe.pem"
  printf 'r' > "$TMP/probe.msg"
  printf '%s' 'kqAJqfDUyrhyDoILX2QlQKKye1QWUD+Ps3YiI+vbadoIWsHkPhWZbkWPNhPQ8R2MOHsurrQwKu6wDSkWErsMAA==' |
    "$1" base64 -d -A > "$TMP/probe.sig" 2>/dev/null &&
    "$1" pkeyutl -verify -pubin -inkey "$TMP/probe.pem" -rawin -in "$TMP/probe.msg" -sigfile "$TMP/probe.sig" >/dev/null 2>&1
}
OPENSSL=""
for c in openssl /opt/homebrew/opt/openssl@3/bin/openssl /usr/local/opt/openssl@3/bin/openssl; do
  if command -v "$c" >/dev/null 2>&1 && capable "$c"; then OPENSSL=$c; break; fi
done

SIG="$D/checksums.txt.sig"
if [ -f "$SIG" ]; then
  if [ -n "$OPENSSL" ]; then
    # An Ed25519 public key in PEM is a fixed 12-byte DER prefix and the 32-byte
    # key; 12 bytes is 16 base64 characters, so the two base64 strings join.
    printf -- '-----BEGIN PUBLIC KEY-----\nMCowBQYDK2VwAyEA%s\n-----END PUBLIC KEY-----\n' "$RELEASE_KEY" > "$TMP/release-key.pem"
    tr -d ' \r\n' < "$SIG" | "$OPENSSL" base64 -d -A > "$TMP/checksums.sig.bin" 2>/dev/null || die "checksums.txt.sig is not valid base64; not installing"
    "$OPENSSL" pkeyutl -verify -pubin -inkey "$TMP/release-key.pem" -rawin \
      -in "$D/checksums.txt" -sigfile "$TMP/checksums.sig.bin" >/dev/null 2>&1 ||
      die "SIGNATURE CHECK FAILED: checksums.txt is not signed by the Branchwall release key; not installing"
    say "signature ok (checksums.txt is signed by the release key)"
  elif [ "$REQUIRE_SIG" = 1 ]; then
    die "cannot check checksums.txt.sig: no OpenSSL with Ed25519 support here.
Install OpenSSL 3 (macOS: brew install openssl@3) and run this again, or check
the download by hand (docs/releasing.md) and pass --no-require-signature."
  else
    say "warning: signature NOT checked (no OpenSSL with Ed25519 support); sha256 only"
  fi
elif [ "$REQUIRE_SIG" = 1 ]; then
  die "the release has no checksums.txt.sig, and a signature is required.
Pass --no-require-signature to install with the sha256 check only."
else
  say "note: no checksums.txt.sig to check; sha256 only"
fi

# The release checksums.txt names its version, under the signature.
SIGNED_VER=$(sed -n 's/^# version: //p' "$D/checksums.txt" | tr -d '\r')
case "$SIGNED_VER" in
  *"
"*) die "checksums.txt names more than one version; not installing" ;;
esac
if [ -n "$VERSION" ] && [ "${SIGNED_VER#v}" != "${VERSION#v}" ]; then
  die "asked for $VERSION, but checksums.txt is for ${SIGNED_VER:-no version}; not installing"
fi
say "release: ${SIGNED_VER:-not named in checksums.txt} (from $SRC)"

# ---------------------------------------------------------------- install
mkdir -p "$DIR"
chmod 0755 "$D/$ASSET"
mv -f "$D/$ASSET" "$DIR/branchwall-agent"
say "installed $DIR/branchwall-agent"

case ":$PATH:" in
  *":$DIR:"*) BIN=branchwall-agent ;;
  *) BIN="$DIR/branchwall-agent"
     say "note: $DIR is not on your PATH. Add it, e.g.:  echo 'export PATH=\"$DIR:\$PATH\"' >> ~/.profile" ;;
esac

TOOL_FLAG=""
[ -z "$TOOL" ] || TOOL_FLAG=" --tool $TOOL"
if [ -n "$CODE" ]; then
  say "joining $SERVER"
  if [ -n "$TOOL" ]; then
    "$DIR/branchwall-agent" join "$SERVER" --code "$CODE" --tool "$TOOL"
  else
    "$DIR/branchwall-agent" join "$SERVER" --code "$CODE"
  fi ||
    die "the agent is installed, but join failed (see above). Get a new code from the settings page and run: $BIN join $SERVER --code <code>$TOOL_FLAG"
else
  printf '\nNext, connect this machine (get a token from the settings page, People):\n\n  %s join %s --token %s%s\n\n' \
    "$BIN" "$SERVER" "$TOKEN_ARG" "$TOOL_FLAG"
fi
say "To remove it later: $BIN leave, then delete $DIR/branchwall-agent (or run this script with --uninstall)."
