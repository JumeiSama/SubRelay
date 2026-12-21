#!/bin/bash
# 从仓库根目录执行。只将发布所需的运行文件放入镜像。
set -eu
export MACOSX_DEPLOYMENT_TARGET=13.0
stage=$(mktemp -d)
trap 'rm -rf "$stage"' EXIT
# 服务、应用和下载文件共用同一版本号，避免升级后“关于”和官网显示不一致。
# 构建号单独递增，保留每次打包的独立目录，便于校验和回归测试。
version=$(cat backend/cmd/server/VERSION)
[[ "$version" =~ ^[0-9]+\.[0-9]+\.[0-9]+$ ]] || { echo "版本号格式错误" >&2; exit 1; }
build=19
sparkle=$(bash desktop/mac/sparkle.sh)
out="work/release-$build"
mkdir -p "$out"
dmg="SubRelay-$version-macOS-arm64.dmg"
A="$stage/SubRelay.app"
C="$A/Contents"
R="$C/Resources"
mkdir -p "$C/MacOS" "$R"
ln -sfn /Applications "$stage/Applications"
# 保留 Sparkle 内部的符号链接、XPC 服务与独立安装程序，确保应用退出后
# 仍能完成替换。使用相对运行路径，移到「应用程序」后无需构建机环境。
ditto "$sparkle/Sparkle.framework" "$C/Frameworks/Sparkle.framework"
cp "$sparkle/LICENSE" "$R/Sparkle-LICENSE"
swiftc -O -target arm64-apple-macos13.0 -F "$sparkle" -framework Sparkle \
  -Xlinker -rpath -Xlinker @executable_path/../Frameworks \
  desktop/mac/main.swift desktop/mac/Console.swift -o "$C/MacOS/SubRelay"
cat >"$C/Info.plist" <<PLIST
<plist version="1.0"><dict>
<key>CFBundleIdentifier</key><string>com.jumeisama.sub2api</string>
<key>CFBundleExecutable</key><string>SubRelay</string>
<key>CFBundleName</key><string>SubRelay</string>
<key>CFBundlePackageType</key><string>APPL</string>
<key>CFBundleIconFile</key><string>SubRelay.icns</string>
<key>CFBundleVersion</key><string>$build</string>
<key>CFBundleShortVersionString</key><string>$version</string>
<key>CFBundleDevelopmentRegion</key><string>zh_CN</string>
<key>CFBundleAllowMixedLocalizations</key><true/>
<key>SUFeedURL</key><string>https://github.com/JumeiSama/SubRelay/releases/latest/download/appcast.xml</string>
<key>SUPublicEDKey</key><string>$(cat desktop/mac/sparkle.pub)</string>
<key>SURequireSignedFeed</key><true/>
<key>SURequireFeedBundleIdentifier</key><true/>
<key>SUSignedFeedFailureExpirationInterval</key><integer>0</integer>
<key>SUVerifyUpdateBeforeExtraction</key><true/>
<key>SUAllowsPackageUpdates</key><false/>
<key>SUEnableAutomaticChecks</key><false/>
<key>SUAllowsAutomaticUpdates</key><false/>
<key>NSLocalNetworkUsageDescription</key><string>允许同一子网的设备使用 API 密钥连接你开启的 SubRelay 局域网网关。</string>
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
