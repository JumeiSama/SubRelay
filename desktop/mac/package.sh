#!/bin/bash
# 从仓库根目录执行。只将发布所需的运行文件放入镜像。
set -eu
export MACOSX_DEPLOYMENT_TARGET=13.0
stage=$(mktemp -d)
trap 'rm -rf "$stage"' EXIT
# 发布目录按构建号隔离，文件名保持稳定，官网的 releases/latest 链接无需跟随构建号改写。
out=work/release-8
mkdir -p "$out"
dmg=SubRelay-0.2.30-macOS-arm64.dmg
A="$stage/SubRelay.app"
C="$A/Contents"
R="$C/Resources"
mkdir -p "$C/MacOS" "$R"
ln -sfn /Applications "$stage/Applications"
swiftc -O -target arm64-apple-macos13.0 desktop/mac/main.swift desktop/mac/Console.swift -o "$C/MacOS/SubRelay"
cat >"$C/Info.plist" <<PLIST
<plist version="1.0"><dict>
<key>CFBundleIdentifier</key><string>com.jumeisama.sub2api</string>
<key>CFBundleExecutable</key><string>SubRelay</string>
<key>CFBundleName</key><string>SubRelay</string>
<key>CFBundlePackageType</key><string>APPL</string>
<key>CFBundleIconFile</key><string>SubRelay.icns</string>
<key>CFBundleVersion</key><string>8</string>
<key>CFBundleShortVersionString</key><string>0.2.30</string>
<key>LSMinimumSystemVersion</key><string>13.0</string>
</dict></plist>
PLIST
cp desktop/mac/SubRelay.icns desktop/mac/start.sh work/redis-7.2.12/src/redis-server work/trial/sub2api work/mihomo work/Mihomo-LICENSE LICENSE "$R/"
cp backend/resources/model-pricing/model_prices_and_context_window.json "$R/pricing.json"
cp work/redis-7.2.12/COPYING "$R/Redis-LICENSE"
cp work/postgresql-17.9/COPYRIGHT "$R/PostgreSQL-LICENSE"
cp work/package/LICENSE.md "$R/Embedded-LICENSE.md"
ditto --arch arm64 work/package/native "$R/pg"
# 裁剪通用二进制后重新签名，并检查整个包的资源封印。
find "$R/pg" -type f \( -name '*.dylib' -o -name '*.so' -o -path '*/bin/*' \) -exec codesign -fs - {} \;
xattr -cr "$A"
codesign -fs - "$A"
codesign --verify --strict --deep "$A"
hdiutil create -ov -volname SubRelay -srcfolder "$stage" -format UDZO "$out/$dmg"
(cd "$out" && shasum -a 256 "$dmg" >"$dmg.sha256" && shasum -a 256 -c "$dmg.sha256")
