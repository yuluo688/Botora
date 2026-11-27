"""Package already built dev binaries; never copy local config, keys or data."""

import argparse
import hashlib
from pathlib import Path
from zipfile import ZIP_DEFLATED, ZipFile, ZipInfo


def sha(data: bytes) -> str:
    return hashlib.sha256(data).hexdigest()


def add(archive: ZipFile, path: str, data: bytes, mode=0o644):
    entry = ZipInfo(path)
    entry.create_system = 3
    entry.external_attr = (0o100000 | mode) << 16
    entry.compress_type = ZIP_DEFLATED
    archive.writestr(entry, data)


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--windows", type=Path, required=True)
    parser.add_argument("--windows-installer", type=Path)
    parser.add_argument("--linux", type=Path, required=True)
    parser.add_argument("--output", type=Path, required=True)
    args = parser.parse_args()
    root = Path(__file__).resolve().parent.parent
    args.output.mkdir(parents=True, exist_ok=True)
    common = [root / path for path in ("README.md", "CHANGELOG.md", "LICENSE", ".github/workflows/build.yml")]
    common.extend(sorted((root / "docs").rglob("*.md")))
    common.extend(sorted((root / "deploy").glob("*.example*")))
    common.append(root / "deploy" / "measure-live-capacity-linux.py")
    checksums = []
    for system, binary in (("linux", args.linux), ("windows", args.windows)):
        files = common.copy()
        if system == "windows":
            files.append(root / "deploy/start-v1-dev.cmd")
        else:
            files.extend(sorted((root / "deploy/desktop").glob("Containerfile")))
            files.extend(sorted((root / "deploy/desktop").glob("editor.py")))
        name = f"botora-v1-dev-{system}-amd64"
        executable = "botora.exe" if system == "windows" else "botora"
        zip_path = args.output / f"{name}.zip"
        exe_bytes = binary.read_bytes()
        with ZipFile(zip_path, "x") as archive:
            add(archive, f"{name}/{executable}", exe_bytes, 0o755)
            add(archive, f"{name}/SHA256SUMS", f"{sha(exe_bytes)}  {executable}\n".encode())
            for file in files:
                location = file.name if file.name == "start-v1-dev.cmd" else file.relative_to(root).as_posix()
                add(archive, f"{name}/{location}", file.read_bytes())
        checksums.append(f"{sha(zip_path.read_bytes())}  {zip_path.name}\n")
    if args.windows_installer is not None:
        installer = args.windows_installer.read_bytes()
        installer_path = args.output / "botora-setup.exe"
        with installer_path.open("xb") as output:
            output.write(installer)
        checksums.append(f"{sha(installer)}  {installer_path.name}\n")
    with (args.output / "SHA256SUMS").open("x", encoding="ascii", newline="\n") as output:
        output.writelines(checksums)


if __name__ == "__main__":
    main()
