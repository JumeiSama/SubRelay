#!/usr/bin/env python3
"""Build the standalone .NET Framework x64 launcher without installing packages on the target."""
import argparse
import hashlib
import os
from pathlib import Path
import re
import shutil
import struct
import subprocess
import tempfile
import urllib.request
import zipfile

HERE = Path(__file__).resolve().parent
ROOT = HERE.parents[1]
CACHE = ROOT / "work" / "win-launcher"

# Windows 自带 .NET Framework 编译器，只需要 WebView2 SDK。交叉编译时用微软 Roslyn
# 和 .NET Framework 4.8 引用程序集；SDK、开发工具及缓存均不进入最终发布包。
PACKAGES = {
    "webview2": ("microsoft.web.webview2", "1.0.3595.46",
                 "f448c20859199ecd846a7d693710d143a8cd019ad1dcdc4cd6332d842d871054"),
    "roslyn": ("microsoft.net.compilers.toolset", "4.12.0",
               "fe24ef31a6ffcb7c49383d2fd362763dee291ad9b9d98cc0c19ef80203b99ebc"),
    "refs": ("microsoft.netframework.referenceassemblies.net48", "1.0.3",
             "8a7e348538e7eb91351696911689f49e3d4f63f8bab517432bbe159b8b1104a2"),
}


def unpack(name, destination):
    package, version, expected = PACKAGES[name]
    archive = CACHE / (name + ".nupkg")
    if not archive.is_file():
        url = f"https://api.nuget.org/v3-flatcontainer/{package}/{version}/{package}.{version}.nupkg"
        with urllib.request.urlopen(url, timeout=90) as response:
            data = response.read()
        if hashlib.sha256(data).hexdigest() != expected:
            raise ValueError("Unexpected NuGet download: " + package)
        archive.write_bytes(data)
    elif hashlib.sha256(archive.read_bytes()).hexdigest() != expected:
        raise ValueError("Untrusted cached SDK, remove " + str(archive))
    folder = destination / name
    with zipfile.ZipFile(archive) as package_zip:
        package_zip.extractall(folder)
    return folder


def icon(target):
    # macOS 图标本身已包含不同大小的 PNG。只换 ICO 容器，保持两个平台的图标逐字节一致。
    raw = (ROOT / "desktop/mac/SubRelay.icns").read_bytes()
    offset, images = 8, {}
    while offset < len(raw):
        _, size = struct.unpack_from(">4sI", raw, offset)
        if size < 8 or offset + size > len(raw):
            raise ValueError("Invalid ICNS block")
        image = raw[offset + 8:offset + size]
        if image.startswith(b"\x89PNG\r\n\x1a\n"):
            width, height = struct.unpack_from(">II", image, 16)
            if width == height and 0 < width <= 256:
                images[width] = image
        offset += size
    if not images:
        raise ValueError("Missing PNG icons")
    header = struct.pack("<HHH", 0, 1, len(images))
    offset, payload = 6 + 16 * len(images), b""
    for width, image in sorted(images.items()):
        header += struct.pack("<BBBBHHII", width % 256, width % 256, 0, 0, 1, 32, len(image), offset)
        payload += image
        offset += len(image)
    target.write_bytes(header + payload)


def build(output, temporary):
    version = (ROOT / "backend/cmd/server/VERSION").read_text().strip()
    if not re.fullmatch(r"[0-9]+\.[0-9]+\.[0-9]+", version):
        raise ValueError("Invalid backend version")
    # 两个平台同一发布共用构建号。调试构建也能在托盘中核对源码版本。
    build_number = re.search(r"^build=([0-9]+)$", (ROOT / "desktop/mac/package.sh").read_text(encoding="utf-8"), re.M)[1]
    release = version + "." + build_number
    (temporary / "Version.cs").write_text(
        'using System.Reflection;\n[assembly: AssemblyTitle("SubRelay")]\n'
        '[assembly: AssemblyProduct("SubRelay")]\n'
        f'[assembly: AssemblyVersion("{release}")]\n[assembly: AssemblyFileVersion("{release}")]\n',
        encoding="utf-8")
    icon(temporary / "SubRelay.ico")
    sdk = unpack("webview2", temporary)
    output.mkdir(parents=True, exist_ok=True)
    for name in ["Microsoft.Web.WebView2.Core.dll", "Microsoft.Web.WebView2.WinForms.dll"]:
        shutil.copyfile(sdk / "lib/net462" / name, output / name)
    shutil.copyfile(sdk / "runtimes/win-x64/native/WebView2Loader.dll", output / "WebView2Loader.dll")
    shutil.copyfile(sdk / "LICENSE.txt", output / "WebView2-LICENSE.txt")
    if os.name == "nt":
        refs = Path(os.environ["WINDIR"]) / "Microsoft.NET/Framework64/v4.0.30319"
        compiler = [str(refs / "csc.exe")]
    else:
        dotnet = shutil.which("dotnet") or str(CACHE / "dotnet/dotnet")
        if not Path(dotnet).is_file():
            raise RuntimeError("Cross-compiling requires Microsoft .NET 8 runtime on PATH")
        refs = unpack("refs", temporary) / "build/.NETFramework/v4.8"
        roslyn = unpack("roslyn", temporary) / "tasks/netcore/bincore/csc.dll"
        compiler = [dotnet, str(roslyn), "-deterministic+"]
    arguments = [
        "-noconfig", "-nostdlib+", "-nologo", "-target:winexe", "-platform:x64", "-optimize+",
        "-langversion:5", "-codepage:65001", "-out:" + str(output / "SubRelay.exe"),
        "-win32icon:" + str(temporary / "SubRelay.ico"), "-win32manifest:" + str(HERE / "SubRelay.manifest"),
    ]
    arguments += ["-reference:" + str(refs / (module + ".dll")) for module in
                  ["mscorlib", "System", "System.Core", "System.Drawing", "System.Windows.Forms", "System.Web.Extensions"]]
    arguments += ["-reference:" + str(output / ("Microsoft.Web.WebView2." + module + ".dll"))
                  for module in ["Core", "WinForms"]]
    arguments += [str(temporary / "Version.cs")] + [str(src) for src in sorted(HERE.glob("*.cs"))]
    subprocess.run(compiler + arguments, check=True)
    print("Built SubRelay", release, "x64 in", output)


if __name__ == "__main__":
    parser = argparse.ArgumentParser()
    parser.add_argument("--output", type=Path, required=True)
    options = parser.parse_args()
    CACHE.mkdir(parents=True, exist_ok=True)
    with tempfile.TemporaryDirectory() as staging:
        build(options.output.resolve(), Path(staging))
