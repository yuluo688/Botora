"""Build the universal Botora.app and its drag-to-Applications disk image on macOS."""

import argparse
from pathlib import Path
import plistlib
import shutil
import subprocess
import sys
from tempfile import TemporaryDirectory


def write_icon(root: Path, work_dir: Path, resources: Path) -> None:
    logo = root / "web/src/assets/botora-logo.png"
    iconset = work_dir / "Botora.iconset"
    iconset.mkdir()
    for size in (16, 32, 128, 256, 512):
        for scale, suffix in ((1, ""), (2, "@2x")):
            target = iconset / f"icon_{size}x{size}{suffix}.png"
            pixels = str(size * scale)
            subprocess.run(
                ["sips", "-z", pixels, pixels, str(logo), "--out", str(target)],
                check=True, stdout=subprocess.DEVNULL,
            )
    subprocess.run(["iconutil", "-c", "icns", str(iconset), "-o", str(resources / "Botora.icns")], check=True)


def main() -> None:
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--arm64", type=Path, required=True)
    parser.add_argument("--amd64", type=Path, required=True)
    parser.add_argument("--version", required=True)
    parser.add_argument("--output", type=Path, required=True)
    args = parser.parse_args()
    if sys.platform != "darwin":
        parser.error("请在 macOS 上运行此脚本")

    root = Path(__file__).resolve().parents[2]
    version = args.version.split("-", 1)[0].split("+", 1)[0]
    output = args.output.resolve()
    if output.exists():
        parser.error(f"产物已存在：{output}")
    output.parent.mkdir(parents=True, exist_ok=True)

    with TemporaryDirectory(prefix=".botora-macos-", dir=output.parent) as temp:
        work_dir = Path(temp)
        volume = work_dir / "volume"
        app = volume / "Botora.app"
        macos = app / "Contents/MacOS"
        resources = app / "Contents/Resources"
        macos.mkdir(parents=True)
        resources.mkdir()

        executable = macos / "botora"
        subprocess.run(["lipo", "-create", str(args.arm64), str(args.amd64), "-output", str(executable)], check=True)
        subprocess.run(["lipo", str(executable), "-verify_arch", "arm64", "x86_64"], check=True)
        executable.chmod(0o755)
        with (app / "Contents/Info.plist").open("wb") as info:
            plistlib.dump({
                "CFBundleDisplayName": "Botora",
                "CFBundleExecutable": "botora",
                "CFBundleIconFile": "Botora.icns",
                "CFBundleIdentifier": "io.github.yuluo688.botora",
                "CFBundleInfoDictionaryVersion": "6.0",
                "CFBundleName": "Botora",
                "CFBundlePackageType": "APPL",
                "CFBundleShortVersionString": version,
                "CFBundleVersion": version,
                "LSMinimumSystemVersion": "12.0",
                "NSHighResolutionCapable": True,
            }, info)
        shutil.copyfile(root / "LICENSE", resources / "LICENSE")
        subprocess.run([
            sys.executable, str(root / "deploy/third-party-notices.py"),
            "--output", str(resources / "THIRD_PARTY_NOTICES.txt"), str(args.arm64), str(args.amd64),
        ], check=True)
        write_icon(root, work_dir, resources)

        subprocess.run(["codesign", "--force", "--sign", "-", str(app)], check=True)
        subprocess.run(["codesign", "--verify", "--strict", str(app)], check=True)
        subprocess.run([str(executable), "version"], check=True)
        (volume / "Applications").symlink_to("/Applications")
        image = work_dir / output.name
        subprocess.run([
            "hdiutil", "create", "-volname", "Botora", "-srcfolder", str(volume),
            "-fs", "HFS+", "-format", "UDZO", str(image),
        ], check=True)
        subprocess.run(["hdiutil", "verify", str(image)], check=True)
        image.replace(output)


if __name__ == "__main__":
    main()
