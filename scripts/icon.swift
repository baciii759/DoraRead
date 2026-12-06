import AppKit
import Foundation

let base = URL(fileURLWithPath: FileManager.default.currentDirectoryPath)
let iconset = base.appendingPathComponent("public/DoraRead.iconset")
try FileManager.default.createDirectory(at: iconset, withIntermediateDirectories: true)

func drawIcon(_ size: Int) -> Data {
    let image = NSImage(size: NSSize(width: size, height: size))
    image.lockFocus()
    let scale = CGFloat(size) / 1024
    let transform = NSAffineTransform()
    transform.scale(by: scale)
    transform.concat()
    let background = NSBezierPath(roundedRect: NSRect(x: 65, y: 65, width: 894, height: 894), xRadius: 205, yRadius: 205)
    let shadow = NSShadow()
    shadow.shadowColor = NSColor.black.withAlphaComponent(0.16)
    shadow.shadowBlurRadius = 28
    shadow.shadowOffset = NSSize(width: 0, height: -10)
    shadow.set()
    NSColor(red: 0.91, green: 0.94, blue: 0.87, alpha: 1).setFill()
    background.fill()
    NSShadow().set()
    let cover = NSBezierPath(roundedRect: NSRect(x: 247, y: 218, width: 530, height: 582), xRadius: 35, yRadius: 35)
    NSColor(red: 0.29, green: 0.45, blue: 0.34, alpha: 1).setFill()
    cover.fill()
    let binding = NSBezierPath()
    binding.move(to: NSPoint(x: 300, y: 225))
    binding.line(to: NSPoint(x: 300, y: 790))
    binding.lineWidth = 3
    NSColor.white.withAlphaComponent(0.16).setStroke()
    binding.stroke()
    let book = NSBezierPath()
    book.move(to: NSPoint(x: 367, y: 605))
    book.curve(to: NSPoint(x: 522, y: 580), controlPoint1: NSPoint(x: 423, y: 625), controlPoint2: NSPoint(x: 481, y: 614))
    book.curve(to: NSPoint(x: 677, y: 605), controlPoint1: NSPoint(x: 571, y: 614), controlPoint2: NSPoint(x: 622, y: 625))
    book.line(to: NSPoint(x: 677, y: 411))
    book.curve(to: NSPoint(x: 522, y: 385), controlPoint1: NSPoint(x: 622, y: 430), controlPoint2: NSPoint(x: 571, y: 419))
    book.curve(to: NSPoint(x: 367, y: 411), controlPoint1: NSPoint(x: 481, y: 419), controlPoint2: NSPoint(x: 423, y: 430))
    book.close()
    book.lineWidth = 12
    book.lineJoinStyle = .round
    NSColor(red: 0.95, green: 0.97, blue: 0.9, alpha: 1).setStroke()
    book.stroke()
    let middle = NSBezierPath()
    middle.move(to: NSPoint(x: 522, y: 580))
    middle.line(to: NSPoint(x: 522, y: 391))
    middle.lineWidth = 9
    middle.lineCapStyle = .round
    middle.stroke()
    let bookmark = NSBezierPath()
    bookmark.move(to: NSPoint(x: 638, y: 801))
    bookmark.line(to: NSPoint(x: 638, y: 680))
    bookmark.line(to: NSPoint(x: 669, y: 701))
    bookmark.line(to: NSPoint(x: 700, y: 680))
    bookmark.line(to: NSPoint(x: 700, y: 801))
    bookmark.close()
    NSColor(red: 0.81, green: 0.69, blue: 0.43, alpha: 1).setFill()
    bookmark.fill()
    image.unlockFocus()
    let bitmap = NSBitmapImageRep(data: image.tiffRepresentation!)!
    return bitmap.representation(using: .png, properties: [:])!
}
for size in [16, 32, 128, 256, 512] {
    try drawIcon(size).write(to: iconset.appendingPathComponent("icon_\(size)x\(size).png"))
    try drawIcon(size * 2).write(to: iconset.appendingPathComponent("icon_\(size)x\(size)@2x.png"))
}
try drawIcon(1024).write(to: base.appendingPathComponent("public/icon.png"))
let process = Process()
process.executableURL = URL(fileURLWithPath: "/usr/bin/iconutil")
process.arguments = ["-c", "icns", iconset.path, "-o", base.appendingPathComponent("public/icon.icns").path]
try process.run()
process.waitUntilExit()
if process.terminationStatus != 0 { exit(process.terminationStatus) }
print("Created public/icon.icns")
