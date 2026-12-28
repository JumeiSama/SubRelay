#!/usr/bin/env python3
"""Build the x64 desktop ZIP from an isolated staging directory on macOS or Windows."""
import argparse
import hashlib
import os
from pathlib import Path
import re
import shutil
import struct
import subprocess
import sys
import tarfile
import tempfile
import zipfile

HERE = Path(__file__).resolve().parent
ROOT = HERE.parents[1]
WORK = ROOT / "work"
CACHE = WORK / "windows-cache"


def digest(path, algorithm="sha256"):
    hasher = hashlib.new(algorithm)
    with path.open("rb") as stream:
        for block in iter(lambda: stream.read(1 << 20), b""):
            hasher.update(block)
    return hasher.hexdigest()


def dependency(name, url, expected):
    # 只下载尚未缓存的固定版本，校验失败不能把半成品当作有效的发布依赖。
    path = CACHE / name
    tmp = path.with_suffix(path.suffix + ".part")
    candidate = path if path.is_file() else tmp
    if candidate == tmp:
        subprocess.run(["curl.exe" if os.name == "nt" else "curl", "--fail", "--location",
                        "--proto", "=https", "--output", str(tmp), url], check=True)
    if digest(candidate, "sha512" if len(expected) == 128 else "sha256") != expected:
        raise ValueError("Invalid dependency: " + name)
    if candidate == tmp:
        tmp.replace(path)
    return path


def services(res):
    # PG 目录布局由 initdb 根据自身位置解析，必须保留 share、lib 及插件的相对位置。
    pg = dependency("pg.tgz",
        "https://registry.npmjs.org/@embedded-postgres/windows-x64/-/windows-x64-17.12.0-beta.19.tgz",
        "0406d1d2746cc8966cff8c0eedbe5fc85dc7b2b8537af128ef8cd4af99e6152fb35f5b3b31bac83954a8b347c64282cd9a93f52e38fe262934077243cfac71f7")
    with tarfile.open(pg) as archive:
        for item in archive:
            if item.isfile() and item.name.startswith("package/native/"):
                target = res / "pg" / item.name.removeprefix("package/native/")
                target.parent.mkdir(parents=True, exist_ok=True)
                with archive.extractfile(item) as src, target.open("wb") as dest:
                    shutil.copyfileobj(src, dest)
        (res / "Embedded-LICENSE.md").write_bytes(archive.extractfile("package/LICENSE.md").read())

    redis = dependency("redis.zip",
        "https://github.com/redis-windows/redis-windows/releases/download/7.2.12/Redis-7.2.12-Windows-x64-msys2.zip",
        "4884630d3f40eab51ca4464718ce426595b8107d8e7439e9bba196fc91456912")
    (res / "redis").mkdir()
    with zipfile.ZipFile(redis) as archive:
        for name in archive.namelist():
            if name.endswith((".dll", "/redis-server.exe")):
                (res / "redis" / Path(name).name).write_bytes(archive.read(name))
    mihomo = dependency("mihomo.zip",
        "https://github.com/MetaCubeX/mihomo/releases/download/v1.19.35/mihomo-windows-amd64-compatible-v1.19.35.zip",
        "ef7dd4dfd66a3c0f89325b6a69a946ca0962f5419c2e35df70d64647cde5dc6a")
    with zipfile.ZipFile(mihomo) as archive:
        (res / "mihomo.exe").write_bytes(archive.read("mihomo-windows-amd64-compatible.exe"))

    # 与 Mac 包复用已经准备好的许可文件。干净构建机只需取得对应的上游原文。
    for dest, local, upstream, expected in [
        ("Mihomo-LICENSE", "Mihomo-LICENSE", "MetaCubeX/mihomo/v1.19.35/LICENSE",
         "3972dc9744f6499f0f9b2dbf76696f2ae7ad8af9b23dde66d6af86c9dfb36986"),
        ("PostgreSQL-LICENSE", "postgresql-17.9/COPYRIGHT", "postgres/postgres/REL_17_9/COPYRIGHT",
         "3d6af92ff8a4c2cdf69afb1cf44edea727922f5cd0cf8b5f72b11cdecac8fdfd"),
        ("Redis-LICENSE", "redis-7.2.12/COPYING", "redis/redis/7.2.12/COPYING",
         "97f0a15b7bbae580d2609dad2e11f1956ae167be296ab60f4691ab9c30ee9828"),
        ("Redis-Windows-LICENSE", "windows-cache/Redis-Windows-LICENSE", "redis-windows/redis-windows/7.2.12/LICENSE",
         "c71d239df91726fc519c6eb72d318ec65820627232b2f796219e87dcf35d0ab4")]:
        source = WORK / local
        if not source.is_file() or digest(source) != expected:
            source = dependency(dest, "https://raw.githubusercontent.com/" + upstream, expected)
        shutil.copyfile(source, res / dest)


def check_amd64(path):
    with path.open("rb") as stream:
        header = stream.read(64)
        stream.seek(struct.unpack_from("<I", header, 60)[0])
        if header[:2] != b"MZ" or stream.read(6) != b"PE\0\0\x64\x86":
            raise ValueError("Expected AMD64 executable: " + str(path))


def build(stage, reuse_web):
    web = ROOT / "backend/internal/web/dist"
    # 两端共用同一份 Vite 桌面产物，显式复用可避免联合发布时重复生成控制台。
    if not reuse_web:
        subprocess.run(["node", "node_modules/vite/bin/vite.js", "build", "--mode", "desktop"],
                       cwd=ROOT / "frontend", check=True)
        subprocess.run(["node", "build.mjs", "desktop"], cwd=ROOT / "glass", check=True)
        shutil.copyfile(ROOT / "desktop/mac/SubRelay.svg", web / "subrelay.svg")
    if not all((web / name).is_file() for name in ("index.html", "subrelay.svg", "assets/relay.js", "assets/relay.css")):
        raise RuntimeError("Missing embedded desktop console")

    res = stage / "resources"
    res.mkdir(parents=True)
    subprocess.run([sys.executable, str(HERE / "build-launcher.py"), "--output", str(stage)], check=True)
    # Windows 环境不一定安装有 IANA 时区数据库，随服务内嵌 Asia/Shanghai 等时区规则。
    env = dict(os.environ, GOOS="windows", GOARCH="amd64", GOAMD64="v1", CGO_ENABLED="0")
    subprocess.run(["go", "build", "-trimpath", "-tags=embed,timetzdata", "-ldflags=-s -w",
                    "-o", str(res / "sub2api.exe"), "./cmd/server"], env=env, cwd=ROOT / "backend", check=True)
    shutil.copyfile(ROOT / "backend/resources/model-pricing/model_prices_and_context_window.json", res / "pricing.json")
    shutil.copyfile(ROOT / "LICENSE", stage / "LICENSE")
    shutil.copyfile(HERE / "README.md", stage / "README.md")
    services(res)
    for exe in ("SubRelay.exe", "WebView2Loader.dll", "resources/sub2api.exe", "resources/mihomo.exe",
                "resources/pg/bin/initdb.exe", "resources/pg/bin/pg_ctl.exe", "resources/pg/bin/postgres.exe",
                "resources/redis/redis-server.exe"):
        check_amd64(stage / exe)


def main():
    parser = argparse.ArgumentParser()
    parser.add_argument("--reuse-web", action="store_true", help="use desktop web assets just built for macOS")
    args = parser.parse_args()
    version = (ROOT / "backend/cmd/server/VERSION").read_text().strip()
    number = re.search(r"^build=(\d+)$", (ROOT / "desktop/mac/package.sh").read_text(encoding="utf-8"), re.M)[1]
    out = WORK / ("release-" + number)
    out.mkdir(parents=True, exist_ok=True)
    CACHE.mkdir(parents=True, exist_ok=True)
    dest = out / ("SubRelay-" + version + "-Windows-x64.zip")
    # 从空目录开始，仅收集上述白名单文件，不会把开发机或用户的数据目录装入 ZIP。
    with tempfile.TemporaryDirectory(dir=WORK) as tmp:
        stage = Path(tmp) / "SubRelay"
        build(stage, args.reuse_web)
        archive = Path(tmp) / dest.name
        with zipfile.ZipFile(archive, "w", zipfile.ZIP_DEFLATED, compresslevel=6) as package:
            for file in sorted(stage.rglob("*")):
                if file.is_file():
                    package.write(file, file.relative_to(tmp).as_posix())
        archive.replace(dest)
    checksum = digest(dest) + "  " + dest.name + "\n"
    dest.with_suffix(".zip.sha256").write_bytes(checksum.encode("ascii"))
    print(checksum, end="")


if __name__ == "__main__":
    main()
