import SwiftUI

/// What continues a drawing to both edges of the window: its own lines, and a
/// few small things. All numbers are points from the top left corner of the
/// drawing. Each line starts inside the line of the drawing that it continues,
/// with the same height, slope, thickness and grey, so that no joint is visible.
struct Landscape: View {
    var lines: [Ridge] = []
    var trees: [(x: CGFloat, y: CGFloat, height: CGFloat)] = [] // y is where it stands
    var tufts: [CGPoint] = []
    var clouds: [(x: CGFloat, y: CGFloat, width: CGFloat)] = []
    var grey: UInt32
    var width: CGFloat

    /// How far it goes to each side, and below. No window is wider.
    static let reach = CGSize(width: 700, height: 30)

    var body: some View {
        Canvas { context, _ in
            context.translateBy(x: Self.reach.width, y: 0)
            var all = Path()
            for line in lines { all.addPath(line.path) }
            for tree in trees { all.addPath(Self.tree(tree.height).offsetBy(dx: tree.x, dy: tree.y)) }
            for tuft in tufts { all.addPath(Self.tuft.offsetBy(dx: tuft.x, dy: tuft.y)) }
            for cloud in clouds { all.addPath(Self.cloud(cloud.width).offsetBy(dx: cloud.x, dy: cloud.y)) }
            context.stroke(all, with: .color(Color(hex: grey)), style: StrokeStyle(lineWidth: width, lineCap: .round, lineJoin: .round))
        }
        .allowsHitTesting(false)
    }

    /// Three pairs of branches on a trunk, standing on 0, 0.
    private static func tree(_ h: CGFloat) -> Path {
        Path { p in
            p.move(to: CGPoint(x: 0, y: 0))
            p.addLine(to: CGPoint(x: 0, y: -h))
            for (top, out, down) in [(1, 0.195, 0.22), (0.71, 0.22, 0.21), (0.45, 0.25, 0.23)] as [(CGFloat, CGFloat, CGFloat)] {
                p.move(to: CGPoint(x: -out * h, y: (down - top) * h))
                p.addLine(to: CGPoint(x: 0, y: -top * h))
                p.addLine(to: CGPoint(x: out * h, y: (down - top) * h))
            }
        }
    }

    private static let tuft = Path { p in
        p.move(to: CGPoint(x: 0, y: -6))
        p.addQuadCurve(to: CGPoint(x: 4, y: 0), control: CGPoint(x: 3, y: -6))
        p.addQuadCurve(to: CGPoint(x: 11, y: -9), control: CGPoint(x: 7, y: -8))
        p.addQuadCurve(to: CGPoint(x: 12, y: 0), control: CGPoint(x: 13, y: -6))
        p.addQuadCurve(to: CGPoint(x: 19, y: -5), control: CGPoint(x: 16, y: -6))
        p.addQuadCurve(to: CGPoint(x: 18, y: 0), control: CGPoint(x: 20, y: -2))
    }

    /// Four bumps on a flat line.
    private static func cloud(_ w: CGFloat) -> Path {
        Path { p in
            p.move(to: CGPoint(x: 0, y: 0))
            p.addCurve(to: CGPoint(x: 0.2, y: -0.17), control1: CGPoint(x: -0.02, y: -0.13), control2: CGPoint(x: 0.09, y: -0.21))
            p.addCurve(to: CGPoint(x: 0.63, y: -0.21), control1: CGPoint(x: 0.24, y: -0.42), control2: CGPoint(x: 0.56, y: -0.42))
            p.addCurve(to: CGPoint(x: 0.85, y: -0.12), control1: CGPoint(x: 0.71, y: -0.27), control2: CGPoint(x: 0.83, y: -0.23))
            p.addCurve(to: CGPoint(x: 1, y: 0), control1: CGPoint(x: 0.93, y: -0.14), control2: CGPoint(x: 1, y: -0.08))
            p.closeSubpath()
        }
        .applying(CGAffineTransform(scaleX: w, y: w))
    }
}

/// A line over the land, from left to right. Each point has the slope of the
/// line there, so it is smooth.
struct Ridge {
    var points: [(x: CGFloat, y: CGFloat, slope: CGFloat)]
    init(_ points: (CGFloat, CGFloat, CGFloat)...) { self.points = points.map { ($0.0, $0.1, $0.2) } }

    var path: Path {
        Path { p in
            p.move(to: CGPoint(x: points[0].x, y: points[0].y))
            for (a, b) in zip(points, points.dropFirst()) {
                let third = (b.x - a.x) / 3
                p.addCurve(to: CGPoint(x: b.x, y: b.y), control1: CGPoint(x: a.x + third, y: a.y + third * a.slope),
                           control2: CGPoint(x: b.x - third, y: b.y - third * b.slope))
            }
        }
    }
}

extension Landscape {
    /// The ground of the trees on the left and on the right.
    static let trees = Landscape(lines: [
        Ridge((-640, 250, 0), (-90, 252, 0), (66, 249.3, 0)),
        Ridge((810, 240.4, 0), (970, 243.5, 0), (1520, 240, 0)),
    ], grey: 0xCCCCCC, width: 1.85)
}

extension Art {
    var landscape: Landscape {
        switch self {
        case .hero:
            Landscape(lines: [
                // the hills
                Ridge((-265, 104, -0.1), (-165, 78, 0), (-62, 110, 0), (6.9, 95.5, -0.31)),
                Ridge((354, 95.2, 0.47), (420, 114, 0), (520, 84, 0), (625, 108, 0.12)),
                // the ground behind the bridge
                Ridge((-265, 152, 0), (-130, 157, 0), (6.9, 150.8, 0)),
                Ridge((354, 150.8, 0), (480, 156, 0), (625, 150, 0)),
                // the banks
                Ridge((-265, 226, 0), (-110, 231, 0), (39.8, 228.4, 0)),
                Ridge((321.2, 228.5, 0), (460, 232, 0), (625, 227, 0)),
            ], trees: [(-192, 154.8, 42), (-168, 156, 30), (540, 153.8, 40)], tufts: [CGPoint(x: -96, y: 196), CGPoint(x: 452, y: 192)],
            clouds: [(506, 34, 58)], grey: 0xD2D2D2, width: 1.95)
        case .reading:
            Landscape(lines: [
                Ridge((-640, 128, -0.08), (-500, 114, 0), (-270, 174.8, 0.17)),
                Ridge((-640, 173, 0), (-420, 169, 0), (-170, 178, 0), (6.5, 169.2, -0.165)),
                Ridge((223.9, 168.9, 0.171), (262, 173.5, 0.07)),
            ], trees: [(-176, 178, 42), (-152, 178, 30)], tufts: [CGPoint(x: -400, y: 196)], grey: 0xCECECE, width: 1.9)
        case .building:
            Landscape(lines: [
                Ridge((-540, 102, -0.06), (-420, 90, 0), (-215, 131.6, 0.14)),
                Ridge((-540, 130, 0), (-330, 129, 0), (-140, 133, 0), (7.4, 131.8, 0)),
                Ridge((323.3, 131.4, 0), (360, 131.8, 0.01)),
            ], trees: [(-122, 133, 38), (-100, 132.8, 27)], tufts: [CGPoint(x: -330, y: 148)], grey: 0xB0B0B0, width: 1.76)
        case .waving:
            Landscape(lines: [
                Ridge((-610, 167, -0.05), (-490, 158, 0), (-290, 185.1, 0.11)),
                Ridge((-610, 184, 0), (-420, 183, 0), (-170, 187, 0), (35.8, 184.4, 0)),
                Ridge((146.7, 184.4, 0), (280, 187, 0)),
            ], trees: [(-212, 186.7, 30), (-194, 186.9, 22)], tufts: [CGPoint(x: -400, y: 200)], grey: 0xD9D9D9, width: 1.95)
        case .broken:
            Landscape(lines: [
                Ridge((-560, 132, -0.07), (-430, 118, 0), (-205, 169.9, 0.16)),
                Ridge((-560, 168, 0), (-350, 167, 0), (-130, 171, 0), (6, 169.7, 0)),
                Ridge((282.6, 169.7, 0), (335, 170.3, 0.01)),
            ], trees: [(-124, 171, 40), (-101, 170.8, 29)], tufts: [CGPoint(x: -345, y: 186)], grey: 0xB0B0B0, width: 1.73)
        }
    }
}
