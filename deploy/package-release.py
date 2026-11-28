"""Package built Botora release binaries and emit SHA256SUMS + manifest.json."""

import argparse
from datetime import datetime, timezone
import hashlib
import io
import json
import os
from pathlib import Path
import subprocess
import tarfile
from zipfile import ZIP_DEFLATED, ZipFile, ZipInfo


def sha(data: bytes) -> str:
    return hashlib.sha256(data).hexdigest()


def add_zip(archive: ZipFile, path: str, data: bytes, mode=0o644):
    entry = ZipInfo(path)
    entry.create_system = 3
    entry.external_attr = (0o100000 | mode) << 16
    entry.compress_type = ZIP_DEFLATED
    archive.writestr(entry, data)


def add_tar(archive: tarfile.TarFile, path: str, data: bytes, mode=0o644):
    info = tarfile.TarInfo(name=path)
    info.size = len(data)
    info.mode = mode
    archive.addfile(info, io.BytesIO(data))


def detect_schema_version(root: Path) -> int:
    schema_go = root / "internal" / "store" / "schema.go"
    for line in schema_go.read_text(encoding="utf-8").splitlines():
        line = line.strip()
        if line.startswith("const schemaVersion ="):
            return int(line.split("=")[1].strip())
    return 30


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--windows", type=Path, required=True)
    parser.add_argument("--windows-tray", type=Path)
    parser.add_argument("--windows-installer", type=Path)
    parser.add_argument("--linux", type=Path, required=True)
    parser.add_argument("--output", type=Path, required=True)
    parser.add_argument("--version", default="1.0.0-dev")
    parser.add_argument("--commit", default="dev")
    parser.add_argument("--channel", default="stable")
    parser.add_argument("--repo", default="yuluo688/Botora")
    parser.add_argument("--tag", default="")
    parser.add_argument("--schema-version", type=int, default=0)
    parser.add_argument("--release-notes", default="")
    parser.add_argument("--signer", type=Path, help="Optional botora binary used for `update sign`")
    args = parser.parse_args()

    root = Path(__file__).resolve().parent.parent
    version = args.version.lstrip("v")
    tag = args.tag or f"v{version}"
    schema_ver = args.schema_version or detect_schema_version(root)
    args.output.mkdir(parents=True, exist_ok=True)

    common = [root / path for path in ("README.md", "CHANGELOG.md", "LICENSE", ".github/workflows/build.yml")]
    common.extend(sorted((root / "docs").rglob("*.md")) if (root / "docs").exists() else [])
    common.extend(sorted((root / "deploy").glob("*.example*")))
    common.append(root / "deploy" / "measure-live-capacity-linux.py")

    checksums = []
    assets = {}
    base_dl = f"https://github.com/{args.repo}/releases/download/{tag}"

    # Windows portable ZIP
    win_files = common.copy()
    win_files.append(root / "deploy/start-v1-dev.cmd")
    win_dir = f"botora-{version}-windows-amd64"
    win_zip_name = "botora-windows-amd64.zip"
    win_zip_path = args.output / win_zip_name
    win_bytes = args.windows.read_bytes()
    win_sums = [f"{sha(win_bytes)}  botora.exe\n"]
    with ZipFile(win_zip_path, "x") as archive:
        add_zip(archive, f"{win_dir}/botora.exe", win_bytes, 0o755)
        if args.windows_tray is not None and args.windows_tray.is_file():
            tray_bytes = args.windows_tray.read_bytes()
            add_zip(archive, f"{win_dir}/botora-tray.exe", tray_bytes, 0o755)
            win_sums.append(f"{sha(tray_bytes)}  botora-tray.exe\n")
        add_zip(archive, f"{win_dir}/SHA256SUMS", "".join(win_sums).encode())
        for file in win_files:
            location = file.name if file.name == "start-v1-dev.cmd" else file.relative_to(root).as_posix()
            add_zip(archive, f"{win_dir}/{location}", file.read_bytes())
    win_zip_bytes = win_zip_path.read_bytes()
    checksums.append(f"{sha(win_zip_bytes)}  {win_zip_name}\n")
    assets["windows-amd64-archive"] = {
        "name": win_zip_name,
        "url": f"{base_dl}/{win_zip_name}",
        "size": len(win_zip_bytes),
        "sha256": sha(win_zip_bytes),
        "kind": "archive",
    }

    # Linux tar.gz
    linux_files = common.copy()
    linux_files.extend(sorted((root / "deploy/desktop").glob("Containerfile")))
    linux_files.extend(sorted((root / "deploy/desktop").glob("editor.py")))
    linux_dir = f"botora-{version}-linux-amd64"
    linux_tgz_name = "botora-linux-amd64.tar.gz"
    linux_tgz_path = args.output / linux_tgz_name
    linux_bytes = args.linux.read_bytes()
    with tarfile.open(linux_tgz_path, "x:gz") as archive:
        add_tar(archive, f"{linux_dir}/botora", linux_bytes, 0o755)
        add_tar(archive, f"{linux_dir}/SHA256SUMS", f"{sha(linux_bytes)}  botora\n".encode())
        for file in linux_files:
            add_tar(archive, f"{linux_dir}/{file.relative_to(root).as_posix()}", file.read_bytes())
    linux_tgz_bytes = linux_tgz_path.read_bytes()
    checksums.append(f"{sha(linux_tgz_bytes)}  {linux_tgz_name}\n")
    assets["linux-amd64-archive"] = {
        "name": linux_tgz_name,
        "url": f"{base_dl}/{linux_tgz_name}",
        "size": len(linux_tgz_bytes),
        "sha256": sha(linux_tgz_bytes),
        "kind": "archive",
    }

    # Windows installer
    if args.windows_installer is not None:
        installer_bytes = args.windows_installer.read_bytes()
        installer_name = "botora-setup-windows-amd64.exe"
        installer_path = args.output / installer_name
        with installer_path.open("xb") as output:
            output.write(installer_bytes)
        checksums.append(f"{sha(installer_bytes)}  {installer_name}\n")
        assets["windows-amd64-installer"] = {
            "name": installer_name,
            "url": f"{base_dl}/{installer_name}",
            "size": len(installer_bytes),
            "sha256": sha(installer_bytes),
            "kind": "installer",
        }

    with (args.output / "SHA256SUMS").open("x", encoding="ascii", newline="\n") as output:
        output.writelines(checksums)

    manifest = {
        "version": version,
        "channel": args.channel,
        "published_at": datetime.now(timezone.utc).strftime("%Y-%m-%dT%H:%M:%SZ"),
        "schema_version": schema_ver,
        "min_schema_version": schema_ver,
        "release_notes": args.release_notes,
        "release_url": f"https://github.com/{args.repo}/releases/tag/{tag}",
        "assets": assets,
    }
    manifest_path = args.output / "manifest.json"
    manifest_path.write_text(json.dumps(manifest, ensure_ascii=False, indent=2) + "\n", encoding="utf-8")

    if args.signer is not None and os.environ.get("BOTORA_UPDATE_SIGNING_KEY", "").strip():
        subprocess.run(
            [str(args.signer), "update", "sign", "-manifest", str(manifest_path)],
            check=True,
        )


if __name__ == "__main__":
    main()
