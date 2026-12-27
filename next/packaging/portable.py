"""Build and independently unpack a local Apple Silicon writing preview."""

import argparse
import hashlib
import os
from pathlib import Path
import stat
import subprocess
import tempfile
from zipfile import BadZipFile, ZIP_DEFLATED, ZipFile, ZipInfo

NEXT = Path(__file__).resolve().parents[1]
ROOT = "Viva-preview"
APP = "Viva Preview.app"
BINARY = f"{APP}/Contents/MacOS/VivaPreview"
RES = f"{APP}/Contents/Resources"
APP_FILES = (BINARY, f"{APP}/Contents/Info.plist", f"{APP}/Contents/_CodeSignature/CodeResources",
             f"{RES}/LICENSE.txt", f"{RES}/ThirdParty.txt", f"{RES}/Viva.icns")


def command(*args):
    return subprocess.check_output(args, cwd=NEXT, text=True).strip()


def source(revision, path):
    return subprocess.check_output(["git", "show", f"{revision}:{path}"], cwd=NEXT)


def guide(revision):
    repo = "https://github.com/yuxino/Viva"
    intro = (f"> Export and test commands require the [source checkout]({repo}/tree/{revision}/next). "
             "The writing sample needs no import.\n>\n"
             "> 导出和测试命令需要下载对应提交的源码。打开样稿无需导入资料。\n\n")
    body = source(revision, "next/internal/migrate/README.md").decode()
    return (intro + body.replace("](../../../", f"]({repo}/blob/{revision}/")).encode()


def entries(files):
    items = {}
    for name, data in files.items():
        path = Path(ROOT, name)
        for parent in path.parents:
            if parent != Path("."):
                items[f"{parent}/"] = (stat.S_IFDIR | 0o755, b"")
        items[str(path)] = (stat.S_IFREG | (0o755 if name == BINARY else 0o644), data)
    return items


def write_zip(destination, files):
    with ZipFile(destination, "w") as archive:
        for name, (mode, data) in sorted(entries(files).items()):
            info = ZipInfo(name)  # fixed timestamp, Unicode names set bit 11 in both headers
            info.create_system = 3
            info.external_attr = (mode << 16) | (0x10 if info.is_dir() else 0)
            archive.writestr(info, data, compress_type=ZIP_DEFLATED)


def check_zip(path, files):
    expected = entries(files)
    try:
        with ZipFile(path) as archive:
            if sorted(archive.namelist()) != sorted(expected):
                raise ValueError("Incorrect ZIP paths or duplicate entries")
            for info in archive.infolist():
                mode, data = expected[info.filename]
                if not info.filename.isascii() and not info.flag_bits & 0x800:
                    raise ValueError(f"Missing UTF-8 flag on {info.filename}")
                if info.create_system != 3 or info.external_attr >> 16 != mode:
                    raise ValueError(f"Incorrect ZIP permissions on {info.filename}")
                # Reading also checks the local filename against the central directory and CRC.
                if archive.read(info) != data:
                    raise ValueError(f"Content mismatch for {info.filename}")
    except (BadZipFile, UnicodeError) as error:
        raise ValueError("Invalid preview ZIP") from error


def check_extraction(folder, files, revision):
    expected = entries(files)
    for path in folder.rglob("*"):
        mode = path.lstat().st_mode
        name = str(path.relative_to(folder)) + ("/" if stat.S_ISDIR(mode) else "")
        if name not in expected or mode != expected[name][0]:
            raise ValueError(f"Unexpected path or permissions after extraction on {name}")
        _, data = expected.pop(name)
        if stat.S_ISREG(mode) and path.read_bytes() != data:
            raise ValueError(f"Extraction changed {name}")
    if expected:
        raise ValueError("Incomplete extraction")
    root = folder / ROOT
    command("codesign", "--verify", "--strict", "--deep", root / APP)
    if command("lipo", "-archs", root / BINARY) != "arm64":
        raise ValueError("Expected an Apple Silicon executable")
    metadata = command("go", "version", "-m", root / BINARY).split()
    required = {"GOOS=darwin", "GOARCH=arm64", "-tags=mygo_noinspector", "-trimpath=true",
                f"vcs.revision={revision}", "vcs.modified=false"}
    if not required.issubset(metadata):
        raise ValueError("Expected a clean build of this revision with only mygo_noinspector")


def payload(build, revision):
    # Never collect adjacent profiles, workspace files, backups or the temporary iconset.
    files = {name: (build / name).read_bytes() for name in APP_FILES}
    notices = files[f"{RES}/ThirdParty.txt"]
    if (files[f"{RES}/LICENSE.txt"] != source(revision, "LICENSE")
            or b"Go runtime" not in notices or b"mygo@" not in notices):
        raise ValueError("Missing or incorrect license notices")
    files["先读我.txt"] = source(revision, "next/packaging/try.txt").replace(b"@REVISION@", revision.encode())
    files["旧版备份与导入.md"] = guide(revision)
    files["试写/雨后散步.md"] = source(revision, "next/packaging/sample.md")
    return files


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("output", type=Path, help="new output directory")
    output = parser.parse_args().output.absolute()
    if output.exists():
        parser.error("Choose a new output directory")
    if command("git", "status", "--porcelain"):
        parser.error("Build from a clean Git checkout")
    revision = command("git", "rev-parse", "HEAD")
    os.umask(0o022)
    with tempfile.TemporaryDirectory() as tmp:
        build = Path(tmp) / "build"
        subprocess.run(["bash", "packaging/mac.sh", build], check=True, cwd=NEXT)
        files = payload(build, revision)
        archive = Path(tmp) / f"Viva-3.0-Preview-macOS-arm64-{revision[:12]}.zip"
        write_zip(archive, files)
        check_zip(archive, files)
        unpacked = Path(tmp) / "unpacked"
        command("ditto", "-x", "-k", archive, unpacked)
        check_extraction(unpacked, files, revision)
        data = archive.read_bytes()
        checksum = f"{hashlib.sha256(data).hexdigest()}  {archive.name}\n"
        output.mkdir(parents=True, exist_ok=False)
        (output / archive.name).write_bytes(data)
        (output / (archive.name + ".sha256")).write_text(checksum, encoding="ascii")
        print(output / archive.name)
        print(checksum, end="")


if __name__ == "__main__":
    main()
