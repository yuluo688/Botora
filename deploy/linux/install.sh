#!/usr/bin/env bash
set -euo pipefail
export PATH=/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin
umask 022

fail() {
  printf '%s\n' "$*" >&2
  exit 1
}

configure_swap() {
  local size_mib=2048
  local swap_dir=/var/lib/botora-swap
  local swap_file="$swap_dir/swapfile"
  local unit unit_file
  unit=$(systemd-escape --path --suffix=swap "$swap_file")
  unit_file="/etc/systemd/system/$unit"

  if [[ ! -f "$unit_file" ]] && awk 'NR > 1 { active = 1 } END { exit !active }' /proc/swaps; then
    printf '检测到已启用的交换空间，继续使用主机配置。\n'
    return
  fi

  if [[ ! -f "$swap_file" ]]; then
    install -d -m 0700 "$swap_dir"
    (
      local available_kib temp_dir
      available_kib=$(df -k --output=avail "$swap_dir" | awk 'NR == 2 { print $1 }')
      (( available_kib >= size_mib * 1024 )) || fail '磁盘空间不足，创建交换文件需要 2 GiB。'
      umask 077
      temp_dir=$(mktemp -d "$swap_dir/.install.XXXXXX")
      trap 'rm -f -- "$temp_dir/swapfile"; rmdir -- "$temp_dir"' EXIT

      if [[ $(stat -f -c %T "$swap_dir") == btrfs ]]; then
        btrfs filesystem mkswapfile --size "${size_mib}M" "$temp_dir/swapfile" ||
          fail '无法在 Btrfs 创建交换文件。请确认 btrfs-progs 版本为 6.1 或更新，并检查文件系统配置。'
      else
        dd if=/dev/zero of="$temp_dir/swapfile" bs=1M count="$size_mib" conv=fsync status=none
        mkswap "$temp_dir/swapfile"
      fi
      mv -T -- "$temp_dir/swapfile" "$swap_file"
    )
  fi

  if [[ ! -f "$unit_file" ]]; then
    cat > "$unit_file" <<EOF
[Unit]
Description=Botora 交换文件

[Swap]
What=$swap_file

[Install]
WantedBy=swap.target
EOF
  fi
  systemctl daemon-reload
  systemctl start "$unit" || fail "无法启用交换文件。运行 journalctl -u '$unit' 查看原因。"
  systemctl enable "$unit"
  printf '交换文件已启用，重启后会由 systemd 自动加载。\n'
}

if [[ ${1:-} == -h || ${1:-} == --help ]]; then
  printf '运行 sudo bash deploy/linux/install.sh [Botora 可执行文件路径]\n'
  exit 0
fi
(( $# <= 1 )) || fail '请仅指定一个 Botora 可执行文件，或使用发行包内的默认文件。'
[[ $(uname -s) == Linux ]] || fail '此安装脚本仅支持 Linux。'
(( EUID == 0 )) || fail '请使用 sudo 运行安装脚本。'
[[ -r /proc/swaps ]] || fail '无法读取主机的交换空间配置。'
command -v curl >/dev/null || fail '服务就绪检查需要 curl。'

package_dir=$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")/../.." && pwd -P)
service_template="$package_dir/deploy/botora.service.example"
source_binary=${1:-"$package_dir/botora"}
[[ -f "$source_binary" && -x "$source_binary" ]] || fail '找不到可执行的 Botora。请使用解压后的发行包，或指定已构建的文件。'
[[ -f "$service_template" ]] || fail '找不到 botora.service.example 服务模板。'
if (( $# == 0 )); then
  (cd -- "$package_dir" && sha256sum --strict --check SHA256SUMS)
fi

exec 9>/run/botora-install.lock
flock 9

install_dir=/opt/botora
installed_binary="$install_dir/botora"
cli=/usr/local/bin/botora
service=botora.service
service_file="/etc/systemd/system/$service"
service_state=$(systemctl show --property=LoadState --value "$service") || fail '安装需要运行中的 systemd。'
was_active=false
if [[ "$service_state" != not-found ]]; then
  service_start=$(systemctl show --property=ExecStart --value "$service")
  [[ "$service_state" == loaded && "$service_start" == *"argv[]=$installed_binary serve ;"* && -f "$installed_binary" ]] ||
    fail '检测到不同的 botora.service 配置，请按该服务的部署方式更新。'
  if systemctl is-active --quiet "$service"; then was_active=true; fi
fi
if [[ -e "$cli" || -L "$cli" ]]; then
  [[ -L "$cli" && $(readlink -- "$cli") == "$installed_binary" ]] ||
    fail "$cli 已被占用，请处理该路径后重试。"
fi

configure_swap

getent group botora >/dev/null || groupadd --system botora
getent passwd botora >/dev/null || useradd --system --gid botora --home-dir /var/lib/botora \
  --no-create-home --shell "$(command -v nologin)" botora

install -d -o root -g root -m 0755 "$install_dir"
stage=$(mktemp -d "$install_dir/.install.XXXXXX")
trap 'rm -f -- "$stage/botora" "$stage/previous"; rmdir -- "$stage"' EXIT
install -m 0755 -- "$source_binary" "$stage/botora"
if [[ -f "$installed_binary" ]]; then
  cp -p -- "$installed_binary" "$stage/previous"
fi

if [[ "$service_state" == not-found ]]; then
  install -m 0644 -- "$service_template" "$service_file"
fi
mv -fT -- "$stage/botora" "$installed_binary"

wait_ready() {
  local attempt
  for ((attempt=0; attempt<30; attempt++)); do
    if systemctl is-active --quiet "$service" &&
      curl -fs --noproxy '*' --max-time 1 http://127.0.0.1:8787/api/setup >/dev/null; then
      return 0
    fi
    sleep 1
  done
  return 1
}

if ! systemctl daemon-reload || ! systemctl restart "$service" || ! wait_ready; then
  if ! systemctl stop "$service"; then
    trap - EXIT
    fail "无法停止启动失败的 Botora。安装暂存目录为 $stage。"
  fi
  if [[ -f "$stage/previous" ]]; then
    if ! mv -fT -- "$stage/previous" "$installed_binary"; then
      trap - EXIT
      fail "无法恢复原二进制。备份文件位于 $stage/previous。"
    fi
  else
    rm -f -- "$installed_binary"
  fi
  if [[ "$service_state" == not-found ]]; then
    rm -f -- "$service_file"
    systemctl daemon-reload
  elif $was_active; then
    systemctl start "$service" || fail '已恢复旧版二进制，但旧服务未能启动，请查看 systemd 日志。'
  fi
  fail '新版本未通过就绪检查，已撤销本次程序替换。请查看 systemd 日志。'
fi

mkdir -p -- "$(dirname -- "$cli")"
ln -sfnT -- "$installed_binary" "$cli"
systemctl enable "$service"
printf 'Botora 已安装。打开 http://127.0.0.1:8787 完成初始化。\n'
printf '远程初始化码可从 sudo journalctl -u botora.service 查看。\n'
