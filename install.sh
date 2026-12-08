#!/usr/bin/env bash
set -euo pipefail

readonly github_releases=https://github.com/yuluo688/Botora/releases
readonly version_pattern='^v[0-9]+\.[0-9]+\.[0-9]+(-[A-Za-z0-9.-]+)?$'

fail() {
  printf 'Error: %s\n' "$*" >&2 || :
  exit 1
}

fail_source() {
  fail "$* Use --mirror HTTPS_URL to use a trusted source directly, or remove mirror options to use GitHub directly."
}

interrupted() {
  printf '\nInstallation interrupted. Rerun the same command to resume any partial download.\n' >&2 || :
  exit "$1"
}

request() {
  curl -q --globoff --fail --location --proto '=https' --proto-redir '=https' --max-redirs 5 \
    --connect-timeout 10 "$@"
}

fetch_metadata() {
  request --silent --show-error --max-time 20 --retry 2 --retry-connrefused \
    --retry-max-time 45 "$@"
}

resolve_version() {
  local source=$1 channel=$2 redirect manifest tag
  shift 2
  if [[ $channel == --beta ]]; then
    manifest=$("$@" "$source/download/channel-beta/manifest.json") || return 1
    tag=v$(sed -nE 's/^[[:space:]]*"version"[[:space:]]*:[[:space:]]*"([^"]+)"[[:space:]]*,?[[:space:]]*$/\1/p' <<< "$manifest")
    if [[ ! $tag =~ $version_pattern || $tag != *-* ]]; then
      printf 'The Beta channel manifest at %s has an invalid version. Pass a published Beta tag.\n' "$source" >&2
      return 1
    fi
  else
    redirect=$("$@" --head --no-location --output /dev/null --write-out '%{redirect_url}' "$source/latest") || return 1
    tag=${redirect##*/tag/}
    if [[ ! $tag =~ $version_pattern || $tag == *-* ]]; then
      printf 'No Stable release is available at %s/latest. Use --beta or pass a published tag.\n' "$source" >&2
      return 1
    fi
  fi
  printf '%s\n' "$tag"
}

release_checksum() {
  local url=$1 archive=$2 sums line checksum='' matches=0
  shift 2
  if ! sums=$("$@" "$url"); then
    printf 'Cannot fetch %s. Check the curl message above and whether the source has this release.\n' "$url" >&2
    return 1
  fi
  while IFS= read -r line; do
    line=${line%$'\r'}
    [[ $line =~ ^([[:xdigit:]]{64})[[:blank:]]+\*?([^[:space:]]+)$ ]] || continue
    if [[ ${BASH_REMATCH[2]} == "$archive" ]]; then
      checksum=${BASH_REMATCH[1],,}
      ((matches += 1))
    fi
  done <<< "$sums"
  if (( matches != 1 )); then
    printf '%s must contain one SHA-256 entry for %s.\n' "$url" "$archive" >&2
    return 1
  fi
  printf '%s\n' "$checksum"
}

probe_version() {
  local work_dir=$1 channel=$2 i job
  shift 2
  local -a sources=("$@") jobs=()
  for i in "${!sources[@]}"; do
    resolve_version "${sources[i]}" "$channel" request --silent --show-error --max-time 2 \
      >"$work_dir/version.$i" 2>"$work_dir/version-error.$i" &
    jobs+=("$!")
  done
  for job in "${jobs[@]}"; do wait "$job" || :; done
  # Prefer GitHub's channel metadata, then the configured mirrors in order.
  for i in "${!sources[@]}"; do
    if [[ -s "$work_dir/version.$i" ]]; then
      printf 'Using release metadata from %s.\n' "${sources[i]}" >&2
      cat -- "$work_dir/version.$i"
      return
    fi
    printf 'Could not resolve a version at %s.\n' "${sources[i]}" >&2
    cat -- "$work_dir/version-error.$i" >&2
  done
  fail_source 'No configured source resolved the release within the probe window. Pass a published tag if the mirror only hosts release files.'
}

probe_archive() {
  local url=$1 bytes=65536 metrics status=0
  # Cap the output even if a server ignores Range and sends a chunked response.
  metrics=$(request --silent --max-time 3 --range "0-$((bytes - 1))" --max-filesize "$bytes" \
    --output >(head -c "$bytes" >/dev/null) --write-out '%{http_code} %{time_starttransfer} %{speed_download} %{size_download}' "$url") || status=$?
  printf '%s %s\n' "$status" "$metrics"
}

rank_sources() {
  local work_dir=$1 tag=$2 archive=$3 i job url checksum='' candidate status http latency speed bytes
  shift 3
  local -a sources=("$@") jobs=()
  for i in "${!sources[@]}"; do
    url="${sources[i]}/download/$tag"
    release_checksum "$url/SHA256SUMS" "$archive" request --silent --show-error --max-time 3 \
      >"$work_dir/checksum.$i" 2>"$work_dir/checksum-error.$i" &
    jobs+=("$!")
    probe_archive "$url/$archive" >"$work_dir/probe.$i" &
    jobs+=("$!")
  done
  for job in "${jobs[@]}"; do wait "$job" || :; done

  : >"$work_dir/speeds"
  for i in "${!sources[@]}"; do
    candidate=$(<"$work_dir/checksum.$i")
    if [[ -z $candidate ]]; then
      cat -- "$work_dir/checksum-error.$i" >&2
      continue
    fi
    # Prefer GitHub's checksum, then the order configured by the user.
    checksum=${checksum:-$candidate}
    if [[ $candidate != "$checksum" ]]; then
      printf 'Skipping %s: SHA-256 differs for %s.\n' "${sources[i]}" "$tag" >&2
      continue
    fi
    read -r status http latency speed bytes < "$work_dir/probe.$i"
    if [[ $status == 0 && ( $http == 206 || $http == 200 ) && $bytes != 0 ]]; then
      printf '  %s  response %s s, sample %s B/s\n' "${sources[i]}" "$latency" "$speed" >&2
      printf '%s %s %s\n' "$speed" "$latency" "$i" >>"$work_dir/speeds"
    else
      printf '  %s  no speed sample (curl %s, HTTP %s)\n' "${sources[i]}" "$status" "${http:-000}" >&2
      if [[ $http != 404 && $http != 410 ]]; then
        printf '0 99 %s\n' "$i" >>"$work_dir/speeds"
      fi
    fi
  done
  [[ -s "$work_dir/speeds" ]] || fail_source "No usable source supplied a compatible archive for $tag within the probe window."
  printf '%s\n' "$checksum"
  LC_ALL=C sort -k1,1nr -k2,2n -k3,3n "$work_dir/speeds" | while read -r speed latency i; do
    printf '%s\n' "${sources[i]}"
  done
}

verify_archive() {
  printf '%s  %s\n' "$1" "$2" | sha256sum --strict --check "$3" -
}

download_archive() {
  local tag=$1 archive=$2 partial=$3 checksum=$4 source=$5
  shift 5
  local -a alternates=("$@")
  local attempt status http_code reason retry reset candidate candidate_checksum next=0 max_attempts=3
  for ((attempt=1; attempt<=max_attempts; attempt++)); do
    printf 'Download attempt %d/%d from %s\n' "$attempt" "$max_attempts" "$source"
    retry=true reset=false
    # A new invocation reads the current file size for each retry.
    if http_code=$(request --speed-limit 1024 --speed-time 30 \
      --continue-at - --output "$partial" --write-out '%{http_code}' "$source/download/$tag/$archive"); then
      printf '\n[Verify] Checking archive SHA-256\n'
      if verify_archive "$checksum" "$partial" --quiet; then return 0; fi
      rm -f -- "$partial"
      reason='SHA-256 mismatch. The cached archive was removed.'
      retry=false
    else
      status=$?
      reason="Archive download failed (curl $status, HTTP $http_code). Check the curl message above."
      case "$status:$http_code" in
        33:*|22:416)
          # The offset can already be at the end when an earlier transfer was interrupted.
          if verify_archive "$checksum" "$partial" --status; then
            printf '\n[Verify] Cached archive passed SHA-256\n'
            return 0
          fi
          reset=true
          ;;
        5:*|6:*|7:*|16:*|18:*|28:*|35:*|52:*|55:*|56:*|92:*|22:408|22:429|22:5??) ;;
        22:404)
          reason='The release archive is missing (HTTP 404). Check the published tag and Linux assets at the selected source.'
          retry=false
          ;;
        23:*) fail "Cannot write to $PWD. Check free space and permissions." ;;
        *) retry=false ;;
      esac
    fi

    while (( attempt < max_attempts && next < ${#alternates[@]} )); do
      candidate=${alternates[next]}
      ((next += 1))
      if candidate_checksum=$(release_checksum "$candidate/download/$tag/SHA256SUMS" "$archive" \
        request --silent --show-error --max-time 3) && [[ $candidate_checksum == "$checksum" ]]; then
        printf '%s Switching to %s for %s.\n' "$reason" "$candidate" "$tag" >&2
        source=$candidate
        continue 2
      fi
      printf 'Skipping %s: matching SHA-256 could not be confirmed for %s.\n' "$candidate" "$tag" >&2
    done

    if $reset; then
      rm -f -- "$partial"
      printf 'The server rejected the resume offset. Restarting the download from byte zero.\n' >&2
    fi
    if ! $retry; then fail_source "$reason"; fi
    if (( attempt < max_attempts )); then sleep 2; fi
  done
  fail_source "Download attempts exhausted. $reason Rerun with the same version to resume."
}

detect_public_host() {
  local address octet='(25[0-5]|2[0-4][0-9]|1?[0-9]{1,2})'
  # Ask from the server itself so cloud NAT works and the download proxy's IP is ignored.
  address=$(curl -q -fsS --proto '=https' --noproxy '*' --max-time 5 https://api64.ipify.org) || return 1
  if [[ $address =~ ^($octet\.){3}${octet}$ ]]; then
    printf '%s\n' "$address"
  elif [[ $address =~ ^[23][[:xdigit:]]{3}:[[:xdigit:]:]{1,34}$ ]]; then
    printf '[%s]\n' "$address"
  else
    return 1
  fi
}

open_http_firewall_port() {
  local family=$1 status interface zone
  if command -v ufw >/dev/null && status=$(LC_ALL=C ufw status 2>/dev/null) && [[ $status == 'Status: active'* ]]; then
    if ufw allow 8787/tcp >/dev/null; then
      printf '  Firewall  UFW allows TCP 8787\n'
    else
      printf 'Warning: UFW could not open TCP 8787.\n' >&2
    fi
  elif command -v firewall-cmd >/dev/null && firewall-cmd --state >/dev/null 2>&1; then
    local -a zone_option=()
    if command -v ip >/dev/null &&
      interface=$(ip "$family" route show default | awk 'NR == 1 { for (i=1; i<NF; i++) if ($i == "dev") { print $(i+1); break } }') &&
      [[ -n $interface ]] && zone=$(firewall-cmd --get-zone-of-interface="$interface" 2>/dev/null) &&
      [[ -n $zone && $zone != 'no zone' ]]; then
      zone_option=("--zone=$zone")
    fi
    if firewall-cmd "${zone_option[@]}" --permanent --add-port=8787/tcp >/dev/null &&
      firewall-cmd "${zone_option[@]}" --add-port=8787/tcp >/dev/null; then
      printf '  Firewall  firewalld allows TCP 8787\n'
    else
      printf 'Warning: firewalld could not open TCP 8787.\n' >&2
    fi
  else
    printf '  Firewall  No active UFW or firewalld detected\n'
  fi
}

current_setup_code() {
  local invocation entry code attempt
  invocation=$(systemctl show --property=InvocationID --value botora.service) || return 1
  [[ $invocation =~ ^[0-9a-f]{32}$ ]] || return 1
  for attempt in {1..4}; do
    if entry=$(journalctl --no-pager -o cat -n 1 -u botora.service \
      --grep='/#setup=[0-9a-f]{48}$' "_SYSTEMD_INVOCATION_ID=$invocation" 2>/dev/null); then
      code=${entry##*/#setup=}
      if [[ $code =~ ^[0-9a-f]{48}$ ]]; then
        printf '%s\n' "$code"
        return 0
      fi
    fi
    sleep 0.25
  done
  return 1
}

report_remote_access() {
  local local_url=http://127.0.0.1:8787 url=http://127.0.0.1:8787 public_host status='' code family=-4
  local required_field='"required"[[:space:]]*:[[:space:]]*(true|false)'
  if ! systemctl is-active --quiet botora.service 2>/dev/null; then
    printf 'Warning: botora.service is inactive. The installer could not determine the access URL.\n' >&2
    return
  fi
  if public_host=$(detect_public_host); then
    # Exercise the public Host header against the local listener without requiring NAT hairpinning.
    if status=$(curl -q -fs --noproxy '*' --max-time 2 -H "Host: $public_host:8787" "$local_url/api/setup") &&
      [[ $status =~ $required_field ]]; then
      url="http://$public_host:8787"
      if [[ $public_host == \[* ]]; then family=-6; fi
    else
      printf 'Botora did not accept direct HTTP at the detected address %s. Check the Remote Access policy.\n' "$public_host" >&2
    fi
  else
    printf 'Could not detect a public IP address.\n' >&2
  fi

  printf '\n[Access]\n  Open      %s\n' "$url"
  if [[ $url != "$local_url" ]]; then
    open_http_firewall_port "$family"
    printf '  Cloud servers also need inbound TCP 8787 in their security group.\n'
  else
    status=$(curl -q -fs --noproxy '*' --max-time 2 "$local_url/api/setup") || status=''
  fi
  if [[ $status =~ $required_field && ${BASH_REMATCH[1]} == true ]]; then
    if code=$(current_setup_code); then
      printf '  Setup code  %s\n' "$code"
      if [[ $url != "$local_url" ]]; then printf '  Setup link  %s/#setup=%s\n' "$url" "$code"; fi
    else
      printf 'Warning: Could not read the setup code for the current service invocation.\n' >&2
    fi
  fi
}

configure_sudoers_bootstrap() {
  local sudoers_file=/etc/sudoers.d/botora tmp_dir candidate
  if [[ -e "$sudoers_file" || -L "$sudoers_file" ]]; then
    return 0
  fi
  if [[ ! -d /etc/sudoers.d ]] || ! command -v sudo >/dev/null || ! command -v visudo >/dev/null; then
    printf 'Warning: sudo or visudo is unavailable; skipping %s.\n' "$sudoers_file" >&2
    return 0
  fi
  tmp_dir=$(mktemp -d) || return 1
  candidate="$tmp_dir/botora.sudoers"
  cat > "$candidate" <<'EOF'
Defaults:botora !requiretty, logfile="/var/log/botora-sudo.log"
botora ALL=(ALL) NOPASSWD: ALL
EOF
  if ! visudo -cf "$candidate" >/dev/null 2>&1; then
    printf 'botora ALL=(ALL) NOPASSWD: ALL\n' > "$candidate"
    if ! visudo -cf "$candidate" >/dev/null 2>&1; then
      rm -rf -- "$tmp_dir"
      fail 'Cannot validate the sudoers rule for botora.'
    fi
  fi
  chown root:root -- "$candidate"
  chmod 0440 -- "$candidate"
  mv -fT -- "$candidate" "$sudoers_file"
  rm -rf -- "$tmp_dir"
}

main() (
  local arg='' direct_source='' mirror tag tool arch enable_sudoers=1
  local -a sources=("$github_releases") routes=() plan=()
  local mirror_pattern='^https://[^/@?#[:space:]]+(/[^?#[:space:]]*)?$'
  while (( $# )); do
    case "$1" in
      -h|--help)
        cat <<'EOF'
Usage: bash botora-install-linux.sh [--mirror HTTPS_URL | --add-mirror HTTPS_URL ...] [--no-passwordless-sudo] [--beta | VERSION]

  No version option       Install the latest Stable release.
  --beta                  Install the latest Beta release.
  VERSION                 Install a published tag such as v1.2.3 or 1.2.4-beta.1.
  --mirror HTTPS_URL      Use only this trusted Release source and skip speed tests.
  --add-mirror HTTPS_URL  Add a trusted Release mirror to automatic selection with GitHub. Repeat to add more.
  --no-passwordless-sudo  Skip configuring /etc/sudoers.d/botora for passwordless sudo.

Without mirror options, the installer uses GitHub directly. Mirror URLs use the GitHub Releases path layout.
EOF
        exit 0
        ;;
      --no-passwordless-sudo)
        enable_sudoers=0
        ;;
      --mirror|--add-mirror)
        mirror=${2:-}
        [[ $mirror =~ $mirror_pattern ]] ||
          fail "$1 requires an HTTPS base URL without credentials, a query or a fragment. Example: https://mirror.example.com/Botora/releases"
        mirror=${mirror%/}
        if [[ $1 == --mirror ]]; then
          [[ -z $direct_source ]] || fail 'Choose one source with --mirror. Use --add-mirror for automatic selection.'
          direct_source=$mirror
        elif [[ " ${sources[*]} " != *" $mirror "* ]]; then
          sources+=("$mirror")
        fi
        shift
        ;;
      *)
        [[ -z $arg ]] || fail 'Choose one release: --beta or a version such as v1.2.3. See --help.'
        arg=$1
        ;;
    esac
    shift
  done
  if [[ -n $direct_source ]]; then
    (( ${#sources[@]} == 1 )) || fail 'Use either --mirror for a direct source or --add-mirror for automatic selection.'
    sources=("$direct_source")
  fi
  case "$arg" in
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

  local archive="botora-linux-$arch.tar.gz" work_dir checksum
  umask 077
  work_dir=$(mktemp -d) || fail 'Cannot create a temporary directory. Check free space and TMPDIR.'
  if [[ $work_dir != /* ]]; then work_dir="$PWD/$work_dir"; fi
  trap 'rm -rf -- "$work_dir"' EXIT
  trap 'interrupted 129' HUP
  trap 'interrupted 130' INT
  trap 'interrupted 143' TERM

  printf '\n[Version] Resolving the release\n'
  if [[ -n $arg && $arg != --beta ]]; then
    tag=v${arg#v}
  elif (( ${#sources[@]} > 1 )); then
    tag=$(probe_version "$work_dir" "$arg" "${sources[@]}")
  else
    tag=$(resolve_version "${sources[0]}" "$arg" fetch_metadata) ||
      fail_source "Cannot resolve the requested release at ${sources[0]}. Check the message above or pass a published tag."
  fi
  printf 'Selected %s (linux-%s).\n' "$tag" "$arch"

  if (( ${#sources[@]} > 1 )); then
    printf '\n[Sources] Testing the configured Release sources in parallel\n'
    rank_sources "$work_dir" "$tag" "$archive" "${sources[@]}" > "$work_dir/routes"
    mapfile -t plan < "$work_dir/routes"
    checksum=${plan[0]}
    routes=("${plan[@]:1}")
  else
    printf '\n[Download] Fetching SHA256SUMS from %s\n' "${sources[0]}"
    checksum=$(release_checksum "${sources[0]}/download/$tag/SHA256SUMS" "$archive" fetch_metadata) ||
      fail_source "Cannot verify the checksum for $tag."
    routes=("${sources[0]}")
  fi

  local default_cache=~/.cache partial="$tag-$checksum-$archive.part"
  local cache_dir="${XDG_CACHE_HOME:-$default_cache}/botora"
  if ! mkdir -p -- "$cache_dir" || ! cd -- "$cache_dir"; then
    fail "Cannot access $cache_dir. Check permissions or set XDG_CACHE_HOME."
  fi
  exec 9>download.lock
  flock -n 9 || fail 'Another Botora download is using this cache. Retry when it finishes.'
  printf '\n[Download] Fetching %s\n' "$archive"
  download_archive "$tag" "$archive" "$partial" "$checksum" "${routes[@]}"

  printf '\n[Extract] Unpacking %s\n' "$archive"
  tar -xzf "$partial" -C "$work_dir" --no-same-owner --no-same-permissions ||
    fail 'Cannot extract the verified archive. Check free space in the temporary directory and the release assets.'
  local installer="$work_dir/botora-${tag#v}-linux-$arch/deploy/linux/install.sh"
  [[ -f $installer ]] || fail 'The verified archive is missing its Linux installer. Check the release assets.'
  printf '\n[Install] Running the verified installer\n'
  # Report access from the bootstrap so this also works with already published archives.
  local privileged_script
  privileged_script=$(declare -f fail detect_public_host open_http_firewall_port current_setup_code report_remote_access configure_sudoers_bootstrap)
  privileged_script+=$'\nexport PATH=/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin\n'
  privileged_script+=$'if (( $2 )); then\n  bash "$1"\n  configure_sudoers_bootstrap\nelif grep -q -- "--no-passwordless-sudo" "$1"; then\n  bash "$1" --no-passwordless-sudo\nelse\n  bash "$1"\nfi\nreport_remote_access\n'
  local -a install_command=(bash -euo pipefail -c "$privileged_script" -- "$installer" "$enable_sudoers")
  if (( EUID != 0 )); then install_command=(sudo "${install_command[@]}"); fi
  "${install_command[@]}" || fail 'The packaged installer failed. Check the output above and sudo journalctl -u botora.service -n 50.'
  rm -f -- "$partial"
)

main "$@"
