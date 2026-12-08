#!/usr/bin/env bash
set -euo pipefail

fail() {
  printf 'Error: %s\n' "$*" >&2 || :
  exit 1
}

interrupted() {
  printf '\nInstallation interrupted. Rerun the same command to resume any partial download.\n' >&2 || :
  exit "$1"
}

request() {
  curl -q --fail --location --proto '=https' --proto-redir '=https' --max-redirs 5 \
    --connect-timeout 10 "$@"
}

fetch_metadata() {
  request --silent --show-error --max-time 20 --retry 2 --retry-connrefused \
    --retry-max-time 45 "$@"
}

verify_archive() {
  printf '%s  %s\n' "$1" "$2" | sha256sum --strict --check "$3" -
}

download_archive() {
  local url=$1 partial=$2 checksum=$3 attempt status http_code max_attempts=3
  for ((attempt=1; attempt<=max_attempts; attempt++)); do
    printf 'Download attempt %d/%d. Curl shows size, speed and time left.\n' "$attempt" "$max_attempts"
    # A new invocation reads the current file size for each retry.
    if http_code=$(request --max-time 600 --speed-limit 1024 --speed-time 30 \
      --continue-at - --output "$partial" --write-out '%{http_code}' "$url"); then
      return 0
    else
      status=$?
    fi
    case "$status:$http_code" in
      33:*|22:416)
        # A server can reject the range when the previous run already downloaded the whole file.
        if verify_archive "$checksum" "$partial" --status; then return 0; fi
        rm -f -- "$partial"
        printf 'The server rejected the resume offset. Restarting the download from byte zero.\n' >&2
        ;;
      5:*|6:*|7:*|16:*|18:*|28:*|35:*|52:*|55:*|56:*|92:*|22:408|22:429|22:5??)
        ;;
      22:404) fail 'The release archive is missing. Check the tag and Linux assets on GitHub Releases.' ;;
      23:*) fail "Cannot write to $PWD. Check free space and permissions." ;;
      *) fail "Archive download failed (curl $status, HTTP $http_code). Check the curl message above." ;;
    esac
    if (( attempt < max_attempts )); then sleep 2; fi
  done
  fail 'Download attempts exhausted. Check your connection to GitHub and rerun to resume.'
}

main() (
  local arg=${1:-} tag version_url manifest tool arch
  local release_base=https://github.com/yuluo688/Botora/releases
  local version_pattern='^v[0-9]+\.[0-9]+\.[0-9]+(-[A-Za-z0-9.-]+)?$'
  (( $# <= 1 )) || fail 'Choose one release: --beta or a version such as v1.2.3. See --help.'
  case "$arg" in
    -h|--help)
      cat <<'EOF'
Usage: bash botora-install-linux.sh [--beta | VERSION]

  No argument    Install the latest Stable release.
  --beta         Install the latest Beta release.
  VERSION        Install a published tag such as v1.2.3 or 1.2.4-beta.1.
EOF
      exit 0
      ;;
    ''|--beta) ;;
    *) [[ v${arg#v} =~ $version_pattern ]] || fail 'Use --beta or a version such as v1.2.3. See --help.' ;;
  esac

  printf '\n[Environment] Checking Linux, tools and systemd\n'
  [[ $(uname -s) == Linux ]] || fail 'This installer requires Linux.'
  case "$(uname -m)" in
    x86_64) arch=amd64 ;;
    aarch64) arch=arm64 ;;
    *) fail 'Botora publishes Linux archives for x86-64 and ARM64.' ;;
  esac
  for tool in curl tar sha256sum flock systemctl; do
    command -v "$tool" >/dev/null || fail "Missing $tool. Install it using your Linux package manager and retry."
  done
  systemctl show --property=Version --value >/dev/null || fail 'Boot a Linux host with systemd running and retry.'
  if (( EUID != 0 )); then
    if ! command -v sudo >/dev/null || ! sudo -v; then
      fail 'Run the installer as root or from a terminal with sudo access.'
    fi
  fi

  printf '\n[Version] Resolving the release\n'
  case "$arg" in
    '')
      version_url=$(fetch_metadata --head --no-location --output /dev/null \
        --write-out '%{redirect_url}' "$release_base/latest") ||
        fail 'Cannot reach GitHub Releases. Check your network or HTTPS proxy and retry.'
      tag=${version_url#"$release_base/tag/"}
      [[ $tag =~ $version_pattern && $tag != *-* ]] ||
        fail 'No Stable release is available. Use --beta or pass a published tag from GitHub Releases.'
      ;;
    --beta)
      manifest=$(fetch_metadata "$release_base/download/channel-beta/manifest.json") ||
        fail 'Cannot fetch the Beta channel manifest. Check GitHub Releases and your network, or pass a published Beta tag.'
      tag=v$(sed -nE 's/^[[:space:]]*"version"[[:space:]]*:[[:space:]]*"([^"]+)"[[:space:]]*,?[[:space:]]*$/\1/p' <<< "$manifest")
      [[ $tag =~ $version_pattern && $tag == *-* ]] ||
        fail 'The Beta channel manifest has an invalid version. Pass a published Beta tag from GitHub Releases.'
      ;;
    *) tag=v${arg#v} ;;
  esac
  printf 'Selected %s (linux-%s).\n' "$tag" "$arch"

  local archive="botora-linux-$arch.tar.gz" release_url="$release_base/download/$tag"
  local work_dir checksum line match_count=0
  umask 077
  work_dir=$(mktemp -d) || fail 'Cannot create a temporary directory. Check free space and TMPDIR.'
  if [[ $work_dir != /* ]]; then work_dir="$PWD/$work_dir"; fi
  trap 'rm -rf -- "$work_dir"' EXIT
  trap 'interrupted 129' HUP
  trap 'interrupted 130' INT
  trap 'interrupted 143' TERM

  printf '\n[Download] Fetching the checksum and %s\n' "$archive"
  fetch_metadata --output "$work_dir/SHA256SUMS" "$release_url/SHA256SUMS" ||
    fail "Cannot fetch SHA256SUMS for $tag. Check that the release is published and accessible from this host."
  while IFS= read -r line; do
    line=${line%$'\r'}
    [[ $line =~ ^([[:xdigit:]]{64})[[:blank:]]+\*?([^[:space:]]+)$ ]] || continue
    if [[ ${BASH_REMATCH[2]} == "$archive" ]]; then
      checksum=${BASH_REMATCH[1]}
      ((match_count += 1))
    fi
  done < "$work_dir/SHA256SUMS"
  (( match_count == 1 )) || fail "SHA256SUMS must contain one entry for $archive. Check the release assets."

  local default_cache=~/.cache partial="$tag-$checksum-$archive.part"
  local cache_dir="${XDG_CACHE_HOME:-$default_cache}/botora"
  if ! mkdir -p -- "$cache_dir" || ! cd -- "$cache_dir"; then
    fail "Cannot access $cache_dir. Check permissions or set XDG_CACHE_HOME."
  fi
  exec 9>download.lock
  flock -n 9 || fail 'Another Botora download is using this cache. Retry when it finishes.'
  download_archive "$release_url/$archive" "$partial" "$checksum"

  printf '\n[Verify] Checking archive SHA-256\n'
  if ! verify_archive "$checksum" "$partial" --quiet; then
    rm -f -- "$partial"
    fail 'SHA-256 mismatch. The cached archive was removed. Rerun to download it again.'
  fi

  printf '\n[Extract] Unpacking %s\n' "$archive"
  tar -xzf "$partial" -C "$work_dir" --no-same-owner --no-same-permissions ||
    fail 'Cannot extract the verified archive. Check free space in the temporary directory and the release assets.'
  local installer="$work_dir/botora-${tag#v}-linux-$arch/deploy/linux/install.sh"
  [[ -f $installer ]] || fail 'The verified archive is missing its Linux installer. Check the release assets.'
  printf '\n[Install] Running the verified installer\n'
  local -a install_command=(bash "$installer")
  if (( EUID != 0 )); then install_command=(sudo "${install_command[@]}"); fi
  "${install_command[@]}" || fail 'The packaged installer failed. Check the output above and sudo journalctl -u botora.service -n 50.'
  rm -f -- "$partial"
)

main "$@"
