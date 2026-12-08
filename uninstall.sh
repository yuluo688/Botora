#!/usr/bin/env bash
set -euo pipefail

fail() {
  printf 'Error: %s\n' "$*" >&2 || :
  exit 1
}

warn() {
  printf 'Warning: %s\n' "$*" >&2 || :
}

usage() {
  cat <<'EOF'
Usage: bash uninstall.sh [--purge] [--remove-swap]

  Default         Stop and remove botora.service, /opt/botora, and /usr/local/bin/botora.
                  Preserve user data (/var/lib/botora), backups, and Botora-created swap.
  --purge         Also remove /var/lib/botora, /var/lib/botora-backups, download cache,
                  and the botora system account. Swap still remains preserved unless --remove-swap is set.
  --remove-swap   Deactivate and remove Botora's swap file (/var/lib/botora-swap) and systemd swap unit.
  -h, --help      Show this help message.
EOF
}

report_firewall_notice() {
  local status z found=0
  if command -v ufw >/dev/null && status=$(LC_ALL=C ufw status 2>/dev/null) && [[ $status == 'Status: active'* ]]; then
    if grep -Eq '(^|[[:space:]])8787/tcp([[:space:]]|$)' <<< "$status"; then
      printf '  Firewall  UFW still allows TCP 8787 (remove manually if unneeded: sudo ufw delete allow 8787/tcp)\n'
    fi
  elif command -v firewall-cmd >/dev/null && firewall-cmd --state >/dev/null 2>&1; then
    if firewall-cmd --list-ports 2>/dev/null | grep -Eq '(^|[[:space:]])8787/tcp([[:space:]]|$)' ||
       firewall-cmd --permanent --list-ports 2>/dev/null | grep -Eq '(^|[[:space:]])8787/tcp([[:space:]]|$)'; then
      found=1
    else
      while IFS= read -r z; do
        [[ -n $z ]] || continue
        if firewall-cmd --zone="$z" --list-ports 2>/dev/null | grep -Eq '(^|[[:space:]])8787/tcp([[:space:]]|$)' ||
           firewall-cmd --zone="$z" --permanent --list-ports 2>/dev/null | grep -Eq '(^|[[:space:]])8787/tcp([[:space:]]|$)'; then
          found=1
          break
        fi
      done < <(firewall-cmd --get-active-zones 2>/dev/null | awk '!/^[[:space:]]/ && NF { print $1 }')
    fi
    if (( found )); then
      printf '  Firewall  firewalld still allows TCP 8787 (inspect with: sudo firewall-cmd --list-all-zones)\n'
    fi
  fi
}

uninstall_privileged() {
  local purge=$1 remove_swap=$2 caller_cache_dir=$3
  export PATH=/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin
  umask 022

  local install_dir=/opt/botora
  local installed_binary="$install_dir/botora"
  local cli=/usr/local/bin/botora
  local service=botora.service
  local service_file="/etc/systemd/system/$service"
  local service_dropin_dir="/etc/systemd/system/$service.d"
  local service_want="/etc/systemd/system/multi-user.target.wants/$service"
  local sudoers_file=/etc/sudoers.d/botora
  local data_dir=/var/lib/botora
  local backups_dir=/var/lib/botora-backups
  local service_user=botora
  local service_group=botora
  local swap_dir=/var/lib/botora-swap
  local swap_file="$swap_dir/swapfile"
  local swap_unit swap_unit_file swap_want
  swap_unit=$(systemd-escape --path --suffix=swap "$swap_file")
  swap_unit_file="/etc/systemd/system/$swap_unit"
  swap_want="/etc/systemd/system/swap.target.wants/$swap_unit"

  exec 9>/run/botora-install.lock
  flock -n 9 || fail 'Another Botora installation or uninstallation is in progress. Retry when it finishes.'

  local service_state service_start service_fragment service_action=absent
  local systemd_reload_needed=0 is_installer_service=0
  service_state=$(systemctl show --property=LoadState --value "$service")
  if [[ "$service_state" != not-found || -e "$service_file" || -L "$service_file" ]]; then
    service_start=$(systemctl show --property=ExecStart --value "$service")
    service_fragment=$(systemctl show --property=FragmentPath --value "$service")
    if [[ "$service_start" == *"argv[]=$installed_binary serve ;"* ]] &&
       { [[ -z "$service_fragment" || "$service_fragment" == "$service_file" ]]; }; then
      is_installer_service=1
    elif [[ -f "$service_file" && ! -L "$service_file" ]] &&
         grep -Eq '^[[:space:]]*ExecStart=/opt/botora/botora serve([[:space:]]|$)' "$service_file"; then
      # Handles interrupted installations where the unit file was written before daemon-reload.
      is_installer_service=1
    fi
    (( is_installer_service )) ||
      fail 'Found a different botora.service configuration. Stop and remove it using its original deployment method.'

    printf '\n[Service] Stopping and removing %s\n' "$service"
    if [[ "$service_state" == loaded ]]; then
      systemctl stop "$service" || fail "Could not stop $service. Run sudo journalctl -u $service -n 50."
    fi
    service_action=removed
  fi

  local passwd_entry='' user_home=''
  if (( purge )); then
    if [[ -f "$data_dir/.botora.lock" && ! -L "$data_dir/.botora.lock" ]]; then
      (exec 8<"$data_dir/.botora.lock" && flock -n 8) ||
        fail "Data directory $data_dir is currently locked by another Botora process. Stop it and retry."
    fi
    if passwd_entry=$(getent passwd "$service_user" 2>/dev/null); then
      IFS=: read -r _ _ _ _ _ user_home _ <<< "$passwd_entry"
      if [[ "$user_home" == "$data_dir" ]] && command -v pgrep >/dev/null && pgrep -u "$service_user" >/dev/null 2>&1; then
        fail "Processes owned by $service_user are still running. Stop them and retry."
      fi
    fi
  fi

  if [[ "$service_action" == removed ]]; then
    if systemctl is-enabled --quiet "$service" 2>/dev/null || [[ -L "$service_want" ]]; then
      systemctl disable "$service" >/dev/null 2>&1 || :
    fi
    if [[ -L "$service_want" ]]; then
      rm -f -- "$service_want"
    fi
    if [[ -e "$service_file" || -L "$service_file" ]]; then
      rm -f -- "$service_file"
    fi
    systemd_reload_needed=1
  fi

  if [[ -e "$service_file.install" || -L "$service_file.install" ]]; then
    rm -f -- "$service_file.install"
  fi
  if (( purge )) && [[ -e "$service_dropin_dir" || -L "$service_dropin_dir" ]]; then
    rm -rf -- "$service_dropin_dir"
    systemd_reload_needed=1
  fi
  if (( systemd_reload_needed )); then
    systemctl daemon-reload || fail 'systemd could not reload its configuration. Run sudo journalctl -b -n 50.'
    systemctl reset-failed "$service" >/dev/null 2>&1 || :
  fi

  printf '\n[Files] Removing Botora program files\n'
  local cli_action=absent install_dir_removed=0
  if [[ -L "$cli" ]]; then
    local cli_target
    cli_target=$(readlink -- "$cli" || :)
    if [[ "$cli_target" == "$installed_binary" ]]; then
      rm -f -- "$cli"
      cli_action=removed
    else
      warn "Leaving $cli untouched because it points to $cli_target instead of $installed_binary."
      cli_action=kept_custom
    fi
  elif [[ -e "$cli" ]]; then
    warn "Leaving $cli untouched because it is not a symlink to $installed_binary."
    cli_action=kept_custom
  fi

  if [[ -e "$install_dir" || -L "$install_dir" ]]; then
    rm -rf -- "$install_dir"
    install_dir_removed=1
  fi

  local sudoers_action=absent
  if [[ -e "$sudoers_file" || -L "$sudoers_file" ]]; then
    rm -f -- "$sudoers_file"
    sudoers_action=removed
  fi

  local data_action=absent backups_action=absent cache_action=absent account_action=absent
  if (( purge )); then
    printf '\n[Data] Removing user data, backups, download cache and service account\n'
    if [[ -e "$data_dir" || -L "$data_dir" ]]; then
      rm -rf -- "$data_dir"
      data_action=removed
    fi
    if [[ -e "$backups_dir" || -L "$backups_dir" ]]; then
      rm -rf -- "$backups_dir"
      backups_action=removed
    fi

    local -a cache_candidates=()
    local -A seen_caches=()
    local candidate sudo_home
    if [[ -n "$caller_cache_dir" && "$caller_cache_dir" == /* ]]; then
      cache_candidates+=("$caller_cache_dir")
    fi
    if [[ -n "${SUDO_USER:-}" && "${SUDO_USER}" != root ]]; then
      if sudo_home=$(getent passwd "$SUDO_USER" 2>/dev/null | awk -F: 'NR == 1 { print $6 }') && [[ -n "$sudo_home" ]]; then
        cache_candidates+=("${sudo_home%/}/.cache/botora")
      fi
    fi
    cache_candidates+=("/root/.cache/botora")

    for candidate in "${cache_candidates[@]}"; do
      [[ -n "$candidate" && "$candidate" == /*/botora ]] || continue
      if [[ -n "${seen_caches["$candidate"]:-}" ]]; then continue; fi
      seen_caches["$candidate"]=1
      if [[ -d "$candidate" && ! -L "$candidate" ]]; then
        rm -rf -- "$candidate"
        cache_action=removed
      fi
    done

    local user_removed=0
    if [[ -n "$passwd_entry" ]]; then
      if [[ "$user_home" == "$data_dir" ]]; then
        if command -v userdel >/dev/null; then
          userdel "$service_user" ||
            fail "Could not remove system user $service_user. Stop any remaining processes owned by $service_user and retry."
          user_removed=1
          account_action=removed
        else
          warn "Missing userdel; leaving system user $service_user."
          account_action=kept
        fi
      else
        warn "Leaving user $service_user untouched because its home directory is $user_home instead of $data_dir."
        account_action=kept_custom
      fi
    fi
    if getent group "$service_group" >/dev/null 2>&1; then
      if (( user_removed )) || ! getent passwd "$service_user" >/dev/null 2>&1; then
        if command -v groupdel >/dev/null; then
          if groupdel "$service_group" 2>/dev/null; then
            if [[ "$account_action" == absent ]]; then account_action=removed; fi
          else
            warn "Could not remove group $service_group (it may still be used by another account)."
          fi
        fi
      fi
    fi
  else
    printf '\n[Data] Preserving user data and backups\n'
    if [[ -e "$data_dir" || -L "$data_dir" ]]; then data_action=preserved; fi
    if [[ -e "$backups_dir" || -L "$backups_dir" ]]; then backups_action=preserved; fi
  fi

  local swap_present=0 swap_action=absent swap_unit_state
  swap_unit_state=$(systemctl show --property=LoadState --value "$swap_unit")
  if [[ "$swap_unit_state" != not-found || -e "$swap_unit_file" || -L "$swap_unit_file" ||
        -e "$swap_unit_file.install" || -e "$swap_dir" || -L "$swap_dir" ]]; then
    swap_present=1
  fi

  if (( remove_swap )); then
    printf '\n[Swap] Removing Botora-managed swap\n'
    if (( swap_present )); then
      local swap_reload=0
      if [[ "$swap_unit_state" == loaded ]]; then
        systemctl stop "$swap_unit" ||
          fail "Could not deactivate $swap_unit. Free memory and retry, or run sudo journalctl -u '$swap_unit'."
        if systemctl is-enabled --quiet "$swap_unit" 2>/dev/null || [[ -L "$swap_want" ]]; then
          systemctl disable "$swap_unit" >/dev/null 2>&1 || :
        fi
        swap_reload=1
      fi
      if [[ -L "$swap_want" ]]; then
        rm -f -- "$swap_want"
      fi
      local resolved_swap_file=''
      if [[ -e "$swap_file" ]]; then
        resolved_swap_file=$(readlink -f -- "$swap_file" 2>/dev/null || printf '%s' "$swap_file")
      fi
      if [[ -r /proc/swaps ]] && awk -v f1="$swap_file" -v f2="$resolved_swap_file" \
        'NR > 1 && ($1 == f1 || (f2 != "" && $1 == f2)) { found = 1 } END { exit !found }' /proc/swaps; then
        command -v swapoff >/dev/null || fail "Swap file $swap_file is still active and swapoff is unavailable."
        swapoff -- "$swap_file" || fail "Could not deactivate $swap_file. Free memory and retry."
      fi
      if [[ -e "$swap_unit_file" || -L "$swap_unit_file" ]]; then
        rm -f -- "$swap_unit_file"
        swap_reload=1
      fi
      if [[ -e "$swap_unit_file.install" || -L "$swap_unit_file.install" ]]; then
        rm -f -- "$swap_unit_file.install"
      fi
      if (( swap_reload )); then
        systemctl daemon-reload || fail 'systemd could not reload its configuration. Run sudo journalctl -b -n 50.'
        systemctl reset-failed "$swap_unit" >/dev/null 2>&1 || :
      fi
      if [[ -e "$swap_dir" || -L "$swap_dir" ]]; then
        rm -rf -- "$swap_dir"
      fi
      swap_action=removed
    fi
  else
    printf '\n[Swap] Preserving Botora swap\n'
    if (( swap_present )); then
      swap_action=preserved
    fi
  fi

  printf '\nBotora uninstallation complete\n'
  if [[ "$service_action" == removed ]]; then
    printf '  Service   Removed %s\n' "$service"
  else
    printf '  Service   Not installed\n'
  fi

  if (( install_dir_removed )) && [[ "$cli_action" == removed ]]; then
    printf '  Program   Removed %s and %s\n' "$install_dir" "$cli"
  elif (( install_dir_removed )); then
    printf '  Program   Removed %s\n' "$install_dir"
  elif [[ "$cli_action" == removed ]]; then
    printf '  Program   Removed %s\n' "$cli"
  else
    printf '  Program   Not found\n'
  fi

  if [[ "$sudoers_action" == removed ]]; then
    printf '  Sudoers   Removed %s\n' "$sudoers_file"
  fi
  case "$data_action" in
    preserved) printf '  Data      Preserved at %s (rerun with --purge to remove)\n' "$data_dir" ;;
    removed) printf '  Data      Removed %s\n' "$data_dir" ;;
    absent) printf '  Data      Not found\n' ;;
  esac
  case "$backups_action" in
    preserved) printf '  Backups   Preserved at %s (rerun with --purge to remove)\n' "$backups_dir" ;;
    removed) printf '  Backups   Removed %s\n' "$backups_dir" ;;
  esac
  if [[ "$cache_action" == removed ]]; then
    printf '  Cache     Removed download cache\n'
  fi
  if [[ "$account_action" == removed ]]; then
    printf '  Account   Removed %s user/group\n' "$service_user"
  fi
  case "$swap_action" in
    preserved) printf '  Swap      Preserved at %s (rerun with --remove-swap to remove)\n' "$swap_dir" ;;
    removed) printf '  Swap      Removed %s and %s\n' "$swap_dir" "$swap_unit" ;;
    absent) printf '  Swap      No Botora-managed swap found\n' ;;
  esac
  report_firewall_notice
}

main() (
  local purge=0 remove_swap=0 tool
  while (( $# )); do
    case "$1" in
      -h|--help)
        usage
        exit 0
        ;;
      --purge)
        purge=1
        ;;
      --remove-swap)
        remove_swap=1
        ;;
      *)
        fail "Unknown option: $1. See --help."
        ;;
    esac
    shift
  done

  printf '\n[Environment] Checking Linux, tools and systemd\n'
  [[ $(uname -s) == Linux ]] || fail 'This uninstaller requires Linux.'
  for tool in flock systemctl systemd-escape awk readlink getent; do
    command -v "$tool" >/dev/null || fail "Missing $tool. Install it using your Linux package manager and retry."
  done
  systemctl show --property=Version --value >/dev/null || fail 'Boot a Linux host with systemd running and retry.'
  if (( EUID != 0 )); then
    if ! command -v sudo >/dev/null || ! sudo -v; then
      fail 'Run the uninstaller as root or from a terminal with sudo access.'
    fi
  fi

  local default_cache=~/.cache
  local raw_cache=${XDG_CACHE_HOME:-$default_cache}
  local caller_cache_dir="${raw_cache%/}/botora"

  local privileged_script
  privileged_script=$(declare -f fail warn report_firewall_notice uninstall_privileged)
  privileged_script+=$'\nuninstall_privileged "$1" "$2" "$3"\n'
  local -a uninstall_command=(bash -euo pipefail -c "$privileged_script" -- "$purge" "$remove_swap" "$caller_cache_dir")
  if (( EUID != 0 )); then uninstall_command=(sudo "${uninstall_command[@]}"); fi
  "${uninstall_command[@]}"
)

main "$@"
