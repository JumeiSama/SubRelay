#!/bin/bash
# 从仓库根目录执行。只将发布所需的运行文件放入镜像。
set -eu
export MACOSX_DEPLOYMENT_TARGET=13.0
stage=$(mktemp -d)
A="$stage/PortRelay.app"
C="$A/Contents"
R="$C/Resources"
mkdir -p "$C/MacOS" "$R"
ln -sfn /Applications "$stage/Applications"
swiftc -O -target arm64-apple-macos13.0 desktop/mac/main.swift -o "$C/MacOS/PortRelay"
cat >"$C/Info.plist" <<PLIST
<plist version="1.0"><dict>
<key>CFBundleIdentifier</key><string>com.jumeisama.sub2api</string>
<key>CFBundleExecutable</key><string>PortRelay</string>
<key>CFBundleName</key><string>PortRelay</string>
<key>CFBundlePackageType</key><string>APPL</string>
<key>CFBundleIconFile</key><string>PortRelay.icns</string>
<key>CFBundleVersion</key><string>5</string>
<key>CFBundleShortVersionString</key><string>0.2.30</string>
<key>LSMinimumSystemVersion</key><string>13.0</string>
<key>LSUIElement</key><true/>
</dict></plist>
PLIST
cp desktop/mac/PortRelay.icns desktop/mac/start.sh work/redis-7.2.12/src/redis-server work/trial/sub2api work/mihomo work/Mihomo-LICENSE LICENSE "$R/"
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
hdiutil create -ov -volname PortRelay -srcfolder "$stage" -format UDZO work/PortRelay-0.2.30-macOS-arm64.dmg
