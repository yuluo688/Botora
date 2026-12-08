#!/usr/bin/env bash
set -Eeuo pipefail
export PATH=/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin
umask 022

fail() {
  printf 'Error: %s\n' "$*" >&2 || :
  exit 1
}

trap 'fail "Installation failed at line $LINENO. Check the command output and sudo journalctl -u botora.service -n 50."' ERR

configure_swap() {
  local size_mib=2048
  local swap_dir=/var/lib/botora-swap
  local swap_file="$swap_dir/swapfile"
  local unit unit_file
  unit=$(systemd-escape --path --suffix=swap "$swap_file")
  unit_file="/etc/systemd/system/$unit"

  if [[ ! -f "$unit_file" ]] && awk 'NR > 1 { active = 1 } END { exit !active }' /proc/swaps; then
    printf "Using the host's active swap.\n"
    return
  fi

  if [[ ! -f "$swap_file" ]]; then
    printf 'Creating a 2 GiB swap file at %s.\n' "$swap_file"
    install -d -m 0700 "$swap_dir"
    (
      local available_kib temp_file="$swap_file.install"
      rm -f -- "$temp_file"
      available_kib=$(df -k --output=avail "$swap_dir" | awk 'NR == 2 { print $1 }')
      (( available_kib >= size_mib * 1024 )) || fail "Free at least 2 GiB in $swap_dir to create the swap file."
      umask 077
      trap 'rm -f -- "$temp_file"' EXIT

      if [[ $(stat -f -c %T "$swap_dir") == btrfs ]]; then
        btrfs filesystem mkswapfile --size "${size_mib}M" "$temp_file" ||
          fail 'Cannot create swap on Btrfs. Check the filesystem configuration and use btrfs-progs 6.1 or later.'
      else
        dd if=/dev/zero of="$temp_file" bs=1M count="$size_mib" conv=fsync status=none
        mkswap "$temp_file"
      fi
      mv -T -- "$temp_file" "$swap_file"
    )
  fi

  if [[ ! -f "$unit_file" ]]; then
    cat > "$unit_file.install" <<EOF
[Unit]
Description=Botora swap file

[Swap]
What=$swap_file

[Install]
WantedBy=swap.target
EOF
    mv -T -- "$unit_file.install" "$unit_file"
  fi
  systemctl daemon-reload
  systemctl start "$unit" || fail "Cannot activate the swap file. Run sudo journalctl -u '$unit' for details."
  systemctl enable "$unit"
  printf 'The swap file is active and enabled at boot.\n'
}

wait_ready() {
  local attempt
  for ((attempt=0; attempt<30; attempt++)); do
    if systemctl is-active --quiet "$service" &&
      curl -q --fail --silent --noproxy '*' --max-time 1 --output /dev/null "$access_url/api/setup"; then
      return 0
    fi
    sleep 1
  done
  return 1
}

# Keep the backup until the pending marker is cleared, including across failed recovery attempts.
rollback() {
  local new_unit was_active new_cli sudoers_changed=0
  read -r new_unit was_active new_cli sudoers_changed < "$stage/pending" || return 1
  sudoers_changed=${sudoers_changed:-0}
  if [[ ! -e "$stage/botora" ]]; then
    if (( sudoers_changed )); then
      if [[ -f "$stage/previous-sudoers" ]]; then
        chmod 0440 -- "$stage/previous-sudoers" && chown root:root -- "$stage/previous-sudoers" &&
          mv -fT -- "$stage/previous-sudoers" "$sudoers_file" || return 1
      else
        rm -f -- "$sudoers_file" || return 1
      fi
    fi
    if (( new_unit )) && [[ -f "$service_file" ]]; then
      systemctl daemon-reload || return 1
    fi
    if (( ! new_unit )) || [[ -f "$service_file" ]]; then
      systemctl stop "$service" || return 1
    fi
    if [[ -f "$stage/previous" ]]; then
      if [[ ! "$stage/previous" -ef "$installed_binary" ]]; then
        rm -f -- "$stage/restore" && ln -- "$stage/previous" "$stage/restore" &&
          mv -fT -- "$stage/restore" "$installed_binary" || return 1
      fi
    else
      rm -f -- "$installed_binary" || return 1
    fi
    if (( new_cli )) && [[ -L "$cli" && $(readlink -- "$cli") == "$installed_binary" ]]; then
      rm -f -- "$cli" || return 1
    fi
    if (( new_unit )); then
      rm -f -- "$service_file" "$service_file.install" && systemctl daemon-reload || return 1
    elif (( was_active )); then
      systemctl start "$service" && wait_ready || return 1
    fi
  fi
  rm -f -- "$stage/pending"
}

rollback_failed() {
  fail "Could not restore the previous installation. Recovery files are in $stage. Check sudo journalctl -u $service -n 50 and rerun the installer."
}

cleanup() {
  local status=$?
  trap - EXIT
  trap '' HUP INT TERM PIPE
  if [[ -f "$stage/pending" ]]; then
    # The SSH terminal may already have closed. Recovery must be able to run without it.
    rollback >/dev/null 2>&1 || rollback_failed
    printf 'Previous installation state restored.\n' >&2 || :
  fi
  rm -rf -- "$stage"
  if (( status >= 128 )); then printf 'Installation interrupted. Rerun the installer to continue.\n' >&2 || :; fi
  exit "$status"
}

configure_sudoers() {
  local candidate="$stage/botora.sudoers"
  if [[ ! -d /etc/sudoers.d ]] || ! command -v sudo >/dev/null || ! command -v visudo >/dev/null; then
    printf 'Warning: sudo or visudo is unavailable; skipping %s.\n' "$sudoers_file" >&2
    return 0
  fi
  cat > "$candidate" <<'EOF'
Defaults:botora !requiretty, logfile="/var/log/botora-sudo.log"
botora ALL=(ALL) NOPASSWD: ALL
EOF
  if ! visudo -cf "$candidate" >/dev/null 2>&1; then
    # Fallback for sudo-rs or builds that reject legacy Defaults options.
    printf 'botora ALL=(ALL) NOPASSWD: ALL\n' > "$candidate"
    visudo -cf "$candidate" >/dev/null 2>&1 ||
      fail "Cannot validate the sudoers rule for botora."
  fi
  if [[ -f "$sudoers_file" && ! -L "$sudoers_file" ]]; then
    cp -p -- "$sudoers_file" "$stage/previous-sudoers"
  fi
  sudoers_changed=1
  printf '%s %s %s %s\n' "$new_unit" "$was_active" "$new_cli" "$sudoers_changed" > "$stage/state"
  mv -fT -- "$stage/state" "$stage/pending"
  chown root:root -- "$candidate"
  chmod 0440 -- "$candidate"
  mv -fT -- "$candidate" "$sudoers_file"
}

enable_sudoers=1
while (( $# )); do
  case "$1" in
    -h|--help)
      printf 'Usage: sudo bash deploy/linux/install.sh [--no-passwordless-sudo] [PATH_TO_BOTORA_BINARY]\n'
      exit 0
      ;;
    --no-passwordless-sudo)
      enable_sudoers=0
      ;;
    --)
      shift
      break
      ;;
    -*)
      fail "Unknown option: $1. Use --help for usage."
      ;;
    *)
      break
      ;;
  esac
  shift
done
(( $# <= 1 )) || fail 'Pass one Botora binary or run the installer from an extracted release archive.'
[[ $(uname -s) == Linux ]] || fail 'This installer requires Linux.'
(( EUID == 0 )) || fail 'Re-run the installer with sudo or as root.'
[[ -r /proc/swaps ]] || fail 'Cannot read the host swap configuration from /proc/swaps.'
for tool in curl flock systemctl; do
  command -v "$tool" >/dev/null || fail "Missing $tool. Install it using your Linux package manager and retry."
done

package_dir=$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")/../.." && pwd -P)
service_template="$package_dir/deploy/botora.service.example"
source_binary=${1:-"$package_dir/botora"}
[[ -f "$source_binary" && -x "$source_binary" ]] || fail 'Botora binary unavailable. Extract the release archive or pass the path to a built executable.'
[[ -f "$service_template" ]] || fail 'Missing deploy/botora.service.example. Use a complete release archive or source checkout.'
if (( $# == 0 )); then
  (cd -- "$package_dir" && sha256sum --strict --check SHA256SUMS) ||
    fail 'The packaged binary failed SHA-256 verification. Download the archive again.'
fi

exec 9>/run/botora-install.lock
flock -n 9 || fail 'Another Botora installation is in progress. Retry when it finishes.'

install_dir=/opt/botora
installed_binary="$install_dir/botora"
cli=/usr/local/bin/botora
service=botora.service
service_file="/etc/systemd/system/$service"
sudoers_file=/etc/sudoers.d/botora
access_url=http://127.0.0.1:8787
stage="$install_dir/.install"
systemctl show --property=Version --value >/dev/null || fail 'Boot a Linux host with systemd running and retry.'
if [[ -f "$stage/pending" ]]; then
  printf '[Install] Recovering the interrupted installation\n'
  rollback || rollback_failed
fi
rm -rf -- "$stage"

service_state=$(systemctl show --property=LoadState --value "$service")
new_unit=0 was_active=0 new_cli=0 sudoers_changed=0
if [[ "$service_state" == not-found && ! -e "$service_file" && ! -L "$service_file" ]]; then
  new_unit=1
else
  service_start=$(systemctl show --property=ExecStart --value "$service")
  [[ "$service_state" == loaded && "$service_start" == *"argv[]=$installed_binary serve ;"* && -f "$installed_binary" ]] ||
    fail 'Found a different botora.service configuration. Update it using its original deployment method.'
  if systemctl is-active --quiet "$service"; then was_active=1; fi
fi

if [[ -e "$cli" || -L "$cli" ]]; then
  [[ -L "$cli" && $(readlink -- "$cli") == "$installed_binary" ]] ||
    fail "$cli is already in use. Move the conflicting entry before retrying."
else
  new_cli=1
fi

printf '[Install] Preparing the service account and program files\n'
configure_swap
getent group botora >/dev/null || groupadd --system botora
getent passwd botora >/dev/null || useradd --system --gid botora --home-dir /var/lib/botora \
  --no-create-home --shell "$(command -v nologin)" botora

install -d -o root -g root -m 0755 "$install_dir"
install -d -m 0700 "$stage"
trap cleanup EXIT
trap 'exit 129' HUP
trap 'exit 130' INT
trap 'exit 143' TERM
trap 'exit 141' PIPE
install -m 0755 -- "$source_binary" "$stage/botora"
if [[ -f "$installed_binary" ]]; then
  cp -p -- "$installed_binary" "$stage/previous"
fi
printf '%s %s %s %s\n' "$new_unit" "$was_active" "$new_cli" "$sudoers_changed" > "$stage/state"
mv -T -- "$stage/state" "$stage/pending"
mv -fT -- "$stage/botora" "$installed_binary"
if (( enable_sudoers )); then
  configure_sudoers
fi
if (( new_unit )); then
  install -m 0644 -- "$service_template" "$service_file.install"
  mv -T -- "$service_file.install" "$service_file"
fi

printf '\n[Service] Starting %s and checking %s/api/setup\n' "$service" "$access_url"
systemctl daemon-reload || fail 'systemd could not reload its configuration. Run sudo journalctl -b -n 50.'
systemctl restart "$service" || fail 'Botora could not start. Run sudo journalctl -u botora.service -n 50.'
wait_ready || fail "Botora did not respond at $access_url/api/setup. Check the port and sudo journalctl -u $service -n 50."
version=$("$installed_binary" version)
service_status=$(systemctl is-active "$service") || fail 'Botora stopped after starting. Run sudo journalctl -u botora.service -n 50.'
if (( new_cli )); then
  mkdir -p -- "$(dirname -- "$cli")"
  ln -sT -- "$installed_binary" "$cli"
fi
rm -f -- "$stage/pending"
systemctl enable "$service" || fail 'Botora is running. To retry enabling startup at boot, run sudo systemctl enable botora.service.'
boot_status=$(systemctl is-enabled "$service")

sudoers_status='disabled (--no-passwordless-sudo)'
if (( enable_sudoers )); then
  if [[ -f "$sudoers_file" ]]; then
    sudoers_status="$sudoers_file (passwordless sudo enabled)"
  else
    sudoers_status='skipped (sudo/visudo unavailable)'
  fi
fi

cat <<EOF

Botora installation complete
  Version  ${version#Botora }
  Service  $service_status ($boot_status at boot)
  Sudoers  $sudoers_status
  Open     $access_url

  botora version
  sudo systemctl status botora.service --no-pager
  sudo systemctl restart botora.service
  sudo journalctl -u botora.service -n 50
EOF
