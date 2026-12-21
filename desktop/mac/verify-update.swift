import Foundation
import CryptoKit

// 只检查发布脚本生成的单条、单架构清单。客户端仍由 Sparkle 执行全部
// 更新策略。这里另外核对标签、附件大小与构建号，防止上传旧包或旧清单。
func require(_ condition: Bool, _ message: String) {
    if !condition {
        FileHandle.standardError.write(Data((message + "\n").utf8))
        exit(1)
    }
}

let args = CommandLine.arguments
let directory = URL(fileURLWithPath: args[1], isDirectory: true)
let version = args[2], build = args[3]
let name = "SubRelay-\(version)-macOS-arm64.dmg"
let download = "https://github.com/JumeiSama/SubRelay/releases/download/subrelay-mac-\(version)/\(name)"
let encodedKey = try String(contentsOfFile: "desktop/mac/sparkle.pub", encoding: .utf8)
let key = try Curve25519.Signing.PublicKey(rawRepresentation: Data(base64Encoded: encodedKey.trimmingCharacters(in: .whitespacesAndNewlines)) ?? Data())
let feed = try Data(contentsOf: directory.appendingPathComponent("appcast.xml"))

// Sparkle 把签名注释放在 XML 末尾。length 是 UTF-8 字节数，不能用
// Swift 字符个数截取含中文说明的内容，也不能重新序列化后再验证。
let marker = Data("<!-- sparkle-signatures:".utf8)
guard let boundary = feed.range(of: marker, options: .backwards)?.lowerBound else {
    FileHandle.standardError.write(Data("清单缺少签名\n".utf8))
    exit(1)
}
let trailer = String(decoding: feed[boundary...], as: UTF8.self).components(separatedBy: "\n")
require(trailer.count == 5 && trailer[0] == "<!-- sparkle-signatures:" &&
        trailer[1].hasPrefix("edSignature: ") && trailer[3] == "-->" && trailer[4].isEmpty, "清单签名格式异常")
let signature = Data(base64Encoded: String(trailer[1].dropFirst("edSignature: ".count))) ?? Data()
require(trailer[2] == "length: \(boundary)" && key.isValidSignature(signature, for: feed.prefix(boundary)), "清单签名无效")
let xml = try XMLDocument(data: feed.prefix(boundary), options: [.nodeLoadExternalEntitiesNever])
func check(_ path: String, _ expected: String) throws {
    let nodes = try xml.nodes(forXPath: path)
    require(nodes.count == 1 && nodes[0].stringValue == expected, "清单内容不匹配 \(path)")
}
try check("/rss/channel/sparkle:bundleIdentifier", "com.jumeisama.sub2api")
try check("//item/sparkle:version", build)
try check("//item/sparkle:shortVersionString", version)
try check("//item/sparkle:hardwareRequirements", "arm64")
try check("//item/enclosure/@url", download)
let image = try Data(contentsOf: directory.appendingPathComponent(name), options: .mappedIfSafe)
try check("//item/enclosure/@length", String(image.count))
let signatures = try xml.nodes(forXPath: "//item/enclosure/@sparkle:edSignature")
require(signatures.count == 1, "缺少唯一的镜像签名")
let imageSignature = Data(base64Encoded: signatures[0].stringValue ?? "") ?? Data()
require(key.isValidSignature(imageSignature, for: image), "DMG 签名无效")
print("SubRelay \(version) (\(build)) 清单、下载地址与 DMG 验签通过")
