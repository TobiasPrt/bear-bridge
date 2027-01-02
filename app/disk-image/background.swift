// Draws background.tiff, the picture behind the icons in the disk image:
//
//   swift app/disk-image/background.swift
//
// The icons are not in it. Finder puts them where layout.py says, so change a
// position in both files. The picture is larger than the window, so that it
// stays white when somebody makes the window bigger.
import AppKit

let folder = URL(fileURLWithPath: #filePath).deletingLastPathComponent()
let canvas = NSSize(width: 1600, height: 1000)
let center: CGFloat = 330 // the middle of the window
let line: CGFloat = 228 // the middle of both icons, from the top
let red = NSColor(srgbRed: 0xCA / 255, green: 0x29 / 255, blue: 0x2D / 255, alpha: 1) // as in Style.swift
let ink = NSColor(srgbRed: 0x23 / 255, green: 0x20 / 255, blue: 0x20 / 255, alpha: 1)

func draw() {
    NSColor.white.setFill()
    NSRect(origin: .zero, size: canvas).fill()

    let text = NSAttributedString(string: "Drag Bear Bridge into Applications", attributes: [
        .font: NSFont.systemFont(ofSize: 26, weight: .bold), .foregroundColor: ink, .kern: -0.5,
    ])
    text.draw(at: NSPoint(x: center - text.size().width / 2, y: 26))

    // The bear on the bridge, without the landscape around it. The numbers are
    // pixels in hero.png.
    let hero = NSBitmapImageRep(data: try! Data(contentsOf: folder.appendingPathComponent("../Resources/hero.png")))!
    let part = NSRect(x: 52, y: 150, width: 444, height: 202)
    let scale: CGFloat = 0.5
    NSGraphicsContext.saveGraphicsState()
    let move = NSAffineTransform()
    move.translateX(by: center - part.midX * scale, yBy: line - 46 - part.maxY * scale)
    move.scale(by: scale)
    move.concat()
    let shape = NSBezierPath(rect: NSRect(x: 150, y: part.minY, width: 250, height: 120))
    shape.appendRect(NSRect(x: 75, y: 262, width: 396, height: 80))
    shape.appendRect(NSRect(x: part.minX, y: 330, width: part.width, height: part.maxY - 330))
    shape.windingRule = .nonZero
    shape.addClip()
    hero.draw(in: NSRect(x: 0, y: 0, width: hero.pixelsWide, height: hero.pixelsHigh), from: .zero, operation: .sourceOver,
              fraction: 1, respectFlipped: true, hints: [.interpolation: NSImageInterpolation.high.rawValue])
    NSGraphicsContext.restoreGraphicsState()

    let arrow = NSBezierPath()
    arrow.move(to: NSPoint(x: center - 98, y: line))
    arrow.line(to: NSPoint(x: center + 98, y: line))
    arrow.move(to: NSPoint(x: center + 68, y: line - 30))
    arrow.line(to: NSPoint(x: center + 98, y: line))
    arrow.line(to: NSPoint(x: center + 68, y: line + 30))
    arrow.lineWidth = 14
    arrow.lineCapStyle = .round
    arrow.lineJoinStyle = .round
    red.setStroke()
    arrow.stroke()
}

// Once for usual screens and once for Retina, in one file.
let pictures = [1, 2].map { (scale: CGFloat) -> NSBitmapImageRep in
    let picture = NSBitmapImageRep(
        bitmapDataPlanes: nil, pixelsWide: Int(canvas.width * scale), pixelsHigh: Int(canvas.height * scale), bitsPerSample: 8,
        samplesPerPixel: 4, hasAlpha: true, isPlanar: false, colorSpaceName: .deviceRGB, bytesPerRow: 0, bitsPerPixel: 0
    )!.retagging(with: .sRGB)!
    let context = NSGraphicsContext(bitmapImageRep: picture)!.cgContext
    context.translateBy(x: 0, y: canvas.height * scale)
    context.scaleBy(x: scale, y: -scale)
    NSGraphicsContext.current = NSGraphicsContext(cgContext: context, flipped: true)
    draw()
    picture.size = canvas
    return picture
}
let file = NSBitmapImageRep.representationOfImageReps(in: pictures, using: .tiff, properties: [.compressionMethod: NSBitmapImageRep.TIFFCompression.lzw.rawValue])!
try! file.write(to: folder.appendingPathComponent("background.tiff"))
