#!/usr/bin/env bash
set -euo pipefail

fail() {
  printf '%s\n' "$*" >&2
  exit 1
}

if [[ ${1:-} == -h || ${1:-} == --help ]]; then
  printf '用法：设置 BOTORA_UPDATE_PUBLIC_KEY 后运行 bash install.sh [v版本号]\n'
  exit 0
fi
(( $# <= 1 )) || fail '请仅指定一个发行版本。'
[[ $(uname -s) == Linux ]] || fail '此安装方式仅支持 Linux。'
case "$(uname -m)" in
  x86_64) arch=amd64 ;;
  aarch64) arch=arm64 ;;
  *) fail 'Botora 发行包支持 x86-64 和 ARM64。' ;;
esac

public_key=${BOTORA_UPDATE_PUBLIC_KEY:-}
[[ "$public_key" =~ ^[[:xdigit:]]{64}$ ]] || fail '请从可信渠道获取并设置 64 位十六进制 BOTORA_UPDATE_PUBLIC_KEY。'
command -v python3 >/dev/null && command -v openssl >/dev/null || fail '签名校验需要 Python 3 和 OpenSSL 3。'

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
  --output manifest.json "$release_url/manifest.json" \
  --output manifest.json.sig "$release_url/manifest.json.sig" || fail '无法下载发行清单和签名。'

expected_digest=$(python3 - "$public_key" "$arch" "$archive" "$tag" <<'PY'
import base64
import json
import re
import subprocess
import sys
from pathlib import Path

public_key, arch, archive, tag = sys.argv[1:]
Path("release-key.der").write_bytes(bytes.fromhex("302a300506032b6570032100" + public_key))
signature = base64.b64decode(Path("manifest.json.sig").read_bytes().strip(), validate=True)
Path("release.sig").write_bytes(signature)
subprocess.run([
    "openssl", "pkeyutl", "-verify", "-pubin", "-keyform", "DER", "-inkey", "release-key.der",
    "-rawin", "-in", "manifest.json", "-sigfile", "release.sig",
], stdout=subprocess.DEVNULL, check=True)
manifest = json.loads(Path("manifest.json").read_bytes())
asset = manifest["assets"][f"linux-{arch}-archive"]
if tag and manifest["version"] != tag[1:]:
    raise SystemExit("发行清单与指定版本不一致。")
if not tag and manifest["channel"] != "stable":
    raise SystemExit("默认安装只接受正式渠道清单。")
if asset["name"] != archive or asset["kind"] != "archive" or not re.fullmatch(r"[0-9a-f]{64}", asset["sha256"]):
    raise SystemExit("发行清单缺少有效的 Linux 归档。")
print(asset["sha256"])
PY
) || fail '发行清单校验失败。'

curl -fsSL --proto '=https' --output "$archive" "$release_url/$archive" || fail '无法下载 Botora 发行包。'
printf '%s  %s\n' "$expected_digest" "$archive" | sha256sum --strict --check - || fail 'Botora 发行包校验失败。'
tar -xzf "$archive" --no-same-owner --no-same-permissions

installers=(botora-*-linux-"$arch"/deploy/linux/install.sh)
(( ${#installers[@]} == 1 )) && [[ -f "${installers[0]}" ]] || fail '发行包缺少可用的 Linux 安装脚本。'
if (( EUID == 0 )); then
  bash "${installers[0]}"
else
  sudo bash "${installers[0]}"
fi
