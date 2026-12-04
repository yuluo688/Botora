"""Write redistribution notices for the supplied Botora release binaries."""

import argparse
import json
from pathlib import Path
import subprocess


NOTICE_FILE = "THIRD_PARTY_NOTICES.txt"
NOTICE_PREFIXES = ("license", "licence", "copying", "notice", "copyright", "unlicense")


def go_output(root, *args):
    return subprocess.check_output(["go", *args], cwd=root, encoding="utf-8")


def notice_files(directory):
    files = sorted(
        file for file in directory.iterdir()
        if file.is_file() and file.name.lower().startswith(NOTICE_PREFIXES)
    )
    if not files:
        raise ValueError(f"找不到第三方许可或声明文件：{directory}")
    return files


def go_notices(root, binaries):
    sources = {}
    for line in go_output(root, "list", "-mod=readonly", "-m", "-f", "{{.Path}}|{{.Version}}|{{.Dir}}", "all").splitlines():
        name, version, directory = line.split("|", 2)
        if directory:
            sources[name, version] = Path(directory)

    deps = set()
    for binary in binaries:
        info = json.loads(go_output(root, "version", "-m", "-json", str(binary.resolve())))
        deps.update((dep["Path"], dep["Version"]) for dep in info["Deps"])
    for name, version in sorted(deps):
        if (name, version) not in sources:
            raise ValueError(f"找不到发行二进制依赖的模块源码：{name} {version}")
        yield f"Go module: {name} {version}", notice_files(sources[name, version])


def npm_notices(root):
    web = root / "web"
    packages = json.loads((web / "package-lock.json").read_text(encoding="utf-8"))["packages"]
    for package, metadata in sorted(packages.items()):
        if not package or metadata.get("dev"):
            continue
        directory = web / package
        if metadata.get("optional") and not directory.exists():
            continue
        installed = json.loads((directory / "package.json").read_text(encoding="utf-8"))
        if installed["version"] != metadata["version"]:
            raise ValueError(f"前端依赖与锁文件不一致：{package}")
        yield f"npm package: {installed['name']} {installed['version']}", notice_files(directory)


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--output", type=Path, required=True)
    parser.add_argument("binaries", type=Path, nargs="+")
    args = parser.parse_args()
    root = Path(__file__).resolve().parents[1]
    go_root = Path(go_output(root, "env", "GOROOT").strip())
    sections = ["Botora third-party notices", ""]
    entries = [
        ("Go standard library", [go_root / "LICENSE"]),
        ("Inter Variable font", [root / "web/src/assets/fonts/Inter-LICENSE.txt"]),
        *go_notices(root, args.binaries),
        *npm_notices(root),
    ]
    for component, files in entries:
        for file in files:
            sections.extend([f"=== {component} / {file.name} ===", file.read_text(encoding="utf-8-sig").strip(), ""])
    with args.output.open("w", encoding="utf-8", newline="\n") as out:
        out.write("\n".join(sections))


if __name__ == "__main__":
    main()
