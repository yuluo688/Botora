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
from typing import Dict, List, Optional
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
            version = int(line.split("=", 1)[1].strip())
            if version > 0:
                return version
            break
    raise ValueError(f"无法从 {schema_go} 读取有效的数据库基线版本")


def package_tar_gz(
    output_dir: Path,
    root: Path,
    version: str,
    platform: str,
    binary_path: Path,
    files: List[Path],
    base_dl: str,
    checksums: List[str],
    assets: Dict[str, dict],
) -> None:
    """Package a Unix binary and support files into a .tar.gz release asset."""
    archive_dir = f"botora-{version}-{platform}"
    tgz_name = f"botora-{platform}.tar.gz"
    tgz_path = output_dir / tgz_name
    bin_bytes = binary_path.read_bytes()
    with tarfile.open(tgz_path, "x:gz") as archive:
        add_tar(archive, f"{archive_dir}/botora", bin_bytes, 0o755)
        add_tar(archive, f"{archive_dir}/SHA256SUMS", f"{sha(bin_bytes)}  botora\n".encode())
        add_tar(archive, f"{archive_dir}/THIRD_PARTY_NOTICES.txt", (binary_path.parent / "THIRD_PARTY_NOTICES.txt").read_bytes())
        for file in files:
            add_tar(archive, f"{archive_dir}/{file.relative_to(root).as_posix()}", file.read_bytes())
    tgz_bytes = tgz_path.read_bytes()
    checksums.append(f"{sha(tgz_bytes)}  {tgz_name}\n")
    assets[f"{platform}-archive"] = {
        "name": tgz_name,
        "url": f"{base_dl}/{tgz_name}",
        "size": len(tgz_bytes),
        "sha256": sha(tgz_bytes),
        "kind": "archive",
    }


def package_windows_zip(
    output_dir: Path,
    root: Path,
    version: str,
    platform: str,
    binary_path: Path,
    tray_path: Optional[Path],
    files: List[Path],
    base_dl: str,
    checksums: List[str],
    assets: Dict[str, dict],
) -> None:
    """Package Windows binaries and support files into a .zip release asset."""
    win_dir = f"botora-{version}-{platform}"
    zip_name = f"botora-{platform}.zip"
    zip_path = output_dir / zip_name
    win_bytes = binary_path.read_bytes()
    win_sums = [f"{sha(win_bytes)}  botora.exe\n"]
    with ZipFile(zip_path, "x") as archive:
        add_zip(archive, f"{win_dir}/botora.exe", win_bytes, 0o755)
        if tray_path is not None and tray_path.is_file():
            tray_bytes = tray_path.read_bytes()
            add_zip(archive, f"{win_dir}/botora-tray.exe", tray_bytes, 0o755)
            win_sums.append(f"{sha(tray_bytes)}  botora-tray.exe\n")
        add_zip(archive, f"{win_dir}/SHA256SUMS", "".join(win_sums).encode())
        add_zip(archive, f"{win_dir}/THIRD_PARTY_NOTICES.txt", (binary_path.parent / "THIRD_PARTY_NOTICES.txt").read_bytes())
        for file in files:
            add_zip(archive, f"{win_dir}/{file.relative_to(root).as_posix()}", file.read_bytes())
    zip_bytes = zip_path.read_bytes()
    checksums.append(f"{sha(zip_bytes)}  {zip_name}\n")
    assets[f"{platform}-archive"] = {
        "name": zip_name,
        "url": f"{base_dl}/{zip_name}",
        "size": len(zip_bytes),
        "sha256": sha(zip_bytes),
        "kind": "archive",
    }


def package_installer(
    output_dir: Path,
    platform: str,
    installer_name: str,
    installer_path_src: Path,
    base_dl: str,
    checksums: List[str],
    assets: Dict[str, dict],
) -> None:
    """Copy an installer and register it in SHA256SUMS and the manifest."""
    installer_bytes = installer_path_src.read_bytes()
    installer_path = output_dir / installer_name
    with installer_path.open("xb") as output:
        output.write(installer_bytes)
    checksums.append(f"{sha(installer_bytes)}  {installer_name}\n")
    assets[f"{platform}-installer"] = {
        "name": installer_name,
        "url": f"{base_dl}/{installer_name}",
        "size": len(installer_bytes),
        "sha256": sha(installer_bytes),
        "kind": "installer",
    }


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--windows", type=Path, required=True)
    parser.add_argument("--windows-tray", type=Path)
    parser.add_argument("--windows-installer", type=Path)
    parser.add_argument("--windows-arm64", type=Path)
    parser.add_argument("--windows-arm64-tray", type=Path)
    parser.add_argument("--windows-arm64-installer", type=Path)
    parser.add_argument("--linux", type=Path, required=True)
    parser.add_argument("--linux-arm64", type=Path)
    parser.add_argument("--darwin-arm64", type=Path)
    parser.add_argument("--darwin-amd64", type=Path)
    parser.add_argument("--macos-installer", type=Path)
    parser.add_argument("--output", type=Path, required=True)
    parser.add_argument("--version", default="0.9.0-dev")
    parser.add_argument("--channel", default="stable")
    parser.add_argument("--repo", default="yuluo688/Botora")
    parser.add_argument("--tag", default="")
    parser.add_argument("--release-notes", default="")
    parser.add_argument("--signer", type=Path, help="Release botora binary with the embedded signing public key")
    args = parser.parse_args()

    root = Path(__file__).resolve().parent.parent
    version = args.version.lstrip("v")
    tag = args.tag or f"v{version}"
    schema_ver = detect_schema_version(root)
    args.output.mkdir(parents=True, exist_ok=True)

    common = [root / path for path in ("README.md", "README.zh-CN.md", "LICENSE", "SECURITY.md", "CONTRIBUTING.md", ".env.example")]
    common.extend(sorted((root / "docs").rglob("*.md")) if (root / "docs").exists() else [])
    common.extend(sorted((root / "deploy").glob("*.example*")))

    checksums = []
    assets = {}
    base_dl = f"https://github.com/{args.repo}/releases/download/{tag}"

    # Windows portable ZIP archives
    win_files = common.copy()
    for platform, binary_path, tray_path in (
        ("windows-amd64", args.windows, args.windows_tray),
        ("windows-arm64", args.windows_arm64, args.windows_arm64_tray),
    ):
        if binary_path is not None:
            package_windows_zip(
                args.output,
                root,
                version,
                platform,
                binary_path,
                tray_path,
                win_files,
                base_dl,
                checksums,
                assets,
            )

    # Linux and macOS tar.gz archives
    linux_files = [*common, root / "deploy" / "linux" / "install.sh", root / "uninstall.sh"]
    for platform, binary_path, files in (
        ("linux-amd64", args.linux, linux_files),
        ("linux-arm64", args.linux_arm64, linux_files),
        ("darwin-arm64", args.darwin_arm64, common),
        ("darwin-amd64", args.darwin_amd64, common),
    ):
        if binary_path is not None:
            package_tar_gz(
                args.output,
                root,
                version,
                platform,
                binary_path,
                files,
                base_dl,
                checksums,
                assets,
            )

    for platform, installer_name, installer_src in (
        ("windows-amd64", "botora-setup-windows-amd64.exe", args.windows_installer),
        ("windows-arm64", "botora-setup-windows-arm64.exe", args.windows_arm64_installer),
        ("darwin-universal", "botora-macos.dmg", args.macos_installer),
    ):
        if installer_src is not None:
            package_installer(
                args.output,
                platform,
                installer_name,
                installer_src,
                base_dl,
                checksums,
                assets,
            )

    for asset_name, script_path in (
        ("botora-install-linux.sh", root / "install.sh"),
        ("botora-uninstall-linux.sh", root / "uninstall.sh"),
    ):
        script_bytes = script_path.read_bytes()
        with (args.output / asset_name).open("xb") as output:
            output.write(script_bytes)
        checksums.append(f"{sha(script_bytes)}  {asset_name}\n")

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

    if args.signer is not None:
        subprocess.run(
            [str(args.signer), "update", "sign", "-release", "-manifest", str(manifest_path)],
            check=True,
        )


if __name__ == "__main__":
    main()
