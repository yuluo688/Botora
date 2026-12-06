#!/usr/bin/env bash
set -euo pipefail

fail() {
  printf '%s\n' "$*" >&2
  exit 1
}

main() {
  if [[ ${1:-} == -h || ${1:-} == --help ]]; then
    printf '用法：curl -fsSL https://github.com/yuluo688/Botora/releases/latest/download/botora-install-linux.sh | bash [-s -- v版本号]\n'
    exit 0
  fi
  (( $# <= 1 )) || fail '请仅指定一个发行版本。'
  [[ $(uname -s) == Linux ]] || fail '此安装方式仅支持 Linux。'
  case "$(uname -m)" in
    x86_64) arch=amd64 ;;
    aarch64) arch=arm64 ;;
    *) fail 'Botora 发行包支持 x86-64 和 ARM64。' ;;
  esac

  command -v curl >/dev/null && command -v tar >/dev/null && command -v sha256sum >/dev/null ||
    fail '安装需要 curl、tar 和 sha256sum。'
  if (( EUID != 0 )); then
    command -v sudo >/dev/null || fail '需要 root 权限或 sudo。'
  fi

  local tag release_base release_url archive work_dir expected_line line match_count=0
  tag=${1:-}
  release_base=https://github.com/yuluo688/Botora/releases
  if [[ -n "$tag" ]]; then
    [[ "$tag" =~ ^v[0-9]+\.[0-9]+\.[0-9]+(-[A-Za-z0-9.-]+)?$ ]] || fail '发行版本应使用 v1.2.3 这样的标签。'
    release_url="$release_base/download/$tag"
  else
    release_url="$release_base/latest/download"
  fi

  archive="botora-linux-$arch.tar.gz"
  work_dir=$(mktemp -d)
  trap 'rm -rf -- "$work_dir"' EXIT
  cd -- "$work_dir"

  curl -fsSL --proto '=https' --fail-early \
    --output SHA256SUMS "$release_url/SHA256SUMS" \
    --output "$archive" "$release_url/$archive" || fail '无法下载 Botora 发行包或校验文件。'

  expected_line=''
  while IFS= read -r line; do
    line=${line%$'\r'}
    [[ "$line" =~ ^([0-9a-f]{64})[[:space:]]+\*?([^[:space:]]+)$ ]] || continue
    if [[ "${BASH_REMATCH[2]}" == "$archive" ]]; then
      expected_line=$line
      ((match_count += 1))
    fi
  done < SHA256SUMS
  (( match_count == 1 )) || fail '校验文件缺少匹配的 Botora 发行包摘要。'
  printf '%s\n' "$expected_line" | sha256sum --strict --check - || fail 'Botora 发行包 SHA-256 校验失败。'
  tar -xzf "$archive" --no-same-owner --no-same-permissions

  local -a installers
  installers=(botora-*-linux-"$arch"/deploy/linux/install.sh)
  (( ${#installers[@]} == 1 )) && [[ -f "${installers[0]}" ]] || fail '发行包缺少可用的 Linux 安装脚本。'
  if (( EUID == 0 )); then
    bash "${installers[0]}"
  else
    sudo bash "${installers[0]}"
  fi
}

main "$@"
