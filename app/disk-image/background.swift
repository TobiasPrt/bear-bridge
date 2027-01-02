// Draws background.tiff, the picture behind the icons in the disk image:
//
//   swift app/disk-image/background.swift
//
// The icons are not in it. Finder puts them where layout.py says, so change a
// position in both files. The picture is larger than the window, so that the
// land goes on when somebody makes the window bigger.
import AppKit

let folder = URL(fileURLWithPath: #filePath).deletingLastPathComponent()
let canvas = NSSize(width: 1600, height: 1000)
let center: CGFloat = 330 // the middle of the window
let line: CGFloat = 228 // the middle of both icons, from the top
let red = NSColor(srgbRed: 0xCA / 255, green: 0x29 / 255, blue: 0x2D / 255, alpha: 1) // as in Style.swift
let ink = NSColor(srgbRed: 0x23 / 255, green: 0x20 / 255, blue: 0x20 / 255, alpha: 1)

let grey = NSColor(srgbRed: 0xD2 / 255, green: 0xD2 / 255, blue: 0xD2 / 255, alpha: 1) // of the ground in hero.png

func stroke(_ path: NSBezierPath) {
    path.lineWidth = 1.5
    path.lineCapStyle = .round
    path.lineJoinStyle = .round
    path.stroke()
}

/// A line over the land, from left to right, as in Landscape.swift. Each point
/// has the slope of the line there, so it is smooth.
func ridge(_ points: [(x: CGFloat, y: CGFloat, slope: CGFloat)]) {
    let path = NSBezierPath()
    path.move(to: NSPoint(x: points[0].x, y: points[0].y))
    for (a, b) in zip(points, points.dropFirst()) {
        let third = (b.x - a.x) / 3
        path.curve(to: NSPoint(x: b.x, y: b.y), controlPoint1: NSPoint(x: a.x + third, y: a.y + third * a.slope),
                   controlPoint2: NSPoint(x: b.x - third, y: b.y - third * b.slope))
    }
    stroke(path)
}

func draw() {
    NSColor.white.setFill()
    NSRect(origin: .zero, size: canvas).fill()

    let text = NSAttributedString(string: "Drag Bear Bridge into Applications", attributes: [
        .font: NSFont.systemFont(ofSize: 26, weight: .bold), .foregroundColor: ink, .kern: -0.5,
    ])
    text.draw(at: NSPoint(x: center - text.size().width / 2, y: 26))

    // The bear on the bridge and the ground behind it, without the hills: they
    // would run through the text. The numbers are pixels in hero.png.
    let hero = NSBitmapImageRep(data: try! Data(contentsOf: folder.appendingPathComponent("../Resources/hero.png")))!
    let part = NSRect(x: 52, y: 150, width: 444, height: 202)
    let scale: CGFloat = 0.5
    NSGraphicsContext.saveGraphicsState()
    let move = NSAffineTransform()
    move.translateX(by: center - part.midX * scale, yBy: line - 46 - part.maxY * scale)
    move.scale(by: scale)
    move.concat()
    NSBezierPath(rect: NSRect(x: 0, y: part.minY, width: 549, height: 206)).addClip()
    hero.draw(in: NSRect(x: 0, y: 0, width: hero.pixelsWide, height: hero.pixelsHigh), from: .zero, operation: .sourceOver,
              fraction: 1, respectFlipped: true, hints: [.interpolation: NSImageInterpolation.high.rawValue])
    NSGraphicsContext.restoreGraphicsState()

    // The land goes on to both sides, above the icons. Each line starts inside
    // the line of the drawing that it continues.
    grey.setStroke()
    ridge([(0, 92, -0.1), (78, 84, 0), (172, 120, 0.28)])
    ridge([(0, 119, 0), (100, 117, 0), (196.5, 120.6, 0)])
    ridge([(463.5, 120.6, 0), (560, 117, 0), (660, 121, 0), (900, 116, 0), (1250, 122, 0), (1600, 118, 0)])
    ridge([(497, 119.6, -0.28), (590, 86, 0), (700, 104, 0), (900, 80, 0), (1200, 104, 0), (1600, 84, 0)])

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
